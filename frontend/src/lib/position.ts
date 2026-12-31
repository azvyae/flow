// Playback position without polling. The backend sends (positionMs, positionAt) only when
// something changes; between those moments the position is worked out from the clock.
// One loop serves every subscriber and runs only while a track is playing and the
// window is visible. Tested in position.test.ts.
import type { PlaybackState } from './api/types';

export type PositionState = Pick<PlaybackState, 'status' | 'positionMs' | 'positionAt' | 'durationMs'>;

/** Where playback is at `now` (Unix ms), given the last state the backend sent. */
export function positionAt(state: PositionState | null | undefined, now: number): number {
  if (!state) return 0;
  const elapsed = state.status === 'playing' ? Math.max(0, now - state.positionAt) : 0;
  const position = state.positionMs + elapsed;
  const limit = state.durationMs > 0 ? state.durationMs : Infinity;
  return Math.max(0, Math.min(position, limit));
}

/** Position as a fraction of the duration, 0..1. */
export function progressOf(state: PositionState | null | undefined, now: number): number {
  if (!state || state.durationMs <= 0) return 0;
  return positionAt(state, now) / state.durationMs;
}

/** What the loop needs from its surroundings. The defaults use the browser; tests pass fakes. */
export interface TickerEnv {
  now(): number;
  requestFrame(callback: () => void): number;
  cancelFrame(handle: number): void;
  isVisible(): boolean;
  /** Calls `callback` when visibility changes; returns the function that stops listening. */
  onVisibilityChange(callback: () => void): () => void;
}

export const browserEnv: TickerEnv = {
  now: () => Date.now(),
  // Ten steps a second: the bar moves a few pixels per second, and a repaint at every
  // refresh of a 100 Hz screen cost more CPU than decoding the music.
  requestFrame: (callback) => window.setTimeout(callback, 100),
  cancelFrame: (handle) => window.clearTimeout(handle),
  isVisible: () => document.visibilityState === 'visible',
  onVisibilityChange(callback) {
    document.addEventListener('visibilitychange', callback);
    return () => document.removeEventListener('visibilitychange', callback);
  },
};

export interface PositionTicker {
  /** Give it every new playback state. */
  setState(state: PositionState | null): void;
  /** `listener(positionMs)` runs once now, then on every step while playing and visible. */
  subscribe(listener: (positionMs: number) => void): () => void;
  /** The position right now. */
  current(): number;
  /** True while a step is scheduled. */
  readonly running: boolean;
}

export function createPositionTicker(env: TickerEnv = browserEnv): PositionTicker {
  let state: PositionState | null = null;
  let frame = 0;
  let stopWatching: (() => void) | null = null;
  const listeners = new Set<(positionMs: number) => void>();

  const current = () => positionAt(state, env.now());
  const emit = () => {
    const position = current();
    listeners.forEach((listener) => listener(position));
  };
  const wanted = () => state?.status === 'playing' && listeners.size > 0 && env.isVisible();

  function loop() {
    frame = 0;
    emit();
    if (wanted()) frame = env.requestFrame(loop);
  }

  function sync() {
    if (wanted()) {
      if (!frame) frame = env.requestFrame(loop);
    } else if (frame) {
      env.cancelFrame(frame);
      frame = 0;
    }
  }

  function onVisibility() {
    // Coming back: draw the true position at once, then resume the loop.
    if (env.isVisible()) emit();
    sync();
  }

  return {
    setState(next) {
      state = next;
      emit();
      sync();
    },
    subscribe(listener) {
      listeners.add(listener);
      if (listeners.size === 1) stopWatching = env.onVisibilityChange(onVisibility);
      listener(current());
      sync();
      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          stopWatching?.();
          stopWatching = null;
        }
        sync();
      };
    },
    current,
    get running() {
      return frame !== 0;
    },
  };
}
