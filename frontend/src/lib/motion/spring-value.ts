// One animated number that can be grabbed, dragged and retargeted at any moment
// (the `smooth-animation` skill, core/web.js, without the fling that Swara does not use).
// Create it once per element, draw in `onChange`, call `stop()` when the element goes away.
// Never put the number in component state: that would render on every frame.
import {
  presets,
  startMotion,
  motionAt,
  isAtRest,
  boundedPosition,
  unboundedPosition,
  boundedVelocity,
  type Motion,
  type Sample,
  type Spring,
} from './smooth';

export const prefersReducedMotion = (): boolean =>
  globalThis.matchMedia?.('(prefers-reduced-motion: reduce)').matches ?? false;

// One frame loop for every moving value.
const frames = (() => {
  const callbacks = new Set<() => void>();
  const run = () => {
    [...callbacks].forEach((f) => f());
    if (callbacks.size) requestAnimationFrame(run);
  };
  return {
    add(f: () => void) {
      if (!callbacks.size) requestAnimationFrame(run);
      callbacks.add(f);
    },
    remove: (f: () => void) => {
      callbacks.delete(f);
    },
  };
})();

export interface SpringValueOptions {
  /** default spring for to() */
  spring?: Spring;
  /** the distance that counts as arrived: 0.1 for px, about 0.001 for opacity or scale */
  epsilon?: number;
  /** limits. Dragging past them rubber-bands */
  min?: number;
  max?: number;
  /** size of the screen on this axis (d in the rubber band) */
  viewport?: () => number;
}

export interface ToOptions {
  /** start at this speed instead of the current one */
  velocity?: number;
  /** the same after a drag: the pointer's speed, slowed down here if it was past a limit */
  fingerVelocity?: number;
  spring?: Spring;
  onRest?: () => void;
}

export interface SpringValue {
  readonly x: number;
  readonly target: number;
  readonly moving: boolean;
  read(now?: number): Sample;
  /** Jump to `x` with no animation. */
  set(x: number): void;
  /** Spring to `target`, continuing at the current speed. */
  to(target: number, options?: ToOptions): void;
  /** Pointer down: freeze where it is right now, mid-flight included. */
  hold(): void;
  /** Pointer moved `distance` since hold(). */
  drag(distance: number): void;
  stop(): void;
}

export function createSpringValue(
  initial: number,
  onChange: (x: number) => void,
  options: SpringValueOptions = {},
): SpringValue {
  const { epsilon = 0.1, viewport = () => innerHeight } = options;
  const spring: Spring = options.spring ?? presets.smooth;
  const min = options.min ?? -Infinity;
  const max = options.max ?? Infinity;
  const clock = () => performance.now() / 1000;
  let x = initial;
  let target = initial;
  let moving = false;
  let motion: Motion | null = null;
  let grabbed = initial;
  let raw = initial;
  let onRest: (() => void) | undefined;

  const show = (next: number) => {
    x = next;
    onChange(next);
  };
  const stop = () => {
    frames.remove(tick);
    motion = null;
    moving = false;
  };
  const start = () => {
    if (!moving) frames.add(tick);
    moving = true;
  };

  function read(now = clock()): Sample {
    return motion ? motionAt(motion, now) : { x, v: 0 };
  }
  function tick() {
    const now = (globalThis.document?.timeline?.currentTime as number | null ?? performance.now()) / 1000;
    if (motion && !isAtRest(motion, now, epsilon)) return show(read(now).x);
    const done = onRest;
    onRest = undefined;
    stop();
    show(target);
    done?.();
  }

  const set = (next: number) => {
    stop();
    target = next;
    show(next);
  };

  return {
    get x() {
      return x;
    },
    get target() {
      return target;
    },
    get moving() {
      return moving;
    },
    read,
    stop,
    set,
    to(next, { velocity, fingerVelocity, spring: s = spring, onRest: done } = {}) {
      if (prefersReducedMotion()) {
        onRest = undefined;
        set(next);
        return done?.();
      }
      const now = clock();
      const sample = read(now);
      let speed = velocity ?? sample.v;
      if (fingerVelocity !== undefined) speed = boundedVelocity(fingerVelocity, raw, min, max, viewport());
      else if (velocity === undefined && !moving && s.impulse) speed = s.impulse * (next - sample.x);
      motion = startMotion(s, sample.x, next, speed, now);
      target = next;
      onRest = done;
      start();
    },
    hold() {
      set(read().x);
      grabbed = raw = unboundedPosition(x, min, max, viewport());
    },
    drag(distance) {
      raw = grabbed + distance;
      set(boundedPosition(raw, min, max, viewport()));
    },
  };
}

/** Pointer speed over the last 100 ms, in units per second. Holding still before release gives 0. */
export function createVelocityTracker(windowSeconds = 0.1) {
  let samples: { x: number; now: number }[] = [];
  return {
    add(x: number, now = performance.now() / 1000) {
      samples.push({ x, now });
      samples = samples.filter((s) => now - s.now <= windowSeconds);
    },
    read(now = performance.now() / 1000) {
      const recent = samples.filter((s) => now - s.now <= windowSeconds);
      if (recent.length < 2) return 0;
      return (recent[recent.length - 1].x - recent[0].x) / (now - recent[0].now);
    },
    reset() {
      samples = [];
    },
  };
}
