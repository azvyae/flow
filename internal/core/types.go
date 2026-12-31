// Package core holds the types shared by every Flow package and by the
// frontend (the JSON names are also the settings and session file formats).
package core

// Source says where a track comes from. Sources are never mixed in one queue.
type Source string

const (
	SourceNone    Source = ""
	SourceLocal   Source = "local"
	SourceSpotify Source = "spotify"
)

// AudioFormat describes audio as stored or streamed.
type AudioFormat struct {
	Codec       string `json:"codec"`       // flac, alac, wav, aiff, mp3, vorbis, opus, aac, spotify
	Lossless    bool   `json:"lossless"`    // true when decoding loses nothing
	SampleRate  int    `json:"sampleRate"`  // Hz, 0 = unknown
	BitDepth    int    `json:"bitDepth"`    // bits per sample, 0 = unknown or lossy
	Channels    int    `json:"channels"`    // 0 = unknown
	BitrateKbps int    `json:"bitrateKbps"` // 0 = unknown
	Tier        string `json:"tier"`        // Spotify only: low, normal, high, very_high, lossless
}

type ArtistRef struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type AlbumRef struct {
	ID    string `json:"id"`
	Title string `json:"title"`
}

// Track IDs: "local:track:<n>" or the Spotify URI "spotify:track:<id>".
type Track struct {
	ID          string       `json:"id"`
	Source      Source       `json:"source"`
	Title       string       `json:"title"`
	Artists     []ArtistRef  `json:"artists"`
	Album       AlbumRef     `json:"album"`
	AlbumArtist string       `json:"albumArtist"`
	DurationMs  int64        `json:"durationMs"`
	TrackNumber int          `json:"trackNumber"`
	DiscNumber  int          `json:"discNumber"`
	Year        int          `json:"year"`
	Genre       string       `json:"genre"`
	ArtworkURL  string       `json:"artworkUrl"` // "/artwork/..." (local) or the Spotify image URL, "" = none
	Explicit    bool         `json:"explicit"`
	Format      *AudioFormat `json:"format"`      // local: always set; Spotify: nil (known only while playing)
	ExternalURL string       `json:"externalUrl"` // Spotify: link back to open.spotify.com
	Playable    bool         `json:"playable"`
	AddedAt     int64        `json:"addedAt"` // Unix ms, 0 = unknown
}

// Album IDs: "local:album:<n>" or "spotify:album:<id>".
type Album struct {
	ID          string       `json:"id"`
	Source      Source       `json:"source"`
	Title       string       `json:"title"`
	Artists     []ArtistRef  `json:"artists"`
	Year        int          `json:"year"`
	TrackCount  int          `json:"trackCount"`
	DurationMs  int64        `json:"durationMs"`
	ArtworkURL  string       `json:"artworkUrl"`
	Format      *AudioFormat `json:"format"` // local: best format among its tracks
	ExternalURL string       `json:"externalUrl"`
	AddedAt     int64        `json:"addedAt"`
	Tracks      []Track      `json:"tracks"` // filled by detail calls only
}

// Artist IDs: "local:artist:<n>" or "spotify:artist:<id>".
type Artist struct {
	ID          string  `json:"id"`
	Source      Source  `json:"source"`
	Name        string  `json:"name"`
	ArtworkURL  string  `json:"artworkUrl"`
	AlbumCount  int     `json:"albumCount"`
	TrackCount  int     `json:"trackCount"`
	ExternalURL string  `json:"externalUrl"`
	Albums      []Album `json:"albums"` // filled by detail calls only
}

