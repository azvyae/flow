package main

import (
	gio "gioui.org/app"
	"gioui.org/io/system"
	"github.com/azvyae/flow/internal/desktop"
)

func nativeParent(_ *gio.Window, event gio.ViewEvent) (desktop.Parent, bool) {
	if e, ok := event.(gio.Win32ViewEvent); ok {
		return desktop.Parent{Handle: e.HWND}, false
	}
	return desktop.Parent{}, false
}

func (*shell) refreshNativeWindow(*gio.Window) {}

func (*shell) raiseNativeWindow(w *gio.Window) { w.Perform(system.ActionRaise) }
