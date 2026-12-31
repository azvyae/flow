package main

import (
	"context"
	"log/slog"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	gio "gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/azvyae/flow/internal/app"
	"github.com/azvyae/flow/internal/core"
	"github.com/azvyae/flow/internal/desktop"
	"github.com/azvyae/flow/internal/mediakeys"
	"github.com/azvyae/flow/internal/ui"
)

type windowRequests struct {
	show, close, quit, minimise, toggleMaximise, trayLost bool
}

type shell struct {
	logger   *slog.Logger
	geometry *windowState
	ui       *ui.UI
	player   *app.PlayerService
	settings *app.SettingsService
	keys     func(uintptr) (mediakeys.Session, error)
	shutdown func()
	files    *fileOpener

	mu       sync.Mutex
	wake     chan struct{}
	window   *gio.Window
	parent   desktop.Parent
	want     windowRequests
	tray     *desktop.Tray
	session  mediakeys.Session
	stopKeys chan struct{}
	token    string // activation token for the next frame
}

func newShell(logger *slog.Logger, files *fileOpener) *shell {
	return &shell{logger: logger, files: files, wake: make(chan struct{}, 1)}
}

func (sh *shell) request(change func(*windowRequests)) {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	change(&sh.want)
	if sh.window != nil {
		sh.window.Invalidate()
		// Gio drops Invalidate while it renders a frame, so ask once more.
		time.AfterFunc(50*time.Millisecond, sh.window.Invalidate)
	}
	if sh.window != nil && (sh.want.quit || sh.want.close || sh.want.show) {
		time.AfterFunc(hiddenAfter, sh.nudge)
	}
	select {
	case sh.wake <- struct{}{}:
	default:
	}
}

// hiddenAfter is when a request that no frame has picked up is taken to be
// waiting for one that will not come.
const hiddenAfter = 400 * time.Millisecond

// nudge carries out what is still wanted from a window that nobody can see: a
// Wayland compositor asks for no frames then, and Gio delivers no event.
func (sh *shell) nudge() {
	sh.mu.Lock()
	w, want := sh.window, sh.want
	sh.mu.Unlock()
	switch {
	case w == nil:
	case want.quit || want.close:
		w.Perform(system.ActionClose)
		w.Invalidate()
	case want.show:
		w.Run(sh.comeForward)
	}
}

// comeForward raises a covered window, which then gets frames again.
func (sh *shell) comeForward() {
	sh.mu.Lock()
	parent := sh.parent
	sh.mu.Unlock()
	parent.Activate(sh.takeToken())
	parent.DispatchActivation()
}

func (sh *shell) takeRequests() windowRequests {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	want := sh.want
	sh.want = windowRequests{}
	return want
}

func (sh *shell) show() {
	sh.request(func(r *windowRequests) { r.show = true })
}

func (sh *shell) Close() {
	sh.request(func(r *windowRequests) { r.close = true })
}

func (sh *shell) Quit() {
	sh.request(func(r *windowRequests) { r.quit = true })
}

func (sh *shell) Minimise() {
	sh.request(func(r *windowRequests) { r.minimise = true })
}

func (sh *shell) ToggleMaximise() {
	sh.request(func(r *windowRequests) { r.toggleMaximise = !r.toggleMaximise })
}

func (sh *shell) trayLost() {
	sh.request(func(r *windowRequests) { r.trayLost = true })
}

func (sh *shell) attachTray(tray *desktop.Tray) {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	sh.tray = tray
	tray.Update(sh.player.State())
}

func (sh *shell) emit(name string, value any) {
	if state, ok := value.(core.PlaybackState); name == core.EventPlayerState && ok {
		sh.mu.Lock()
		if sh.session != nil {
			sh.session.Update(state)
		}
		if sh.tray != nil {
			sh.tray.Update(state)
		}
		sh.mu.Unlock()
		desktop.UpdateMenu(state)
	}
	sh.ui.Emit(name, value)
}

