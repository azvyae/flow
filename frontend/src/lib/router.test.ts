import { describe, expect, it } from 'vitest';
import {
  back,
  canGoBack,
  canGoForward,
  canonical,
  createHistory,
  currentEntry,
  forward,
  historyLimit,
  parsePath,
  pathFor,
  push,
  replace,
  without,
  withScroll,
  type Route,
} from './router';

describe('paths', () => {
  const cases: [string, Route][] = [
    ['/library/recent', { view: 'recent' }],
    ['/library/albums', { view: 'albums' }],
    ['/library/album/local%3Aalbum%3A12', { view: 'album', id: 'local:album:12' }],
    ['/library/artists', { view: 'artists' }],
    ['/library/artist/local%3Aartist%3A7', { view: 'artist', id: 'local:artist:7' }],
    ['/library/songs', { view: 'songs' }],
    ['/playlist/local%3Aplaylist%3A3', { view: 'playlist', id: 'local:playlist:3' }],
    ['/search?q=low%20tide', { view: 'search', query: 'low tide' }],
    ['/search', { view: 'search', query: '' }],
    ['/spotify/connect', { view: 'spotify', path: 'connect' }],
    ['/spotify/album/spotify%3Aalbum%3Aabc', { view: 'spotify', path: 'album/spotify:album:abc' }],
  ];
  it.each(cases)('%s round-trips', (path, route) => {
    expect(parsePath(path)).toEqual(route);
    expect(pathFor(route)).toBe(path);
  });

  it('reads unencoded ids too', () => {
    expect(parsePath('/library/album/local:album:12')).toEqual({ view: 'album', id: 'local:album:12' });
    expect(canonical('/library/album/local:album:12')).toBe('/library/album/local%3Aalbum%3A12');
  });
  it('keeps special characters in a search', () => {
    const route: Route = { view: 'search', query: 'a&b=c/d?e' };
    expect(parsePath(pathFor(route))).toEqual(route);
  });
  it('sends a bare /spotify to the connect view', () => {
    expect(parsePath('/spotify')).toEqual({ view: 'spotify', path: 'connect' });
  });
  it('reports unknown paths instead of guessing', () => {
    expect(parsePath('/nope')).toEqual({ view: 'not-found', path: '/nope' });
    expect(parsePath('/library/album')).toEqual({ view: 'not-found', path: '/library/album' });
    expect(parsePath('/library/albums/extra')).toEqual({ view: 'not-found', path: '/library/albums/extra' });
    expect(parsePath('')).toEqual({ view: 'not-found', path: '' });
  });
  it('survives a broken escape', () => {
    expect(parsePath('/playlist/%E0%A4%A')).toEqual({ view: 'playlist', id: '%E0%A4%A' });
  });
});

describe('history', () => {
  it('starts with one entry and nowhere to go', () => {
    const h = createHistory();
    expect(currentEntry(h)).toEqual({ path: '/library/albums', scroll: 0 });
    expect(canGoBack(h)).toBe(false);
    expect(canGoForward(h)).toBe(false);
    expect(back(h)).toBe(h);
    expect(forward(h)).toBe(h);
  });

  it('goes back and forward', () => {
    let h = createHistory('/library/albums');
    h = push(h, '/library/album/local:album:1');
    h = push(h, '/library/artist/local:artist:2');
    expect(h.index).toBe(2);
    h = back(h);
    expect(currentEntry(h).path).toBe('/library/album/local%3Aalbum%3A1');
    expect(canGoForward(h)).toBe(true);
    h = forward(h);
    expect(currentEntry(h).path).toBe('/library/artist/local%3Aartist%3A2');
    expect(canGoForward(h)).toBe(false);
  });

  it('drops the forward entries on a new push', () => {
    let h = createHistory('/library/albums');
    h = push(h, '/library/songs');
    h = push(h, '/library/artists');
    h = back(back(h));
    h = push(h, '/library/recent');
    expect(h.entries.map((e) => e.path)).toEqual(['/library/albums', '/library/recent']);
    expect(canGoForward(h)).toBe(false);
  });

  it('ignores a push to the path already shown', () => {
    const h = push(createHistory('/library/albums'), '/library/songs');
    expect(push(h, '/library/songs')).toBe(h);
  });

  it('restores the scroll offset of the entry it returns to', () => {
    let h = createHistory('/library/songs');
    h = withScroll(h, 12_800);
    h = push(h, '/library/album/local:album:9');
    expect(currentEntry(h).scroll).toBe(0);
    h = withScroll(h, 240);
    h = back(h);
    expect(currentEntry(h)).toEqual({ path: '/library/songs', scroll: 12_800 });
    h = forward(h);
    expect(currentEntry(h).scroll).toBe(240);
  });

  it('replaces the current entry while a search is typed', () => {
    let h = createHistory('/library/albums');
    h = push(h, '/search?q=l');
    h = replace(h, '/search?q=lo');
    h = replace(h, '/search?q=low');
    expect(h.entries.length).toBe(2);
    expect(currentEntry(h).path).toBe('/search?q=low');
    expect(currentEntry(back(h)).path).toBe('/library/albums');
  });

  it('keeps a bounded number of entries', () => {
    let h = createHistory('/library/albums');
    for (let i = 0; i < historyLimit + 20; i++) h = push(h, `/library/album/local:album:${i}`);
    expect(h.entries.length).toBe(historyLimit);
    expect(h.index).toBe(historyLimit - 1);
    expect(currentEntry(h).path).toBe(`/library/album/local%3Aalbum%3A${historyLimit + 19}`);
  });

  it('forgets a path that no longer exists', () => {
    let h = createHistory('/library/albums');
    h = push(h, '/playlist/local:playlist:1');
    h = push(h, '/library/songs');
    h = push(h, '/playlist/local:playlist:1');
    const cleaned = without(h, '/playlist/local:playlist:1');
    expect(cleaned.entries.map((e) => e.path)).toEqual(['/library/albums', '/library/songs']);
    expect(currentEntry(cleaned).path).toBe('/library/songs');

    const only = without(createHistory('/playlist/local:playlist:1'), '/playlist/local:playlist:1');
    expect(currentEntry(only).path).toBe('/library/albums');
  });

  it('does not leave two equal neighbours after forgetting a path', () => {
    let h = createHistory('/library/songs');
    h = push(h, '/playlist/local:playlist:1');
    h = push(h, '/library/songs');
    const cleaned = without(h, '/playlist/local:playlist:1');
    expect(cleaned.entries.map((e) => e.path)).toEqual(['/library/songs']);
    expect(cleaned.index).toBe(0);
  });
});
