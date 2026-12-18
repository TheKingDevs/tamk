//go:build !windows

package tools

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/pkg/download"
	"github.com/TheKingDevs/tamk/pkg/progress"
)

// Pinned build-tool versions downloaded by `tamk setup` when they are not
// already on the PATH. All artifacts come from the official distribution
// points: Google's Android repository and the Kotlin/bundletool releases.
const (
	buildToolsVersion = "35.0.1"
	kotlinVersion     = "2.5.0"
	bundletoolVersion = "1.18.3"
)

func buildToolsURL() (string, error) {
	switch runtime.GOOS {
	case "linux":
		if runtime.GOARCH != "amd64" {
			return "", fmt.Errorf("no official Android build-tools download for linux/%s: install aapt2, apksigner, zipalign and d8 with your package manager and put them on the PATH", runtime.GOARCH)
		}
		return "https://dl.google.com/android/repository/build-tools_r" + buildToolsVersion + "_linux.zip", nil
	case "darwin":
		return "https://dl.google.com/android/repository/build-tools_r" + buildToolsVersion + "_macosx.zip", nil
	default:
		return "", fmt.Errorf("automatic tool download is not available on %s: install aapt2, apksigner, zipalign, d8 and kotlinc and put them on the PATH", runtime.GOOS)
	}
}

func kotlinCompilerURL() string {
	return "https://github.com/JetBrains/kotlin/releases/download/v" + kotlinVersion +
		"/kotlin-compiler-" + kotlinVersion + ".zip"
}

func bundletoolURL() string {
	return "https://github.com/google/bundletool/releases/download/" + bundletoolVersion +
		"/bundletool-all-" + bundletoolVersion + ".jar"
}

// buildToolsFiles is the subset of the build-tools archive tamk needs;
// extracting everything would also install LLVM/renderscript (~150 MB).
var buildToolsFiles = map[string]bool{
	"aapt2":              true,
	"zipalign":           true,
	"apksigner":          true,
	"d8":                 true,
	"dexdump":            true,
	"lib/apksigner.jar":  true,
	"lib/d8.jar":         true,
	"lib64/libc++.so":    true,
	"lib64/libc++.so.1":  true,
	"NOTICE.txt":         true,
	"source.properties":  true,
	"runtime.properties": true,
}

// downloadMissingTools fetches every build tool that neither the PATH nor
// the tools directory provides yet. It keeps going after a failure so one
// broken download does not hide the others, and reports all of them.
func (m *systemToolManager) downloadMissingTools(ctx context.Context) error {
	if config.IsTermuxEnv() {
		// Termux: tools come from pkg, the Linux binaries would not run.
		var missing []string
		for _, name := range []string{"aapt2", "kotlinc", "d8", "apksigner", "zipalign", "keytool", "java"} {
			if _, err := m.resolveTool(name); err != nil {
				missing = append(missing, name)
			}
		}
		if len(missing) > 0 {
			return fmt.Errorf("missing tools (%s): install them in Termux with 'pkg install -y aapt2 kotlin d8 apksigner zipalign %s'", strings.Join(missing, ", "), TermuxJDKPackage)
		}
		return nil
	}

	var failures []string

	needsBuildTools := false
	for _, name := range []string{"aapt2", "zipalign", "apksigner", "d8"} {
		if _, err := m.resolveTool(name); err != nil {
			if _, jarErr := m.resolveTool(name + ".jar"); jarErr != nil {
				needsBuildTools = true
			}
		}
	}
	if needsBuildTools {
		if err := m.downloadBuildTools(ctx); err != nil {
			failures = append(failures, err.Error())
		}
	}

	if _, err := m.resolveTool("kotlinc"); err != nil {
		if err := m.downloadKotlinCompiler(ctx); err != nil {
			failures = append(failures, err.Error())
		}
	}

	if _, err := m.resolveTool("bundletool"); err != nil {
		if _, jarErr := m.resolveTool("bundletool.jar"); jarErr != nil {
			if err := m.downloadBundletool(ctx); err != nil {
				failures = append(failures, err.Error())
			}
		}
	}

	if len(failures) > 0 {
		return fmt.Errorf("could not download every build tool: %s", strings.Join(failures, "; "))
	}
	return nil
}

