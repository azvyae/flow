// The scrolling measurement. With ?perf=songs the app opens the Songs table, scrolls its
// 20,000 rows for ten seconds at changing speeds, and leaves the frame intervals in
// window.__perf: { count, p50, p95, max, over20, over10, seconds, rows }.
// The budget (docs/SPEC.md, section 8): no frame over 20 ms, 95% within 10 ms, on the
// reference laptop inside the app's own webview. A browser run is only a first reading.
import { frameStats, type FrameStats } from './virtual';

export interface PerfResult extends FrameStats {
  seconds: number;
  rows: number;
  /** frames per second the display delivered, from the median interval */
  hz: number;
}

declare global {
  interface Window {
    __perf?: PerfResult;
  }
}

export const perfMode = new URLSearchParams(location.search).get('perf');

/** Runs once the Songs rows are on screen. */
export function runSongsScroll(seconds = 10): void {
  const start = () => {
    const scroller = document.querySelector<HTMLElement>('.content-scroll');
    const rows = document.querySelectorAll('.song-row').length;
    if (!scroller || rows < 10 || scroller.scrollHeight < 100_000) {
      requestAnimationFrame(start);
      return;
    }
    const limit = scroller.scrollHeight - scroller.clientHeight;
    const intervals: number[] = [];
    let first = 0;
    let last = 0;
    let position = 0;
    const frame = (now: number) => {
      if (!first) first = last = now;
      const dt = now - last;
      if (dt > 0) intervals.push(dt);
      last = now;
      const t = (now - first) / 1000;
      // Between a slow read and a hard fling: 600 to 9,000 px per second, in both directions.
      const speed = 4800 + 4200 * Math.sin(t * 1.3);
      const direction = Math.floor(t / 4) % 2 === 0 ? 1 : -1;
      position = Math.max(0, Math.min(limit, position + (direction * speed * dt) / 1000));
      if (position >= limit || position <= 0) position = position <= 0 ? 1 : limit - 1;
      scroller.scrollTop = position;
      if (t < seconds) {
        requestAnimationFrame(frame);
        return;
      }
      const stats = frameStats(intervals);
      window.__perf = {
        ...stats,
        seconds,
        rows: Math.round(scroller.scrollHeight / 32),
        hz: stats.p50 > 0 ? Math.round(1000 / stats.p50) : 0,
      };
      document.documentElement.dataset.perf = 'done';
    };
    requestAnimationFrame(frame);
  };
  requestAnimationFrame(start);
}
