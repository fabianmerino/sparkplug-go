package drivers

import (
	"fmt"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

// ChangeFunc is called with the absolute path of a configuration file that
// changed. Calls are sequential, never concurrent.
type ChangeFunc func(configPath string)

// ConfigWatcher reports changes of configuration files.
//
// It watches the directories that contain the files rather than the files
// themselves: editors and tools that save atomically (write a temporary
// file, then rename it over the original) replace the inode, which ends a
// watch placed on the file. Kubernetes ConfigMap volumes, which swap a
// "..data" symlink, are handled too. Bursts of events for one file are
// debounced into a single notification.
type ConfigWatcher struct {
	watcher  *fsnotify.Watcher
	onChange ChangeFunc
	debounce time.Duration

	mu      sync.Mutex
	files   map[string]bool // absolute paths of watched files
	dirs    map[string]bool
	timers  map[string]*time.Timer
	stopped bool

	pending chan string
	done    chan struct{}
	wg      sync.WaitGroup
}

// NewConfigWatcher creates a watcher that calls onChange after debounce
// without further events for a file (500ms when debounce <= 0).
func NewConfigWatcher(onChange ChangeFunc, debounce time.Duration) (*ConfigWatcher, error) {
	if onChange == nil {
		return nil, fmt.Errorf("onChange is required")
	}
	if debounce <= 0 {
		debounce = 500 * time.Millisecond
	}
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	return &ConfigWatcher{
		watcher:  watcher,
		onChange: onChange,
		debounce: debounce,
		files:    make(map[string]bool),
		dirs:     make(map[string]bool),
		timers:   make(map[string]*time.Timer),
		pending:  make(chan string, 64),
		done:     make(chan struct{}),
	}, nil
}

// Watch adds a configuration file. The file's directory must exist.
func (w *ConfigWatcher) Watch(configPath string) error {
	abs, err := filepath.Abs(configPath)
	if err != nil {
		return err
	}
	dir := filepath.Dir(abs)

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return fmt.Errorf("watcher stopped")
	}
	if !w.dirs[dir] {
		if err := w.watcher.Add(dir); err != nil {
			return fmt.Errorf("watch %s: %w", dir, err)
		}
		w.dirs[dir] = true
	}
	w.files[abs] = true
	log.Printf("ConfigWatcher: watching %s", abs)
	return nil
}

// Start begins delivering change notifications.
func (w *ConfigWatcher) Start() {
	w.wg.Add(2)
	go w.eventLoop()
	go w.dispatchLoop()
}

// Stop ends watching. Pending (debounced) notifications are dropped and no
// onChange call is running when Stop returns.
func (w *ConfigWatcher) Stop() error {
	w.mu.Lock()
	if w.stopped {
		w.mu.Unlock()
		return nil
	}
	w.stopped = true
	for _, t := range w.timers {
		t.Stop()
	}
	w.timers = map[string]*time.Timer{}
	w.mu.Unlock()

	close(w.done)
	err := w.watcher.Close()
	w.wg.Wait()
	return err
}

func (w *ConfigWatcher) eventLoop() {
	defer w.wg.Done()
	for {
		select {
		case <-w.done:
			return
		case event, ok := <-w.watcher.Events:
			if !ok {
				return
			}
			w.handleEvent(event)
		case err, ok := <-w.watcher.Errors:
			if !ok {
				return
			}
			log.Printf("ConfigWatcher: %v", err)
		}
	}
}

func (w *ConfigWatcher) handleEvent(event fsnotify.Event) {
	if !event.Has(fsnotify.Write) && !event.Has(fsnotify.Create) && !event.Has(fsnotify.Rename) {
		return
	}
	abs, err := filepath.Abs(event.Name)
	if err != nil {
		return
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopped {
		return
	}
	switch {
	case w.files[abs]:
		if !event.Has(fsnotify.Rename) { // a rename away is followed by a Create
			w.schedule(abs)
		}
	case strings.HasPrefix(filepath.Base(abs), ".."):
		// ConfigMap-style atomic update: every watched file of the
		// directory may have changed.
		dir := filepath.Dir(abs)
		for f := range w.files {
			if filepath.Dir(f) == dir {
				w.schedule(f)
			}
		}
	}
}

// schedule (re)arms the debounce timer of a file; w.mu must be held.
func (w *ConfigWatcher) schedule(path string) {
	if t, ok := w.timers[path]; ok {
		t.Stop()
	}
	w.timers[path] = time.AfterFunc(w.debounce, func() {
		w.mu.Lock()
		delete(w.timers, path)
		stopped := w.stopped
		w.mu.Unlock()
		if stopped {
			return
		}
		select {
		case w.pending <- path:
		case <-w.done:
		}
	})
}

func (w *ConfigWatcher) dispatchLoop() {
	defer w.wg.Done()
	for {
		select {
		case <-w.done:
			return
		case path := <-w.pending:
			log.Printf("ConfigWatcher: change detected in %s", path)
			w.onChange(path)
		}
	}
}