func (m *systemToolManager) downloadBuildTools(ctx context.Context) error {
	url, err := buildToolsURL()
	if err != nil {
		return err
	}
	return progress.RunBytes(os.Stderr, "Downloading Android build-tools "+buildToolsVersion, func(report func(written, total int64)) error {
		zipPath, err := m.fetchToTemp(ctx, url, report)
		if err != nil {
			return fmt.Errorf("download build-tools: %w", err)
		}
		defer func() { _ = os.Remove(zipPath) }()

		dest := filepath.Join(m.toolsDir, "build-tools")
		// The archive wraps everything in one android-<api>/ directory.
		return extractZip(zipPath, dest, true, func(rel string) bool {
			return buildToolsFiles[rel]
		})
	})
}

func (m *systemToolManager) downloadKotlinCompiler(ctx context.Context) error {
	return progress.RunBytes(os.Stderr, "Downloading Kotlin compiler "+kotlinVersion, func(report func(written, total int64)) error {
		zipPath, err := m.fetchToTemp(ctx, kotlinCompilerURL(), report)
		if err != nil {
			return fmt.Errorf("download Kotlin compiler: %w", err)
		}
		defer func() { _ = os.Remove(zipPath) }()

		// The archive root is kotlinc/, which becomes toolsDir/kotlinc.
		return extractZip(zipPath, m.toolsDir, false, func(rel string) bool {
			return strings.HasPrefix(rel, "kotlinc/")
		})
	})
}

func (m *systemToolManager) downloadBundletool(ctx context.Context) error {
	dest := filepath.Join(m.toolsDir, "bundletool.jar")
	return progress.RunBytes(os.Stderr, "Downloading bundletool "+bundletoolVersion, func(report func(written, total int64)) error {
		if err := download.ToFileWithProgress(ctx, bundletoolURL(), dest, 256<<20, report); err != nil {
			return fmt.Errorf("download bundletool: %w", err)
		}
		return nil
	})
}

// fetchToTemp downloads url into a temp file inside the tools directory.
func (m *systemToolManager) fetchToTemp(ctx context.Context, url string, report func(written, total int64)) (string, error) {
	if err := os.MkdirAll(m.toolsDir, 0o750); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(m.toolsDir, ".tamk-tool-*.zip")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	if err := tmp.Close(); err != nil {
		return "", err
	}
	_ = os.Remove(tmpPath) // download.ToFile renames over the destination

	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if err := download.ToFileWithProgress(ctx, url, tmpPath, 512<<20, report); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	return tmpPath, nil
}

// extractZip extracts the allowed entries of zipPath under destDir,
// atomically: extraction happens in a sibling temp directory that is
// renamed into place, so an interrupted setup never leaves half a tool
// that later looks installed. When stripFirst is set, the archive's single
// top-level directory is removed from every path.
func extractZip(zipPath, destDir string, stripFirst bool, allow func(rel string) bool) error {
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("open downloaded archive: %w", err)
	}
	defer reader.Close()

	parent := filepath.Dir(destDir)
	if err := os.MkdirAll(parent, 0o750); err != nil {
		return err
	}
	tmpDir, err := os.MkdirTemp(parent, ".tamk-extract-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmpDir) }()

	var total int64
	for _, f := range reader.File {
		rel := f.Name
		if stripFirst {
			if i := strings.Index(rel, "/"); i >= 0 {
				rel = rel[i+1:]
			} else {
				continue
			}
		}
		if rel == "" || !allow(rel) {
			continue
		}
		// Zip-slip guard: entries must stay inside the target directory,
		// and symlinks/special files are never materialized.
		target := filepath.Join(tmpDir, filepath.FromSlash(rel))
		if target != tmpDir && !strings.HasPrefix(target, tmpDir+string(os.PathSeparator)) {
			return fmt.Errorf("archive entry %q escapes target directory", f.Name)
		}
		if f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o750); err != nil {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if f.Mode()&0o111 != 0 {
			mode = 0o755
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode) // #nosec G304 -- target containment inside tmpDir is checked immediately above
		if err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			out.Close()
			return err
		}
		written, err := io.Copy(out, io.LimitReader(rc, 1<<30))
		rc.Close()
		closeErr := out.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		total += written
		if total > 2<<30 {
			return fmt.Errorf("extracted archive exceeds size limit")
		}
	}

	// Merge the extracted tree into destDir (destDir may already hold
	// other tools, e.g. toolsDir itself for kotlinc/).
	return mergeTree(tmpDir, destDir)
}

// mergeTree moves every entry of src into dst, replacing existing files.
func mergeTree(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0o750)
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(target, 0o750)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o750); err != nil {
			return err
		}
		// Same filesystem (sibling temp dir), so rename always works.
		_ = os.Remove(target)
		return os.Rename(path, target)
	})
}
