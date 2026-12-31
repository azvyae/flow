package library

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"
)

const (
	defaultWatchDebounce = 2 * time.Second
	// maxWatchWaits bounds how long a steady stream of events (a long copy)
	// can postpone a scan: this many debounce periods.
	maxWatchWaits = 15
)

// WatchState describes folder watching, for the interface to explain why
// changes may show up late.
type WatchState struct {
	// Active is true while the folders are being watched.
	Active bool `json:"active"`
	// Folders is the number of folders with a watch on them.
	Folders int `json:"folders"`
	// Limited is true when the system refused more watches. Changes in the
	// folders without one are found by the next Rescan.
	Limited bool `json:"limited"`
}

// watcher turns file system events into scans of the folders they happened
// in. The system watches single folders, not trees: every folder below a
// library folder gets its own watch, added by the scanner as it walks.
type watcher struct {
	l        *Library
	fs       *fsnotify.Watcher
	debounce time.Duration

	mu      sync.Mutex
	dirs    map[string]struct{}
	used    int // entries counted against watchBudget
	limited bool
	closed  bool
}

func (l *Library) startWatcher() error {
	fw, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}
	w := &watcher{l: l, fs: fw, debounce: l.opts.WatchDebounce, dirs: map[string]struct{}{}}
	if w.debounce <= 0 {
		w.debounce = defaultWatchDebounce
	}
	l.watcher = w
	l.wg.Add(1)
	go w.loop()
	return nil
}

// WatchState reports whether folder watching is on and whether it is
// complete.
func (l *Library) WatchState() WatchState {
	w := l.watcher
	if w == nil {
		return WatchState{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return WatchState{Active: !w.closed, Folders: len(w.dirs), Limited: w.limited}
}

// add puts a watch on dir. When the system has no watches left (inotify's
// per-user limit, or file descriptors) watching stops growing: the folders
// that have a watch keep working, the rest wait for the next rescan.
func (w *watcher) add(dir string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed || w.limited {
		return
	}
	if _, ok := w.dirs[dir]; ok {
		return
	}
	if watchBudget > 0 && w.used >= watchBudget {
		w.limit(dir, errors.New("the budget of open files for watching is used up"))
		return
	}
	if err := w.fs.Add(dir); err != nil {
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
			return // gone again, or not ours to read: not a limit
		}
		w.limit(dir, err)
		return
	}
	w.dirs[dir] = struct{}{}
	w.used++
}

func (w *watcher) limit(dir string, err error) {
	w.limited = true
	w.l.log.Warn("cannot watch more folders; changes elsewhere are found by the next rescan",
		"watched", len(w.dirs), "first_unwatched", dir, "error", err)
}

// charge counts the entries of a folder that was just watched. Only systems
// with a budget (see watchBudget) care.
func (w *watcher) charge(entries int) {
	if watchBudget == 0 {
		return
	}
	w.mu.Lock()
	w.used += entries
	w.mu.Unlock()
}

// forget drops the watches on dir and everything below it.
func (w *watcher) forget(dir string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for d := range w.dirs {
		if d == dir || isUnder(d, dir) {
			delete(w.dirs, d)
			if !w.closed {
				_ = w.fs.Remove(d) // already gone when the folder was deleted
			}
		}
	}
	// With watches given back there may be room again.
	if watchBudget > 0 {
		w.used = len(w.dirs)
	}
	w.limited = false
}

func (w *watcher) close() {
	w.mu.Lock()
	w.closed = true
	w.mu.Unlock()
	_ = w.fs.Close()
}

// loop collects events and, once the folders have been quiet for the
// debounce period, asks for a scan of the places that changed. It holds one
// timer only while changes are pending: an idle library wakes nothing.
func (w *watcher) loop() {
	defer w.l.wg.Done()
	pending := map[scanStart]struct{}{}
	full := false
	var first time.Time
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	arm := func() {
		now := time.Now()
		if first.IsZero() {
			first = now
		}
		wait := w.debounce
		if latest := first.Add(maxWatchWaits * w.debounce); now.Add(wait).After(latest) {
			wait = max(0, latest.Sub(now))
		}
		timer.Reset(wait)
	}
	for {
		select {
		case <-w.l.ctx.Done():
			return
		case ev, ok := <-w.fs.Events:
			if !ok {
				return
			}
			if w.handle(ev, pending) {
				arm()
			}
		case err, ok := <-w.fs.Errors:
			if !ok {
				return
			}
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				// Events were lost, so nobody knows what changed: look at
				// everything.
				full = true
				arm()
			} else {
				w.l.log.Warn("folder watching reported an error", "error", err)
			}
		case <-timer.C:
			starts := make([]scanStart, 0, len(pending))
			for s := range pending {
				starts = append(starts, s)
			}
			w.l.requestScan(full, starts...)
			clear(pending)
			full, first = false, time.Time{}
		}
	}
}

// handle notes what an event means for the index and reports whether a scan
// is needed. Events for files the library does not index are ignored, so a
// busy download folder does not keep the scanner awake.
func (w *watcher) handle(ev fsnotify.Event, pending map[scanStart]struct{}) bool {
	if ev.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Remove|fsnotify.Rename) == 0 {
		return false // attribute changes only
	}
	path := filepath.Clean(ev.Name)
	name := filepath.Base(path)
	if strings.HasPrefix(name, ".") {
		return false
	}
	parent := filepath.Dir(path)

	w.mu.Lock()
	_, wasDir := w.dirs[path]
	w.mu.Unlock()

	if ev.Op&(fsnotify.Remove|fsnotify.Rename) != 0 {
		if wasDir {
			// A folder left: everything below it is gone from here.
			w.forget(path)
			pending[scanStart{path, true}] = struct{}{}
			return true
		}
	} else if st, err := os.Stat(path); err == nil && st.IsDir() {
		// A new folder (or one moved in): watch it now and scan the tree.
		w.add(path)
		pending[scanStart{path, true}] = struct{}{}
		return true
	}
	if !isAudioFile(name) && folderImageRank(name) < 0 {
		return false
	}
	pending[scanStart{parent, false}] = struct{}{}
	return true
}
