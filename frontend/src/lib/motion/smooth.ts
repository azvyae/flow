// The math of the `smooth-animation` skill (core/smooth.js), typed. Do not retune it here:
// the numbers are tested upstream and again in smooth.test.ts.
//   1. Rubber band: offset = (1 - 1 / (c*x/d + 1)) * d
//   2. Spring:      m*x'' = -k*x - b*x'   (solved exactly, so any frame rate gives the same motion)
//   3. Decay:       v(t) = v0 * rate^(1000*t)
// Positions are in any unit (px, 0..1), time is in seconds, velocity is units per second.

export interface Spring {
  response: number;
  dampingRatio: number;
  /** Starting speed in "travels per second", used when the motion begins from rest. */
  impulse?: number;
}

export interface Motion {
  spring: Spring;
  from: number;
  velocity: number;
  to: number;
  startedAt: number;
}

export interface Sample {
  x: number;
  v: number;
}

// ---------------------------------------------------------------- rubber band

/** How far the content moves when the finger is `x` past the edge. `d` is the viewport size on that axis. */
export function rubberBand(x: number, d: number, c = 0.55): number {
  if (Math.abs(d) < Number.EPSILON) return 0;
  const pull = Math.abs(x);
  return Math.sign(x) * (1 - 1 / ((c * pull) / d + 1)) * d;
}

/** The finger distance that shows as `offset`. Use it when content is grabbed while already past the edge. */
export function rubberBandInverse(offset: number, d: number, c = 0.55): number {
  if (Math.abs(d) < Number.EPSILON) return 0;
  const shown = Math.min(Math.abs(offset), d * 0.999); // the curve never reaches d
  return (Math.sign(offset) * shown * d) / (c * (d - shown));
}

/** Content speed / finger speed at finger distance `x`. Multiply the release velocity by this. */
export function rubberBandSlope(x: number, d: number, c = 0.55): number {
  if (Math.abs(d) < Number.EPSILON) return 0;
  const q = (c * Math.abs(x)) / d + 1;
  return c / (q * q);
}

/** Finger position -> shown position: 1:1 inside [min, max], rubber band outside. */
export function boundedPosition(raw: number, min: number, max: number, d: number, c = 0.55): number {
  if (raw > max) return max + rubberBand(raw - max, d, c);
  if (raw < min) return min + rubberBand(raw - min, d, c);
  return raw;
}

/** Shown position -> finger position. Exact inverse of boundedPosition. */
export function unboundedPosition(shown: number, min: number, max: number, d: number, c = 0.55): number {
  if (shown > max) return max + rubberBandInverse(shown - max, d, c);
  if (shown < min) return min + rubberBandInverse(shown - min, d, c);
  return shown;
}

/** Finger velocity -> shown velocity at finger position `raw`. */
export function boundedVelocity(velocity: number, raw: number, min: number, max: number, d: number, c = 0.55): number {
  if (raw > max) return velocity * rubberBandSlope(raw - max, d, c);
  if (raw < min) return velocity * rubberBandSlope(raw - min, d, c);
  return velocity;
}

// ---------------------------------------------------------------------- decay

/** Where a throw would come to rest. Pick the snap point nearest to this, not nearest to the finger. */
export function project(from: number, velocity: number, rate = 0.998): number {
  return from + ((velocity / 1000) * rate) / (1 - rate);
}

// --------------------------------------------------------------------- spring

/** SwiftUI's presets. Same spring, different friction. */
export const presets = {
  smooth: { response: 0.5, dampingRatio: 1 },
  snappy: { response: 0.5, dampingRatio: 0.85 },
  bouncy: { response: 0.5, dampingRatio: 0.7 },
} satisfies Record<string, Spring>;

/** Exact position and velocity `t` seconds after leaving `from` at `velocity`, heading to `to`. */
export function springAt(spring: Spring, from: number, to: number, velocity: number, t: number): Sample {
  const w = (2 * Math.PI) / spring.response;
  const z = spring.dampingRatio;
  const x0 = from - to; // displacement from rest
  if (t <= 0) return { x: from, v: velocity };

  if (Math.abs(z - 1) < 1e-6) {
    const c = velocity + w * x0;
    const e = Math.exp(-w * t);
    return { x: to + (x0 + c * t) * e, v: (velocity - w * c * t) * e };
  }
  if (z < 1) {
    const wd = w * Math.sqrt(1 - z * z);
    const e = Math.exp(-z * w * t);
    const cos = Math.cos(wd * t);
    const sin = Math.sin(wd * t);
    const s = (velocity + z * w * x0) / wd;
    return {
      x: to + e * (x0 * cos + s * sin),
      v: e * (velocity * cos - (x0 * wd + z * w * s) * sin),
    };
  }
  const root = w * Math.sqrt(z * z - 1);
  const slow = -z * w + root;
  const fast = -z * w - root;
  const b = (slow * x0 - velocity) / (slow - fast);
  const a = x0 - b;
  const ea = a * Math.exp(slow * t);
  const eb = b * Math.exp(fast * t);
  return { x: to + ea + eb, v: slow * ea + fast * eb };
}

// ------------------------------------------------- a motion you can interrupt

/** A motion is plain data. */
export function startMotion(spring: Spring, from: number, to: number, velocity: number, now: number): Motion {
  return { spring, from, velocity, to, startedAt: now };
}

/** Position and velocity of a motion at time `now` (seconds). */
export function motionAt(motion: Motion, now: number): Sample {
  return springAt(motion.spring, motion.from, motion.to, motion.velocity, now - motion.startedAt);
}

/** Change the target mid-flight. Position and velocity carry over, so nothing jumps. */
export function retarget(motion: Motion, to: number, now: number, spring: Spring = motion.spring): Motion {
  const { x, v } = motionAt(motion, now);
  return startMotion(spring, x, to, v, now);
}

/**
 * True once the motion stays within `epsilon` of its target for good.
 * It measures total energy, which only ever falls, so a bounce crossing the target does not end it early.
 */
export function isAtRest(motion: Motion, now: number, epsilon = 0.1): boolean {
  const { x, v } = motionAt(motion, now);
  const w = (2 * Math.PI) / motion.spring.response;
  return Math.hypot(x - motion.to, v / w) < epsilon;
}
