package watcher

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func collect(t *testing.T) (chan string, FileChangeHandler) {
	t.Helper()
	ch := make(chan string, 64)
	return ch, func(path string) { ch <- path }
}

func waitFor(t *testing.T, ch chan string, want string) {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case got := <-ch:
			if got == want {
				return
			}
		case <-deadline:
			t.Fatalf("timed out waiting for event %q", want)
		}
	}
}

func TestWatcher_RestartAfterStop(t *testing.T) {
	dir := t.TempDir()
	ch, handler := collect(t)
	w := New(handler, 50*time.Millisecond)
	if err := w.Start(dir); err != nil {
		t.Fatal(err)
	}
	w.Stop()
	// Reuse after Stop used to panic closing an already-closed channel.
	if err := w.Start(dir); err != nil {
		t.Fatal(err)
	}
	defer w.Stop()
	// Double Start must not leak the first watcher.
	if err := w.Start(dir); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "index.html")
	if err := os.WriteFile(file, []byte("<html/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ch, file)
}

func TestWatcher_NewDirectoryAndRemoval(t *testing.T) {
	dir := t.TempDir()
	ch, handler := collect(t)
	w := New(handler, 50*time.Millisecond)
	if err := w.Start(dir); err != nil {
		t.Fatal(err)
	}
	defer w.Stop()

	sub := filepath.Join(dir, "pages")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	// Give the watcher a moment to register the new directory.
	time.Sleep(300 * time.Millisecond)
	file := filepath.Join(sub, "about.html")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ch, file)

	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	waitFor(t, ch, file)
}
