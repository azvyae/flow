import { describe, expect, it } from 'vitest';
import { createMockApi } from './mock';
import { library, TRACK_TOTAL } from './mock-library';
import type { ListQuery, PlaybackState, Queue } from './types';

const query = (over: Partial<ListQuery> = {}): ListQuery => ({
  offset: 0,
  limit: 0,
  sort: 'title',
  desc: false,
  filter: '',
  losslessOnly: false,
  ...over,
});

/** A mock on a clock the test moves by hand. */
function setup(search = '?os=linux') {
  let time = 1_700_000_000_000;
  let nextId = 1;
  const timers = new Map<number, { at: number; run: () => void }>();
  const api = createMockApi({
    search,
    now: () => time,
    setTimer(run, ms) {
      timers.set(nextId, { at: time + ms, run });
      return nextId++;
    },
    clearTimer: (id) => timers.delete(id),
  });
  return {
    api,
    timers,
    /** Moves the clock, firing the timers that come due, in order. */
    advance(ms: number) {
      const end = time + ms;
      for (;;) {
        const due = [...timers.entries()].filter(([, t]) => t.at <= end).sort((a, b) => a[1].at - b[1].at)[0];
        if (!due) break;
        timers.delete(due[0]);
        time = due[1].at;
        due[1].run();
      }
      time = end;
    },
  };
}

describe('mock library', () => {
  it('is the same 20,000 tracks every time', () => {
    const l = library();
    expect(l.tracks.length).toBe(TRACK_TOTAL);
    expect(l.albums.reduce((sum, a) => sum + a.trackCount, 0)).toBe(TRACK_TOTAL);
    expect(new Set(l.artists.map((a) => a.name)).size).toBe(l.artists.length);
    expect(l.tracks[0].id).toBe('local:track:1');
    expect(l.tracks[TRACK_TOTAL - 1].id).toBe(`local:track:${TRACK_TOTAL}`);
    expect(l.albums[0].artworkUrl.startsWith('data:image/svg+xml,')).toBe(true);
    // Never a real cover: artwork is generated, and nothing points at the network.
    expect(l.albums.some((a) => /^https?:/.test(a.artworkUrl))).toBe(false);
  });

  it('pages and sorts tracks', async () => {
    const { api } = setup();
    const first = await api.library.tracks(query());
    expect(first.total).toBe(TRACK_TOTAL);
    expect(first.items.length).toBe(200);
    const titles = first.items.map((t) => t.title.toLowerCase().replace(/^the /, ''));
    expect(titles).toEqual([...titles].sort());

    const later = await api.library.tracks(query({ offset: 19_900, limit: 200 }));
    expect(later.items.length).toBe(100);
    expect(later.offset).toBe(19_900);

    const longest = await api.library.tracks(query({ sort: 'duration', desc: true, limit: 3 }));
    expect(longest.items[0].durationMs).toBeGreaterThanOrEqual(longest.items[1].durationMs);

    const onlyLossless = await api.library.tracks(query({ losslessOnly: true, limit: 50 }));
    expect(onlyLossless.total).toBeLessThan(TRACK_TOTAL);
    expect(onlyLossless.items.every((t) => t.format?.lossless)).toBe(true);
  });

  it('returns album and artist details', async () => {
    const { api } = setup();
    const albums = await api.library.albums(query({ sort: 'artist', limit: 10 }));
    expect(albums.items[0].tracks).toEqual([]);
    const album = await api.library.album(albums.items[0].id);
    expect(album.tracks.length).toBe(album.trackCount);
    const artist = await api.library.artist(album.artists[0].id);
    expect(artist.albums.some((a) => a.id === album.id)).toBe(true);
    await expect(api.library.album('local:album:999999')).rejects.toThrow(/no longer/);
  });

  it('searches the library only', async () => {
    const { api } = setup();
    const results = await api.library.search('lantern', 8);
    expect(results.tracks.length).toBeGreaterThan(0);
    expect(results.tracks.length).toBeLessThanOrEqual(8);
    expect(results.tracks.every((t) => t.source === 'local')).toBe(true);
    expect((await api.library.search('zzzzqq', 8)).tracks).toEqual([]);
    expect((await api.spotify.search('lantern', 8)).tracks).toEqual([]);
  });

  it('edits playlists', async () => {
    const { api } = setup();
    const created = await api.library.createPlaylist('Test list');
    const l = library();
    await api.library.addToPlaylist(created.id, [l.tracks[0].id, l.tracks[1].id, l.tracks[2].id]);
    await api.library.movePlaylistTrack(created.id, 0, 2);
    let p = await api.library.playlist(created.id);
    expect(p.tracks.map((t) => t.id)).toEqual([l.tracks[1].id, l.tracks[2].id, l.tracks[0].id]);
    await api.library.removeFromPlaylist(created.id, [1]);
    p = await api.library.playlist(created.id);
    expect(p.tracks.map((t) => t.id)).toEqual([l.tracks[1].id, l.tracks[0].id]);
    await api.library.deletePlaylist(created.id);
    await expect(api.library.playlist(created.id)).rejects.toThrow();
  });

  it('starts empty when asked to, and fills after a scan', async () => {
    const { api, advance } = setup('?os=linux&state=empty');
    expect((await api.library.stats()).tracks).toBe(0);
    expect(await api.library.folders()).toEqual([]);
    const scans: number[] = [];
    api.events.on('library:scan', (s) => scans.push(s.done));
    const folder = await api.library.addFolder();
    expect(folder.path).toBe('/home/listener/Music');
    expect((await api.library.scanStatus()).running).toBe(true);
    advance(5_000);
    expect((await api.library.scanStatus()).running).toBe(false);
    expect(scans[scans.length - 1]).toBe(TRACK_TOTAL);
    expect((await api.library.stats()).tracks).toBe(TRACK_TOTAL);
  });
});

