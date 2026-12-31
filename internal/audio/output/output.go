// Package output hands PCM to an audio device: PipeWire on Linux, WASAPI on
// Windows, Core Audio on macOS, plus a capture backend that records what a
// device would receive and a null backend that throws it away.
//
// A Stream owns a lock-free ring buffer. The player writes decoded samples
// into it; the device callback takes them out, converts them to the format
// the device was opened with and applies the volume. Nothing in that
// callback allocates, locks, logs or makes a system call.
package output

import (
	"context"
	"errors"
	"fmt"

	"github.com/azvyae/flow/internal/audio/ring"
	"github.com/azvyae/flow/internal/core"
)

// Format describes PCM as the player produces it.
type Format struct {
	SampleRate int
	Channels   int
	BitDepth   int  // valid bits of an integer sample; 32 for float
	Float      bool // IEEE float32 samples in [-1, 1]
}

func (f Format) String() string {
	kind := "bit"
	if f.Float {
		kind = "bit float"
	}
	return fmt.Sprintf("%d Hz, %d %s, %d ch", f.SampleRate, f.BitDepth, kind, f.Channels)
}

// Compatible reports whether a stream opened for f can carry g without
// being reopened: this is the condition for a gapless track change.
func (f Format) Compatible(g Format) bool { return f == g }

// Encoding is how samples are laid out in the buffer handed to the device.
// All encodings are little-endian.
type Encoding uint8

const (
	S16 Encoding = iota + 1 // 16-bit integer
	S24                     // 24-bit integer in 3 bytes
	S32                     // 32-bit integer
	F32                     // 32-bit float
)

// Bytes is the size of one sample.
func (e Encoding) Bytes() int {
	switch e {
	case S16:
		return 2
	case S24:
		return 3
	}
	return 4
}

// Bits is the number of bits an integer encoding carries (32 for float).
func (e Encoding) Bits() int {
	if e == F32 {
		return 32
	}
	return e.Bytes() * 8
}

func (e Encoding) String() string {
	return [...]string{"none", "S16LE", "S24LE", "S32LE", "F32LE"}[e]
}

// Natural is the smallest encoding that holds a format without loss.
func Natural(f Format) Encoding {
	switch {
	case f.Float:
		return F32
	case f.BitDepth <= 16:
		return S16
	case f.BitDepth <= 24:
		return S24
	}
	return S32
}

// Lossless reports whether samples of format f survive encoding e bit for
// bit at unity gain. A float32 holds integers up to 24 bits exactly.
func Lossless(f Format, e Encoding) bool {
	switch {
	case f.Float:
		return e == F32
	case e == F32:
		return f.BitDepth <= 24
	}
	return f.BitDepth <= e.Bits()
}

// Config asks a backend for a stream.
type Config struct {
	// DeviceID picks the device: the PipeWire node.name, the WASAPI endpoint
	// ID or the Core Audio device UID. Empty means the system default.
	DeviceID string
	// Exclusive asks for sole access to the device in the source's own
	// format. A backend that cannot grant it opens a shared stream and says
	// why in Info.ExclusiveDenied.
	Exclusive bool
	// Format is what the player will write into the ring.
	Format Format
	// BufferFrames is the ring size. Zero picks half a second.
	BufferFrames int
	// Processed says that the player already changes the samples (equalizer,
	// crossfade) and delivers them as floats. An exclusive stream may then
	// use any encoding the device takes, and a device with long cycles is
	// asked for shorter ones, so that a change is heard soon.
	Processed bool
	// SourceBits is the bit depth of the integer samples a processed stream
	// carries, 0 when they come from a float source.
	SourceBits int
	// FadeIn makes the first block rise from silence instead of starting at
	// full level, for a stream that takes over from another one.
	FadeIn bool
	// MediaName is shown by the system mixer next to the stream.
	MediaName string
}

func (c Config) bufferFrames() int {
	if c.BufferFrames > 0 {
		return c.BufferFrames
	}
	return max(c.Format.SampleRate/2, 1024)
}

func (c Config) check() error {
	f := c.Format
	if f.SampleRate < 1 || f.Channels < 1 || f.Channels > 64 || f.BitDepth < 1 || f.BitDepth > 32 || (f.Float && f.BitDepth != 32) {
		return fmt.Errorf("output: cannot play %v", f)
	}
	return nil
}

