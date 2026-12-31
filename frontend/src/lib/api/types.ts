// Mirror of internal/core/types.go. The JSON field names are the contract with the
// Go side: change them there first (through the orchestrator), then here.
// int64 values (durations, Unix ms) arrive as JSON numbers; pointers as `T | null`.

/** Where a track comes from. Sources are never mixed in one queue. */
export type Source = '' | 'local' | 'spotify';

/** Audio as stored or streamed. */
export interface AudioFormat {
  /** flac, alac, wav, aiff, mp3, vorbis, opus, aac, spotify */
  codec: string;
  /** true when decoding loses nothing */
  lossless: boolean;
  /** Hz, 0 = unknown */
  sampleRate: number;
  /** bits per sample, 0 = unknown or lossy */
  bitDepth: number;
  /** 0 = unknown */
  channels: number;
  /** 0 = unknown */
  bitrateKbps: number;
  /** Spotify only: low, normal, high, very_high, lossless */
  tier: string;
}

export interface ArtistRef {
  id: string;
  name: string;
}

export interface AlbumRef {
  id: string;
  title: string;
}

/** Track IDs: "local:track:<n>" or the Spotify URI "spotify:track:<id>". */
export interface Track {
  id: string;
  source: Source;
  title: string;
  artists: ArtistRef[];
  album: AlbumRef;
  albumArtist: string;
  durationMs: number;
  trackNumber: number;
  discNumber: number;
  year: number;
  genre: string;
  /** "/artwork/..." (local) or the Spotify image URL, "" = none */
  artworkUrl: string;
  explicit: boolean;
  /** local: always set; Spotify: null (known only while playing) */
  format: AudioFormat | null;
  /** Spotify: link back to open.spotify.com */
  externalUrl: string;
  playable: boolean;
  /** Unix ms, 0 = unknown */
  addedAt: number;
}

/** Album IDs: "local:album:<n>" or "spotify:album:<id>". */
export interface Album {
  id: string;
  source: Source;
  title: string;
  artists: ArtistRef[];
  year: number;
  trackCount: number;
  durationMs: number;
  artworkUrl: string;
  /** local: best format among its tracks */
  format: AudioFormat | null;
  externalUrl: string;
  addedAt: number;
  /** filled by detail calls only */
  tracks: Track[];
}

/** Artist IDs: "local:artist:<n>" or "spotify:artist:<id>". */
export interface Artist {
  id: string;
  source: Source;
  name: string;
  artworkUrl: string;
  albumCount: number;
  trackCount: number;
  externalUrl: string;
  /** filled by detail calls only */
  albums: Album[];
}

/** Playlist IDs: "local:playlist:<n>" or "spotify:playlist:<id>". */
export interface Playlist {
  id: string;
  source: Source;
  name: string;
  description: string;
  owner: string;
  trackCount: number;
  durationMs: number;
  artworkUrl: string;
  externalUrl: string;
  editable: boolean;
  /** filled by detail calls only */
  tracks: Track[];
}

export interface TrackPage {
  items: Track[];
  total: number;
  offset: number;
}

export interface AlbumPage {
  items: Album[];
  total: number;
  offset: number;
}

export interface ArtistPage {
  items: Artist[];
  total: number;
  offset: number;
}

export interface PlaylistPage {
  items: Playlist[];
  total: number;
  offset: number;
}

export interface SearchResults {
  tracks: Track[];
  albums: Album[];
  artists: Artist[];
  playlists: Playlist[];
}

/** Pages and orders a local library list. */
export interface ListQuery {
  offset: number;
  /** 0 = default (200) */
  limit: number;
  /** title, artist, album, year, added, duration */
  sort: string;
  desc: boolean;
  /** free text, "" = none */
  filter: string;
  losslessOnly: boolean;
}

export type PlaybackStatus = 'stopped' | 'playing' | 'paused' | 'buffering';

export type RepeatMode = 'off' | 'all' | 'one';

/** One codec a connected Bluetooth device offers. */
export interface BluetoothCodec {
  /** sbc, sbc_xq, aac, aptx, aptx_hd, aptx_ll, ldac, lc3, opus, ... */
  id: string;
  /** "LDAC", "aptX HD", ... */
  label: string;
  /** typical maximum, 0 = unknown */
  bitrateKbps: number;
}

export interface BluetoothInfo {
  /** active codec ID, "" = unknown */
  codec: string;
  /** "LDAC" */
  codecLabel: string;
  /** empty when the OS cannot tell */
  available: BluetoothCodec[];
  /** the OS lets Swara choose the codec */
  canSwitch: boolean;
  /** auto, hq (990 kbps), sq (660), mq (330), "" = n/a */
  ldacQuality: string;
  canSetLdacQuality: boolean;
}

export interface OutputDevice {
  /** stable per OS; "" = system default */
  id: string;
  name: string;
  /** builtin, headphones, usb, hdmi, bluetooth, network, virtual, unknown */
  kind: string;
  isDefault: boolean;
  /** supported rates, empty = unknown */
  sampleRates: number[];
  /** 0 = unknown */
  maxBitDepth: number;
  /** null unless kind == bluetooth */
  bluetooth: BluetoothInfo | null;
}

