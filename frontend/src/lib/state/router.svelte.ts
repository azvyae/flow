// The router as the interface uses it: the pure history from lib/router.ts in a rune, the
// address-bar hash kept in step, and scroll offsets saved and restored per entry.
import {
  back,
  canGoBack,
  canGoForward,
  createHistory,
  currentEntry,
  forward,
  homePath,
  parsePath,
  pathFor,
  push,
  replace,
  without,
  withScroll,
  type HistoryState,
  type Route,
} from '$lib/router';

function initialPath(): string {
  const hash = location.hash.replace(/^#/, '');
  return hash.startsWith('/') ? hash : homePath;
}

class Router {
  history = $state.raw<HistoryState>(createHistory(initialPath()));
  /** The element that scrolls the content; App.svelte registers it. */
  scroller: HTMLElement | null = null;

  get path() {
    return currentEntry(this.history).path;
  }
  get route(): Route {
    return parsePath(this.path);
  }
  get canGoBack() {
    return canGoBack(this.history);
  }
  get canGoForward() {
    return canGoForward(this.history);
  }
  /** The offset the current entry should be scrolled to. */
  get savedScroll() {
    return currentEntry(this.history).scroll;
  }

  private commit(next: HistoryState) {
    if (next === this.history) return;
    this.history = next;
    // The hash makes a view linkable in a browser; inside the app nobody sees it.
    history.replaceState(null, '', `${location.pathname}${location.search}#${this.path}`);
  }
  private leaving(): HistoryState {
    return withScroll(this.history, this.scroller?.scrollTop ?? 0);
  }

  go = (to: string | Route) => this.commit(push(this.leaving(), typeof to === 'string' ? to : pathFor(to)));
  replace = (to: string | Route) => this.commit(replace(this.history, typeof to === 'string' ? to : pathFor(to)));
  back = () => this.commit(back(this.leaving()));
  forward = () => this.commit(forward(this.leaving()));
  /** A page that no longer exists (a deleted playlist) is taken out of the history. */
  forget = (path: string) => this.commit(without(this.history, path));
}

export const router = new Router();
