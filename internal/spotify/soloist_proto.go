package spotify

import (
	"encoding/json"
	"math"
)

// This file is the Soloist WebSocket protocol as its reference documents it:
// JSON text frames, every message from the client is {"type":"command",...},
// every message from Soloist has a "type".

// Cover is one size of an entity's cover image.
type Cover struct {
	URL  string `json:"url"`
	Size string `json:"size"` // small, default, large or xlarge
}

// EntityRef wraps a related entity (a track's album, a track's artist).
type EntityRef struct {
	Entity Entity `json:"entity"`
}

// Decorations are the details of an entity. Every part is optional.
type Decorations struct {
	Identity struct {
		Name string `json:"name"`
	} `json:"identity"`
	VisualIdentity struct {
		Cover []Cover `json:"cover"`
	} `json:"visual_identity"`
	Parent   *EntityRef  `json:"parent"`
	Creators []EntityRef `json:"creators"`
	Playback struct {
		DurationMs     float64  `json:"duration_ms"`
		ContentRatings []string `json:"content_ratings"`
	} `json:"playback"`
}

// Entity is the envelope Soloist uses for tracks, episodes, albums, artists,
// playlists and contexts.
type Entity struct {
	URI         string      `json:"uri"`
	EntityType  string      `json:"entity_type"` // track, episode, artist, album, playlist, show, ad, unknown, or ""
	Decorations Decorations `json:"decorations"`
}

// Position is a playback position anchor: PositionMs was true at
// TimestampMs (Unix ms on the machine running Soloist) and advances at
// Speed, which is 0 while paused or stopped.
type Position struct {
	PositionMs  float64 `json:"position_ms"`
	TimestampMs float64 `json:"timestamp_ms"`
	Speed       float64 `json:"speed"`
}

// AudioQuality is the quality of the stream being played.
type AudioQuality struct {
	Tier           string `json:"tier"`             // low, normal, high, very_high, lossless or unknown
	SourceBitDepth *int   `json:"source_bit_depth"` // 16 or 24 for lossless, otherwise null
}

// PlaybackOptions are the shuffle and repeat settings.
type PlaybackOptions struct {
	Shuffle       bool    `json:"shuffle"`
	Repeat        string  `json:"repeat"` // off, context or track
	PlaybackSpeed float64 `json:"playback_speed"`
}

// Playback statuses Soloist reports.
const (
	soloistIdle      = "idle"
	soloistPlaying   = "playing"
	soloistPaused    = "paused"
	soloistBuffering = "buffering"
)

// Action names in available_actions (player action names, not command
// names: "shuffle" stands for set_shuffle, "set_repeat" for the two repeat
// commands).
const (
	ActionPause      = "pause"
	ActionPlay       = "play"
	ActionSeek       = "seek"
	ActionSkipNext   = "skip_next"
	ActionSkipPrev   = "skip_prev"
	ActionAddToQueue = "add_to_queue"
	ActionShuffle    = "shuffle"
	ActionSetRepeat  = "set_repeat"
)

// QueueEntry is one entry of Soloist's play queue.
type QueueEntry struct {
	UID    string `json:"uid"`    // stable when available, otherwise the item URI
	Source string `json:"source"` // context, queue or autoplay
	Item   Entity `json:"item"`
}

// Event is something Soloist, or the connection to it, reported. The
// concrete types are listed below.
type Event interface{ soloistEvent() }

// AuthStateEvent says whether Soloist has a Spotify Connect session. It is
// sent on connect, when the session changes, and in answer to
// get_auth_state.
type AuthStateEvent struct {
	LoggedIn   bool
	IsActive   bool
	DeviceName string
}

// PlaybackStateEvent is a full snapshot: sent on connect during a session,
// in answer to get_state, and when the track, status, speed or audio
// quality changes.
type PlaybackStateEvent struct {
	Status           string
	AudioQuality     AudioQuality
	Item             Entity
	Context          Entity
	Position         Position
	Volume           int
	IsActive         bool
	Options          PlaybackOptions
	AvailableActions map[string]json.RawMessage
}

// TrackChangedEvent carries the new current item.
type TrackChangedEvent struct{ Item Entity }

// PlaybackChangedEvent carries the new status.
type PlaybackChangedEvent struct{ Status string }

// VolumeChangedEvent carries the new volume, 0 to 100.
type VolumeChangedEvent struct{ Volume int }

// DeviceChangedEvent says whether Soloist is the active Connect device.
type DeviceChangedEvent struct {
	IsActive   bool
	DeviceName string
}

// ContextChangedEvent carries the new playback context.
type ContextChangedEvent struct{ Context Entity }

