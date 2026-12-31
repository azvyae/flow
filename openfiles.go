package main

import (
	"context"
	"runtime"
	"sync"
	"time"

	"github.com/azvyae/flow/internal/app"
	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/desktop"
)

// fileOpener collects files to play from the command line, later starts of
// Flow and the system's open events. They can arrive before the player exists.
type fileOpener struct {
	mu      sync.Mutex
	files   []string
	batches int
	wake    chan struct{}
}

func newFileOpener() *fileOpener {
	return &fileOpener{wake: make(chan struct{}, 1)}
}

func (o *fileOpener) add(files []string) {
	if len(files) == 0 {
		return
	}
	o.mu.Lock()
	o.files = append(o.files, files...)
	o.batches++
	o.mu.Unlock()
	select {
	case o.wake <- struct{}{}:
	default:
	}
}

func (o *fileOpener) take() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	files, batches := o.files, o.batches
	o.files, o.batches = nil, 0
	if batches > 1 {
		// They arrived one by one, in no particular order.
		app.SortFiles(files)
	}
	return files
}

// run plays what is added until ctx ends. settle is how long to wait for more
// files of the same selection.
func (o *fileOpener) run(ctx context.Context, settle time.Duration, play func([]string)) {
	for {
		select {
		case <-ctx.Done():
			return
		case <-o.wake:
		}
		for more := settle > 0; more; {
			select {
			case <-ctx.Done():
				return
			case <-o.wake:
			case <-time.After(settle):
				more = false
			}
		}
		if files := o.take(); len(files) > 0 {
			play(files)
		}
	}
}

// Explorer starts Flow once for every selected file, and macOS reports files
// one at a time. Linux file managers pass the whole selection at once.
func openSettle() time.Duration {
	switch runtime.GOOS {
	case "windows":
		return 400 * time.Millisecond
	case "darwin":
		return 100 * time.Millisecond
	}
	return 0
}

// open handles another start of Flow.
func (sh *shell) open(launch desktop.Launch) {
	sh.files.add(launch.Files)
	if launch.Token != "" {
		sh.mu.Lock()
		sh.token = launch.Token
		sh.mu.Unlock()
	}
	sh.show()
}

func (sh *shell) playFiles(files []string) {
	err := sh.player.PlayFiles(files)
	if err == nil {
		return
	}
	sh.logger.Warn("open files", "error", err)
	// The interface shows an error when it differs from the last one it saw.
	state := sh.player.State()
	sh.ui.Emit(core.EventPlayerState, state)
	state.Error = err.Error()
	sh.ui.Emit(core.EventPlayerState, state)
	sh.request(func(*windowRequests) {}) // draw it, see request
}

func (sh *shell) takeToken() string {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	token := sh.token
	sh.token = ""
	return token
}
