// Drives headless Chrome over the DevTools protocol for the screenshot and performance
// scripts. It serves frontend/dist itself, uses a throwaway Chrome profile (never the
// user's own), and closes everything when done. Run it through scripts/capped:
//   scripts/capped bun run shots        (from frontend/, after a build)
//   scripts/capped bun run perf
import { join, normalize } from 'node:path';
import { homedir } from 'node:os';

const dist = join(import.meta.dir, '..', 'dist');
const profile = process.env.SWARA_CHROME_PROFILE ?? join(homedir(), '.cache', 'swara-work', 'frontend', 'chrome');

const types: Record<string, string> = {
  '.html': 'text/html; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.json': 'application/json',
};

function serveDist() {
  return Bun.serve({
    hostname: '127.0.0.1',
    port: 0,
    async fetch(request) {
      const path = normalize(decodeURIComponent(new URL(request.url).pathname));
      const file = Bun.file(join(dist, path === '/' ? 'index.html' : path));
      if (!path.includes('..') && (await file.exists())) {
        const ext = path === '/' ? '.html' : path.slice(path.lastIndexOf('.'));
        return new Response(file, { headers: { 'content-type': types[ext] ?? 'application/octet-stream' } });
      }
      return new Response('Not found', { status: 404 });
    },
  });
}

export interface Page {
  send<T = unknown>(method: string, params?: Record<string, unknown>): Promise<T>;
  /** Evaluates an expression in the page and returns its JSON value. */
  evaluate<T = unknown>(expression: string): Promise<T>;
  /** Loads a URL of the built app (path, query and hash) and waits until it has drawn. */
  open(url: string, viewport?: { width: number; height: number; scale?: number }): Promise<void>;
  /** Waits until an expression is truthy. */
  until(expression: string, timeoutMs?: number): Promise<void>;
  screenshot(file: string): Promise<number>;
  sleep(ms: number): Promise<void>;
}

export async function withChrome<T>(run: (page: Page) => Promise<T>): Promise<T> {
  const server = serveDist();
  const base = `http://127.0.0.1:${server.port}`;
  const chrome = Bun.spawn(
    [
      process.env.CHROME ?? 'google-chrome',
      '--headless=new',
      `--user-data-dir=${profile}`,
      '--no-first-run',
      '--no-default-browser-check',
      '--hide-scrollbars',
      '--mute-audio',
      '--disable-extensions',
      '--remote-debugging-port=0',
      '--window-size=1440,900',
      'about:blank',
    ],
    { stderr: 'pipe', stdout: 'ignore' },
  );

  try {
    // Chrome prints the address of its DevTools socket on stderr.
    let endpoint = '';
    const reader = chrome.stderr.getReader();
    const decoder = new TextDecoder();
    let text = '';
    const deadline = Date.now() + 20_000;
    while (!endpoint && Date.now() < deadline) {
      const { value, done } = await reader.read();
      if (done) break;
      text += decoder.decode(value);
      endpoint = text.match(/DevTools listening on (ws:\/\/\S+)/)?.[1] ?? '';
    }
    if (!endpoint) throw new Error(`Chrome did not start:\n${text}`);
    reader.releaseLock();

    const socket = new WebSocket(endpoint);
    await new Promise<void>((resolve, reject) => {
      socket.onopen = () => resolve();
      socket.onerror = () => reject(new Error('Could not connect to Chrome.'));
    });
    let nextId = 1;
    const waiting = new Map<number, { resolve: (v: unknown) => void; reject: (e: Error) => void }>();
    socket.onmessage = (event) => {
      const message = JSON.parse(String(event.data));
      const entry = waiting.get(message.id);
      if (!entry) return;
      waiting.delete(message.id);
      if (message.error) entry.reject(new Error(message.error.message));
      else entry.resolve(message.result);
    };
    let sessionId: string | undefined;
    const send = <R>(method: string, params: Record<string, unknown> = {}) =>
      new Promise<R>((resolve, reject) => {
        const id = nextId++;
        waiting.set(id, { resolve: resolve as (v: unknown) => void, reject });
        socket.send(JSON.stringify({ id, method, params, sessionId }));
      });

    const { targetId } = await send<{ targetId: string }>('Target.createTarget', { url: 'about:blank' });
    sessionId = (await send<{ sessionId: string }>('Target.attachToTarget', { targetId, flatten: true })).sessionId;
    await send('Page.enable');
    await send('Runtime.enable');

    const sleep = (ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms));
    const evaluate = async <R>(expression: string) => {
      const out = await send<{ result: { value: R }; exceptionDetails?: { text: string } }>('Runtime.evaluate', {
        expression,
        returnByValue: true,
        awaitPromise: true,
      });
      if (out.exceptionDetails) throw new Error(`${out.exceptionDetails.text}: ${expression}`);
      return out.result.value;
    };
    const until = async (expression: string, timeoutMs = 15_000) => {
      const end = Date.now() + timeoutMs;
      while (Date.now() < end) {
        if (await evaluate<boolean>(`Boolean(${expression})`)) return;
        await sleep(50);
      }
      throw new Error(`Timed out waiting for: ${expression}`);
    };

    const page: Page = {
      send,
      evaluate,
      until,
      sleep,
      async open(url, viewport = { width: 1440, height: 900 }) {
        await send('Emulation.setDeviceMetricsOverride', {
          width: viewport.width,
          height: viewport.height,
          deviceScaleFactor: viewport.scale ?? 1,
          mobile: false,
        });
        // A fresh document each time, so one picture never inherits state from the last.
        await send('Page.navigate', { url: 'about:blank' });
        await send('Page.navigate', { url: base + url });
        await until(`document.documentElement.dataset.ready === 'true'`);
        // Let images decode and springs come to rest.
        await sleep(700);
      },
      async screenshot(file) {
        const { data } = await send<{ data: string }>('Page.captureScreenshot', { format: 'png', optimizeForSpeed: false });
        const bytes = Buffer.from(data, 'base64');
        await Bun.write(file, bytes);
        return bytes.length;
      },
    };
    const result = await run(page);
    socket.close();
    return result;
  } finally {
    chrome.kill();
    await chrome.exited;
    await server.stop(true);
  }
}
