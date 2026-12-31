//go:build !(linux && cgo)

package output

import "github.com/azvyae/flow/internal/core"

// EqualizerSink is an equalizer for the sound of another program. It exists
// on Linux only.
type EqualizerSink struct{}

// NewEqualizerSink returns ErrUnsupported.
func NewEqualizerSink() (*EqualizerSink, error) { return nil, ErrUnsupported }

// Set returns ErrUnsupported.
func (*EqualizerSink) Set(core.Equalizer) error { return ErrUnsupported }

// Target returns ErrUnsupported.
func (*EqualizerSink) Target(string) error { return ErrUnsupported }

// Attach returns ErrUnsupported.
func (*EqualizerSink) Attach(int) error { return ErrUnsupported }

// Detach returns ErrUnsupported.
func (*EqualizerSink) Detach() error { return ErrUnsupported }

// Done returns a channel that is never closed.
func (*EqualizerSink) Done() <-chan struct{} { return nil }

// Close does nothing.
func (*EqualizerSink) Close() error { return nil }
