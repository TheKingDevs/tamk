package usecase

import (
	"archive/zip"
	"os"
	"path/filepath"
	"testing"
)

func TestZipDir_Basic(t *testing.T) {
	srcDir := t.TempDir()
	destFile := filepath.Join(t.TempDir(), "out.zip")

	os.WriteFile(filepath.Join(srcDir, "file1.txt"), []byte("hello"), 0o644)
	os.WriteFile(filepath.Join(srcDir, "file2.txt"), []byte("world"), 0o644)

	if err := zipDir(srcDir, destFile); err != nil {
		t.Fatalf("zipDir() error = %v", err)
	}

	if _, err := os.Stat(destFile); os.IsNotExist(err) {
		t.Fatal("zip file was not created")
	}

	r, err := zip.OpenReader(destFile)
	if err != nil {
		t.Fatalf("failed to open zip: %v", err)
	}
	defer r.Close()

	if len(r.File) != 2 {
		t.Errorf("zip contains %d files, want 2", len(r.File))
	}
}

func TestZipDir_Empty(t *testing.T) {
	srcDir := t.TempDir()
	destFile := filepath.Join(t.TempDir(), "empty.zip")

	if err := zipDir(srcDir, destFile); err != nil {
		t.Fatalf("zipDir() error = %v", err)
	}

	r, err := zip.OpenReader(destFile)
	if err != nil {
		t.Fatalf("failed to open zip: %v", err)
	}
	defer r.Close()

	if len(r.File) != 0 {
		t.Errorf("zip contains %d files, want 0", len(r.File))
	}
}

func TestZipDir_WithSubdirectory(t *testing.T) {
	srcDir := t.TempDir()
	subDir := filepath.Join(srcDir, "sub")
	os.MkdirAll(subDir, 0o755)
	os.WriteFile(filepath.Join(subDir, "nested.txt"), []byte("nested"), 0o644)
	os.WriteFile(filepath.Join(srcDir, "root.txt"), []byte("root"), 0o644)

	destFile := filepath.Join(t.TempDir(), "nested.zip")
	if err := zipDir(srcDir, destFile); err != nil {
		t.Fatalf("zipDir() error = %v", err)
	}

	r, err := zip.OpenReader(destFile)
	if err != nil {
		t.Fatalf("failed to open zip: %v", err)
	}
	defer r.Close()

	if len(r.File) < 2 {
		t.Errorf("zip contains %d files, want at least 2", len(r.File))
	}

	found := false
	for _, f := range r.File {
		if f.Name == "sub/nested.txt" || f.Name == "sub\\nested.txt" {
			found = true
			break
		}
	}
	if !found {
		t.Error("nested file not found in zip")
	}
}

func TestZipDir_NonexistentSource(t *testing.T) {
	destFile := filepath.Join(t.TempDir(), "out.zip")
	err := zipDir("/nonexistent/path", destFile)
	if err == nil {
		t.Error("zipDir() with nonexistent source should return error")
	}
}

func TestExtractZipFile_RejectsZipSlip(t *testing.T) {
	zipPath := filepath.Join(t.TempDir(), "evil.zip")
	f, err := os.Create(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	entry, _ := w.Create("../escaped.txt")
	entry.Write([]byte("x"))
	w.Close()
	f.Close()

	dest := filepath.Join(t.TempDir(), "dest")
	if err := extractZipFile(zipPath, dest); err == nil {
		t.Fatal("extractZipFile accepted a zip-slip entry")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dest), "escaped.txt")); !os.IsNotExist(err) {
		t.Fatal("zip-slip entry was written outside destination")
	}
}

func TestAddFileToZip_ReplacesEntry(t *testing.T) {
	dir := t.TempDir()
	zipPath := filepath.Join(dir, "app.apk")
	src := filepath.Join(dir, "src")
	os.MkdirAll(src, 0o755)
	os.WriteFile(filepath.Join(src, "classes.dex"), []byte("old"), 0o644)
	os.WriteFile(filepath.Join(src, "AndroidManifest.xml"), []byte("<manifest/>"), 0o644)
	if err := zipDir(src, zipPath); err != nil {
		t.Fatal(err)
	}
	dex := filepath.Join(dir, "classes.dex")
	os.WriteFile(dex, []byte("new-dex"), 0o644)
	if err := addFileToZip(zipPath, dex); err != nil {
		t.Fatal(err)
	}
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if len(r.File) != 2 {
		t.Fatalf("zip has %d entries, want 2", len(r.File))
	}
	for _, file := range r.File {
		if file.Name == "classes.dex" && file.UncompressedSize64 != uint64(len("new-dex")) {
			t.Errorf("classes.dex not replaced: size %d", file.UncompressedSize64)
		}
	}
}

func TestCopyDirTree_SkipsSymlinks(t *testing.T) {
	src := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.txt")
	os.WriteFile(outside, []byte("secret"), 0o644)
	os.WriteFile(filepath.Join(src, "ok.txt"), []byte("ok"), 0o644)
	if err := os.Symlink(outside, filepath.Join(src, "link.txt")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	dest := filepath.Join(t.TempDir(), "dest")
	if err := copyDirTree(src, dest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "ok.txt")); err != nil {
		t.Error("regular file not copied")
	}
	if _, err := os.Lstat(filepath.Join(dest, "link.txt")); !os.IsNotExist(err) {
		t.Error("symlink was copied")
	}
}
