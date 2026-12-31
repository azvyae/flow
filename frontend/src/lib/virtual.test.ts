import { describe, expect, it } from 'vitest';
import {
  dropIndex,
  frameStats,
  gridMetrics,
  moved,
  moveIndex,
  pagesForRange,
  poolSize,
  scrollToReveal,
  visibleRange,
} from './virtual';

describe('visibleRange', () => {
  const base = { viewportHeight: 640, rowHeight: 32, count: 20_000 };
  it('starts at the top', () => {
    expect(visibleRange({ ...base, scrollTop: 0, overscan: 0 })).toEqual({ start: 0, end: 20 });
    expect(visibleRange({ ...base, scrollTop: 0 })).toEqual({ start: 0, end: 26 });
  });
  it('includes partly visible rows', () => {
    expect(visibleRange({ ...base, scrollTop: 16, overscan: 0 })).toEqual({ start: 0, end: 21 });
    expect(visibleRange({ ...base, scrollTop: 3200, overscan: 0 })).toEqual({ start: 100, end: 120 });
  });
  it('stops at the end', () => {
    const bottom = 20_000 * 32 - 640;
    expect(visibleRange({ ...base, scrollTop: bottom })).toEqual({ start: 19_974, end: 20_000 });
    expect(visibleRange({ ...base, scrollTop: bottom + 5_000 })).toEqual({ start: 20_000, end: 20_000 });
  });
  it('handles empty and degenerate input', () => {
    expect(visibleRange({ ...base, count: 0, scrollTop: 0 })).toEqual({ start: 0, end: 0 });
    expect(visibleRange({ ...base, rowHeight: 0, scrollTop: 0 })).toEqual({ start: 0, end: 0 });
    expect(visibleRange({ ...base, scrollTop: -40, overscan: 0 })).toEqual({ start: 0, end: 20 });
  });
  it('never renders more rows than the pool holds', () => {
    const pool = poolSize(640, 32, 6);
    for (const scrollTop of [0, 1, 31, 32, 33, 4_001, 319_999, 639_360]) {
      const r = visibleRange({ ...base, scrollTop });
      expect(r.end - r.start).toBeLessThanOrEqual(pool);
      const slots = new Set<number>();
      for (let i = r.start; i < r.end; i++) slots.add(i % pool);
      expect(slots.size).toBe(r.end - r.start);
    }
  });
});

describe('pagesForRange', () => {
  it('names the pages a window touches', () => {
    expect(pagesForRange(0, 26, 200)).toEqual([0]);
    expect(pagesForRange(190, 216, 200)).toEqual([0, 1]);
    expect(pagesForRange(200, 400, 200)).toEqual([1]);
    expect(pagesForRange(399, 401, 200)).toEqual([1, 2]);
    expect(pagesForRange(5, 5, 200)).toEqual([]);
  });
});

describe('gridMetrics', () => {
  it('fits whole columns and shares the rest', () => {
    expect(gridMetrics(1000, 160, 20)).toEqual({ columns: 5, tile: 184 });
    expect(gridMetrics(340, 160, 20)).toEqual({ columns: 2, tile: 160 });
    expect(gridMetrics(339, 160, 20)).toEqual({ columns: 1, tile: 339 });
    expect(gridMetrics(0, 160, 20)).toEqual({ columns: 1, tile: 0 });
  });
});

describe('moveIndex', () => {
  it('moves through a list', () => {
    const list = { count: 100, pageRows: 20 };
    expect(moveIndex(5, 'ArrowDown', list)).toBe(6);
    expect(moveIndex(5, 'ArrowUp', list)).toBe(4);
    expect(moveIndex(0, 'ArrowUp', list)).toBe(0);
    expect(moveIndex(99, 'ArrowDown', list)).toBe(99);
    expect(moveIndex(5, 'ArrowRight', list)).toBe(5);
    expect(moveIndex(5, 'Home', list)).toBe(0);
    expect(moveIndex(5, 'End', list)).toBe(99);
    expect(moveIndex(5, 'PageDown', list)).toBe(25);
    expect(moveIndex(95, 'PageDown', list)).toBe(99);
    expect(moveIndex(5, 'PageUp', list)).toBe(0);
    expect(moveIndex(5, 'a', list)).toBe(5);
  });
  it('moves through a grid', () => {
    const grid = { count: 23, columns: 5, pageRows: 2 };
    expect(moveIndex(7, 'ArrowRight', grid)).toBe(8);
    expect(moveIndex(7, 'ArrowLeft', grid)).toBe(6);
    expect(moveIndex(7, 'ArrowDown', grid)).toBe(12);
    expect(moveIndex(7, 'ArrowUp', grid)).toBe(2);
    expect(moveIndex(2, 'ArrowUp', grid)).toBe(2);
    expect(moveIndex(19, 'ArrowDown', grid)).toBe(19); // no tile below in the short last row
    expect(moveIndex(17, 'ArrowDown', grid)).toBe(22);
    expect(moveIndex(22, 'ArrowRight', grid)).toBe(22);
    expect(moveIndex(7, 'PageDown', grid)).toBe(17);
  });
  it('has nowhere to go in an empty collection', () => {
    expect(moveIndex(0, 'ArrowDown', { count: 0 })).toBe(-1);
  });
});

describe('scrollToReveal', () => {
  it('does not move when the row is in view', () => {
    expect(scrollToReveal(5, 32, 0, 640)).toBe(0);
  });
  it('scrolls down just enough', () => {
    expect(scrollToReveal(20, 32, 0, 640)).toBe(32);
  });
  it('scrolls up to clear a sticky header', () => {
    expect(scrollToReveal(10, 32, 400, 640)).toBe(320);
    expect(scrollToReveal(10, 32, 400, 640, 28)).toBe(292);
    expect(scrollToReveal(0, 32, 400, 640, 28)).toBe(0);
  });
});

describe('reordering', () => {
  it('moves an item', () => {
    expect(moved(['a', 'b', 'c', 'd'], 0, 2)).toEqual(['b', 'c', 'a', 'd']);
    expect(moved(['a', 'b', 'c', 'd'], 3, 0)).toEqual(['d', 'a', 'b', 'c']);
    expect(moved(['a', 'b'], 1, 9)).toEqual(['a', 'b']);
    expect(moved(['a', 'b'], 5, 0)).toEqual(['a', 'b']);
  });
  it('finds the slot under a dragged row', () => {
    expect(dropIndex(2, 0, 36, 10)).toBe(2);
    expect(dropIndex(2, 17, 36, 10)).toBe(2);
    expect(dropIndex(2, 19, 36, 10)).toBe(3);
    expect(dropIndex(2, -60, 36, 10)).toBe(0);
    expect(dropIndex(2, -600, 36, 10)).toBe(0);
    expect(dropIndex(2, 6000, 36, 10)).toBe(9);
  });
});

describe('frameStats', () => {
  it('summarises frame intervals', () => {
    const intervals = [...Array(95).fill(10), 12, 14, 18, 22, 40];
    expect(frameStats(intervals)).toEqual({ count: 100, p50: 10, p95: 12, max: 40, over20: 2, over10: 5 });
    expect(frameStats([])).toEqual({ count: 0, p50: 0, p95: 0, max: 0, over20: 0, over10: 0 });
  });
});
