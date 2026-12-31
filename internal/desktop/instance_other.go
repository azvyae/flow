//go:build !linux && !windows && !darwin

package desktop

import "context"

// SingleInstance reports that desktop activation is unavailable.
func SingleInstance(context.Context, string, func()) (bool, func(), error) {
	return false, nil, ErrUnsupported
}
