// Call by Go name so frontend builds can run before bindings are generated.
import { Call, Events } from '@wailsio/runtime';
import type { Api } from './index';
import type { AppEvents, EventName } from './types';

const app = 'github.com/azvyae/swara/internal/app';
const shell = 'main.AppService';
const sliceFields = new Set([
  'albums', 'artists', 'available', 'items', 'playlists', 'previous',
  'reasons', 'sampleRates', 'tracks', 'upcoming',
]);

// Go encodes nil slices as null. Keep nullable pointers intact.
function normalize(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(normalize);
  if (value === null || typeof value !== 'object') return value;
  return Object.fromEntries(Object.entries(value).map(([key, item]) => [
    key, item === null && sliceFields.has(key) ? [] : normalize(item),
  ]));
}

async function invoke<T>(method: string, args: unknown[], list = false): Promise<T> {
  const result: unknown = await Call.ByName(method, ...args);
  return normalize(list && result === null ? [] : result) as T;
}

export function createWailsApi(): Api {
  return {
    player: {
      state: (...args) => invoke(`${app}.PlayerService.State`, args),
      queue: (...args) => invoke(`${app}.PlayerService.Queue`, args),
      play: (...args) => invoke(`${app}.PlayerService.Play`, args),
      pause: (...args) => invoke(`${app}.PlayerService.Pause`, args),
      resume: (...args) => invoke(`${app}.PlayerService.Resume`, args),
      togglePlay: (...args) => invoke(`${app}.PlayerService.TogglePlay`, args),
      next: (...args) => invoke(`${app}.PlayerService.Next`, args),
      previous: (...args) => invoke(`${app}.PlayerService.Previous`, args),
      seek: (...args) => invoke(`${app}.PlayerService.SeekTo`, args),
      setVolume: (...args) => invoke(`${app}.PlayerService.SetVolume`, args),
      setMuted: (...args) => invoke(`${app}.PlayerService.SetMuted`, args),
      setShuffle: (...args) => invoke(`${app}.PlayerService.SetShuffle`, args),
      setRepeat: (...args) => invoke(`${app}.PlayerService.SetRepeat`, args),
      enqueueNext: (...args) => invoke(`${app}.PlayerService.EnqueueNext`, args),
      enqueueLast: (...args) => invoke(`${app}.PlayerService.EnqueueLast`, args),
      removeFromQueue: (...args) => invoke(`${app}.PlayerService.RemoveFromQueue`, args),
      moveInQueue: (...args) => invoke(`${app}.PlayerService.MoveInQueue`, args),
      clearQueue: (...args) => invoke(`${app}.PlayerService.ClearQueue`, args),
    },
    library: {
      folders: (...args) => invoke(`${app}.LibraryService.Folders`, args, true),
      addFolder: (...args) => invoke(`${app}.LibraryService.AddFolder`, args),
      removeFolder: (...args) => invoke(`${app}.LibraryService.RemoveFolder`, args),
      rescan: (...args) => invoke(`${app}.LibraryService.Rescan`, args),
      scanStatus: (...args) => invoke(`${app}.LibraryService.ScanStatus`, args),
      stats: (...args) => invoke(`${app}.LibraryService.Stats`, args),
      albums: (...args) => invoke(`${app}.LibraryService.Albums`, args),
      album: (...args) => invoke(`${app}.LibraryService.Album`, args),
      artists: (...args) => invoke(`${app}.LibraryService.Artists`, args),
      artist: (...args) => invoke(`${app}.LibraryService.Artist`, args),
      tracks: (...args) => invoke(`${app}.LibraryService.Tracks`, args),
      recentlyAdded: (...args) => invoke(`${app}.LibraryService.RecentlyAdded`, args, true),
      search: (...args) => invoke(`${app}.LibraryService.Search`, args),
      playlists: (...args) => invoke(`${app}.LibraryService.Playlists`, args, true),
      playlist: (...args) => invoke(`${app}.LibraryService.Playlist`, args),
      createPlaylist: (...args) => invoke(`${app}.LibraryService.CreatePlaylist`, args),
      renamePlaylist: (...args) => invoke(`${app}.LibraryService.RenamePlaylist`, args),
      deletePlaylist: (...args) => invoke(`${app}.LibraryService.DeletePlaylist`, args),
      addToPlaylist: (...args) => invoke(`${app}.LibraryService.AddToPlaylist`, args),
      removeFromPlaylist: (...args) => invoke(`${app}.LibraryService.RemoveFromPlaylist`, args),
      movePlaylistTrack: (...args) => invoke(`${app}.LibraryService.MovePlaylistTrack`, args),
    },
    spotify: {
      status: (...args) => invoke(`${app}.SpotifyService.Status`, args),
      configure: (...args) => invoke(`${app}.SpotifyService.Configure`, args),
      pickSoloist: (...args) => invoke(`${app}.SpotifyService.PickSoloist`, args),
      setupSoloistAPIKey: (...args) => invoke(`${app}.SpotifyService.SetupSoloistAPIKey`, args),
      retrySoloist: (...args) => invoke(`${app}.SpotifyService.RetrySoloist`, args),
      login: (...args) => invoke(`${app}.SpotifyService.Login`, args),
      logout: (...args) => invoke(`${app}.SpotifyService.Logout`, args),
      search: (...args) => invoke(`${app}.SpotifyService.Search`, args),
      savedAlbums: (...args) => invoke(`${app}.SpotifyService.SavedAlbums`, args),
      savedTracks: (...args) => invoke(`${app}.SpotifyService.SavedTracks`, args),
      playlists: (...args) => invoke(`${app}.SpotifyService.Playlists`, args),
      playlist: (...args) => invoke(`${app}.SpotifyService.Playlist`, args),
      album: (...args) => invoke(`${app}.SpotifyService.Album`, args),
      artist: (...args) => invoke(`${app}.SpotifyService.Artist`, args),
    },
    output: {
      devices: (...args) => invoke(`${app}.OutputService.Devices`, args, true),
      setDevice: (...args) => invoke(`${app}.OutputService.SetDevice`, args),
      setBluetoothCodec: (...args) => invoke(`${app}.OutputService.SetBluetoothCodec`, args),
      setLdacQuality: (...args) => invoke(`${app}.OutputService.SetLdacQuality`, args),
    },
    settings: {
      get: (...args) => invoke(`${app}.SettingsBindings.Get`, args),
      update: (...args) => invoke(`${app}.SettingsBindings.Update`, args),
    },
    app: {
      info: (...args) => invoke(`${shell}.Info`, args),
      openURL: (...args) => invoke(`${shell}.OpenURL`, args),
      windowMinimise: (...args) => invoke(`${shell}.WindowMinimise`, args),
      windowToggleMaximise: (...args) => invoke(`${shell}.WindowToggleMaximise`, args),
      windowClose: (...args) => invoke(`${shell}.WindowClose`, args),
    },
    events: {
      on<K extends EventName>(name: K, handler: (payload: AppEvents[K]) => void) {
        return Events.On(name, ({ data }: { data: unknown }) => {
          handler(normalize(name === 'output:changed' && data === null ? [] : data) as AppEvents[K]);
        });
      },
    },
  };
}
