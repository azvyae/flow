// The line of the app's icon, as a function. The page draws it still; main.js moves its numbers.

/** A sound wave between -1 and 1. `detail` is the fine part a lossy format leaves out. */
const sound = (x, detail) =>
    0.6 * Math.sin(x) + 0.24 * Math.sin(2.31 * x + 0.9) + detail * 0.15 * Math.sin(9.7 * x + 0.4);

const path = (points) => `M${points.map(([x, y]) => `${x.toFixed(1)} ${y.toFixed(1)}`).join("L")}`;

/** The hero's line across `width`, `phase` further along. */
export function heroLine(width, height, phase = 0) {
    const points = [];
    for (let x = 0; x <= width; x += 6) {
        const swell = 0.55 + 0.45 * Math.sin(x / 310 + 0.6);
        points.push([x, height / 2 + height * 0.42 * swell * Math.sin(x / 47 + phase)]);
    }
    return path(points);
}

export const STILL = { volume: 1, detail: 1, bass: 0, steps: 0 };

/**
 * The signal before and after Flow, each `width` wide. Both halves draw the same sound, so they are the same shape
 * whenever nothing changed it.
 */
export function signalLines(width, height, { volume, detail, bass, steps } = STILL) {
    const middle = height / 2;
    const at = (x) => sound((x / width) * 15, detail);
    const before = [];
    const after = [];
    for (let x = 0; x <= width; x += 3) {
        before.push([x, middle - at(x) * height * 0.42]);
        // Another sample rate is drawn as fewer, wider steps.
        const wide = 26;
        const held = at(Math.floor(x / wide) * wide);
        const heard = at(x) * (1 - steps) + held * steps;
        const lifted = heard * (1 - 0.35 * bass) + bass * 0.4 * Math.sin((x / width) * 15);
        after.push([x, middle - volume * lifted * height * 0.42]);
    }
    return [path(before), path(after)];
}
