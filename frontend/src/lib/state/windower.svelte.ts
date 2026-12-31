// Windowing for long lists and grids inside the content scroller: which rows to render
// for the current scroll position, as element slots that are reused instead of recreated
// (row i always lives in slot i % pool, so scrolling changes text, not the DOM tree).
// The arithmetic is in lib/virtual.ts; this adds the scroll and resize listeners.
import { poolSize, scrollToReveal, visibleRange } from '$lib/virtual';

export interface WindowerOptions {
  rowHeight: () => number;
  /** number of rows (not items, for a grid) */
  count: () => number;
  overscan?: number;
}

export function createWindower(options: WindowerOptions) {
  const overscan = options.overscan ?? 6;
  let scrollTop = $state(0);
  let viewport = $state(0);
  /** distance from the top of the scrolled content to the first row */
  let offset = $state(0);
  let scroller: HTMLElement | null = null;

  const start = $derived(
    visibleRange({ scrollTop: scrollTop - offset, viewportHeight: viewport, rowHeight: options.rowHeight(), count: options.count(), overscan }).start,
  );
  const end = $derived(
    visibleRange({ scrollTop: scrollTop - offset, viewportHeight: viewport, rowHeight: options.rowHeight(), count: options.count(), overscan }).end,
  );
  const pool = $derived(poolSize(viewport, options.rowHeight(), overscan));
  /** For each slot, the row it shows now, or -1 when it is unused. */
  const slots = $derived.by(() => {
    const out: number[] = [];
    for (let s = 0; s < pool; s++) {
      const row = start + ((((s - start) % pool) + pool) % pool);
      out.push(row < end ? row : -1);
    }
    return out;
  });

  return {
    /** Attachment for the element that holds the rows: `{@attach win.attach}`. */
    attach(node: HTMLElement) {
      const found = node.closest<HTMLElement>('.content-scroll');
      if (!found) return;
      scroller = found;
      const measure = () => {
        viewport = found.clientHeight;
        offset = node.getBoundingClientRect().top - found.getBoundingClientRect().top + found.scrollTop;
        scrollTop = found.scrollTop;
      };
      // Scroll events arrive once per frame; reading scrollTop there forces no layout.
      const onScroll = () => (scrollTop = found.scrollTop);
      found.addEventListener('scroll', onScroll, { passive: true });
      const observer = new ResizeObserver(measure);
      observer.observe(found);
      if (node.parentElement) observer.observe(node.parentElement);
      measure();
      return () => {
        found.removeEventListener('scroll', onScroll);
        observer.disconnect();
        scroller = null;
      };
    },
    get start() {
      return start;
    },
    get end() {
      return end;
    },
    get slots() {
      return slots;
    },
    /** rows that fit in the viewport, for Page Up and Page Down */
    get pageRows() {
      return Math.max(1, Math.floor(viewport / Math.max(1, options.rowHeight())) - 1);
    },
    /** Scrolls just far enough to show a row. `top` is the height of a sticky header. */
    reveal(row: number, top = 0) {
      if (!scroller) return;
      const next = scrollToReveal(row, options.rowHeight(), scroller.scrollTop - offset, viewport, top) + offset;
      if (Math.abs(next - scroller.scrollTop) > 0.5) scroller.scrollTop = next;
    },
  };
}
