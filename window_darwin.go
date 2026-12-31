//go:build cgo

package main

import (
	gio "gioui.org/app"
	"gioui.org/io/system"
	"github.com/azvyae/flow/internal/desktop"
)

func nativeParent(w *gio.Window, event gio.ViewEvent) (desktop.Parent, bool) {
	if e, ok := event.(gio.AppKitViewEvent); ok && e.View != 0 {
		w.Run(func() { desktop.ConfigureWindow(e.View) })
		return desktop.Parent{Handle: e.View}, false
	}
	return desktop.Parent{}, false
}

func (sh *shell) refreshNativeWindow(w *gio.Window) {
	// Gio configures the window again on each mode change.
	sh.mu.Lock()
	view := sh.parent.Handle
	sh.mu.Unlock()
	if view != 0 {
		w.Run(func() { desktop.ConfigureWindow(view) })
	}
}

func (sh *shell) raiseNativeWindow(w *gio.Window) {
	sh.mu.Lock()
	view := sh.parent.Handle
	sh.mu.Unlock()
	if view != 0 {
		w.Run(func() { desktop.RestoreWindow(view) })
	}
	w.Perform(system.ActionRaise)
}
