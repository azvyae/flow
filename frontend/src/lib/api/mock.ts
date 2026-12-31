// The mock backend: every service of the real one, in memory. It is used whenever the
// page is not inside Wails, so the interface can be built, tested and screenshotted in a
// browser. Playback is simulated with the clock: no sound, one timer for the end of the
// current track, no polling.
//
// Query parameters (all optional) choose the starting state:
//   os=darwin|windows|linux     the platform to imitate
//   state=empty|scanning|error  no library yet / first scan in progress / a playback error
//   play=1                      start playing instead of paused
//   device=usb|builtin|bt|hdmi  the output device in use
//   exclusive=0                 start with exclusive mode off
//   latency=<ms>                delay every library call, to see the loading states
import type {
  Album,
  AppEvents,
  AppInfo,
  Artist,
  EventName,
  Folder,
  LibraryStats,
  ListQuery,
  OutputDevice,
  PlaybackState,
  Playlist,
  PlayRequest,
  Queue,
  QueueItem,
  ScanStatus,
  SearchResults,
  Settings,
  SignalPath,
  SpotifyStatus,
  Track,
} from './types';
import type { Api } from './index';
import { byText, library, MOCK_NOW, sortKey, TRACK_TOTAL } from './mock-library';

export interface MockOptions {
  /** query string to read the starting state from; defaults to the page's */
  search?: string;
  /** Unix ms clock; tests pass a fake */
  now?: () => number;
  setTimer?: (callback: () => void, ms: number) => number;
  clearTimer?: (handle: number) => void;
}

/** Upcoming tracks sent to the interface. The real contract has no paging for the queue yet. */
const QUEUE_WINDOW = 500;

const emptyFormat = { sampleRate: 0, bitDepth: 0, channels: 0, exclusive: false };

function guessOs(): string {
  const ua = globalThis.navigator?.userAgent ?? '';
  if (/Mac/i.test(ua)) return 'darwin';
  if (/Win/i.test(ua)) return 'windows';
  return 'linux';
}

function devicesFor(os: string): OutputDevice[] {
  const canSwitch = os === 'linux';
  return [
    {
      id: 'usb:aria-dac-2',
      name: 'Aria DAC 2',
      kind: 'usb',
      isDefault: true,
      sampleRates: [44100, 48000, 88200, 96000, 176400, 192000, 352800, 384000],
      maxBitDepth: 32,
      bluetooth: null,
    },
    {
      id: 'builtin:speakers',
      name: os === 'darwin' ? 'MacBook Speakers' : 'Built-in Speakers',
      kind: 'builtin',
      isDefault: false,
      sampleRates: [44100, 48000],
      maxBitDepth: 24,
      bluetooth: null,
    },
    {
      id: 'bt:lumen-5',
      name: 'Lumen 5 Headphones',
      kind: 'bluetooth',
      isDefault: false,
      sampleRates: [44100, 48000, 96000],
      maxBitDepth: 24,
      bluetooth: {
        codec: canSwitch ? 'ldac' : 'aac',
        codecLabel: canSwitch ? 'LDAC' : 'AAC',
        available: canSwitch
          ? [
              { id: 'sbc', label: 'SBC', bitrateKbps: 328 },
              { id: 'aac', label: 'AAC', bitrateKbps: 256 },
              { id: 'aptx_hd', label: 'aptX HD', bitrateKbps: 576 },
              { id: 'ldac', label: 'LDAC', bitrateKbps: 990 },
            ]
          : [],
        canSwitch,
        ldacQuality: canSwitch ? 'hq' : '',
        canSetLdacQuality: canSwitch,
      },
    },
    {
      id: 'hdmi:display',
      name: 'Studio Display',
      kind: 'hdmi',
      isDefault: false,
      sampleRates: [48000],
      maxBitDepth: 16,
      bluetooth: null,
    },
  ];
}

function foldersFor(os: string): string[] {
  if (os === 'darwin') return ['/Users/listener/Music', '/Volumes/Archive/Lossless'];
  if (os === 'windows') return ['C:\\Users\\listener\\Music', 'D:\\Lossless'];
  return ['/home/listener/Music', '/mnt/archive/Lossless'];
}

