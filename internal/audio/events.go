package audio

import (
	"time"

	"github.com/azvyae/swara/internal/audio/output"
	"github.com/azvyae/swara/internal/core"
)

// EventKind says what an Event reports.
type EventKind uint8

const (
	// EventState: the player moved to Event.State.
	EventState EventKind = iota + 1
	// EventTrackStarted: the first sample of Event.Path reached the device.
	// Event.Gapless says whether it followed the previous track without a
	// break, Event.Duration is its length (0 = unknown).
	EventTrackStarted
	// EventTrackFinished: the last sample of Event.Path was played.
	EventTrackFinished
	// EventPosition: the position jumped or stopped moving. It is sent on
	// start, seek, pause, resume and underrun (Event.Reason), never on a
	// timer: between two events the position advances with the clock.
	EventPosition
	// EventDeviceChanged: the stream plays to another device or under other
	// conditions than before; ask SignalPath again.
	EventDeviceChanged
	// EventDeviceLost: the device is gone. The player is paused where it
	// was; Resume opens the device again (or the default one).
	EventDeviceLost
	// EventError: Event.Err happened while playing Event.Path. The player
	// goes on with the next track when there is one.
	EventError
)

func (k EventKind) String() string {
	names := [...]string{"none", "state", "track-started", "track-finished", "position", "device-changed", "device-lost", "error"}
	if int(k) < len(names) {
		return names[k]
	}
	return "unknown"
}

// Event is one message on Player.Events.
type Event struct {
	Kind      EventKind
	State     core.PlaybackStatus // EventState
	Path      string              // the track the event is about
	Gapless   bool                // EventTrackStarted
	Duration  time.Duration       // EventTrackStarted
	Position  time.Duration       // EventPosition, EventTrackStarted
	At        time.Time           // when Position was true
	Reason    string              // EventPosition: start, seek, pause, resume, underrun
	Underruns uint64              // EventPosition with Reason "underrun": total so far
	Err       error               // EventError, EventDeviceLost
}

// Position is where playback is.
type Position struct {
	Path     string        // the track being heard, "" when stopped
	Position time.Duration // into that track
	Duration time.Duration // of that track, 0 = unknown
	At       time.Time     // when Position was true
	Playing  bool          // the position advances with the clock
}

// Details are the facts behind SignalPath, for logs and the command line
// tool: everything the engine and the system report about the stream.
type Details struct {
	Backend         string          // pipewire, wasapi, coreaudio, capture, null
	Source          output.Format   // what the decoder delivers
	Encoding        output.Encoding // what the stream hands to the system
	GraphRate       int             // rate of the system graph or mixer, 0 = unknown
	DeviceRate      int             // rate the device runs at, 0 = unknown
	DeviceBits      int             // sample size the device is opened with, 0 = unknown
	DeviceChannels  int
	ExclusiveAsked  bool
	Exclusive       bool    // sole access is in effect
	ExclusiveDenied string  // why not, when it was asked for
	Resampled       bool    // the system converts the sample rate
	Volume          float64 // 0..1 as set
	Muted           bool
	Gain            float64  // linear gain in the device callback (volume cubed, 0 when muted)
	Dither          bool     // TPDF dither is being added (gain below 1 on integer output)
	Underruns       uint64   // device callbacks that ran short of data on this stream
	Notes           []string // the system's reasons in words
}
