import { Call, Events } from '@wailsio/runtime';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createWailsApi } from './wails';

vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: vi.fn() },
  Events: { On: vi.fn() },
}));

const api = createWailsApi();
const go = 'github.com/azvyae/swara/internal/app';

afterEach(() => vi.resetAllMocks());

describe('Wails adapter', () => {
  it('uses the Go reflection names and forwards arguments in order', async () => {
    await api.spotify.setupSoloistAPIKey('test-key');
    await api.spotify.retrySoloist();
    await api.spotify.playlist('spotify:playlist:test', 20, 20);
    await api.settings.get();
    await api.app.windowToggleMaximise();

    expect(Call.ByName).toHaveBeenNthCalledWith(1, `${go}.SpotifyService.SetupSoloistAPIKey`, 'test-key');
    expect(Call.ByName).toHaveBeenNthCalledWith(2, `${go}.SpotifyService.RetrySoloist`);
    expect(Call.ByName).toHaveBeenNthCalledWith(3, `${go}.SpotifyService.Playlist`, 'spotify:playlist:test', 20, 20);
    expect(Call.ByName).toHaveBeenNthCalledWith(4, `${go}.SettingsBindings.Get`);
    expect(Call.ByName).toHaveBeenNthCalledWith(5, 'main.AppService.WindowToggleMaximise');
  });

  it('normalizes nil Go slices and keeps nullable pointers', async () => {
    vi.mocked(Call.ByName).mockReturnValueOnce(null as never);
    expect(await api.library.folders()).toEqual([]);
    vi.mocked(Call.ByName).mockReturnValueOnce({
      previous: null,
      current: null,
      upcoming: [{ uid: '1', track: { artists: null, format: null } }],
    } as never);
    expect(await api.player.queue()).toMatchObject({
      previous: [],
      current: null,
      upcoming: [{ track: { artists: [], format: null } }],
    });
  });

  it('forwards event data and returns the Wails unsubscribe function', () => {
    const off = vi.fn();
    const handler = vi.fn();
    vi.mocked(Events.On).mockReturnValue(off);
    expect(api.events.on('output:changed', handler)).toBe(off);
    const [[event, dispatch]] = vi.mocked(Events.On).mock.calls;
    expect(event).toBe('output:changed');
    dispatch({ name: event, data: null });
    expect(handler).toHaveBeenCalledWith([]);
  });
});
