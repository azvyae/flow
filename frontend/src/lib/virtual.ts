// The arithmetic behind every long list and grid: which rows are in view, which pages
// of data they need, how the keyboard moves, and how far to scroll to show an item.
// Pure functions, tested in virtual.test.ts. No DOM here.

export interface Range {
  /** first index to render */
  start: number;
  /** one past the last index to render */
  end: number;
}

export interface WindowInput {
  /** scroll offset measured from the top of the first row */
  scrollTop: number;
  viewportHeight: number;
  rowHeight: number;
  /** number of rows */
  count: number;
  /** extra rows rendered above and below, so a fast scroll does not show gaps */
  overscan?: number;
}

/** The rows to render for a scroll position. */
export function visibleRange({ scrollTop, viewportHeight, rowHeight, count, overscan = 6 }: WindowInput): Range {
  if (count <= 0 || rowHeight <= 0 || viewportHeight <= 0) return { start: 0, end: 0 };
  const first = Math.floor(Math.max(0, scrollTop) / rowHeight);
  const last = Math.ceil((Math.max(0, scrollTop) + viewportHeight) / rowHeight);
  const start = Math.min(count, Math.max(0, first - overscan));
  const end = Math.min(count, Math.max(start, last + overscan));
  return { start, end };
}

/**
 * How many element slots a window needs so rows can be reused instead of created:
 * row `i` always lives in slot `i % pool`, and no two visible rows share a slot.
 */
export function poolSize(viewportHeight: number, rowHeight: number, overscan = 6): number {
  if (rowHeight <= 0) return 0;
  return Math.ceil(viewportHeight / rowHeight) + 2 * overscan + 2;
}

/** The page indexes that cover rows [start, end). */
export function pagesForRange(start: number, end: number, pageSize: number): number[] {
  if (end <= start || pageSize <= 0) return [];
  const pages: number[] = [];
  for (let p = Math.floor(start / pageSize); p <= Math.floor((end - 1) / pageSize); p++) pages.push(p);
  return pages;
}

export interface GridMetrics {
  columns: number;
  /** width of one tile in CSS pixels */
  tile: number;
}

/** Fits as many columns of at least `minTile` as the width allows; tiles share what is left. */
export function gridMetrics(width: number, minTile: number, gap: number): GridMetrics {
  if (width <= 0 || minTile <= 0) return { columns: 1, tile: Math.max(0, width) };
  const columns = Math.max(1, Math.floor((width + gap) / (minTile + gap)));
  // Whole pixels keep artwork edges sharp.
  const tile = Math.floor((width - gap * (columns - 1)) / columns);
  return { columns, tile };
}

export interface MoveInput {
  count: number;
  /** 1 for a list */
  columns?: number;
  /** rows that fit in the viewport, for Page Up and Page Down */
  pageRows?: number;
}

/**
 * Where the keyboard focus goes from `index` for a key. Returns the same index when the
 * key does not move (or would leave the collection), so callers can tell "handled".
 */
export function moveIndex(index: number, key: string, { count, columns = 1, pageRows = 10 }: MoveInput): number {
  if (count <= 0) return -1;
  const last = count - 1;
  const clamp = (i: number) => Math.max(0, Math.min(last, i));
  const current = clamp(index);
  switch (key) {
    case 'ArrowDown':
      return current + columns <= last ? current + columns : current;
    case 'ArrowUp':
      return current - columns >= 0 ? current - columns : current;
    case 'ArrowRight':
      return columns > 1 ? clamp(current + 1) : current;
    case 'ArrowLeft':
      return columns > 1 ? clamp(current - 1) : current;
    case 'Home':
      return 0;
    case 'End':
      return last;
    case 'PageDown':
      return clamp(current + columns * pageRows);
    case 'PageUp':
      return clamp(current - columns * pageRows);
    default:
      return current;
  }
}

/**
 * The scroll offset that brings a row fully into view with the least movement.
 * `top` is the height covered at the top of the viewport (a sticky header).
 */
export function scrollToReveal(
  row: number,
  rowHeight: number,
  scrollTop: number,
  viewportHeight: number,
  top = 0,
): number {
  const rowTop = row * rowHeight;
  const rowBottom = rowTop + rowHeight;
  if (rowTop < scrollTop + top) return Math.max(0, rowTop - top);
  if (rowBottom > scrollTop + viewportHeight) return rowBottom - viewportHeight;
  return scrollTop;
}

/** Moves one element of a list from `from` to `to`, returning a new array. */
export function moved<T>(list: readonly T[], from: number, to: number): T[] {
  const next = list.slice();
  if (from < 0 || from >= next.length) return next;
  const [item] = next.splice(from, 1);
  next.splice(Math.max(0, Math.min(next.length, to)), 0, item);
  return next;
}

/**
 * While a row is dragged: the slot it would land in, from how far it has travelled.
 * It changes slot when its centre crosses the middle of a neighbour.
 */
export function dropIndex(from: number, offsetY: number, rowHeight: number, count: number): number {
  if (rowHeight <= 0 || count <= 0) return from;
  return Math.max(0, Math.min(count - 1, from + Math.round(offsetY / rowHeight)));
}

/** The frame-interval summary the performance harness reports. */
export interface FrameStats {
  count: number;
  p50: number;
  p95: number;
  max: number;
  over20: number;
  over10: number;
}

export function frameStats(intervals: readonly number[]): FrameStats {
  if (intervals.length === 0) return { count: 0, p50: 0, p95: 0, max: 0, over20: 0, over10: 0 };
  const sorted = [...intervals].sort((a, b) => a - b);
  const at = (q: number) => sorted[Math.min(sorted.length - 1, Math.floor(q * sorted.length))];
  const round = (n: number) => Math.round(n * 100) / 100;
  return {
    count: sorted.length,
    p50: round(at(0.5)),
    p95: round(at(0.95)),
    max: round(sorted[sorted.length - 1]),
    over20: sorted.filter((ms) => ms > 20).length,
    over10: sorted.filter((ms) => ms > 10).length,
  };
}
