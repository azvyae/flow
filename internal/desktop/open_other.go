//go:build !linux && !windows && !darwin

package desktop

// OpenURL reports that this platform has no desktop browser integration.
func OpenURL(string) error { return ErrUnsupported }
