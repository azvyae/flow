//go:build !linux && !windows && (!darwin || !cgo)

package desktop

import "context"

// WatchPreferences uses the default appearance when the platform has no integration.
func WatchPreferences(_ context.Context, update func(dark, reducedMotion bool)) func() {
	update(false, false)
	return func() {}
}
