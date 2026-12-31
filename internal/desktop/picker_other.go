//go:build !linux && !windows && (!darwin || !cgo)

package desktop

import "context"

// PickPath reports that this platform has no native picker.
func PickPath(context.Context, Parent, bool) (string, error) {
	return "", ErrUnsupported
}
