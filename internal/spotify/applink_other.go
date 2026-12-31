//go:build !linux

package spotify

import (
	"context"
	"log/slog"

	"github.com/azvyae/flow/internal/core"
)

// openAppLink returns nil: only Linux lets another program talk to the
// Spotify app directly.
func openAppLink(context.Context, string, *slog.Logger, func(bool, core.PlaybackState)) (appLink, error) {
	return nil, nil
}