func (sh *shell) action(name string) {
	switch name {
	case "quit":
		sh.Quit()
	case "close":
		sh.Close()
	case "show":
		sh.show()
	default:
		if strings.HasPrefix(name, "https://") {
			go func() {
				if err := sh.openURL(context.Background(), name); err != nil {
					sh.logger.Warn("open help page", "error", err)
				}
			}()
			return
		}
		sh.mu.Lock()
		hidden := sh.window == nil
		sh.mu.Unlock()
		if hidden {
			sh.show()
		}
		sh.ui.Action(name)
	}
}

// Tray actions work even when there is no frame loop to run UI.Action.
func (sh *shell) trayAction(name string) {
	var cmd mediakeys.Command
	switch name {
	case "toggle-play":
		if sh.player.State().Track == nil {
			return
		}
		cmd.Kind = mediakeys.CmdToggle
	case "next":
		cmd.Kind = mediakeys.CmdNext
	case "previous":
		cmd.Kind = mediakeys.CmdPrevious
	}
	if err := sh.dispatch(sh.player, cmd); err != nil {
		sh.logger.Warn("tray command failed", "command", name, "error", err)
	}
}

func (sh *shell) startMediaKeys(hwnd uintptr) {
	keys, err := sh.keys(hwnd)
	if err != nil {
		sh.logger.Warn("media controls unavailable", "error", err)
		return
	}
	stop := make(chan struct{})
	sh.mu.Lock()
	sh.session, sh.stopKeys = keys, stop
	keys.Update(sh.player.State())
	sh.mu.Unlock()
	go func() {
		for {
			select {
			case <-stop:
				return
			case cmd, ok := <-keys.Commands():
				if !ok {
					return
				}
				if err := sh.dispatch(sh.player, cmd); err != nil {
					sh.logger.Warn("media command failed", "command", cmd.Kind, "error", err)
				}
			}
		}
	}()
}

func (sh *shell) stopMediaKeys() {
	sh.mu.Lock()
	keys, stop := sh.session, sh.stopKeys
	sh.session, sh.stopKeys = nil, nil
	sh.mu.Unlock()
	if keys != nil {
		close(stop)
		keys.Close()
	}
}

type windowResult uint8

const (
	exitApp windowResult = iota
	waitInTray
	reopenWindow
)

func (sh *shell) runWindows(started time.Time) error {
	ready := false
	for {
		result, err := sh.runWindow(started, &ready)
		if result == exitApp || err != nil {
			return err
		}
		if result == reopenWindow {
			continue
		}
		// The former window and its frame operations are out of scope now.
		debug.FreeOSMemory()
		for {
			want := sh.takeRequests()
			if want.quit {
				return nil
			}
			if want.show || want.trayLost {
				break
			}
			<-sh.wake
		}
	}
}

