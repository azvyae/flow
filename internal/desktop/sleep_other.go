//go:build !linux

package desktop

import (
	"context"
	"log/slog"
)

// WatchSleep does nothing on systems where Flow does not follow sleep yet.
func WatchSleep(context.Context, *slog.Logger, func()) func() { return func() {} }
