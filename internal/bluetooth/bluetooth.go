// Package bluetooth reports which Bluetooth audio codec a headset is using
// and, where the operating system allows it, switches the codec and the LDAC
// quality.
//
// The codec belongs to the operating system, not to the player. On Linux,
// PipeWire exposes it and lets a client change it; this package reads and
// writes that state through PipeWire's own tools (pw-dump and pw-cli). Windows
// and macOS have no public way to read the active codec, so there the package
// reports "unknown" instead of guessing.
package bluetooth

import (
	"errors"
	"log/slog"
	"time"
)

// LDAC quality names, as PipeWire spells them.
const (
	LdacAuto = "auto" // adaptive bitrate: PipeWire moves between hq, sq and mq with the link
	LdacHQ   = "hq"   // 990 kbps (909 kbps at 44.1 and 88.2 kHz)
	LdacSQ   = "sq"   // 660 kbps (606 kbps)
	LdacMQ   = "mq"   // 330 kbps (303 kbps)
)

var (
	// ErrNotSupported is returned by every setter, and by Watch, on systems
	// where the codec cannot be read or changed.
	ErrNotSupported = errors.New("bluetooth: not supported on this system")
	// ErrNotBluetooth means the named output is not a Bluetooth device (or is gone).
	ErrNotBluetooth = errors.New("bluetooth: not a Bluetooth output")
	// ErrCodecUnavailable means the headset does not offer the requested codec.
	ErrCodecUnavailable = errors.New("bluetooth: the headset does not offer this codec")
	// ErrLdacNotActive means the LDAC quality cannot be set because the
	// headset is not using LDAC right now.
	ErrLdacNotActive = errors.New("bluetooth: LDAC is not the active codec")
	// ErrInvalidQuality means the quality is not one of auto, hq, sq, mq.
	ErrInvalidQuality = errors.New("bluetooth: LDAC quality must be auto, hq, sq or mq")
	// ErrToolMissing means a PipeWire command line tool was not found.
	ErrToolMissing = errors.New("bluetooth: PipeWire tool not found")
	// ErrNotConfirmed means a change was requested but PipeWire did not
	// report the new state in time. The headset may have refused it.
	ErrNotConfirmed = errors.New("bluetooth: the change was not confirmed")
)

// Options configures a Manager. The zero value is ready to use.
type Options struct {
	// Logger receives diagnostics. Nil means slog.Default().
	Logger *slog.Logger
	// PwDump and PwCli are absolute paths to PipeWire's tools. Empty means
	// "look them up in PATH once". Used on Linux only.
	PwDump string
	PwCli  string
	// Remote is the PipeWire remote to talk to ("" = the user's default).
	Remote string
	// QueryTimeout bounds one read of PipeWire's state. Default 3 s.
	QueryTimeout time.Duration
	// SwitchTimeout bounds how long a codec switch may take to show up in
	// PipeWire (the headset renegotiates the link). Default 10 s.
	SwitchTimeout time.Duration
	// QualityTimeout bounds how long an LDAC quality change may take to show
	// up. Default 3 s.
	QualityTimeout time.Duration
}

func (o Options) withDefaults() Options {
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.QueryTimeout <= 0 {
		o.QueryTimeout = 3 * time.Second
	}
	if o.SwitchTimeout <= 0 {
		o.SwitchTimeout = 10 * time.Second
	}
	if o.QualityTimeout <= 0 {
		o.QualityTimeout = 3 * time.Second
	}
	return o
}

func validQuality(q string) bool {
	switch q {
	case LdacAuto, LdacHQ, LdacSQ, LdacMQ:
		return true
	}
	return false
}
