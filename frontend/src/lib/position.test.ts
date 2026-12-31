import { describe, expect, it } from 'vitest';
import { createPositionTicker, positionAt, progressOf, type PositionState, type TickerEnv } from './position';

const state = (over: Partial<PositionState>): PositionState => ({
  status: 'playing',
  positionMs: 10_000,
  positionAt: 1_000_000,
  durationMs: 200_000,
  ...over,
});

describe('positionAt', () => {
  it('advances with the clock while playing', () => {
    expect(positionAt(state({}), 1_000_000)).toBe(10_000);
    expect(positionAt(state({}), 1_002_500)).toBe(12_500);
  });
  it('stands still when paused, stopped or buffering', () => {
    expect(positionAt(state({ status: 'paused' }), 1_050_000)).toBe(10_000);
    expect(positionAt(state({ status: 'stopped' }), 1_050_000)).toBe(10_000);
    expect(positionAt(state({ status: 'buffering' }), 1_050_000)).toBe(10_000);
  });
  it('never passes the end or goes below zero', () => {
    expect(positionAt(state({}), 9_000_000)).toBe(200_000);
    expect(positionAt(state({ positionMs: -50 }), 1_000_000)).toBe(0);
  });
  it('does not run backwards when the clock is behind the stamp', () => {
    expect(positionAt(state({}), 999_000)).toBe(10_000);
  });
  it('has no upper limit when the duration is unknown', () => {
    expect(positionAt(state({ durationMs: 0 }), 1_500_000)).toBe(510_000);
  });
  it('is zero without a state', () => {
    expect(positionAt(null, 1)).toBe(0);
    expect(progressOf(null, 1)).toBe(0);
  });
  it('gives progress as a fraction', () => {
    expect(progressOf(state({}), 1_090_000)).toBeCloseTo(0.5, 6);
    expect(progressOf(state({ durationMs: 0 }), 1_090_000)).toBe(0);
  });
});

function fakeEnv() {
  let time = 1_000_000;
  let visible = true;
  let next = 1;
  const frames = new Map<number, () => void>();
  const watchers = new Set<() => void>();
  const env: TickerEnv = {
    now: () => time,
    requestFrame(callback) {
      frames.set(next, callback);
      return next++;
    },
    cancelFrame(handle) {
      frames.delete(handle);
    },
    isVisible: () => visible,
    onVisibilityChange(callback) {
      watchers.add(callback);
      return () => watchers.delete(callback);
    },
  };
  return {
    env,
    pending: () => frames.size,
    watchers: () => watchers.size,
    /** Advance the clock and run the frames that were scheduled. */
    frame(ms = 16) {
      time += ms;
      const due = [...frames.values()];
      frames.clear();
      due.forEach((f) => f());
    },
    setVisible(v: boolean) {
      visible = v;
      watchers.forEach((w) => w());
    },
    advance(ms: number) {
      time += ms;
    },
  };
}

describe('createPositionTicker', () => {
  it('schedules frames only while playing with a subscriber', () => {
    const fake = fakeEnv();
    const ticker = createPositionTicker(fake.env);
    ticker.setState(state({}));
    expect(fake.pending()).toBe(0); // nobody listens yet

    const seen: number[] = [];
    const off = ticker.subscribe((p) => seen.push(p));
    expect(seen).toEqual([10_000]);
    expect(ticker.running).toBe(true);

    fake.frame(16);
    fake.frame(16);
    expect(seen).toEqual([10_000, 10_016, 10_032]);
    expect(fake.pending()).toBe(1);

    off();
    expect(ticker.running).toBe(false);
    expect(fake.pending()).toBe(0);
    expect(fake.watchers()).toBe(0);
  });

  it('stops when playback pauses and reports the frozen position once', () => {
    const fake = fakeEnv();
    const ticker = createPositionTicker(fake.env);
    const seen: number[] = [];
    ticker.subscribe((p) => seen.push(p));
    ticker.setState(state({}));
    fake.frame(100);
    ticker.setState(state({ status: 'paused', positionMs: 10_100, positionAt: 1_000_100 }));
    expect(ticker.running).toBe(false);
    expect(fake.pending()).toBe(0);
    fake.frame(5_000);
    expect(seen[seen.length - 1]).toBe(10_100);
  });

  it('runs no frames while the window is hidden and catches up when it returns', () => {
    const fake = fakeEnv();
    const ticker = createPositionTicker(fake.env);
    const seen: number[] = [];
    ticker.subscribe((p) => seen.push(p));
    ticker.setState(state({}));
    fake.setVisible(false);
    expect(fake.pending()).toBe(0);
    fake.advance(30_000);
    const before = seen.length;
    fake.setVisible(true);
    expect(seen.length).toBe(before + 1);
    expect(seen[seen.length - 1]).toBe(40_000);
    expect(fake.pending()).toBe(1);
  });

  it('never schedules two loops', () => {
    const fake = fakeEnv();
    const ticker = createPositionTicker(fake.env);
    ticker.subscribe(() => {});
    ticker.subscribe(() => {});
    ticker.setState(state({}));
    ticker.setState(state({ positionMs: 20_000 }));
    expect(fake.pending()).toBe(1);
  });
});
