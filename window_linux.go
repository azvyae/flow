package main

import (
	"fmt"

	gio "gioui.org/app"
	"gioui.org/io/system"
	"github.com/azvyae/flow/internal/desktop"
)

func nativeParent(w *gio.Window, event gio.ViewEvent) (desktop.Parent, bool) {
	switch e := event.(type) {
	case gio.X11ViewEvent:
		if e.Valid() {
			return desktop.Parent{Portal: fmt.Sprintf("x11:%x", e.Window)}, false
		}
	case gio.WaylandViewEvent:
		if e.Valid() {
			return desktop.WaylandParent(e.Display, e.Surface, w.Invalidate), true
		}
	}
	return desktop.Parent{}, false
}

func (*shell) refreshNativeWindow(*gio.Window) {}

func (*shell) raiseNativeWindow(w *gio.Window) { w.Perform(system.ActionRaise) }
