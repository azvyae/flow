// Where the app runs. Known before first paint from index.html; confirmed by AppService.Info.
import { api, isWails, type AppInfo } from '$lib/api';

const root = document.documentElement;
const params = new URLSearchParams(location.search);

export const platform = $state({
  /** darwin, windows or linux */
  os: root.dataset.os ?? 'linux',
  /** true inside the app, false in a browser (where the mock backend answers) */
  wails: isWails(),
  info: null as AppInfo | null,
});

if (platform.wails) root.dataset.wails = '';
// The system accent is used inside the app. In a browser the mock keeps Swara's own accent
// so pictures are the same on every machine, unless ?accent=system asks otherwise.
if (platform.wails || params.get('accent') === 'system') root.dataset.accent = 'system';

export async function loadPlatform(): Promise<void> {
  const info = await api.app.info();
  platform.info = info;
  if (info.os && info.os !== platform.os) {
    platform.os = info.os;
    root.dataset.os = info.os;
  }
  try {
    if (platform.wails) localStorage.setItem('swara.os', info.os);
  } catch {
    // Storage can be unavailable; the next start then guesses the platform for one frame.
  }
}

/** The primary modifier, for labels. */
export const isMac = () => platform.os === 'darwin';
