// The local library as the interface needs it: totals, folders, scan progress, playlists.
// Lists and detail pages fetch their own data (paged) and cache it per revision here, so
// going back to a page shows it at once and scroll restoration has something to land on.
import { api, type Folder, type LibraryStats, type Playlist, type ScanStatus } from '$lib/api';
import { ui } from './ui.svelte';

const noStats: LibraryStats = { tracks: 0, albums: 0, artists: 0, durationMs: 0, sizeBytes: 0, losslessTracks: 0 };
const noScan: ScanStatus = { running: false, done: 0, total: 0, current: '', added: 0, updated: 0, removed: 0, errors: 0 };

class LibraryStore {
  /** false until the first answers are in, so first-run does not flash on a full library */
  ready = $state(false);
  stats = $state.raw<LibraryStats>(noStats);
  folders = $state.raw<Folder[]>([]);
  scan = $state.raw<ScanStatus>(noScan);
  playlists = $state.raw<Playlist[]>([]);
  /** goes up whenever the library changed; views key their data on it */
  revision = $state(0);

  /** Nothing to show yet: no tracks indexed. */
  get empty() {
    return this.ready && this.stats.tracks === 0;
  }
  /** 0..1 */
  get scanProgress() {
    return this.scan.total > 0 ? Math.min(1, this.scan.done / this.scan.total) : 0;
  }

  async refresh() {
    const [stats, folders, playlists] = await Promise.all([api.library.stats(), api.library.folders(), api.library.playlists()]);
    this.stats = stats;
    this.folders = folders;
    this.playlists = playlists;
    cache.clear();
    this.revision++;
  }

  addFolder = async () => {
    try {
      // An empty path means the dialog was cancelled.
      const folder = await api.library.addFolder();
      if (folder.path) this.folders = await api.library.folders();
    } catch (error) {
      ui.report(error, this.addFolder);
    }
  };

  removeFolder = async (path: string) => {
    try {
      await api.library.removeFolder(path);
      this.folders = await api.library.folders();
    } catch (error) {
      ui.report(error, () => void this.removeFolder(path));
    }
  };

  rescan = async () => {
    try {
      await api.library.rescan();
    } catch (error) {
      ui.report(error, this.rescan);
    }
  };

  async createPlaylist(name: string, trackIds: string[] = []): Promise<Playlist | null> {
    try {
      const playlist = await api.library.createPlaylist(name);
      if (trackIds.length) await api.library.addToPlaylist(playlist.id, trackIds);
      this.playlists = await api.library.playlists();
      return playlist;
    } catch (error) {
      ui.report(error);
      return null;
    }
  }

  async addToPlaylist(id: string, trackIds: string[]) {
    try {
      await api.library.addToPlaylist(id, trackIds);
    } catch (error) {
      ui.report(error, () => void this.addToPlaylist(id, trackIds));
    }
  }

  async renamePlaylist(id: string, name: string) {
    try {
      await api.library.renamePlaylist(id, name);
    } catch (error) {
      ui.report(error);
    }
  }

  async deletePlaylist(id: string) {
    try {
      await api.library.deletePlaylist(id);
    } catch (error) {
      ui.report(error);
    }
  }
}

export const library = new LibraryStore();

// ---- A small cache for page data, emptied whenever the library changes. ----
const cache = new Map<string, unknown>();

/** The cached value for a key, if this page was loaded before. */
export function cached<T>(key: string): T | undefined {
  return cache.get(key) as T | undefined;
}

export function remember<T>(key: string, value: T): T {
  // Keep it bounded: views ask for few distinct keys, but searches are unbounded.
  if (cache.size > 200) cache.delete(cache.keys().next().value as string);
  cache.set(key, value);
  return value;
}

export async function loadLibrary(): Promise<void> {
  api.events.on('library:scan', (s) => (library.scan = s));
  api.events.on('library:changed', () => {
    library.refresh().catch((error) => ui.report(error));
  });
  const [scan] = await Promise.all([api.library.scanStatus(), library.refresh()]);
  library.scan = scan;
  library.ready = true;
}
