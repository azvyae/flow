import { describe, expect, it } from 'vitest';
import { presets, retarget, rubberBand, springAt, startMotion, motionAt, isAtRest } from './smooth';
import { ios } from './ios';

// The checks the smooth-animation skill asks for: they catch a wrong unit, axis or sign.
describe('smooth-animation math', () => {
  it('rubber band matches UIKit', () => {
    expect(rubberBand(844, 844)).toBeCloseTo(299.48, 2);
    expect(rubberBand(16880, 844)).toBeCloseTo(773.67, 2);
    expect(rubberBand(-844, 844)).toBeCloseTo(-299.48, 2);
  });

  it('smooth spring from rest', () => {
    const s = springAt(presets.smooth, 0, 1, 0, 0.12);
    expect(s.x).toBeCloseTo(0.445, 3);
    expect(s.v).toBeCloseTo(4.19, 2);
  });

  it('keeps velocity when the target changes mid-flight', () => {
    const first = startMotion(presets.smooth, 0, 1, 0, 0);
    const before = motionAt(first, 0.12);
    const back = retarget(first, 0, 0.12);
    const after = motionAt(back, 0.12);
    expect(after.v).toBeCloseTo(before.v, 10);
    expect(after.x).toBeCloseTo(before.x, 10);
    // It keeps rising for a moment before it turns.
    expect(motionAt(back, 0.13).x).toBeGreaterThan(before.x);
    expect(motionAt(back, 2).x).toBeCloseTo(0, 3);
  });

  it('underdamped springs overshoot and still come to rest', () => {
    const m = startMotion(ios.popoverIn, 0, 1, 0, 0);
    let peak = 0;
    for (let t = 0; t < 1; t += 0.005) peak = Math.max(peak, motionAt(m, t).x);
    expect(peak).toBeGreaterThan(1);
    expect(peak).toBeLessThan(1.05);
    expect(isAtRest(m, 0.05, 0.001)).toBe(false);
    expect(isAtRest(m, 2, 0.001)).toBe(true);
  });
});
