//go:build !linux && !windows && (!darwin || !cgo)

package desktop

import "context"

// OpenURL reports that this platform has no desktop browser integration.
func OpenURL(context.Context, Parent, string) error { return ErrUnsupported }
