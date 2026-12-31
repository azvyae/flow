//go:build !linux

package bluetooth

import (
	"context"

	"github.com/azvyae/swara/internal/core"
)

// Manager is the Bluetooth codec reporter. Outside Linux it knows nothing:
// Windows and macOS choose the codec themselves and offer no public way to
// read which one is in use, and Swara does not guess.
type Manager struct{}

// New returns a Manager.
func New(Options) (*Manager, error) { return &Manager{}, nil }

// Close does nothing on this system.
func (*Manager) Close() error { return nil }

// Info returns an empty description: the codec is unknown and cannot be
// switched. The caller decides whether the device is a Bluetooth one.
func (*Manager) Info(context.Context, string) (*core.BluetoothInfo, error) {
	return &core.BluetoothInfo{Available: []core.BluetoothCodec{}}, nil
}

// SetCodec is not supported on this system.
func (*Manager) SetCodec(context.Context, string, string) error { return ErrNotSupported }

// SetLdacQuality is not supported on this system.
func (*Manager) SetLdacQuality(context.Context, string, string) error { return ErrNotSupported }

// Watch is not supported on this system: there is nothing to watch.
func (*Manager) Watch(context.Context) (<-chan struct{}, error) { return nil, ErrNotSupported }