/** What Swara hands to the device. */
export interface OutputFormat {
  sampleRate: number;
  bitDepth: number;
  channels: number;
  exclusive: boolean;
}

/** One reason the path is not bit-perfect. */
export type SignalReason =
  | 'resampled'
  | 'volume'
  | 'shared'
  | 'normalization'
  | 'bluetooth'
  | 'lossy_source'
  | 'unknown';

/** Explains, end to end, what happens to the audio. */
export interface SignalPath {
  source: AudioFormat | null;
  output: OutputFormat;
  /** samples reach the device unchanged */
  bitPerfect: boolean;
  /** Reasons it is not bit-perfect, in order: resampled, volume, shared, normalization, bluetooth, lossy_source, unknown. */
  reasons: string[];
  device: OutputDevice;
  /** hires (lossless above 16/44.1 or 16/48), lossless, lossy, or "" when nothing plays */
  quality: string;
}

export interface PlaybackState {
  source: Source;
  status: PlaybackStatus;
  track: Track | null;
  positionMs: number;
  /** Unix ms at which positionMs was true; the UI extrapolates */
  positionAt: number;
  durationMs: number;
  /** 0..1 */
  volume: number;
  muted: boolean;
  shuffle: boolean;
  repeat: RepeatMode;
  canNext: boolean;
  canPrevious: boolean;
  canSeek: boolean;
  signalPath: SignalPath;
  /** last playback error, "" = none */
  error: string;
}

export interface QueueItem {
  uid: string;
  track: Track;
}

export interface Queue {
  source: Source;
  previous: QueueItem[];
  current: QueueItem | null;
  upcoming: QueueItem[];
  /** false for Spotify (only "add to queue" works there) */
  editable: boolean;
}

/** Starts playback. Exactly one of contextId or trackIds is set. */
export interface PlayRequest {
  /**
   * "local:album:<n>", "local:artist:<n>", "local:playlist:<n>", "local:songs",
   * or a Spotify URI (album, playlist, artist, track, "spotify:collection" for Liked Songs).
   * "local:songs:<sort>:asc|desc" is all songs in the order the Songs view shows.
   */
  contextId: string;
  /** optionally picks where to start inside the context */
  trackId: string;
  /** plays an explicit list of local tracks */
  trackIds: string[];
  startIndex: number;
  /** null = keep the current setting */
  shuffle: boolean | null;
}

export interface Folder {
  path: string;
  trackCount: number;
  lastScanAt: number;
  /** the folder is gone or unreadable */
  missing: boolean;
}

export interface ScanStatus {
  running: boolean;
  done: number;
  total: number;
  current: string;
  added: number;
  updated: number;
  removed: number;
  errors: number;
}

export interface LibraryStats {
  tracks: number;
  albums: number;
  artists: number;
  durationMs: number;
  sizeBytes: number;
  losslessTracks: number;
}

export interface SpotifyUser {
  id: string;
  displayName: string;
  /** premium, free, ... */
  product: string;
  imageUrl: string;
}

export interface SpotifyStatus {
  /** a client ID is saved */
  configured: boolean;
  clientId: string;
  soloistPath: string;
  soloistFound: boolean;
  soloistVersion: string;
  /** Unix ms, 0 = unknown */
  soloistExpiresAt: number;
  soloistRunning: boolean;
  /** Web API token present and valid */
  loggedIn: boolean;
  user: SpotifyUser | null;
  deviceName: string;
  /** Soloist has a Spotify Connect session */
  deviceLoggedIn: boolean;
  deviceActive: boolean;
  error: string;
}

export interface SpotifyConfig {
  clientId: string;
  soloistPath: string;
  deviceName: string;
}

export type Appearance = 'auto' | 'light' | 'dark';

export interface Settings {
  /** auto, light, dark */
  appearance: string;
  /** "" = follow the system default */
  outputDeviceId: string;
  /** take the device exclusively for bit-perfect output */
  exclusive: boolean;
  /** Spotify loudness normalization (off = untouched samples) */
  normalization: boolean;
  resumeOnStart: boolean;
}

export interface AppInfo {
  name: string;
  version: string;
  commit: string;
  /** linux, darwin, windows */
  os: string;
  arch: string;
}

/** Event names sent to the frontend, with their payload types. */
export interface CoreEvents {
  'player:state': PlaybackState;
  'player:queue': Queue;
  'library:scan': ScanStatus;
  'library:changed': LibraryStats;
  'spotify:status': SpotifyStatus;
  'output:changed': OutputDevice[];
  'settings:changed': Settings;
}

/** Commands the native macOS menu sends as the Wails event "menu". */
export type MenuCommand =
  | 'settings'
  | 'about'
  | 'add-folder'
  | 'new-playlist'
  | 'search'
  | 'toggle-sidebar'
  | 'toggle-queue'
  | 'toggle-play'
  | 'next'
  | 'previous'
  | 'volume-up'
  | 'volume-down'
  | 'toggle-mute'
  | 'toggle-shuffle'
  | 'cycle-repeat'
  | 'go-back'
  | 'go-forward';

export interface AppEvents extends CoreEvents {
  menu: MenuCommand;
}

export type EventName = keyof AppEvents;