export function createMockApi(options: MockOptions = {}): Api {
  const params = new URLSearchParams(options.search ?? globalThis.location?.search ?? '');
  const now = options.now ?? (() => Date.now());
  const setTimer = options.setTimer ?? ((cb, ms) => setTimeout(cb, ms) as unknown as number);
  const clearTimer = options.clearTimer ?? ((h) => clearTimeout(h));
  const os = params.get('os') ?? guessOs();
  const startState = params.get('state') ?? '';
  const latency = Number(params.get('latency') ?? 0);
  const sep = os === 'windows' ? '\\' : '/';

  // ------------------------------------------------------------------ events
  const handlers = new Map<string, Set<(payload: never) => void>>();
  function emit<K extends EventName>(name: K, payload: AppEvents[K]) {
    handlers.get(name)?.forEach((h) => (h as (p: AppEvents[K]) => void)(structuredClone(payload)));
  }

  /** Results are copies, as they are after crossing the real bridge. */
  function reply<T>(value: T): Promise<T> {
    const copy = value === undefined ? value : structuredClone(value);
    return latency > 0 ? new Promise((resolve) => setTimer(() => resolve(copy), latency)) : Promise.resolve(copy);
  }
  const fail = (message: string) => Promise.reject(new Error(message));

  // ----------------------------------------------------------------- library
  let populated = startState !== 'empty' && startState !== 'scanning';
  const lib = library;
  const trackIndex = (id: string) => Number(id.split(':')[2]) - 1;
  const trackById = (id: string): Track | undefined => (populated ? lib().tracks[trackIndex(id)] : undefined);

  let folders: Folder[] =
    startState === 'empty'
      ? []
      : foldersFor(os).map((path, i) => ({
          path,
          trackCount: populated ? (i === 0 ? 13_480 : TRACK_TOTAL - 13_480) : 0,
          lastScanAt: populated ? MOCK_NOW - (i + 1) * 3_600_000 : 0,
          missing: false,
        }));
  if (startState === 'scanning') folders = folders.slice(0, 1);

  let scan: ScanStatus = { running: false, done: 0, total: 0, current: '', added: 0, updated: 0, removed: 0, errors: 0 };
  if (startState === 'scanning') {
    // A frozen moment of a first scan, for a stable picture of that state.
    const t = lib().tracks[3119];
    scan = {
      running: true,
      done: 3120,
      total: 8532,
      current: [folders[0].path, t.albumArtist, t.album.title, `${String(t.trackNumber).padStart(2, '0')} ${t.title}.flac`].join(sep),
      added: 3120,
      updated: 0,
      removed: 0,
      errors: 2,
    };
  }

  function stats(): LibraryStats {
    if (!populated) return { tracks: 0, albums: 0, artists: 0, durationMs: 0, sizeBytes: 0, losslessTracks: 0 };
    const l = lib();
    let durationMs = 0;
    let sizeBytes = 0;
    let losslessTracks = 0;
    for (const t of l.tracks) {
      durationMs += t.durationMs;
      sizeBytes += ((t.format?.bitrateKbps ?? 0) * 125 * t.durationMs) / 1000;
      if (t.format?.lossless) losslessTracks++;
    }
    return { tracks: l.tracks.length, albums: l.albums.length, artists: l.artists.length, durationMs, sizeBytes, losslessTracks };
  }

  /** A scan that takes four seconds and reports ten times a second while it runs. */
  function runScan(total: number, done: () => void) {
    if (scan.running) return;
    const steps = 40;
    let step = 0;
    const l = lib();
    scan = { running: true, done: 0, total, current: '', added: 0, updated: 0, removed: 0, errors: 0 };
    emit('library:scan', scan);
    const tick = () => {
      step++;
      const count = Math.round((total * step) / steps);
      const t = l.tracks[Math.min(l.tracks.length - 1, count)];
      scan = {
        ...scan,
        done: count,
        added: populated ? 0 : count,
        current: [folders[0]?.path ?? '', t.albumArtist, t.album.title, `${String(t.trackNumber).padStart(2, '0')} ${t.title}.flac`].join(sep),
      };
      if (step < steps) {
        emit('library:scan', scan);
        setTimer(tick, 100);
        return;
      }
      scan = { ...scan, running: false, current: '' };
      done();
      emit('library:scan', scan);
      emit('library:changed', stats());
    };
    setTimer(tick, 100);
  }

  const sorted = new Map<string, Int32Array>();
  function order(sort: string, desc: boolean): Int32Array {
    const key = `${sort}:${desc}`;
    let indexes = sorted.get(key);
    if (indexes) return indexes;
    const { tracks } = lib();
    indexes = Int32Array.from(tracks.keys());
    const text = (pick: (t: Track) => string) => {
      const keys = tracks.map((t) => sortKey(pick(t)));
      return (a: number, b: number) => byText(keys[a], keys[b]) || a - b;
    };
    const compare =
      sort === 'artist'
        ? text((t) => t.albumArtist)
        : sort === 'album'
          ? text((t) => t.album.title)
          : sort === 'duration'
            ? (a: number, b: number) => tracks[a].durationMs - tracks[b].durationMs || a - b
            : sort === 'year'
              ? (a: number, b: number) => tracks[a].year - tracks[b].year || a - b
              : sort === 'added'
                ? (a: number, b: number) => tracks[a].addedAt - tracks[b].addedAt || a - b
                : sort === 'format'
                  ? text((t) => `${t.format?.lossless ? 'a' : 'b'}${String(1e7 - (t.format?.sampleRate ?? 0)).padStart(8, '0')}${t.format?.codec}`)
                  : text((t) => t.title);
    indexes.sort(compare);
    if (desc) indexes.reverse();
    sorted.set(key, indexes);
    return indexes;
  }

  function page<T>(all: readonly T[], q: ListQuery) {
    const offset = Math.max(0, q.offset || 0);
    const limit = q.limit > 0 ? q.limit : 200;
    return { items: all.slice(offset, offset + limit), total: all.length, offset };
  }

  const albumWithTracks = (index: number): Album => {
    const l = lib();
    return { ...l.albums[index], tracks: l.albumTracks[index].map((i) => l.tracks[i]) };
  };

  function sortedAlbums(q: ListQuery): Album[] {
    const l = lib();
    let list = l.albums;
    const needle = q.filter.trim().toLowerCase();
    if (needle) list = list.filter((a) => `${a.title} ${a.artists[0].name}`.toLowerCase().includes(needle));
    if (q.losslessOnly) list = list.filter((a) => a.format?.lossless);
    const key = (a: Album) =>
      q.sort === 'title' || q.sort === 'album' ? sortKey(a.title) : `${sortKey(a.artists[0].name)}\u0000${String(a.year)}`;
    const copy = list.slice();
    if (q.sort === 'year') copy.sort((a, b) => a.year - b.year || byText(sortKey(a.title), sortKey(b.title)));
    else if (q.sort === 'added') copy.sort((a, b) => a.addedAt - b.addedAt);
    else copy.sort((a, b) => byText(key(a), key(b)));
    if (q.desc) copy.reverse();
    return copy;
  }

  // --------------------------------------------------------------- playlists
  interface StoredPlaylist {
    id: string;
    name: string;
    trackIds: string[];
  }
  let nextPlaylist = 1;
  const playlists: StoredPlaylist[] = [];
  function seedPlaylists() {
    const l = lib();
    const take = (start: number, step: number, count: number) =>
      Array.from({ length: count }, (_, i) => l.tracks[(start + i * step) % l.tracks.length].id);
    playlists.push(
      { id: `local:playlist:${nextPlaylist++}`, name: 'Late drive', trackIds: take(311, 977, 24) },
      { id: `local:playlist:${nextPlaylist++}`, name: 'Sunday pressings', trackIds: take(42, 1543, 38) },
      { id: `local:playlist:${nextPlaylist++}`, name: 'Focus, no words', trackIds: take(7001, 211, 61) },
      { id: `local:playlist:${nextPlaylist++}`, name: 'For the long flight', trackIds: take(15_020, 89, 112) },
    );
  }
  if (populated) seedPlaylists();

  function playlistView(p: StoredPlaylist, withTracks: boolean): Playlist {
    const tracks = p.trackIds.map(trackById).filter((t): t is Track => Boolean(t));
    return {
      id: p.id,
      source: 'local',
      name: p.name,
      description: '',
      owner: '',
      trackCount: tracks.length,
      durationMs: tracks.reduce((sum, t) => sum + t.durationMs, 0),
      artworkUrl: tracks[0]?.artworkUrl ?? '',
      externalUrl: '',
      editable: true,
      tracks: withTracks ? tracks : [],
    };
  }
  const findPlaylist = (id: string) => playlists.find((p) => p.id === id);

  // ---------------------------------------------------------------- settings
  let settings: Settings = {
    appearance: 'auto',
    outputDeviceId: '',
    exclusive: params.get('exclusive') !== '0',
    normalization: false,
    resumeOnStart: true,
  };

  // ------------------------------------------------------------------ output
  const devices = devicesFor(os);
  const wanted = { usb: 'usb:aria-dac-2', builtin: 'builtin:speakers', bt: 'bt:lumen-5', hdmi: 'hdmi:display' }[
    params.get('device') ?? ''
  ];
  if (wanted) settings.outputDeviceId = wanted;
  const currentDevice = (): OutputDevice =>
    devices.find((d) => d.id === settings.outputDeviceId) ?? devices.find((d) => d.isDefault) ?? devices[0];

  // ------------------------------------------------------------------ player
  let uid = 0;
  /** The whole play order as track indexes; `cursor` points at the current one. */
  let order_: number[] = [];
  let uids: string[] = [];
  let cursor = -1;
  let endTimer = 0;

  const player: PlaybackState = {
    source: '',
    status: 'stopped',
    track: null,
    positionMs: 0,
    positionAt: now(),
    durationMs: 0,
    volume: 1,
    muted: false,
    shuffle: false,
    repeat: 'off',
    canNext: false,
    canPrevious: false,
    canSeek: false,
    signalPath: signalPath(null),
    error: '',
  };

  function signalPath(track: Track | null): SignalPath {
    const device = currentDevice();
    const source = track?.format ?? null;
    if (!track || !source) {
      return { source: null, output: emptyFormat, bitPerfect: false, reasons: [], device, quality: '' };
    }
    const bluetooth = device.kind === 'bluetooth';
    const exclusive = settings.exclusive && !bluetooth;
    const rates = device.sampleRates;
    const sampleRate =
      rates.length === 0 || rates.includes(source.sampleRate)
        ? source.sampleRate
        : (rates.filter((r) => r <= source.sampleRate).pop() ?? rates[0]);
    const depth = source.bitDepth || 16;
    const bitDepth = device.maxBitDepth ? Math.min(depth, device.maxBitDepth) : depth;
    const reasons: string[] = [];
    if (sampleRate !== source.sampleRate || bitDepth !== depth) reasons.push('resampled');
    if (player.volume < 1) reasons.push('volume');
    if (!exclusive && !bluetooth) reasons.push('shared');
    if (bluetooth) reasons.push('bluetooth');
    if (!source.lossless) reasons.push('lossy_source');
    return {
      source,
      output: { sampleRate, bitDepth, channels: source.channels, exclusive },
      bitPerfect: reasons.length === 0,
      reasons,
      device,
      quality: !source.lossless ? 'lossy' : source.bitDepth > 16 || source.sampleRate > 48000 ? 'hires' : 'lossless',
    };
  }

  /** Brings the position up to the present before anything changes. */
  function settle() {
    const at = now();
    if (player.status === 'playing') {
      player.positionMs = Math.min(player.durationMs, player.positionMs + (at - player.positionAt));
    }
    player.positionAt = at;
  }

  function scheduleEnd() {
    clearTimer(endTimer);
    endTimer = 0;
    if (player.status !== 'playing') return;
    endTimer = setTimer(onTrackEnd, Math.max(0, player.durationMs - player.positionMs));
  }

  function onTrackEnd() {
    endTimer = 0;
    if (player.repeat === 'one') return load(cursor, true);
    if (cursor < order_.length - 1) return load(cursor + 1, true);
    if (player.repeat === 'all' && order_.length) return load(0, true);
    load(order_.length ? 0 : -1, false);
    player.status = order_.length ? 'paused' : 'stopped';
    publish();
  }

  function queue(): Queue {
    const { tracks } = lib();
    const item = (i: number): QueueItem => ({ uid: uids[i], track: tracks[order_[i]] });
    const upcomingEnd = Math.min(order_.length, cursor + 1 + QUEUE_WINDOW);
    const previousStart = Math.max(0, cursor - 50);
    return {
      source: cursor >= 0 ? 'local' : '',
      previous: cursor > 0 ? Array.from({ length: cursor - previousStart }, (_, i) => item(previousStart + i)) : [],
      current: cursor >= 0 ? item(cursor) : null,
      upcoming: cursor >= 0 ? Array.from({ length: upcomingEnd - cursor - 1 }, (_, i) => item(cursor + 1 + i)) : [],
      editable: true,
    };
  }

  function publish(withQueue = true) {
    player.track = cursor >= 0 ? lib().tracks[order_[cursor]] : null;
    player.source = player.track ? 'local' : '';
    player.durationMs = player.track?.durationMs ?? 0;
    player.canSeek = Boolean(player.track);
    player.canPrevious = Boolean(player.track);
    player.canNext = cursor >= 0 && (cursor < order_.length - 1 || player.repeat === 'all');
    player.signalPath = signalPath(player.track);
    scheduleEnd();
    emit('player:state', player);
    if (withQueue) emit('player:queue', queue());
  }

  /** Makes `index` of the play order current, from the start of the track. */
  function load(index: number, play: boolean) {
    cursor = index;
    player.positionMs = 0;
    player.positionAt = now();
    player.error = '';
    if (index < 0) {
      order_ = [];
      uids = [];
      player.status = 'stopped';
    } else {
      player.status = play ? 'playing' : 'paused';
    }
    publish();
  }

  function setOrder(indexes: number[], start: number, play: boolean) {
    order_ = indexes;
    uids = indexes.map(() => `q${++uid}`);
    load(indexes.length ? Math.max(0, Math.min(indexes.length - 1, start)) : -1, play);
  }

  /** A fixed shuffle: the same context always shuffles the same way, so pictures are stable. */
  function shuffled(indexes: number[], keepFirst: number): number[] {
    const rest = indexes.filter((_, i) => i !== keepFirst);
    let seed = 0x9e3779b9 ^ indexes.length;
    for (let i = rest.length - 1; i > 0; i--) {
      seed = (Math.imul(seed, 1664525) + 1013904223) >>> 0;
      const j = seed % (i + 1);
      [rest[i], rest[j]] = [rest[j], rest[i]];
    }
    return keepFirst >= 0 ? [indexes[keepFirst], ...rest] : rest;
  }

  function contextTracks(contextId: string): number[] | null {
    const l = lib();
    const [, kind, n] = contextId.split(':');
    if (kind === 'songs') return Array.from(order(n || 'title', contextId.endsWith(':desc')));
    if (kind === 'album') return l.albumTracks[Number(n) - 1] ?? null;
    if (kind === 'artist') return l.artistAlbums[Number(n) - 1]?.flatMap((a) => l.albumTracks[a]) ?? null;
    if (kind === 'playlist') return findPlaylist(contextId)?.trackIds.map(trackIndex) ?? null;
    return null;
  }

  // The app opens the way "resume on start" leaves it: a hi-res track loaded, paused part-way.
  if (populated) {
    const l = lib();
    const albumAt = l.albums.findIndex((a) => a.format?.sampleRate === 96000 && a.trackCount >= 9);
    order_ = l.albumTracks[albumAt].slice();
    uids = order_.map(() => `q${++uid}`);
    cursor = 2;
    player.status = params.get('play') === '1' ? 'playing' : 'paused';
    player.positionMs = 84_000;
    player.positionAt = now();
    if (startState === 'error') {
      player.status = 'paused';
      player.error = `Could not open "${currentDevice().name}": the device is in use by another app.`;
    }
    player.track = l.tracks[order_[cursor]];
    player.source = 'local';
    player.durationMs = player.track.durationMs;
    player.canSeek = player.canPrevious = player.canNext = true;
    player.signalPath = signalPath(player.track);
    scheduleEnd();
  }

  const spotifyStatus: SpotifyStatus = {
    configured: false,
    clientId: '',
    soloistPath: '',
    soloistFound: false,
    soloistVersion: '',
    soloistExpiresAt: 0,
    soloistRunning: false,
    loggedIn: false,
    user: null,
    deviceName: 'Swara',
    deviceLoggedIn: false,
    deviceActive: false,
    error: '',
  };
  const noSpotify = () => fail('Spotify is not connected.');
  const emptyResults: SearchResults = { tracks: [], albums: [], artists: [], playlists: [] };

  const info: AppInfo = { name: 'Swara', version: '0.1.0', commit: 'mock', os, arch: 'amd64' };

  return {
    player: {
      state: () => {
        settle();
        return reply(player);
      },
      queue: () => reply(queue()),
      play(request: PlayRequest) {
        if (!populated) return fail('The library is empty.');
        let indexes: number[] | null;
        let start = Math.max(0, request.startIndex || 0);
        if (request.trackIds?.length) {
          indexes = request.trackIds.map(trackIndex).filter((i) => i >= 0 && i < TRACK_TOTAL);
        } else {
          indexes = contextTracks(request.contextId);
          if (!indexes) return fail(`Nothing to play for "${request.contextId}".`);
          indexes = indexes.slice();
          if (request.trackId) {
            const at = indexes.indexOf(trackIndex(request.trackId));
            if (at >= 0) start = at;
          }
        }
        if (indexes.length === 0) return fail('There are no tracks to play.');
        if (request.shuffle !== null && request.shuffle !== undefined) player.shuffle = request.shuffle;
        if (player.shuffle) {
          const pinned = request.trackId || request.trackIds?.length ? start : -1;
          indexes = shuffled(indexes, pinned);
          start = 0;
        }
        setOrder(indexes, start, true);
        return reply(undefined);
      },
      pause() {
        if (player.status === 'playing') {
          settle();
          player.status = 'paused';
          publish(false);
        }
        return reply(undefined);
      },
      resume() {
        if (player.track && player.status !== 'playing') {
          settle();
          player.status = 'playing';
          player.error = '';
          publish(false);
        }
        return reply(undefined);
      },
      togglePlay() {
        return player.status === 'playing' ? this.pause() : this.resume();
      },
      next() {
        if (cursor < 0) return reply(undefined);
        const playing = player.status === 'playing';
        if (cursor < order_.length - 1) load(cursor + 1, playing);
        else if (player.repeat === 'all') load(0, playing);
        return reply(undefined);
      },
      previous() {
        if (cursor < 0) return reply(undefined);
        settle();
        const playing = player.status === 'playing';
        // As every player does: back to the start first, to the previous track when already there.
        if (player.positionMs > 3000 || cursor === 0) load(cursor, playing);
        else load(cursor - 1, playing);
        return reply(undefined);
      },
      seek(positionMs: number) {
        if (!player.track) return reply(undefined);
        player.positionMs = Math.max(0, Math.min(player.durationMs, positionMs));
        player.positionAt = now();
        publish(false);
        return reply(undefined);
      },
      setVolume(volume: number) {
        settle();
        player.volume = Math.max(0, Math.min(1, volume));
        if (player.volume > 0) player.muted = false;
        publish(false);
        return reply(undefined);
      },
      setMuted(muted: boolean) {
        settle();
        player.muted = muted;
        publish(false);
        return reply(undefined);
      },
      setShuffle(shuffle: boolean) {
        settle();
        player.shuffle = shuffle;
        if (cursor >= 0) {
          const rest = order_.slice(cursor + 1);
          const restUids = uids.slice(cursor + 1);
          const pairs = rest.map((index, i) => ({ index, uid: restUids[i] }));
          if (shuffle) {
            const mixed = shuffled(pairs.map((_, i) => i), -1);
            order_ = [...order_.slice(0, cursor + 1), ...mixed.map((i) => pairs[i].index)];
            uids = [...uids.slice(0, cursor + 1), ...mixed.map((i) => pairs[i].uid)];
          } else {
            pairs.sort((a, b) => a.index - b.index);
            order_ = [...order_.slice(0, cursor + 1), ...pairs.map((p) => p.index)];
            uids = [...uids.slice(0, cursor + 1), ...pairs.map((p) => p.uid)];
          }
        }
        publish();
        return reply(undefined);
      },
      setRepeat(mode) {
        settle();
        player.repeat = mode;
        publish(false);
        return reply(undefined);
      },
      enqueueNext(trackIds: string[]) {
        const indexes = trackIds.map(trackIndex).filter((i) => i >= 0 && i < TRACK_TOTAL);
        if (!populated || indexes.length === 0) return reply(undefined);
        if (cursor < 0) {
          setOrder(indexes, 0, false);
          return reply(undefined);
        }
        settle();
        order_.splice(cursor + 1, 0, ...indexes);
        uids.splice(cursor + 1, 0, ...indexes.map(() => `q${++uid}`));
        publish();
        return reply(undefined);
      },
      enqueueLast(trackIds: string[]) {
        const indexes = trackIds.map(trackIndex).filter((i) => i >= 0 && i < TRACK_TOTAL);
        if (!populated || indexes.length === 0) return reply(undefined);
        if (cursor < 0) {
          setOrder(indexes, 0, false);
          return reply(undefined);
        }
        settle();
        order_.push(...indexes);
        uids.push(...indexes.map(() => `q${++uid}`));
        publish();
        return reply(undefined);
      },
      removeFromQueue(id: string) {
        const at = uids.indexOf(id);
        if (at > cursor) {
          settle();
          order_.splice(at, 1);
          uids.splice(at, 1);
          publish();
        }
        return reply(undefined);
      },
      moveInQueue(id: string, toIndex: number) {
        // `toIndex` counts within the upcoming tracks.
        const at = uids.indexOf(id);
        if (at > cursor) {
          settle();
          const to = cursor + 1 + Math.max(0, Math.min(order_.length - cursor - 2, toIndex));
          const [index] = order_.splice(at, 1);
          const [moved] = uids.splice(at, 1);
          order_.splice(to, 0, index);
          uids.splice(to, 0, moved);
          publish();
        }
        return reply(undefined);
      },
      clearQueue() {
        if (cursor >= 0) {
          settle();
          order_ = order_.slice(0, cursor + 1);
          uids = uids.slice(0, cursor + 1);
          publish();
        }
        return reply(undefined);
      },
    },

    library: {
      folders: () => reply(folders),
      addFolder() {
        // Stands in for the native folder dialog.
        const taken = new Set(folders.map((f) => f.path));
        const path = foldersFor(os).find((p) => !taken.has(p)) ?? `${foldersFor(os)[0]}${sep}More ${folders.length}`;
        const folder: Folder = { path, trackCount: 0, lastScanAt: 0, missing: false };
        folders = [...folders, folder];
        runScan(populated ? 1240 : TRACK_TOTAL, () => {
          const first = !populated;
          populated = true;
          if (first && playlists.length === 0) seedPlaylists();
          folders = folders.map((f) =>
            f.path === path ? { ...f, trackCount: first ? TRACK_TOTAL : 1240, lastScanAt: now() } : f,
          );
        });
        return reply(folder);
      },
      removeFolder(path: string) {
        folders = folders.filter((f) => f.path !== path);
        emit('library:changed', stats());
        return reply(undefined);
      },
      rescan() {
        if (folders.length === 0) return reply(undefined);
        runScan(populated ? TRACK_TOTAL : 8532, () => {
          if (!populated) {
            populated = true;
            if (playlists.length === 0) seedPlaylists();
            folders = folders.map((f, i) => ({ ...f, trackCount: i === 0 ? TRACK_TOTAL : 0 }));
          }
          folders = folders.map((f) => ({ ...f, lastScanAt: now() }));
        });
        return reply(undefined);
      },
      scanStatus: () => reply(scan),
      stats: () => reply(stats()),
      albums: (q: ListQuery) => reply(populated ? page(sortedAlbums(q), q) : { items: [], total: 0, offset: 0 }),
      album(id: string) {
        const index = Number(id.split(':')[2]) - 1;
        return populated && lib().albums[index] ? reply(albumWithTracks(index)) : fail('This album is no longer in the library.');
      },
      artists(q: ListQuery) {
        if (!populated) return reply({ items: [], total: 0, offset: 0 });
        const needle = q.filter.trim().toLowerCase();
        let list: Artist[] = lib().artists;
        if (needle) list = list.filter((a) => a.name.toLowerCase().includes(needle));
        list = list.slice().sort((a, b) => byText(sortKey(a.name), sortKey(b.name)));
        if (q.desc) list.reverse();
        return reply(page(list, q));
      },
      artist(id: string) {
        const index = Number(id.split(':')[2]) - 1;
        const l = lib();
        if (!populated || !l.artists[index]) return fail('This artist is no longer in the library.');
        const albums = l.artistAlbums[index].map((a) => l.albums[a]).sort((a, b) => b.year - a.year);
        return reply({ ...l.artists[index], albums });
      },
      tracks(q: ListQuery) {
        if (!populated) return reply({ items: [], total: 0, offset: 0 });
        const l = lib();
        let indexes: ArrayLike<number> = order(q.sort || 'title', q.desc);
        const needle = q.filter.trim().toLowerCase();
        if (needle || q.losslessOnly) {
          indexes = Array.from(indexes).filter(
            (i) => (!needle || l.haystack[i].includes(needle)) && (!q.losslessOnly || l.tracks[i].format?.lossless),
          );
        }
        const offset = Math.max(0, q.offset || 0);
        const limit = q.limit > 0 ? q.limit : 200;
        const items: Track[] = [];
        for (let i = offset; i < Math.min(indexes.length, offset + limit); i++) items.push(l.tracks[indexes[i]]);
        return reply({ items, total: indexes.length, offset });
      },
      recentlyAdded(limit: number) {
        if (!populated) return reply([]);
        return reply(
          lib()
            .albums.slice()
            .sort((a, b) => b.addedAt - a.addedAt)
            .slice(0, limit || 60),
        );
      },
      search(text: string, limit: number) {
        const needle = text.trim().toLowerCase();
        if (!populated || !needle) return reply(emptyResults);
        const l = lib();
        const max = limit || 20;
        const tracks: Track[] = [];
        // Titles that start with the text first, then titles that contain it, then artist and album matches.
        const ranks: Track[][] = [[], [], []];
        for (let i = 0; i < l.tracks.length && ranks[0].length < max; i++) {
          if (!l.haystack[i].includes(needle)) continue;
          const title = l.tracks[i].title.toLowerCase();
          const rank = title.startsWith(needle) ? 0 : title.includes(needle) ? 1 : 2;
          if (ranks[rank].length < max) ranks[rank].push(l.tracks[i]);
        }
        for (const list of ranks) for (const t of list) if (tracks.length < max) tracks.push(t);
        return reply({
          tracks,
          albums: l.albums.filter((a) => a.title.toLowerCase().includes(needle)).slice(0, max),
          artists: l.artists.filter((a) => a.name.toLowerCase().includes(needle)).slice(0, max),
          playlists: playlists.filter((p) => p.name.toLowerCase().includes(needle)).map((p) => playlistView(p, false)).slice(0, max),
        });
      },
      playlists: () => reply(playlists.map((p) => playlistView(p, false))),
      playlist(id: string) {
        const p = findPlaylist(id);
        return p ? reply(playlistView(p, true)) : fail('This playlist no longer exists.');
      },
      createPlaylist(name: string) {
        const p: StoredPlaylist = { id: `local:playlist:${nextPlaylist++}`, name: name.trim() || 'New playlist', trackIds: [] };
        playlists.push(p);
        emit('library:changed', stats());
        return reply(playlistView(p, true));
      },
      renamePlaylist(id: string, name: string) {
        const p = findPlaylist(id);
        if (!p) return fail('This playlist no longer exists.');
        p.name = name.trim() || p.name;
        emit('library:changed', stats());
        return reply(undefined);
      },
      deletePlaylist(id: string) {
        const at = playlists.findIndex((p) => p.id === id);
        if (at >= 0) playlists.splice(at, 1);
        emit('library:changed', stats());
        return reply(undefined);
      },
      addToPlaylist(id: string, trackIds: string[]) {
        const p = findPlaylist(id);
        if (!p) return fail('This playlist no longer exists.');
        p.trackIds.push(...trackIds);
        emit('library:changed', stats());
        return reply(undefined);
      },
      removeFromPlaylist(id: string, positions: number[]) {
        const p = findPlaylist(id);
        if (!p) return fail('This playlist no longer exists.');
        const drop = new Set(positions);
        p.trackIds = p.trackIds.filter((_, i) => !drop.has(i));
        emit('library:changed', stats());
        return reply(undefined);
      },
      movePlaylistTrack(id: string, from: number, to: number) {
        const p = findPlaylist(id);
        if (!p) return fail('This playlist no longer exists.');
        if (from >= 0 && from < p.trackIds.length) {
          const [moved] = p.trackIds.splice(from, 1);
          p.trackIds.splice(Math.max(0, Math.min(p.trackIds.length, to)), 0, moved);
        }
        emit('library:changed', stats());
        return reply(undefined);
      },
    },

    spotify: {
      status: () => reply(spotifyStatus),
      configure: () => reply(spotifyStatus),
      pickSoloist: () => reply(''),
      setupSoloistAPIKey: noSpotify,
      retrySoloist: noSpotify,
      login: noSpotify,
      logout: () => reply(undefined),
      search: () => reply(emptyResults),
      savedAlbums: noSpotify,
      savedTracks: noSpotify,
      playlists: noSpotify,
      playlist: noSpotify,
      album: noSpotify,
      artist: noSpotify,
    },

    output: {
      devices: () => reply(devices),
      setDevice(id: string) {
        settle();
        settings = { ...settings, outputDeviceId: devices.some((d) => d.id === id) ? id : '' };
        emit('settings:changed', settings);
        emit('output:changed', devices);
        publish(false);
        return reply(undefined);
      },
      setBluetoothCodec(deviceId: string, codecId: string) {
        const bt = devices.find((d) => d.id === deviceId)?.bluetooth;
        const codec = bt?.available.find((c) => c.id === codecId);
        if (!bt || !bt.canSwitch || !codec) return fail('This system chooses the Bluetooth codec itself.');
        settle();
        bt.codec = codec.id;
        bt.codecLabel = codec.label;
        bt.ldacQuality = codec.id === 'ldac' ? bt.ldacQuality || 'auto' : '';
        bt.canSetLdacQuality = codec.id === 'ldac';
        emit('output:changed', devices);
        publish(false);
        return reply(undefined);
      },
      setLdacQuality(deviceId: string, quality: string) {
        const bt = devices.find((d) => d.id === deviceId)?.bluetooth;
        if (!bt || !bt.canSetLdacQuality) return fail('LDAC quality cannot be changed on this system.');
        settle();
        bt.ldacQuality = quality;
        emit('output:changed', devices);
        publish(false);
        return reply(undefined);
      },
    },

    settings: {
      get: () => reply(settings),
      update(next: Settings) {
        settle();
        settings = { ...next };
        emit('settings:changed', settings);
        publish(false);
        return reply(settings);
      },
    },

    app: {
      info: () => reply(info),
      openURL(url: string) {
        globalThis.open?.(url, '_blank', 'noopener');
        return reply(undefined);
      },
      // A browser tab has no window to manage.
      windowMinimise: () => reply(undefined),
      windowToggleMaximise: () => reply(undefined),
      windowClose: () => reply(undefined),
    },

    events: {
      on(name, handler) {
        let set = handlers.get(name);
        if (!set) handlers.set(name, (set = new Set()));
        set.add(handler as (payload: never) => void);
        return () => set.delete(handler as (payload: never) => void);
      },
    },
  };
}
