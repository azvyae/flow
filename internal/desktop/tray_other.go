//go:build !linux && !windows && (!darwin || !cgo)

package desktop

import (
	"context"
	"log/slog"

	"github.com/azvyae/flow/internal/core"
)

// Tray is unavailable on this platform.
type Tray struct{}

// NewTray returns an unavailable tray.
func NewTray(context.Context, *slog.Logger, func(string), func(), func(), func()) *Tray {
	return &Tray{}
}

// Available reports that this platform provides no tray.
func (*Tray) Available() bool { return false }

// Update ignores playback updates on this platform.
func (*Tray) Update(core.PlaybackState) {}

// Close has no native resources to close on this platform.
func (*Tray) Close() {}
