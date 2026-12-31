//go:build darwin && !cgo

package mediakeys

import "log/slog"

// New returns a session that does nothing. macOS's Now Playing is reached
// through Objective-C, which needs cgo; release builds for macOS have it.
func New(opts Options) (Session, error) {
	log := opts.Logger
	if log == nil {
		log = slog.Default()
	}
	log.Warn("mediakeys: built without cgo, macOS media controls are off")
	return Noop(), nil
}