// Playlist IDs: "local:playlist:<n>" or "spotify:playlist:<id>".
type Playlist struct {
	ID          string  `json:"id"`
	Source      Source  `json:"source"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Owner       string  `json:"owner"`
	TrackCount  int     `json:"trackCount"`
	DurationMs  int64   `json:"durationMs"`
	ArtworkURL  string  `json:"artworkUrl"`
	ExternalURL string  `json:"externalUrl"`
	Editable    bool    `json:"editable"`
	Tracks      []Track `json:"tracks"` // filled by detail calls only
}

type TrackPage struct {
	Items  []Track `json:"items"`
	Total  int     `json:"total"`
	Offset int     `json:"offset"`
}

type AlbumPage struct {
	Items  []Album `json:"items"`
	Total  int     `json:"total"`
	Offset int     `json:"offset"`
}

type ArtistPage struct {
	Items  []Artist `json:"items"`
	Total  int      `json:"total"`
	Offset int      `json:"offset"`
}

type PlaylistPage struct {
	Items  []Playlist `json:"items"`
	Total  int        `json:"total"`
	Offset int        `json:"offset"`
}

type SearchResults struct {
	Tracks    []Track    `json:"tracks"`
	Albums    []Album    `json:"albums"`
	Artists   []Artist   `json:"artists"`
	Playlists []Playlist `json:"playlists"`
}

// ListQuery pages and orders a local library list.
type ListQuery struct {
	Offset       int    `json:"offset"`
	Limit        int    `json:"limit"` // 0 = default (200)
	Sort         string `json:"sort"`  // title, artist, album, year, added, duration, format
	Desc         bool   `json:"desc"`
	Filter       string `json:"filter"` // free text, "" = none
	LosslessOnly bool   `json:"losslessOnly"`
}

type PlaybackStatus string

const (
	StatusStopped   PlaybackStatus = "stopped"
	StatusPlaying   PlaybackStatus = "playing"
	StatusPaused    PlaybackStatus = "paused"
	StatusBuffering PlaybackStatus = "buffering"
)

type RepeatMode string

const (
	RepeatOff RepeatMode = "off"
	RepeatAll RepeatMode = "all"
	RepeatOne RepeatMode = "one"
)

// BluetoothCodec is one codec a connected Bluetooth device offers.
type BluetoothCodec struct {
	ID          string `json:"id"`          // sbc, sbc_xq, aac, aptx, aptx_hd, aptx_ll, ldac, lc3, opus, ...
	Label       string `json:"label"`       // "LDAC", "aptX HD", ...
	BitrateKbps int    `json:"bitrateKbps"` // typical maximum, 0 = unknown
}

type BluetoothInfo struct {
	Codec             string           `json:"codec"`       // active codec ID, "" = unknown
	CodecLabel        string           `json:"codecLabel"`  // "LDAC"
	Available         []BluetoothCodec `json:"available"`   // empty when the OS cannot tell
	CanSwitch         bool             `json:"canSwitch"`   // the OS lets Flow choose the codec
	LdacQuality       string           `json:"ldacQuality"` // auto, hq (990 kbps), sq (660), mq (330), "" = n/a
	CanSetLdacQuality bool             `json:"canSetLdacQuality"`
}

type OutputDevice struct {
	ID          string         `json:"id"` // stable per OS; "" = system default
	Name        string         `json:"name"`
	Kind        string         `json:"kind"` // builtin, headphones, usb, hdmi, bluetooth, network, virtual, unknown
	IsDefault   bool           `json:"isDefault"`
	SampleRates []int          `json:"sampleRates"` // supported rates, empty = unknown
	MaxBitDepth int            `json:"maxBitDepth"` // 0 = unknown
	Bluetooth   *BluetoothInfo `json:"bluetooth"`   // nil unless Kind == bluetooth
}

// OutputFormat is what Flow hands to the device.
type OutputFormat struct {
	SampleRate int  `json:"sampleRate"`
	BitDepth   int  `json:"bitDepth"`
	Channels   int  `json:"channels"`
	Exclusive  bool `json:"exclusive"`
}

// SignalPath explains, end to end, what happens to the audio.
type SignalPath struct {
	Source     *AudioFormat `json:"source"`
	Output     OutputFormat `json:"output"`
	BitPerfect bool         `json:"bitPerfect"` // samples reach the device unchanged
	// Reasons it is not bit-perfect, in order: resampled, volume, equalizer, shared, normalization, bluetooth, lossy_source, unknown.
	Reasons []string     `json:"reasons"`
	Device  OutputDevice `json:"device"`
	// Quality is the one-word summary for the badge: hires (lossless above 16/44.1 or 16/48),
	// lossless, lossy, or "" when nothing plays.
	Quality string `json:"quality"`
}

type PlaybackState struct {
	Source      Source         `json:"source"`
	Status      PlaybackStatus `json:"status"`
	Track       *Track         `json:"track"`
	PositionMs  int64          `json:"positionMs"`
	PositionAt  int64          `json:"positionAt"` // Unix ms at which PositionMs was true; the UI extrapolates
	DurationMs  int64          `json:"durationMs"`
	Volume      float64        `json:"volume"` // 0..1
	Muted       bool           `json:"muted"`
	Shuffle     bool           `json:"shuffle"`
	Repeat      RepeatMode     `json:"repeat"`
	CanNext     bool           `json:"canNext"`
	CanPrevious bool           `json:"canPrevious"`
	CanSeek     bool           `json:"canSeek"`
	SignalPath  SignalPath     `json:"signalPath"`
	Error       string         `json:"error"` // last playback error, "" = none
}

type QueueItem struct {
	UID   string `json:"uid"`
	Track Track  `json:"track"`
}

type Queue struct {
	Source   Source      `json:"source"`
	Previous []QueueItem `json:"previous"`
	Current  *QueueItem  `json:"current"`
	Upcoming []QueueItem `json:"upcoming"`
	Editable bool        `json:"editable"` // false for Spotify (only "add to queue" works there)
}

// PlayRequest starts playback. Exactly one of ContextID or TrackIDs is set.
type PlayRequest struct {
	// ContextID: "local:album:<n>", "local:artist:<n>", "local:playlist:<n>", "local:songs",
	// "local:songs:<sort>:asc|desc" (all songs in that order),
	// or a Spotify URI (album, playlist, artist, track, "spotify:collection" for Liked Songs).
	ContextID string `json:"contextId"`
	// TrackID optionally picks where to start inside the context.
	TrackID string `json:"trackId"`
	// TrackIDs plays an explicit list of local tracks.
	TrackIDs   []string `json:"trackIds"`
	StartIndex int      `json:"startIndex"`
	Shuffle    *bool    `json:"shuffle"` // nil = keep the current setting
}

type Folder struct {
	Path       string `json:"path"`
	TrackCount int    `json:"trackCount"`
	LastScanAt int64  `json:"lastScanAt"`
	Missing    bool   `json:"missing"` // the folder is gone or unreadable
}

type ScanStatus struct {
	Running bool   `json:"running"`
	Done    int    `json:"done"`
	Total   int    `json:"total"`
	Current string `json:"current"`
	Added   int    `json:"added"`
	Updated int    `json:"updated"`
	Removed int    `json:"removed"`
	Errors  int    `json:"errors"`
}

type LibraryStats struct {
	Tracks         int   `json:"tracks"`
	Albums         int   `json:"albums"`
	Artists        int   `json:"artists"`
	DurationMs     int64 `json:"durationMs"`
	SizeBytes      int64 `json:"sizeBytes"`
	LosslessTracks int   `json:"losslessTracks"`
}

type SpotifyUser struct {
	ID          string `json:"id"`
	DisplayName string `json:"displayName"`
	Product     string `json:"product"` // premium, free, ...
	ImageURL    string `json:"imageUrl"`
}

type SpotifyStatus struct {
	Configured       bool         `json:"configured"` // a client ID is saved
	ClientID         string       `json:"clientId"`
	SoloistPath      string       `json:"soloistPath"`
	SoloistFound     bool         `json:"soloistFound"`
	SoloistVersion   string       `json:"soloistVersion"`
	SoloistExpiresAt int64        `json:"soloistExpiresAt"` // Unix ms, 0 = unknown
	SoloistRunning   bool         `json:"soloistRunning"`
	LoggedIn         bool         `json:"loggedIn"` // Web API token present and valid
	User             *SpotifyUser `json:"user"`
	DeviceName       string       `json:"deviceName"`
	DeviceLoggedIn   bool         `json:"deviceLoggedIn"` // Soloist has a Spotify Connect session
	DeviceActive     bool         `json:"deviceActive"`
	Error            string       `json:"error"`
}

type SpotifyConfig struct {
	ClientID    string `json:"clientId"`
	SoloistPath string `json:"soloistPath"`
	DeviceName  string `json:"deviceName"`
}

type Settings struct {
	Appearance     string `json:"appearance"`     // auto, light, dark
	OutputDeviceID string `json:"outputDeviceId"` // "" = follow the system default
	Exclusive      bool   `json:"exclusive"`      // take the device exclusively for bit-perfect output
	Normalization  bool   `json:"normalization"`  // Spotify loudness normalization (off = untouched samples)
	ResumeOnStart  bool   `json:"resumeOnStart"`
	CloseToTray    bool   `json:"closeToTray"` // closing the window keeps Flow playing in the tray
	// Equalizer shapes the sound of local music, and on Linux of Spotify too.
	Equalizer Equalizer `json:"equalizer"`
	// CrossfadeSeconds overlaps the end of one local track with the start of the
	// next, 0 (off) to MaxCrossfade. Spotify forbids other apps to mix its tracks.
	CrossfadeSeconds int `json:"crossfadeSeconds"`
}

// MaxCrossfade is the longest crossfade in seconds.
const MaxCrossfade = 12

// EqualizerBands are the centre frequencies of the equalizer in Hz.
var EqualizerBands = [6]float64{60, 150, 400, 1000, 2400, 15000}

// MaxEqualizerGain is the most a band can be raised or lowered, in dB.
const MaxEqualizerGain = 12

// Equalizer is the user's equalizer. Preset names one of the presets in
// internal/audio/eq, or is "" for the user's own Gains.
type Equalizer struct {
	On     bool       `json:"on"`
	Preset string     `json:"preset"`
	Gains  [6]float64 `json:"gains"` // dB per band, always filled in, also for a preset
}

type AppInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Commit  string `json:"commit"`
	OS      string `json:"os"` // linux, darwin, windows
	Arch    string `json:"arch"`
}

// Event names sent to the frontend. The payload type is noted after each.
const (
	EventPlayerState   = "player:state"     // PlaybackState
	EventPlayerQueue   = "player:queue"     // Queue
	EventLibraryScan   = "library:scan"     // ScanStatus
	EventLibraryChange = "library:changed"  // LibraryStats
	EventSpotifyStatus = "spotify:status"   // SpotifyStatus
	EventOutputChanged = "output:changed"   // []OutputDevice
	EventSettings      = "settings:changed" // Settings
)
