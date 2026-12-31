// Commands: one name per thing the user can ask for, whichever way they ask.
// The native macOS menu sends these names as the Wails event "menu"; the keyboard handler
// produces the same names; both end up in one dispatcher, which drops the second copy
// when the same command arrives from both within a moment. Tested in commands.test.ts.
import type { MenuCommand } from './api/types';

/** Every MenuCommand, plus the two that only the keyboard produces. */
export type Command = MenuCommand | 'play-selection' | 'escape';

export type Origin = 'menu' | 'key' | 'ui';

export interface KeyLike {
  key: string;
  metaKey: boolean;
  ctrlKey: boolean;
  altKey: boolean;
  shiftKey: boolean;
}

export interface KeyContext {
  /** 'darwin' uses Command, everything else Control */
  os: string;
  /** focus is in a text field: plain keys belong to the text */
  typing: boolean;
  /** focus is on a control that uses Space itself (button, slider, switch, menu item) */
  onControl: boolean;
}

/**
 * The command for a key press, or null when the key is not a shortcut here.
 * Enter is not global: lists turn it into `play-selection` themselves.
 */
export function commandForKey(e: KeyLike, { os, typing, onControl }: KeyContext): Command | null {
  const mod = os === 'darwin' ? e.metaKey && !e.ctrlKey : e.ctrlKey && !e.metaKey;
  if (mod && !e.altKey && !e.shiftKey) {
    switch (e.key) {
      case 'f':
      case 'F':
        return 'search';
      case ',':
        return 'settings';
      case 'ArrowRight':
        return typing ? null : 'next';
      case 'ArrowLeft':
        return typing ? null : 'previous';
      case 'ArrowUp':
        return 'volume-up';
      case 'ArrowDown':
        return 'volume-down';
      case '[':
        return 'go-back';
      case ']':
        return 'go-forward';
    }
    return null;
  }
  if (e.metaKey || e.ctrlKey || e.altKey) return null;
  if (e.key === ' ' && !typing && !onControl) return 'toggle-play';
  return null;
}

export interface Dispatcher {
  /** Runs the command unless it is the echo of one that just ran from another origin. */
  dispatch(command: Command, origin: Origin): boolean;
}

/**
 * `window` is how long (ms) a command from one origin shadows the same command from
 * another. A real second press comes from the same origin, so key repeat still works.
 */
export function createDispatcher(
  run: (command: Command) => void,
  now: () => number = () => performance.now(),
  window = 250,
): Dispatcher {
  let last: { command: Command; origin: Origin; at: number } | null = null;
  return {
    dispatch(command, origin) {
      const at = now();
      if (last && last.command === command && last.origin !== origin && at - last.at < window) {
        // Keep the first origin on record, so a third copy is still recognised.
        return false;
      }
      last = { command, origin, at };
      run(command);
      return true;
    },
  };
}

/** The shortcut for a command, written for the platform ("⌘F" or "Ctrl+F"). Used in tooltips. */
export function shortcutLabel(command: Command, os: string): string {
  const mac = os === 'darwin';
  const mod = (key: string) => (mac ? `\u2318${key}` : `Ctrl+${key}`);
  switch (command) {
    case 'search':
      return mod('F');
    case 'settings':
      return mod(',');
    case 'next':
      return mod('\u2192');
    case 'previous':
      return mod('\u2190');
    case 'volume-up':
      return mod('\u2191');
    case 'volume-down':
      return mod('\u2193');
    case 'go-back':
      return mod('[');
    case 'go-forward':
      return mod(']');
    case 'toggle-play':
      return 'Space';
    default:
      return '';
  }
}
