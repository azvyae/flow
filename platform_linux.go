//go:build linux

package main

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// systemPrefersDark asks the desktop portal for the colour scheme. Wails has
// the same answer only after the application runs, which is too late for the
// first frame of the window.
func systemPrefersDark() bool {
	conn, err := dbus.SessionBus()
	if err != nil {
		return false
	}
	// The portal answers in well under a millisecond; the limit only guards
	// against one that hangs, so that it cannot hold up the start.
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()

	var value dbus.Variant
	err = conn.Object("org.freedesktop.portal.Desktop", "/org/freedesktop/portal/desktop").
		CallWithContext(ctx, "org.freedesktop.portal.Settings.Read", 0, "org.freedesktop.appearance", "color-scheme").
		Store(&value)
	if err != nil {
		return false
	}
	// Read wraps the value twice on most portals and once on some.
	if inner, ok := value.Value().(dbus.Variant); ok {
		value = inner
	}
	scheme, _ := value.Value().(uint32)
	return scheme == 1 // 0 no preference, 1 dark, 2 light
}

func micaAvailable() bool { return false }

// positionRestorable reports whether a saved window position means anything:
// a Wayland compositor places windows itself and tells nobody where.
func positionRestorable() bool { return !onWayland() }

func onWayland() bool {
	if backend := os.Getenv("GDK_BACKEND"); backend != "" {
		return strings.HasPrefix(backend, "wayland")
	}
	return os.Getenv("WAYLAND_DISPLAY") != ""
}
