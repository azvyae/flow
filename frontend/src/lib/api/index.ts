// The one door to the backend. Every screen imports `api` from here and nothing else:
//
//   import { api } from '$lib/api';
//   const state = await api.player.state();
//   const off = api.events.on('player:state', (s) => { ... });
//
// Inside Wails the calls go to the Go services (wails.ts); in a plain browser they go to
// the mock (mock.ts), so the whole interface can be built and screenshotted without Go.
import type {
  Album,
  AlbumPage,
  AppEvents,
  AppInfo,
  Artist,
  ArtistPage,
  EventName,
  Folder,
  LibraryStats,
  ListQuery,
  OutputDevice,
  PlaybackState,
  Playlist,
  PlaylistPage,
  PlayRequest,
  Queue,
  RepeatMode,
  ScanStatus,
  SearchResults,
  Settings,
  SpotifyConfig,
  SpotifyStatus,
  TrackPage,
} from './types';

export type * from './types';

/** PlayerService. Changes arrive as `player:state` and `player:queue` events. */
export interface PlayerApi {
  state(): Promise<PlaybackState>;
  queue(): Promise<Queue>;
  play(request: PlayRequest): Promise<void>;
  pause(): Promise<void>;
  resume(): Promise<void>;
  togglePlay(): Promise<void>;
  next(): Promise<void>;
  previous(): Promise<void>;
  seek(positionMs: number): Promise<void>;
  /** 0..1 */
  setVolume(volume: number): Promise<void>;
  setMuted(muted: boolean): Promise<void>;
  setShuffle(shuffle: boolean): Promise<void>;
  setRepeat(mode: RepeatMode): Promise<void>;
  enqueueNext(trackIds: string[]): Promise<void>;
  enqueueLast(trackIds: string[]): Promise<void>;
  removeFromQueue(uid: string): Promise<void>;
  moveInQueue(uid: string, toIndex: number): Promise<void>;
  clearQueue(): Promise<void>;
}

/** LibraryService (local files). Events: `library:scan`, `library:changed`. */
export interface LibraryApi {
  folders(): Promise<Folder[]>;
  /** Opens the native folder dialog. An empty path means the user cancelled. */
  addFolder(): Promise<Folder>;
  removeFolder(path: string): Promise<void>;
  rescan(): Promise<void>;
  scanStatus(): Promise<ScanStatus>;
  stats(): Promise<LibraryStats>;
  albums(query: ListQuery): Promise<AlbumPage>;
  album(id: string): Promise<Album>;
  artists(query: ListQuery): Promise<ArtistPage>;
  artist(id: string): Promise<Artist>;
  tracks(query: ListQuery): Promise<TrackPage>;
  recentlyAdded(limit: number): Promise<Album[]>;
  search(text: string, limit: number): Promise<SearchResults>;
  playlists(): Promise<Playlist[]>;
  playlist(id: string): Promise<Playlist>;
  createPlaylist(name: string): Promise<Playlist>;
  renamePlaylist(id: string, name: string): Promise<void>;
  deletePlaylist(id: string): Promise<void>;
  addToPlaylist(id: string, trackIds: string[]): Promise<void>;
  removeFromPlaylist(id: string, positions: number[]): Promise<void>;
  movePlaylistTrack(id: string, from: number, to: number): Promise<void>;
}

/** SpotifyService. Event: `spotify:status`. */
export interface SpotifyApi {
  status(): Promise<SpotifyStatus>;
  configure(config: SpotifyConfig): Promise<SpotifyStatus>;
  /** Opens the native file dialog and returns the chosen path. */
  pickSoloist(): Promise<string>;
  setupSoloistAPIKey(key: string): Promise<void>;
  retrySoloist(): Promise<void>;
  /** Opens the system browser. */
  login(): Promise<void>;
  logout(): Promise<void>;
  search(text: string, limit: number): Promise<SearchResults>;
  savedAlbums(offset: number, limit: number): Promise<AlbumPage>;
  savedTracks(offset: number, limit: number): Promise<TrackPage>;
  playlists(offset: number, limit: number): Promise<PlaylistPage>;
  playlist(id: string, offset: number, limit: number): Promise<Playlist>;
  album(id: string): Promise<Album>;
  artist(id: string): Promise<Artist>;
}

/** OutputService. Event: `output:changed`. */
export interface OutputApi {
  devices(): Promise<OutputDevice[]>;
  setDevice(id: string): Promise<void>;
  setBluetoothCodec(deviceId: string, codecId: string): Promise<void>;
  setLdacQuality(deviceId: string, quality: string): Promise<void>;
}

/** SettingsService. Event: `settings:changed`. */
export interface SettingsApi {
  get(): Promise<Settings>;
  update(settings: Settings): Promise<Settings>;
}

/** AppService. The window calls are used on Windows and Linux only. */
export interface AppApi {
  info(): Promise<AppInfo>;
  openURL(url: string): Promise<void>;
  windowMinimise(): Promise<void>;
  windowToggleMaximise(): Promise<void>;
  windowClose(): Promise<void>;
}

export interface EventsApi {
  /** Subscribes to a backend event. Returns the function that unsubscribes. */
  on<K extends EventName>(name: K, handler: (payload: AppEvents[K]) => void): () => void;
}

export interface Api {
  player: PlayerApi;
  library: LibraryApi;
  spotify: SpotifyApi;
  output: OutputApi;
  settings: SettingsApi;
  app: AppApi;
  events: EventsApi;
}

/** True when the page runs inside a Wails webview (WebView2, WKWebView or WebKitGTK). */
export function isWails(): boolean {
  const w = globalThis as unknown as {
    chrome?: { webview?: { postMessage?: unknown } };
    webkit?: { messageHandlers?: { external?: { postMessage?: unknown } } };
  };
  return Boolean(w.chrome?.webview?.postMessage || w.webkit?.messageHandlers?.external?.postMessage);
}

// The implementation is loaded on first use, so the app never ships the mock's
// generator to the Go-backed path and the browser preview never loads the Wails runtime.
let loading: Promise<Api> | undefined;
function implementation(): Promise<Api> {
  loading ??= isWails()
    ? import('./wails').then((m) => m.createWailsApi())
    : import('./mock').then((m) => m.createMockApi());
  return loading;
}

type Service = Exclude<keyof Api, 'events'>;

/** A service whose every method waits for the implementation, then forwards the call. */
function lazy<K extends Service>(service: K): Api[K] {
  return new Proxy({} as Api[K], {
    get(_target, method: string) {
      return async (...args: unknown[]) => {
        const target = (await implementation())[service] as unknown as Record<
          string,
          (...a: unknown[]) => Promise<unknown>
        >;
        return target[method](...args);
      };
    },
  });
}

export const api: Api = {
  player: lazy('player'),
  library: lazy('library'),
  spotify: lazy('spotify'),
  output: lazy('output'),
  settings: lazy('settings'),
  app: lazy('app'),
  events: {
    on(name, handler) {
      let off: (() => void) | undefined;
      let cancelled = false;
      void implementation().then((impl) => {
        if (!cancelled) off = impl.events.on(name, handler);
      });
      return () => {
        cancelled = true;
        off?.();
      };
    },
  },
};
