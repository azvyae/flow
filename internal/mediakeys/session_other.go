//go:build !linux && !windows && !darwin

package mediakeys

// New returns a session that does nothing: this system has no media controls
// Swara knows how to talk to.
func New(Options) (Session, error) { return Noop(), nil }
