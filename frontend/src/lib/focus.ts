// Keyboard focus helpers shared by popovers, menus, dialogs and lists.

const focusable =
  'button:not(:disabled), [href], input:not(:disabled), select:not(:disabled), [tabindex]:not([tabindex="-1"])';

export function focusables(root: HTMLElement): HTMLElement[] {
  return [...root.querySelectorAll<HTMLElement>(focusable)].filter((el) => el.offsetParent !== null || el === document.activeElement);
}

/** Keeps Tab inside `root`. Call from its keydown handler. */
export function trapTab(event: KeyboardEvent, root: HTMLElement) {
  if (event.key !== 'Tab') return;
  const items = focusables(root);
  if (items.length === 0) {
    event.preventDefault();
    root.focus();
    return;
  }
  const first = items[0];
  const last = items[items.length - 1];
  const active = document.activeElement;
  if (event.shiftKey && (active === first || active === root)) {
    event.preventDefault();
    last.focus();
  } else if (!event.shiftKey && active === last) {
    event.preventDefault();
    first.focus();
  }
}

/**
 * Attachment: arrow keys move focus among the children that match `selector`, and only
 * one of them is in the Tab order (roving tabindex). For sidebars, tab lists, radio groups.
 *   <nav {@attach roving({ selector: '.item' })}>
 */
export function roving(options: { selector: string; horizontal?: boolean }) {
  return (node: HTMLElement) => attachRoving(node, options);
}

function attachRoving(node: HTMLElement, options: { selector: string; horizontal?: boolean }) {
  const items = () => [...node.querySelectorAll<HTMLElement>(options.selector)].filter((el) => !el.hasAttribute('disabled'));

  function sync(current?: HTMLElement) {
    const list = items();
    const chosen =
      current ??
      list.find((el) => el.getAttribute('aria-current') === 'page' || el.getAttribute('aria-selected') === 'true' || el.getAttribute('aria-checked') === 'true') ??
      list.find((el) => el.getAttribute('tabindex') === '0') ??
      list[0];
    for (const el of list) el.tabIndex = el === chosen ? 0 : -1;
  }

  function onKeydown(event: KeyboardEvent) {
    const list = items();
    const at = list.indexOf(document.activeElement as HTMLElement);
    if (at < 0 || event.metaKey || event.ctrlKey || event.altKey) return;
    const previous = options.horizontal ? 'ArrowLeft' : 'ArrowUp';
    const next = options.horizontal ? 'ArrowRight' : 'ArrowDown';
    let to = at;
    if (event.key === next) to = Math.min(list.length - 1, at + 1);
    else if (event.key === previous) to = Math.max(0, at - 1);
    else if (event.key === 'Home') to = 0;
    else if (event.key === 'End') to = list.length - 1;
    else return;
    event.preventDefault();
    if (to !== at) {
      sync(list[to]);
      list[to].focus();
    }
  }
  function onFocusin(event: FocusEvent) {
    const target = (event.target as HTMLElement).closest<HTMLElement>(options.selector);
    if (target && node.contains(target)) sync(target);
  }

  node.addEventListener('keydown', onKeydown);
  node.addEventListener('focusin', onFocusin);
  // Children arrive and leave (playlists are added); keep exactly one in the Tab order.
  const observer = new MutationObserver((records) => {
    // A new selection takes the tab stop, unless focus is inside (then the focused item keeps it).
    const selectionChanged = records.some((r) => r.type === 'attributes');
    const inside = node.contains(document.activeElement);
    sync(selectionChanged && !inside ? undefined : items().find((el) => el.getAttribute('tabindex') === '0'));
  });
  observer.observe(node, {
    childList: true,
    subtree: true,
    attributes: true,
    attributeFilter: ['aria-current', 'aria-selected', 'aria-checked'],
  });
  sync();

  return () => {
    node.removeEventListener('keydown', onKeydown);
    node.removeEventListener('focusin', onFocusin);
    observer.disconnect();
  };
}

/** True when plain keys belong to the focused element's text. */
export function isTyping(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  if (target.isContentEditable) return true;
  if (target instanceof HTMLTextAreaElement) return true;
  if (target instanceof HTMLInputElement) return !['checkbox', 'radio', 'range', 'button'].includes(target.type);
  return false;
}

/** True when the focused element uses Space itself. */
export function usesSpace(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  return Boolean(
    target.closest('button, a[href], select, summary, [role="button"], [role="slider"], [role="switch"], [role="menuitem"], [role="tab"], [role="radio"]'),
  );
}