// OptionsChangedEvent carries the new shuffle and repeat settings.
type OptionsChangedEvent struct{ Options PlaybackOptions }

// PositionSyncEvent is a new position anchor.
type PositionSyncEvent struct{ Position Position }

// QueueChangedEvent is the play queue: Previous from the most recently
// played to the oldest, Upcoming from the next onward. Broadcasts carry up
// to ten of each.
type QueueChangedEvent struct {
	Previous []QueueEntry
	Upcoming []QueueEntry
}

// ConnectionEvent is Swara's own: the WebSocket to Soloist opened or closed.
type ConnectionEvent struct{ Connected bool }

func (AuthStateEvent) soloistEvent()       {}
func (PlaybackStateEvent) soloistEvent()   {}
func (TrackChangedEvent) soloistEvent()    {}
func (PlaybackChangedEvent) soloistEvent() {}
func (VolumeChangedEvent) soloistEvent()   {}
func (DeviceChangedEvent) soloistEvent()   {}
func (ContextChangedEvent) soloistEvent()  {}
func (OptionsChangedEvent) soloistEvent()  {}
func (PositionSyncEvent) soloistEvent()    {}
func (QueueChangedEvent) soloistEvent()    {}
func (ConnectionEvent) soloistEvent()      {}

// wireMessage is the union of every documented message from Soloist.
type wireMessage struct {
	Type string `json:"type"`

	LoggedIn   bool   `json:"logged_in"`
	IsActive   bool   `json:"is_active"`
	DeviceName string `json:"device_name"`

	Status           string                     `json:"status"`
	AudioQuality     *AudioQuality              `json:"audio_quality"`
	Item             *Entity                    `json:"item"`
	Context          *Entity                    `json:"context"`
	Position         *Position                  `json:"position"`
	Volume           *float64                   `json:"volume"`
	Options          *PlaybackOptions           `json:"options"`
	AvailableActions map[string]json.RawMessage `json:"available_actions"`

	Previous []QueueEntry `json:"previous"`
	Upcoming []QueueEntry `json:"upcoming"`

	Command string `json:"command"`
	Message string `json:"message"`
}

// Message types that answer a command instead of reporting a change.
const (
	msgCommandResult = "command_result"
	msgError         = "error"
)

func percent(v *float64) int {
	if v == nil {
		return 0
	}
	return int(math.Round(math.Max(0, math.Min(100, *v))))
}

func entityOr(e *Entity) Entity {
	if e == nil {
		return Entity{}
	}
	return *e
}

// event converts a decoded message into its Event, or nil for the two
// answer types and for types this version of Swara does not know.
func (m *wireMessage) event() Event {
	switch m.Type {
	case "auth_state":
		return AuthStateEvent{LoggedIn: m.LoggedIn, IsActive: m.IsActive, DeviceName: m.DeviceName}
	case "playback_state":
		ev := PlaybackStateEvent{
			Status:           m.Status,
			Item:             entityOr(m.Item),
			Context:          entityOr(m.Context),
			Volume:           percent(m.Volume),
			IsActive:         m.IsActive,
			AvailableActions: m.AvailableActions,
		}
		if m.AudioQuality != nil {
			ev.AudioQuality = *m.AudioQuality
		}
		if m.Position != nil {
			ev.Position = *m.Position
		}
		if m.Options != nil {
			ev.Options = *m.Options
		}
		return ev
	case "track_changed":
		return TrackChangedEvent{Item: entityOr(m.Item)}
	case "playback_changed":
		return PlaybackChangedEvent{Status: m.Status}
	case "volume_changed":
		return VolumeChangedEvent{Volume: percent(m.Volume)}
	case "device_changed":
		return DeviceChangedEvent{IsActive: m.IsActive, DeviceName: m.DeviceName}
	case "context_changed":
		return ContextChangedEvent{Context: entityOr(m.Context)}
	case "options_changed":
		if m.Options == nil {
			return nil
		}
		return OptionsChangedEvent{Options: *m.Options}
	case "position_sync":
		if m.Position == nil {
			return nil
		}
		return PositionSyncEvent{Position: *m.Position}
	case "queue_changed":
		return QueueChangedEvent{Previous: m.Previous, Upcoming: m.Upcoming}
	}
	return nil
}

// wireCommand is a message to Soloist. Only the fields a command documents
// are sent.
type wireCommand struct {
	Type       string `json:"type"` // always "command"
	Command    string `json:"command"`
	URI        string `json:"uri,omitempty"`
	PositionMs *int64 `json:"position_ms,omitempty"`
	Volume     *int   `json:"volume,omitempty"`
	Enabled    *bool  `json:"enabled,omitempty"`
	Limit      *int   `json:"limit,omitempty"`
}
