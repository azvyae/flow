// One value loaded for a page (an album, an artist, a playlist), with its loading and
// error states. Cached per library revision, so Back shows the page at once.
//   const album = resource(() => `album:${id}`, () => api.library.album(id));
//   album.value / album.error / album.loading / album.reload()
import { cached, library, remember } from './library.svelte';

export function resource<T>(key: () => string, load: () => Promise<T>, shouldCache = () => true) {
  let value = $state.raw<T | undefined>(undefined);
  let error = $state<unknown>(null);
  let loading = $state(false);
  let attempt = $state(0);
  let previousAttempt = 0;

  $effect(() => {
    const cache = shouldCache();
    const id = cache ? `${key()}@${library.revision}` : key();
    const refreshing = attempt !== previousAttempt;
    previousAttempt = attempt;
    const hit = cache && !refreshing ? cached<T>(id) : undefined;
    error = null;
    if (hit !== undefined) {
      value = hit;
      loading = false;
      return;
    }
    value = undefined;
    let stale = false;
    loading = true;
    load()
      .then((result) => {
        if (stale) return;
        value = cache ? remember(id, result) : result;
      })
      .catch((reason) => {
        if (!stale) error = reason;
      })
      .finally(() => {
        if (!stale) loading = false;
      });
    return () => {
      stale = true;
    };
  });

  return {
    get value() {
      return value;
    },
    /** Replaces the value shown (after an edit made here). */
    set value(next: T | undefined) {
      value = next;
      if (shouldCache() && next !== undefined) remember(`${key()}@${library.revision}`, next);
    },
    get error() {
      return error;
    },
    get loading() {
      return loading;
    },
    reload() {
      attempt++;
    },
  };
}

export const message = (error: unknown) => (error instanceof Error ? error.message : String(error));
