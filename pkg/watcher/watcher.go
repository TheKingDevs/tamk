// Package watcher watches project files for changes.
package watcher

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/TheKingDevs/tamk/pkg/logger"
)

type FileChangeHandler func(path string)

type ExtSet map[string]bool

var WatchExtensions = ExtSet{
	".html": true, ".css": true, ".js": true,
	".json": true, ".png": true, ".jpg": true,
	".jpeg": true, ".svg": true, ".webp": true,
	".xml": true, ".kt": true, ".java": true,
	// tamk.config: an external WebApp dev session watches it so a
	// web_url edit reloads clients instead of going unnoticed.
	".config": true,
}

var IgnoreDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"secret":       true,
	".idea":        true,
	".tamk-build":  true,
}

type Watcher struct {
	watcher  *fsnotify.Watcher
	handler  FileChangeHandler
	debounce time.Duration
	events   chan string
	done     chan struct{}
	mu       sync.Mutex
	running  bool
	timer    *time.Timer
	pending  map[string]struct{}
	wg       sync.WaitGroup
}

func New(handler FileChangeHandler, debounce time.Duration) *Watcher {
	if debounce == 0 {
		debounce = 500 * time.Millisecond
	}
	return &Watcher{
		handler:  handler,
		debounce: debounce,
		events:   make(chan string, 256),
		done:     make(chan struct{}),
		pending:  make(map[string]struct{}),
	}
}

func (w *Watcher) Start(watchPath string) error {
	// Restarting a running watcher stops the previous one first instead
	// of leaking its fsnotify instance and goroutines.
	w.Stop()

	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}

	if err := filepath.WalkDir(watchPath, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			// Never skip the root itself, even if its name is ignored.
			if path != watchPath && IgnoreDirs[filepath.Base(path)] {
				return filepath.SkipDir
			}
			return watcher.Add(path)
		}
		return nil
	}); err != nil {
		watcher.Close()
		return err
	}

	w.mu.Lock()
	w.watcher = watcher
	// Fresh channels per run: reusing a stopped watcher must not close
	// an already-closed done channel.
	w.events = make(chan string, 256)
	w.done = make(chan struct{})
	w.pending = make(map[string]struct{})
	w.running = true
	w.mu.Unlock()

	w.wg.Add(2)
	go w.processEvents()
	go w.watchLoop()

	return nil
}

func (w *Watcher) Stop() {
	w.mu.Lock()
	if !w.running {
		w.mu.Unlock()
		return
	}
	w.running = false
	done := w.done
	watcher := w.watcher
	w.mu.Unlock()

	close(done)
	if watcher != nil {
		watcher.Close()
	}
	w.wg.Wait()
}

func (w *Watcher) IsRunning() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.running
}

func (w *Watcher) watchLoop() {
	defer w.wg.Done()
	defer func() {
		if r := recover(); r != nil {
			logger.Error(fmt.Sprintf("Watcher watchLoop panicked: %v", r))
		}
	}()
	if w.watcher == nil {
		return
	}
	for {
		select {
		case event, ok := <-w.watcher.Events:
			if !ok {
				return
			}
			if event.Op&fsnotify.Create != 0 {
				// Directories created after Start must be watched too,
				// otherwise files inside them never trigger a rebuild.
				if info, err := os.Stat(event.Name); err == nil && info.IsDir() {
					if !IgnoreDirs[filepath.Base(event.Name)] {
						_ = filepath.WalkDir(event.Name, func(path string, d os.DirEntry, err error) error {
							if err == nil && d.IsDir() {
								if path != event.Name && IgnoreDirs[filepath.Base(path)] {
									return filepath.SkipDir
								}
								_ = w.watcher.Add(path)
							}
							return nil
						})
					}
					continue
				}
			}
			if event.Op&(fsnotify.Write|fsnotify.Create|fsnotify.Remove|fsnotify.Rename) != 0 {
				ext := strings.ToLower(filepath.Ext(event.Name))
				if WatchExtensions[ext] {
					w.queueEvent(event.Name)
				}
			}
		case err, ok := <-w.watcher.Errors:
			if !ok {
				return
			}
			logger.Warn(fmt.Sprintf("Watcher error: %v", err))
		case <-w.done:
			return
		}
	}
}

func (w *Watcher) queueEvent(name string) {
	select {
	case w.events <- name:
	default:
		logger.Warn(fmt.Sprintf("Watcher event queue full, dropping change to %s", name))
	}
}

func (w *Watcher) processEvents() {
	defer w.wg.Done()
	defer func() {
		if r := recover(); r != nil {
			logger.Error(fmt.Sprintf("Watcher panicked: %v", r))
		}
	}()
	if w.watcher == nil {
		return
	}

	w.timer = time.NewTimer(w.debounce)
	w.timer.Stop()

	for {
		select {
		case path := <-w.events:
			w.mu.Lock()
			w.pending[path] = struct{}{}
			w.timer.Reset(w.debounce)
			w.mu.Unlock()

		case <-w.timer.C:
			w.mu.Lock()
			pending := w.pending
			w.pending = make(map[string]struct{})
			w.mu.Unlock()

			for path := range pending {
				select {
				case <-w.done:
					w.timer.Stop()
					return
				default:
				}
				w.handler(path)
			}

		case <-w.done:
			w.timer.Stop()
			return
		}
	}
}
