//go:build !linux && !windows && (!darwin || !cgo)

package main

import (
	gio "gioui.org/app"
	"gioui.org/io/system"
	"github.com/azvyae/flow/internal/desktop"
)

func nativeParent(*gio.Window, gio.ViewEvent) (desktop.Parent, bool) {
	return desktop.Parent{}, false
}

func (*shell) refreshNativeWindow(*gio.Window) {}

func (*shell) raiseNativeWindow(w *gio.Window) { w.Perform(system.ActionRaise) }
