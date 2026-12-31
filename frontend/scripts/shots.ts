// Takes the pictures in docs/screenshots from the built app and the mock backend.
//   scripts/capped bun run shots            every picture
//   scripts/capped bun run shots albums     only the ones whose name contains "albums"
import { join } from 'node:path';
import { mkdir } from 'node:fs/promises';
import { withChrome, type Page } from './chrome';

const out = process.env.SWARA_SHOTS ?? join(import.meta.dir, '..', '..', 'docs', 'screenshots');
const filter = process.argv[2] ?? '';

interface Shot {
  name: string;
  /** query string without theme */
  query?: string;
  hash?: string;
  /** light and dark by default */
  themes?: ('light' | 'dark')[];
  width?: number;
  height?: number;
  /** runs in the page once it is ready, before the picture */
  act?: (page: Page) => Promise<void>;
}

const press = (key: string, code = key) => async (page: Page) => {
  await page.send('Input.dispatchKeyEvent', { type: 'keyDown', key, code });
  await page.send('Input.dispatchKeyEvent', { type: 'keyUp', key, code });
};

const album = '/library/album/local%3Aalbum%3A2';

const shots: Shot[] = [
  { name: 'albums-linux', query: 'os=linux', hash: '/library/albums' },
  { name: 'albums-darwin', query: 'os=darwin', hash: '/library/albums' },
  { name: 'albums-windows', query: 'os=windows', hash: '/library/albums' },
  { name: 'album', query: 'os=darwin', hash: album },
  { name: 'songs', query: 'os=darwin', hash: '/library/songs' },
  { name: 'artists', query: 'os=darwin', hash: '/library/artists' },
  { name: 'playlist', query: 'os=darwin', hash: '/playlist/local%3Aplaylist%3A2' },
  { name: 'search', query: 'os=darwin', hash: '/search?q=lantern' },
  { name: 'signal-path', query: 'os=darwin&open=signal&play=1', hash: album },
  { name: 'signal-path-bluetooth', query: 'os=linux&open=signal&device=bt', hash: album },
  { name: 'signal-path-resampled', query: 'os=windows&open=signal&device=builtin&exclusive=0', hash: album, themes: ['light'] },
  { name: 'queue', query: 'os=darwin&open=queue', hash: album },
  { name: 'output', query: 'os=darwin&open=output', hash: '/library/albums' },
  { name: 'settings-library', query: 'os=darwin&settings=library', hash: '/library/albums' },
  { name: 'settings-playback', query: 'os=linux&settings=playback', hash: '/library/albums', themes: ['light'] },
  { name: 'first-run', query: 'os=darwin&state=empty', hash: '/library/albums' },
  { name: 'first-run-scanning', query: 'os=linux&state=scanning', hash: '/library/albums' },
  { name: 'error', query: 'os=darwin&state=error', hash: '/library/songs', themes: ['light'] },
  {
    name: 'context-menu',
    query: 'os=darwin',
    hash: '/library/songs',
    themes: ['light'],
    act: async (page) => {
      const at = await page.evaluate<{ x: number; y: number }>(
        `(() => { const r = document.querySelectorAll('.song-row')[6].getBoundingClientRect(); return { x: r.left + 180, y: r.top + 16 }; })()`,
      );
      await page.send('Input.dispatchMouseEvent', { type: 'mousePressed', x: at.x, y: at.y, button: 'right', clickCount: 1 });
      await page.send('Input.dispatchMouseEvent', { type: 'mouseReleased', x: at.x, y: at.y, button: 'right', clickCount: 1 });
      await page.sleep(300);
      await press('ArrowDown')(page);
      await press('ArrowDown')(page);
      await press('ArrowDown')(page);
      await press('ArrowRight')(page);
    },
  },
  {
    name: 'focus-keyboard',
    query: 'os=darwin',
    hash: '/library/albums',
    themes: ['dark'],
    act: async (page) => {
      // Tab into the grid, then walk it with the arrow keys.
      await page.evaluate(`document.querySelector('[role="grid"]').focus({ focusVisible: true })`);
      await press('ArrowRight')(page);
      await press('ArrowRight')(page);
      await press('ArrowDown')(page);
    },
  },
  { name: 'narrow', query: 'os=windows', hash: '/library/songs', themes: ['light'], width: 800, height: 600 },
];

await mkdir(out, { recursive: true });
await withChrome(async (page) => {
  for (const shot of shots) {
    if (filter && !shot.name.includes(filter)) continue;
    for (const theme of shot.themes ?? ['light', 'dark']) {
      const url = `/?${shot.query ? shot.query + '&' : ''}theme=${theme}#${shot.hash ?? '/library/albums'}`;
      await page.open(url, { width: shot.width ?? 1440, height: shot.height ?? 900 });
      if (shot.act) {
        await shot.act(page);
        await page.sleep(600);
      }
      const file = join(out, `${shot.name}-${theme}.png`);
      const bytes = await page.screenshot(file);
      console.log(`${shot.name}-${theme}.png  ${(bytes / 1024).toFixed(0)} kB`);
    }
  }
});
