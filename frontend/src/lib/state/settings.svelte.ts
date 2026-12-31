// Settings from the backend, and the one that has a visible effect here: appearance.
import { api, type Appearance, type Settings } from '$lib/api';
import { ui } from './ui.svelte';

const root = document.documentElement;
const systemDark = matchMedia('(prefers-color-scheme: dark)');
// ?theme= pins the theme for pictures, whatever the setting says.
const pinned = new URLSearchParams(location.search).get('theme');

class SettingsStore {
  value = $state.raw<Settings>({
    appearance: 'auto',
    outputDeviceId: '',
    exclusive: false,
    normalization: false,
    resumeOnStart: true,
  });

  get appearance(): Appearance {
    const a = this.value.appearance;
    return a === 'light' || a === 'dark' ? a : 'auto';
  }

  /** Applies the theme to the document and remembers it for the next start's first frame. */
  applyAppearance() {
    const choice = pinned === 'light' || pinned === 'dark' ? pinned : this.appearance;
    const dark = choice === 'dark' || (choice === 'auto' && systemDark.matches);
    root.dataset.theme = dark ? 'dark' : 'light';
    try {
      localStorage.setItem('swara.appearance', this.appearance);
    } catch {
      // Without storage the first frame follows the system; nothing else is lost.
    }
  }

  set(next: Settings) {
    this.value = next;
    this.applyAppearance();
  }

  async update(patch: Partial<Settings>) {
    const before = this.value;
    // Show the change at once; put it back if the backend refuses.
    this.set({ ...before, ...patch });
    try {
      this.set(await api.settings.update({ ...before, ...patch }));
    } catch (error) {
      this.set(before);
      ui.report(error, () => void this.update(patch));
    }
  }
}

export const settings = new SettingsStore();

export async function loadSettings(): Promise<void> {
  api.events.on('settings:changed', (s) => settings.set(s));
  systemDark.addEventListener('change', () => settings.applyAppearance());
  settings.set(await api.settings.get());
}
