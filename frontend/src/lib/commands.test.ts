import { describe, expect, it } from 'vitest';
import { commandForKey, createDispatcher, shortcutLabel, type Command, type KeyLike } from './commands';

const key = (k: string, mods: Partial<KeyLike> = {}): KeyLike => ({
  key: k,
  metaKey: false,
  ctrlKey: false,
  altKey: false,
  shiftKey: false,
  ...mods,
});
const idle = { typing: false, onControl: false };

describe('commandForKey', () => {
  it('uses Command on macOS and Control elsewhere', () => {
    expect(commandForKey(key('f', { metaKey: true }), { os: 'darwin', ...idle })).toBe('search');
    expect(commandForKey(key('f', { ctrlKey: true }), { os: 'darwin', ...idle })).toBeNull();
    expect(commandForKey(key('f', { ctrlKey: true }), { os: 'linux', ...idle })).toBe('search');
    expect(commandForKey(key('f', { ctrlKey: true }), { os: 'windows', ...idle })).toBe('search');
    expect(commandForKey(key('f', { metaKey: true }), { os: 'windows', ...idle })).toBeNull();
  });

  it('maps every shortcut', () => {
    const ctx = { os: 'linux', ...idle };
    const mod = { ctrlKey: true };
    expect(commandForKey(key(',', mod), ctx)).toBe('settings');
    expect(commandForKey(key('ArrowRight', mod), ctx)).toBe('next');
    expect(commandForKey(key('ArrowLeft', mod), ctx)).toBe('previous');
    expect(commandForKey(key('ArrowUp', mod), ctx)).toBe('volume-up');
    expect(commandForKey(key('ArrowDown', mod), ctx)).toBe('volume-down');
    expect(commandForKey(key('[', mod), ctx)).toBe('go-back');
    expect(commandForKey(key(']', mod), ctx)).toBe('go-forward');
    expect(commandForKey(key(' '), ctx)).toBe('toggle-play');
  });

  it('leaves Space to text fields and to controls that use it', () => {
    expect(commandForKey(key(' '), { os: 'linux', typing: true, onControl: false })).toBeNull();
    expect(commandForKey(key(' '), { os: 'linux', typing: false, onControl: true })).toBeNull();
  });

  it('leaves word movement to text fields', () => {
    const typing = { os: 'linux', typing: true, onControl: false };
    expect(commandForKey(key('ArrowLeft', { ctrlKey: true }), typing)).toBeNull();
    expect(commandForKey(key('ArrowRight', { ctrlKey: true }), typing)).toBeNull();
    expect(commandForKey(key('f', { ctrlKey: true }), typing)).toBe('search');
  });

  it('ignores other modifier combinations and plain keys', () => {
    const ctx = { os: 'linux', ...idle };
    expect(commandForKey(key('f', { ctrlKey: true, shiftKey: true }), ctx)).toBeNull();
    expect(commandForKey(key('f', { ctrlKey: true, altKey: true }), ctx)).toBeNull();
    expect(commandForKey(key('f'), ctx)).toBeNull();
    expect(commandForKey(key('Enter'), ctx)).toBeNull();
    expect(commandForKey(key(' ', { altKey: true }), ctx)).toBeNull();
  });
});

describe('createDispatcher', () => {
  function setup() {
    let time = 0;
    const ran: Command[] = [];
    const d = createDispatcher((c) => ran.push(c), () => time);
    return { d, ran, at: (t: number) => (time = t) };
  }

  it('runs a command once when the menu and the keyboard both report it', () => {
    const { d, ran, at } = setup();
    at(1000);
    expect(d.dispatch('toggle-play', 'key')).toBe(true);
    at(1004);
    expect(d.dispatch('toggle-play', 'menu')).toBe(false);
    expect(ran).toEqual(['toggle-play']);
  });

  it('works in the other order too', () => {
    const { d, ran, at } = setup();
    at(1000);
    d.dispatch('next', 'menu');
    at(1030);
    d.dispatch('next', 'key');
    expect(ran).toEqual(['next']);
  });

  it('lets a held key repeat', () => {
    const { d, ran, at } = setup();
    at(1000);
    d.dispatch('volume-up', 'key');
    at(1033);
    d.dispatch('volume-up', 'key');
    at(1066);
    d.dispatch('volume-up', 'key');
    expect(ran.length).toBe(3);
  });

  it('drops the echo of every repeat while a key is held', () => {
    const { d, ran, at } = setup();
    for (let i = 0; i < 3; i++) {
      at(1000 + i * 40);
      d.dispatch('volume-up', 'key');
      at(1002 + i * 40);
      d.dispatch('volume-up', 'menu');
    }
    expect(ran.length).toBe(3);
  });

  it('runs a different command at once', () => {
    const { d, ran, at } = setup();
    at(1000);
    d.dispatch('next', 'key');
    at(1001);
    d.dispatch('previous', 'menu');
    expect(ran).toEqual(['next', 'previous']);
  });

  it('runs the same command again after the window has passed', () => {
    const { d, ran, at } = setup();
    at(1000);
    d.dispatch('toggle-play', 'key');
    at(1400);
    d.dispatch('toggle-play', 'menu');
    expect(ran).toEqual(['toggle-play', 'toggle-play']);
  });
});

describe('shortcutLabel', () => {
  it('writes shortcuts the way the platform does', () => {
    expect(shortcutLabel('search', 'darwin')).toBe('\u2318F');
    expect(shortcutLabel('search', 'linux')).toBe('Ctrl+F');
    expect(shortcutLabel('toggle-play', 'windows')).toBe('Space');
    expect(shortcutLabel('about', 'darwin')).toBe('');
  });
});
