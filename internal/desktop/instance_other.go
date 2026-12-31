//go:build !linux && !windows && !darwin

package desktop

import "context"

// SingleInstance reports that desktop activation is unavailable.
func SingleInstance(context.Context, string, Launch, func(Launch)) (bool, func(), error) {
	return false, nil, ErrUnsupported
}
