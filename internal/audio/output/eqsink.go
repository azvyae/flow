package output

import "errors"

// ErrUnsupported is returned by NewEqualizerSink on systems where Flow
// cannot put an equalizer behind another program.
var ErrUnsupported = errors.New("an equalizer for other programs is not supported on this system")
