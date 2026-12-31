package audio

import (
	"context"

	"github.com/azvyae/swara/internal/audio/output"
	"github.com/azvyae/swara/internal/core"
)

// Devices lists the audio output devices of the system. Device IDs are the
// PipeWire node.name on Linux, the WASAPI endpoint ID on Windows and the
// Core Audio device UID on macOS, the same identifiers Soloist takes for
// --audio-device. The Bluetooth field is left nil.
func Devices(ctx context.Context) ([]core.OutputDevice, error) {
	b, err := output.System()
	if err != nil {
		return nil, err
	}
	return b.Devices(ctx)
}

// WatchDevices sends the device list each time a device is plugged in or
// removed or the system default changes. It is driven by notifications from
// the system, not by polling. The channel is closed when ctx ends.
func WatchDevices(ctx context.Context) (<-chan []core.OutputDevice, error) {
	b, err := output.System()
	if err != nil {
		return nil, err
	}
	return b.Watch(ctx)
}
