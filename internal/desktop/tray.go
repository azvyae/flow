//go:build linux || windows || (darwin && cgo)

package desktop

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"

	"fyne.io/systray"

	"github.com/azvyae/flow/internal/core"
)

// Tray is the process's status item and its player controls.
type Tray struct {
	cancel    context.CancelFunc
	done      chan struct{}
	available atomic.Bool
	update    chan struct{}
	mu        sync.Mutex
	state     core.PlaybackState
}

// NewTray starts the system tray. lost reports when a visible tray disappears.
func NewTray(ctx context.Context, logger *slog.Logger, action func(string), show, quit, lost func()) *Tray {
	ctx, cancel := context.WithCancel(ctx)
	t := &Tray{cancel: cancel, done: make(chan struct{}), update: make(chan struct{}, 1)}
	go func() {
		defer close(t.done)
		menuCtx, stopMenu := context.WithCancel(ctx)
		menuDone := make(chan struct{})
		var readyMu sync.Mutex
		var menuReady, stopping bool
		onReady := func() {
			readyMu.Lock()
			defer readyMu.Unlock()
			if stopping {
				return
			}
			// Publish callbacks before making an icon visible to the host.
			systray.SetOnTapped(show)
			systray.SetTitle("Flow")
			systray.SetTooltip("Flow")
			track := systray.AddMenuItem("No track playing", "")
			track.Disable()
			play := systray.AddMenuItem("Play", "")
			next := systray.AddMenuItem("Next", "")
			previous := systray.AddMenuItem("Previous", "")
			systray.AddSeparator()
			open := systray.AddMenuItem("Show Flow", "")
			exit := systray.AddMenuItem("Quit Flow", "")
			systray.SetIcon(trayIcon)
			menuReady = true
			go func() {
				defer close(menuDone)
				t.runMenu(menuCtx, action, show, quit, track, play, next, previous, open, exit)
			}()
		}
		runTray(ctx, logger, t, onReady, lost, func() {
			stopMenu()
			readyMu.Lock()
			stopping = true
			ready := menuReady
			readyMu.Unlock()
			if ready {
				<-menuDone
			}
		})
	}()
	return t
}

// Available reports whether the system has a tray Flow can return to.
func (t *Tray) Available() bool { return t.available.Load() }

// Update publishes the latest playback state to the menu.
func (t *Tray) Update(state core.PlaybackState) {
	t.mu.Lock()
	t.state = state
	t.mu.Unlock()
	select {
	case t.update <- struct{}{}:
	default:
	}
}

// Close stops the tray and its event loop.
func (t *Tray) Close() {
	t.cancel()
	<-t.done
}

func (t *Tray) runMenu(ctx context.Context, action func(string), show, quit func(), track, play, next, previous, open, exit *systray.MenuItem) {
	lastTrack, lastPlay := "No track playing", "Play"
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.update:
			t.mu.Lock()
			state := t.state
			t.mu.Unlock()
			trackTitle, playTitle := "No track playing", "Play"
			if state.Track != nil {
				trackTitle = state.Track.Title
			}
			if state.Status == core.StatusPlaying || state.Status == core.StatusBuffering {
				playTitle = "Pause"
			}
			if trackTitle != lastTrack {
				track.SetTitle(trackTitle)
				lastTrack = trackTitle
			}
			if playTitle != lastPlay {
				play.SetTitle(playTitle)
				lastPlay = playTitle
			}
		case <-play.ClickedCh:
			action("toggle-play")
		case <-next.ClickedCh:
			action("next")
		case <-previous.ClickedCh:
			action("previous")
		case <-open.ClickedCh:
			show()
		case <-exit.ClickedCh:
			quit()
		}
	}
}
