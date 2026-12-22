package usecase

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

func zipDir(src, dest string) error {
	f, err := os.Create(dest)
	if err != nil {
		return err
	}
	w := zip.NewWriter(f)

	walkErr := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == src {
			return nil
		}
		// Never follow symlinks: a link inside the project must not pull
		// files from outside it into the repackaged APK/AAB.
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, _ := filepath.Rel(src, path)
		if d.IsDir() {
			_, err := w.Create(rel + "/")
			return err
		}
		header := &zip.FileHeader{
			Name:   rel,
			Method: zip.Store,
		}
		header.Modified = time.Now()
		fw, err := w.CreateHeader(header)
		if err != nil {
			return err
		}
		fh, err := os.Open(path) // #nosec G122 -- symlinks are skipped earlier in this walk
		if err != nil {
			return err
		}
		_, err = io.Copy(fw, fh)
		fh.Close()
		return err
	})
	if walkErr != nil {
		w.Close()
		f.Close()
		return walkErr
	}
	if err := w.Close(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// extractZipFile extracts src into destDir in-process, rejecting entries
// that would escape destDir (zip-slip) and never materializing symlinks.
// It replaces the external `unzip` dependency.
func extractZipFile(src, destDir string) error {
	reader, err := zip.OpenReader(src)
	if err != nil {
		return err
	}
	defer reader.Close()

	cleanDest := filepath.Clean(destDir)
	if err := os.MkdirAll(cleanDest, 0o755); err != nil {
		return err
	}
	var total int64
	for _, f := range reader.File {
		target := filepath.Join(cleanDest, f.Name) // #nosec G305 -- containment against cleanDest is checked immediately below
		if target != cleanDest && !strings.HasPrefix(target, cleanDest+string(os.PathSeparator)) {
			return fmt.Errorf("zip entry %q escapes destination", f.Name)
		}
		if f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			rc.Close()
			return err
		}
		written, copyErr := io.Copy(out, io.LimitReader(rc, 1<<30))
		rc.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		total += written
		if total > 2<<30 {
			return fmt.Errorf("extracted zip exceeds size limit")
		}
	}
	return nil
}

// copyDirTree copies src into dest recursively, skipping symlinks.
// It replaces the external `cp -r` dependency. Files copy on the
// bounded io pool; directories are created first, in walk order.
func copyDirTree(src, dest string) error {
	type fileCopy struct{ from, to string }
	var files []fileCopy
	err := filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dest, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		files = append(files, fileCopy{path, target})
		return nil
	})
	if err != nil {
		return err
	}
	return parallelFor(len(files), currentBuildLimits().io, func(i int) error {
		in, err := os.Open(files[i].from) // #nosec G304 -- paths from walking the project's own tree
		if err != nil {
			return err
		}
		out, err := os.OpenFile(files[i].to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			in.Close()
			return err
		}
		_, copyErr := io.Copy(out, in)
		in.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
}

// addFileToZip inserts filePath into the zip at zipPath under its base
// name, replacing any existing entry with that name. It replaces the
// external `zip -j` dependency.
func addFileToZip(zipPath, filePath string) error {
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer reader.Close()

	tmp, err := os.CreateTemp(filepath.Dir(zipPath), ".tamk-zip-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	writer := zip.NewWriter(tmp)
	base := filepath.Base(filePath)
	for _, f := range reader.File {
		if f.Name == base {
			continue
		}
		if err := writer.Copy(f); err != nil {
			writer.Close()
			tmp.Close()
			return err
		}
	}
	header := &zip.FileHeader{Name: base, Method: zip.Store}
	header.Modified = time.Now()
	entry, err := writer.CreateHeader(header)
	if err != nil {
		writer.Close()
		tmp.Close()
		return err
	}
	in, err := os.Open(filePath)
	if err != nil {
		writer.Close()
		tmp.Close()
		return err
	}
	_, copyErr := io.Copy(entry, in)
	in.Close()
	if copyErr != nil {
		writer.Close()
		tmp.Close()
		return copyErr
	}
	if err := writer.Close(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Windows refuses to replace a file that is still open.
	if err := reader.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, zipPath)
}

// addEntriesToZip inserts files into the zip at explicit entry names
// (DEX files, lib/<abi>/*.so), replacing existing entries with the
// same name, in a single rewrite.
func addEntriesToZip(zipPath string, entries map[string]string) error {
	if len(entries) == 0 {
		return nil
	}
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer reader.Close()

	tmp, err := os.CreateTemp(filepath.Dir(zipPath), ".tamk-zip-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	writer := zip.NewWriter(tmp)
	for _, f := range reader.File {
		if _, replaced := entries[f.Name]; replaced {
			continue
		}
		if err := writer.Copy(f); err != nil {
			writer.Close()
			tmp.Close()
			return err
		}
	}
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		header := &zip.FileHeader{Name: name, Method: zip.Store}
		header.Modified = time.Now()
		entry, err := writer.CreateHeader(header)
		if err != nil {
			writer.Close()
			tmp.Close()
			return err
		}
		in, err := os.Open(entries[name]) // #nosec G304 -- entry files are build outputs and extracted library files
		if err != nil {
			writer.Close()
			tmp.Close()
			return err
		}
		_, copyErr := io.Copy(entry, in)
		in.Close()
		if copyErr != nil {
			writer.Close()
			tmp.Close()
			return copyErr
		}
	}
	if err := writer.Close(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	// Windows refuses to replace a file that is still open.
	if err := reader.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, zipPath)
}
