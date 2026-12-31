// The in-app router: paths, and a history with back, forward and a remembered scroll
// offset per entry. Pure data, tested in router.test.ts; state/router.svelte.ts wraps it
// in runes and keeps the address bar hash in step (useful in a browser, harmless in Wails).
//
// Paths:
//   /library/recent  /library/albums  /library/album/<id>
//   /library/artists /library/artist/<id>  /library/songs
//   /playlist/<id>   /search?q=<text>
//   /spotify/<anything>  

export type Route =
  | { view: 'recent' }
  | { view: 'albums' }
  | { view: 'album'; id: string }
  | { view: 'artists' }
  | { view: 'artist'; id: string }
  | { view: 'songs' }
  | { view: 'playlist'; id: string }
  | { view: 'search'; query: string }
  /** `path` is what follows "/spotify/", for example "connect" or "album/spotify:album:1" */
  | { view: 'spotify'; path: string }
  | { view: 'not-found'; path: string };

export function musicDetail(view: 'album' | 'artist' | 'playlist', id: string): Route {
  return id.startsWith('spotify:') ? { view: 'spotify', path: `${view}/${id}` } : { view, id };
}

export const homePath = '/library/albums';

const enc = encodeURIComponent;
const dec = (s: string) => {
  try {
    return decodeURIComponent(s);
  } catch {
    return s;
  }
};

/** Path for a route. IDs contain colons ("local:album:12"), so each one is encoded. */
export function pathFor(route: Route): string {
  switch (route.view) {
    case 'recent':
      return '/library/recent';
    case 'albums':
      return '/library/albums';
    case 'album':
      return `/library/album/${enc(route.id)}`;
    case 'artists':
      return '/library/artists';
    case 'artist':
      return `/library/artist/${enc(route.id)}`;
    case 'songs':
      return '/library/songs';
    case 'playlist':
      return `/playlist/${enc(route.id)}`;
    case 'search':
      return route.query ? `/search?q=${enc(route.query)}` : '/search';
    case 'spotify':
      return `/spotify/${route.path.split('/').map(enc).join('/')}`;
    case 'not-found':
      return route.path;
  }
}

export function parsePath(path: string): Route {
  const [pathname, search = ''] = path.split('?');
  const parts = pathname.split('/').filter(Boolean).map(dec);
  const [a, b, c] = parts;
  if (a === 'library') {
    if (b === 'recent' && parts.length === 2) return { view: 'recent' };
    if (b === 'albums' && parts.length === 2) return { view: 'albums' };
    if (b === 'artists' && parts.length === 2) return { view: 'artists' };
    if (b === 'songs' && parts.length === 2) return { view: 'songs' };
    if (b === 'album' && c && parts.length === 3) return { view: 'album', id: c };
    if (b === 'artist' && c && parts.length === 3) return { view: 'artist', id: c };
  }
  if (a === 'playlist' && b && parts.length === 2) return { view: 'playlist', id: b };
  if (a === 'search' && parts.length === 1) {
    return { view: 'search', query: new URLSearchParams(search).get('q') ?? '' };
  }
  if (a === 'spotify') return { view: 'spotify', path: parts.slice(1).join('/') || 'connect' };
  return { view: 'not-found', path };
}

/** Normalises a path so equal routes compare equal. */
export function canonical(path: string): string {
  const route = parsePath(path);
  return route.view === 'not-found' ? path : pathFor(route);
}

export interface Entry {
  path: string;
  /** scroll offset of the content when the entry was left */
  scroll: number;
}

export interface HistoryState {
  entries: Entry[];
  index: number;
}

/** Old entries beyond this are dropped from the back of the history. */
export const historyLimit = 100;

export function createHistory(path: string = homePath): HistoryState {
  return { entries: [{ path: canonical(path), scroll: 0 }], index: 0 };
}

export const currentEntry = (h: HistoryState): Entry => h.entries[h.index];
export const canGoBack = (h: HistoryState): boolean => h.index > 0;
export const canGoForward = (h: HistoryState): boolean => h.index < h.entries.length - 1;

/** Remembers how far the current entry was scrolled. Call it before leaving the entry. */
export function withScroll(h: HistoryState, scroll: number): HistoryState {
  const entries = h.entries.slice();
  entries[h.index] = { ...entries[h.index], scroll: Math.max(0, scroll) };
  return { entries, index: h.index };
}

/**
 * Goes to a new path. Entries ahead of the current one are discarded, as in a browser.
 * Going to the path already shown changes nothing.
 */
export function push(h: HistoryState, path: string): HistoryState {
  const next = canonical(path);
  if (currentEntry(h).path === next) return h;
  const entries = [...h.entries.slice(0, h.index + 1), { path: next, scroll: 0 }];
  const overflow = Math.max(0, entries.length - historyLimit);
  return { entries: entries.slice(overflow), index: entries.length - 1 - overflow };
}

/** Replaces the current entry (typing in the search field does this for every keystroke). */
export function replace(h: HistoryState, path: string): HistoryState {
  const entries = h.entries.slice();
  entries[h.index] = { path: canonical(path), scroll: 0 };
  return { entries, index: h.index };
}

export function back(h: HistoryState): HistoryState {
  return canGoBack(h) ? { entries: h.entries, index: h.index - 1 } : h;
}

export function forward(h: HistoryState): HistoryState {
  return canGoForward(h) ? { entries: h.entries, index: h.index + 1 } : h;
}

/**
 * Removes every entry for a path that no longer exists (a deleted playlist), so Back
 * never lands on it. The current entry moves to the nearest one that is left.
 */
export function without(h: HistoryState, path: string, fallback: string = homePath): HistoryState {
  const gone = canonical(path);
  const kept: Entry[] = [];
  let index = 0;
  h.entries.forEach((entry, i) => {
    if (entry.path === gone) return;
    // Neighbours that became equal once the entry between them went away count as one.
    const duplicate = kept.length > 0 && kept[kept.length - 1].path === entry.path;
    if (!duplicate) kept.push(entry);
    if (i <= h.index) index = kept.length - 1;
  });
  if (kept.length === 0) return createHistory(fallback);
  return { entries: kept, index: Math.min(index, kept.length - 1) };
}