// Info is what a backend knows about an open stream. Every field is a fact
// the operating system reported, not an assumption.
type Info struct {
	// Device is the device the stream is playing to right now.
	Device core.OutputDevice
	// Stream is the encoding and layout the stream hands to the system.
	Encoding Encoding
	// Exclusive reports whether the stream has sole access to the device.
	Exclusive bool
	// ExclusiveDenied says why exclusive access was asked for but is not in
	// effect. Empty when it was not asked for or was granted.
	ExclusiveDenied string
	// GraphRate is the rate the system's audio graph or mixer runs at for
	// this device, DeviceRate the rate the device itself is opened at, and
	// DeviceBits and DeviceChannels its sample format. Zero means the system
	// did not say.
	GraphRate      int
	DeviceRate     int
	DeviceBits     int
	DeviceChannels int
	// Resampled reports that the system converts the sample rate somewhere
	// between the stream and the device.
	Resampled bool
	// Reasons lists, in the order of core.SignalPath.Reasons, why the
	// backend cannot prove that samples reach the device unchanged at unity
	// gain: "resampled", "volume" (a software volume of the system mixer),
	// "shared", "bluetooth", "unknown". Empty means it can prove it.
	Reasons []string
	// Notes explains the reasons in a few words each, for logs and tools.
	Notes []string
}

// EventKind says what happened to a stream.
type EventKind uint8

const (
	// InfoChanged: the stream is fine but Info returns something new (the
	// stream was moved to another device, the graph rate changed, another
	// application joined or left).
	InfoChanged EventKind = iota + 1
	// Lost: the stream is dead (device unplugged, daemon gone). Close it.
	Lost
	// Reopen: the stream still plays, but to a device that is no longer the
	// system default; the player should open a new one.
	Reopen
)

// Event is a notification from a stream.
type Event struct {
	Kind EventKind
	Err  error // for Lost
}

// Stream is one open connection to a device.
//
// All methods except Ring are safe for use from any goroutine. Only one
// goroutine may write to the ring.
type Stream interface {
	// Ring is where the player writes samples.
	Ring() *ring.Buffer
	// Start makes the device take samples from the ring. A new stream is
	// stopped.
	Start() error
	// Stop makes the device stop taking samples. What is in the ring stays.
	Stop() error
	// SetGain sets the linear gain, 0 to 1, applied in the device callback.
	// At exactly 1 samples pass untouched; below 1 integer output gets TPDF
	// dither.
	SetGain(gain float64)
	// Delay is the number of frames the device has taken from the ring but
	// not played yet, as far as the system can tell.
	Delay() int64
	// Info describes the stream as it is now.
	Info() Info
	// Events reports changes. The channel is closed by Close.
	Events() <-chan Event
	// Need is nil for a real device, which takes samples in real time. A
	// backend that takes samples as fast as it can sends on it when it runs
	// out of samples or advances to a capture limit. It wants Wake after the
	// player wrote more.
	Need() <-chan struct{}
	// Wake tells a backend with a Need channel that the ring has data.
	Wake()
	// Close stops the stream and frees the device.
	Close() error
}

// Quantumer is implemented by streams that know how many frames the device
// takes from the ring at once.
type Quantumer interface {
	// Quantum returns that number, 0 when it is not known yet.
	Quantum() int
}

// Backend opens streams and lists devices on one audio system.
type Backend interface {
	// Name is "pipewire", "wasapi", "coreaudio", "capture" or "null".
	Name() string
	// Open creates a stopped stream.
	Open(ctx context.Context, cfg Config) (Stream, error)
	// Devices lists the output devices.
	Devices(ctx context.Context) ([]core.OutputDevice, error)
	// Watch sends the device list whenever a device appears or disappears
	// or the default changes, without polling. The channel is closed when
	// ctx ends.
	Watch(ctx context.Context) (<-chan []core.OutputDevice, error)
	// Close frees what the backend holds. Streams must be closed first.
	Close() error
}

// ErrNotSupported is returned on systems Flow has no audio backend for.
var ErrNotSupported = errors.New("audio output is not supported on this system")

// ErrDeviceNotFound is returned by Open when no device has the given ID.
var ErrDeviceNotFound = errors.New("audio device not found")

// ErrNoAudioSystem is returned when the system's audio service cannot be
// reached (for example PipeWire is not running).
var ErrNoAudioSystem = errors.New("audio system is not available")
