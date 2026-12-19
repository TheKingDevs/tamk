package usecase

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFindAPKInDir_ReleaseAPK(t *testing.T) {
	tmpDir := t.TempDir()
	apk := filepath.Join(tmpDir, "myapp-1.0.0-release.apk")
	os.WriteFile(apk, []byte("fake"), 0o644)

	got, err := FindAPKInDir(tmpDir)
	if err != nil {
		t.Fatalf("FindAPKInDir() error = %v", err)
	}
	if got != apk {
		t.Errorf("FindAPKInDir() = %q, want %q", got, apk)
	}
}

func TestFindAPKInDir_DevAPK(t *testing.T) {
	tmpDir := t.TempDir()
	apk := filepath.Join(tmpDir, "myapp-1.0.0-dev.apk")
	os.WriteFile(apk, []byte("fake"), 0o644)

	got, err := FindAPKInDir(tmpDir)
	if err != nil {
		t.Fatalf("FindAPKInDir() error = %v", err)
	}
	if got != apk {
		t.Errorf("FindAPKInDir() = %q, want %q", got, apk)
	}
}

func TestFindAPKInDir_PrefersRelease(t *testing.T) {
	tmpDir := t.TempDir()
	release := filepath.Join(tmpDir, "app-1.0.0-release.apk")
	dev := filepath.Join(tmpDir, "app-1.0.0-dev.apk")
	os.WriteFile(release, []byte("release"), 0o644)
	os.WriteFile(dev, []byte("dev"), 0o644)

	got, err := FindAPKInDir(tmpDir)
	if err != nil {
		t.Fatalf("FindAPKInDir() error = %v", err)
	}
	if got != release {
		t.Errorf("FindAPKInDir() = %q, want %q (should prefer release)", got, release)
	}
}

func TestFindAPKInDir_NotFound(t *testing.T) {
	tmpDir := t.TempDir()
	_, err := FindAPKInDir(tmpDir)
	if err == nil {
		t.Error("FindAPKInDir() should return error when no APK found")
	}
}
