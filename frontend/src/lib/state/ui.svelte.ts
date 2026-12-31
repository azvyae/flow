// What is open, and what the user should be told. No data lives here.
export type PopoverId = 'signal' | 'output' | 'volume';
export type SettingsPane = 'general' | 'library' | 'playback' | 'spotify' | 'about';
export const settingsPanes: SettingsPane[] = ['general', 'library', 'playback', 'spotify', 'about'];

export interface Notice {
  id: number;
  message: string;
  /** shown as a "Try Again" button */
  retry?: () => void;
}

export interface MenuItem {
  label: string;
  action?: () => void;
  /** one level of submenu at most */
  items?: MenuItem[];
  /** draws a line above this item */
  separated?: boolean;
  checked?: boolean;
  destructive?: boolean;
}

export interface MenuRequest {
  items: MenuItem[];
  /** viewport point to open at */
  x: number;
  y: number;
  /** element to return focus to */
  origin: HTMLElement | null;
  /** accessible name of the menu */
  label: string;
}

export interface PromptRequest {
  title: string;
  label: string;
  value: string;
  confirm: string;
  onConfirm: (value: string) => void;
}

const params = new URLSearchParams(location.search);
const open = params.get('open') ?? '';
const paneParam = params.get('settings') as SettingsPane | null;

function remembered(key: string, fallback: boolean): boolean {
  try {
    const v = localStorage.getItem(key);
    return v === null ? fallback : v === '1';
  } catch {
    return fallback;
  }
}
function remember(key: string, value: string) {
  try {
    localStorage.setItem(key, value);
  } catch {
    // Not being able to remember a panel is not worth telling anyone.
  }
}

let noticeId = 0;

/** Below this window width the sidebar no longer fits beside the content and opens over it. */
export const NARROW = 900;

class Ui {
  /** the user's choice for a window wide enough to hold the sidebar */
  sidebar = $state(remembered('swara.sidebar', true));
  narrow = $state(window.innerWidth < NARROW);
  /** in a narrow window: the sidebar is open over the content */
  sidebarOver = $state(false);
  queue = $state(open === 'queue' || (open === '' && remembered('swara.queue', false)));
  popover = $state<PopoverId | null>(open === 'signal' || open === 'output' || open === 'volume' ? open : null);
  /** the open Settings pane, or null when Settings is closed */
  settings = $state<SettingsPane | null>(paneParam && settingsPanes.includes(paneParam) ? paneParam : null);
  lastPane: SettingsPane = 'general';
  notice = $state<Notice | null>(null);
  menu = $state<MenuRequest | null>(null);
  prompt = $state<PromptRequest | null>(null);
  /** bumped to ask the search field for focus */
  searchFocus = $state(0);

  get sidebarShown() {
    return this.narrow ? this.sidebarOver : this.sidebar;
  }
  toggleSidebar() {
    if (this.narrow) {
      this.sidebarOver = !this.sidebarOver;
      return;
    }
    this.sidebar = !this.sidebar;
    remember('swara.sidebar', this.sidebar ? '1' : '0');
  }
  toggleQueue() {
    this.queue = !this.queue;
    remember('swara.queue', this.queue ? '1' : '0');
  }
  togglePopover(id: PopoverId) {
    // One popover at a time: opening another closes the first.
    this.popover = this.popover === id ? null : id;
  }
  openSettings(pane?: SettingsPane) {
    this.popover = null;
    this.menu = null;
    // Settings reopens on the pane last used.
    this.settings = pane ?? this.lastPane;
    this.lastPane = this.settings;
  }
  closeSettings() {
    this.settings = null;
  }
  /** A non-blocking message with the error text, and a way to try again when there is one. */
  report(error: unknown, retry?: () => void) {
    const message = error instanceof Error ? error.message : String(error);
    this.notice = { id: ++noticeId, message, retry };
  }
  dismissNotice() {
    this.notice = null;
  }
  openMenu(event: MouseEvent | KeyboardEvent, items: MenuItem[], label: string) {
    event.preventDefault();
    const target = event.currentTarget instanceof HTMLElement ? event.currentTarget : null;
    let x = 0;
    let y = 0;
    if (event instanceof MouseEvent && (event.clientX || event.clientY)) {
      x = event.clientX;
      y = event.clientY;
    } else if (target) {
      const box = target.getBoundingClientRect();
      x = box.left + Math.min(box.width / 2, 120);
      y = box.bottom - 4;
    }
    this.popover = null;
    this.menu = { items, x, y, origin: target, label };
  }
  closeMenu() {
    this.menu = null;
  }
  ask(request: PromptRequest) {
    this.menu = null;
    this.prompt = request;
  }
}

export const ui = new Ui();