describe('mock player', () => {
  it('opens paused part-way through a hi-res track, bit-perfect on the default device', async () => {
    const { api, timers } = setup();
    const s = await api.player.state();
    expect(s.status).toBe('paused');
    expect(s.positionMs).toBe(84_000);
    expect(s.signalPath.quality).toBe('hires');
    expect(s.signalPath.bitPerfect).toBe(true);
    expect(s.signalPath.reasons).toEqual([]);
    // Paused: nothing is scheduled.
    expect(timers.size).toBe(0);
  });

  it('advances with the clock and moves to the next track at the end', async () => {
    const { api, advance, timers } = setup();
    const states: PlaybackState[] = [];
    api.events.on('player:state', (s) => states.push(s));
    await api.player.resume();
    expect(timers.size).toBe(1); // one timer for the end of the track, no polling
    const first = await api.player.state();
    advance(10_000);
    const later = await api.player.state();
    expect(later.positionMs).toBe(first.positionMs + 10_000);
    expect(later.track?.id).toBe(first.track?.id);

    advance(first.durationMs); // past the end
    const next = states[states.length - 1];
    expect(next.track?.id).not.toBe(first.track?.id);
    expect(next.status).toBe('playing');
    expect(timers.size).toBe(1);

    await api.player.pause();
    expect(timers.size).toBe(0);
  });

  it('plays a context from a chosen track', async () => {
    const { api } = setup();
    const album = await api.library.album('local:album:5');
    await api.player.play({ contextId: album.id, trackId: album.tracks[3].id, trackIds: [], startIndex: 0, shuffle: false });
    const s = await api.player.state();
    const q = await api.player.queue();
    expect(s.track?.id).toBe(album.tracks[3].id);
    expect(q.previous.length).toBe(3);
    expect(q.upcoming.map((i) => i.track.id)).toEqual(album.tracks.slice(4).map((t) => t.id));
    expect(q.editable).toBe(true);
  });

  it('edits the queue', async () => {
    const { api } = setup();
    const album = await api.library.album('local:album:5');
    await api.player.play({ contextId: album.id, trackId: '', trackIds: [], startIndex: 0, shuffle: false });
    let q: Queue = await api.player.queue();
    const ids = () => q.upcoming.map((i) => i.track.id);
    const before = ids();

    await api.player.moveInQueue(q.upcoming[0].uid, 2);
    q = await api.player.queue();
    expect(ids()).toEqual([before[1], before[2], before[0], ...before.slice(3)]);

    await api.player.removeFromQueue(q.upcoming[0].uid);
    q = await api.player.queue();
    expect(ids()).toEqual([before[2], before[0], ...before.slice(3)]);

    await api.player.enqueueNext(['local:track:1']);
    q = await api.player.queue();
    expect(ids()[0]).toBe('local:track:1');

    await api.player.enqueueLast(['local:track:2']);
    q = await api.player.queue();
    expect(ids()[ids().length - 1]).toBe('local:track:2');

    await api.player.clearQueue();
    q = await api.player.queue();
    expect(q.upcoming).toEqual([]);
    expect(q.current).not.toBeNull();
  });

  it('caps the upcoming list it sends for a very long context', async () => {
    const { api } = setup();
    await api.player.play({ contextId: 'local:songs', trackId: '', trackIds: [], startIndex: 0, shuffle: false });
    expect((await api.player.queue()).upcoming.length).toBe(500);
  });

  it('says honestly why a path is not bit-perfect', async () => {
    const { api } = setup();
    await api.player.setVolume(0.8);
    expect((await api.player.state()).signalPath.reasons).toEqual(['volume']);
    await api.player.setVolume(1);

    await api.output.setDevice('builtin:speakers');
    let path = (await api.player.state()).signalPath;
    expect(path.bitPerfect).toBe(false);
    expect(path.reasons).toEqual(['resampled']);
    expect(path.output.sampleRate).toBe(48000);

    const settings = await api.settings.get();
    await api.settings.update({ ...settings, exclusive: false });
    path = (await api.player.state()).signalPath;
    expect(path.reasons).toEqual(['resampled', 'shared']);

    await api.output.setDevice('bt:lumen-5');
    path = (await api.player.state()).signalPath;
    expect(path.reasons).toEqual(['bluetooth']);
    expect(path.device.bluetooth?.codec).toBe('ldac');
  });

  it('lets Linux choose the Bluetooth codec and refuses elsewhere', async () => {
    const linux = setup('?os=linux&device=bt').api;
    await linux.output.setBluetoothCodec('bt:lumen-5', 'aptx_hd');
    let bt = (await linux.player.state()).signalPath.device.bluetooth!;
    expect(bt.codecLabel).toBe('aptX HD');
    expect(bt.canSetLdacQuality).toBe(false);
    await linux.output.setBluetoothCodec('bt:lumen-5', 'ldac');
    await linux.output.setLdacQuality('bt:lumen-5', 'sq');
    bt = (await linux.player.state()).signalPath.device.bluetooth!;
    expect(bt.ldacQuality).toBe('sq');

    const mac = setup('?os=darwin&device=bt').api;
    const macBt = (await mac.player.state()).signalPath.device.bluetooth!;
    expect(macBt.canSwitch).toBe(false);
    expect(macBt.available).toEqual([]);
    await expect(mac.output.setBluetoothCodec('bt:lumen-5', 'ldac')).rejects.toThrow(/chooses the Bluetooth codec itself/);
  });

  it('reports a playback error and clears it on resume', async () => {
    const { api } = setup('?os=linux&state=error');
    expect((await api.player.state()).error).toMatch(/Aria DAC 2/);
    await api.player.resume();
    expect((await api.player.state()).error).toBe('');
  });
});
