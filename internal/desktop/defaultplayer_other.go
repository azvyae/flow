//go:build !linux && !windows && (!darwin || !cgo)

package desktop

// IsDefaultPlayer reports that this platform has no default player setting.
func IsDefaultPlayer() (bool, error) { return false, ErrUnsupported }

// MakeDefaultPlayer reports that this platform has no default player setting.
func MakeDefaultPlayer() error { return ErrUnsupported }