func (sh *shell) runWindow(started time.Time, ready *bool) (windowResult, error) {
	w := new(gio.Window)
	width, height := unit.Dp(sh.geometry.Width), unit.Dp(sh.geometry.Height)
	options := []gio.Option{
		gio.Title(appName),
		gio.Size(width, height),
		gio.MinSize(minWidth, minHeight),
		gio.Decorated(false),
	}
	restoreMax := sh.geometry.Maximised
	w.Option(options...)
	sh.mu.Lock()
	sh.window = w
	sh.mu.Unlock()
	sh.ui.Attach(w)

	var (
		native                                               desktop.Parent
		ops                                                  op.Ops
		mode                                                 gio.WindowMode
		metric                                               unit.Metric
		closing, quitting, reopening, wayland, toTray, drawn bool
	)
	for {
		switch e := w.Event().(type) {
		case gio.ViewEvent:
			if wayland && quitting && !e.Valid() {
				// The window is gone. Asking Gio for the event that says so
				// makes it open another one first.
				sh.mu.Lock()
				sh.window, sh.parent = nil, desktop.Parent{}
				sh.mu.Unlock()
				native.CloseActivation(true)
				sh.ui.Attach(nil)
				sh.geometry.save()
				return exitApp, nil
			}
			parent, wl := nativeParent(w, e)
			if wl && !wayland {
				wayland = true
				// Gio adds its fallback title-bar height during initial
				// Wayland sizing. Reapply now that decoration is disabled.
				w.Option(gio.Size(width, height), gio.MinSize(minWidth, minHeight))
			}
			sh.mu.Lock()
			old := sh.parent
			sh.parent = parent
			sh.mu.Unlock()
			native.CloseActivation(!e.Valid())
			native = parent
			if runtime.GOOS == "windows" && old.Handle != parent.Handle {
				sh.stopMediaKeys()
				if parent.Handle != 0 {
					sh.startMediaKeys(parent.Handle)
				}
			}
		case gio.ConfigEvent:
			mode = e.Config.Mode
			// Gio hides the Mac's window buttons whenever it configures an
			// undecorated window, which it also does after the view exists.
			sh.refreshNativeWindow(w)
			sh.ui.SetWindow(e.Config.Focused, mode == gio.Maximized)
			desktop.MenuFullscreen(mode == gio.Fullscreen)
			if metric.PxPerDp != 0 && !closing && !restoreMax {
				sh.geometry.capture(mode, e.Config.Size.X, e.Config.Size.Y, metric)
			}
		case gio.FrameEvent:
			metric = e.Metric
			if !closing && !restoreMax {
				sh.geometry.capture(mode, e.Size.X, e.Size.Y, metric)
			}
			sh.ui.Frame(gio.NewContext(&ops, e))
			e.Frame(&ops)
			if !drawn {
				drawn = true
				sh.refreshNativeWindow(w)
			}
			if !*ready {
				*ready = true
				sh.logger.Info("interface ready", "after", time.Since(started).Round(time.Millisecond).String())
				if runtime.GOOS != "windows" {
					sh.startMediaKeys(0)
				}
			}
			if restoreMax {
				restoreMax = false
				w.Perform(system.ActionMaximize)
				sh.refreshNativeWindow(w)
			}
		case *gio.ClosingEvent:
			native.CloseActivation(false)
			sh.mu.Lock()
			quitting = quitting || sh.want.quit
			sh.mu.Unlock()
			if !closing {
				toTray = !quitting && sh.settings.Get().CloseToTray && sh.tray.Available()
				closing = true
			}
		case gio.DestroyEvent:
			sh.mu.Lock()
			sh.window, sh.parent = nil, desktop.Parent{}
			sh.mu.Unlock()
			native.CloseActivation(true)
			sh.ui.Attach(nil)
			sh.geometry.save()
			if runtime.GOOS == "windows" {
				sh.stopMediaKeys()
			}
			if e.Err != nil {
				return exitApp, e.Err
			}
			want := sh.takeRequests()
			if quitting || want.quit || (!reopening && !toTray) {
				return exitApp, nil
			}
			if reopening || want.show || want.trayLost || !sh.tray.Available() {
				return reopenWindow, nil
			}
			return waitInTray, nil
		}

		if drawn {
			// Only a window on screen can come forward.
			native.Activate(sh.takeToken())
		}
		native.DispatchActivation()
		want := sh.takeRequests()
		quitting = quitting || want.quit
		reopening = reopening || (closing && want.show)
		switch {
		case closing:
		case quitting || want.close:
			toTray = !quitting && sh.settings.Get().CloseToTray && sh.tray.Available()
			closing = true
			w.Perform(system.ActionClose)
		case want.show:
			if mode == gio.Minimized {
				if wayland {
					// Wayland provides no explicit unminimise request.
					reopening, closing = true, true
					w.Perform(system.ActionClose)
					break
				}
				restore := gio.Windowed
				if sh.geometry.Maximised {
					restore = gio.Maximized
				}
				w.Option(restore.Option())
				sh.refreshNativeWindow(w)
			}
			sh.raiseNativeWindow(w)
		case want.minimise:
			w.Perform(system.ActionMinimize)
			sh.refreshNativeWindow(w)
		case want.toggleMaximise:
			action := system.ActionMaximize
			if mode == gio.Maximized {
				action = system.ActionUnmaximize
			}
			w.Perform(action)
			sh.refreshNativeWindow(w)
		}
	}
}
