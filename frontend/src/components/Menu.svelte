<!--
  The context menu. There is one, mounted once in App.svelte; anything can open it:
    oncontextmenu={(e) => ui.openMenu(e, items, 'Track')}
  Items follow the HIG for context menus: only what applies (nothing dimmed), no shortcuts,
  at most one level of submenu. Arrow keys, Home, End, typing a first letter, Enter and
  Escape all work; focus returns to where the menu was opened from.
-->
<script lang="ts">
  import { tick } from 'svelte';
  import { presence } from '$lib/motion/presence.svelte';
  import { ui, type MenuItem, type MenuRequest } from '$lib/state/ui.svelte';
  import Icon from './Icon.svelte';

  // The request is kept while the menu closes, so its items stay drawn during the motion.
  let shown = $state.raw<MenuRequest | null>(null);
  let root = $state<HTMLUListElement>();
  let left = $state(0);
  let top = $state(0);
  let originX = $state(0);
  let originY = $state(0);
  let sub = $state(-1);
  let subLeft = $state(false);
  const open = $derived(ui.menu !== null);

  $effect(() => {
    const request = ui.menu;
    if (!request) return;
    shown = request;
    sub = -1;
    left = request.x;
    top = request.y;
  });

  $effect(() => {
    if (!root || !ui.menu) return;
    const request = ui.menu;
    // Keep the menu inside the window: slide it left, or open it upwards.
    const w = root.offsetWidth;
    const h = root.offsetHeight;
    const x = Math.max(8, Math.min(request.x, window.innerWidth - w - 8));
    const y = request.y + h > window.innerHeight - 8 ? Math.max(8, request.y - h) : request.y;
    left = x;
    top = y;
    originX = request.x - x;
    originY = request.y - y;
    subLeft = x + w + 220 > window.innerWidth;
    void tick().then(() => items(root!)[0]?.focus({ preventScroll: true }));
  });

  const items = (list: HTMLElement) =>
    [...list.querySelectorAll<HTMLElement>(':scope > li > [role="menuitem"]')];

  function close(restoreFocus: boolean) {
    const origin = shown?.origin;
    ui.closeMenu();
    if (restoreFocus) origin?.focus({ preventScroll: true });
  }

  function activate(item: MenuItem, index: number, level: number) {
    if (item.items) {
      if (level === 0) void openSub(index);
      return;
    }
    close(true);
    item.action?.();
  }

  async function openSub(index: number) {
    sub = index;
    await tick();
    const list = root?.querySelector<HTMLElement>('.submenu');
    if (list) items(list)[0]?.focus({ preventScroll: true });
  }

  function onkeydown(event: KeyboardEvent) {
    const target = event.target as HTMLElement;
    const list = target.closest<HTMLElement>('[role="menu"]');
    if (!list) return;
    const all = items(list);
    const at = all.indexOf(target);
    const inSub = list.classList.contains('submenu');
    let to = -1;
    switch (event.key) {
      case 'ArrowDown':
        to = (at + 1) % all.length;
        break;
      case 'ArrowUp':
        to = (at - 1 + all.length) % all.length;
        break;
      case 'Home':
        to = 0;
        break;
      case 'End':
        to = all.length - 1;
        break;
      case 'ArrowRight':
        if (target.getAttribute('aria-haspopup')) target.click();
        break;
      case 'ArrowLeft':
        if (inSub) {
          const parent = root ? items(root)[sub] : undefined;
          sub = -1;
          parent?.focus();
        }
        break;
      case 'Escape':
        event.stopPropagation();
        if (inSub) {
          const parent = root ? items(root)[sub] : undefined;
          sub = -1;
          parent?.focus();
        } else {
          close(true);
        }
        break;
      case 'Tab':
        close(true);
        break;
      default:
        if (event.key.length === 1 && !event.metaKey && !event.ctrlKey && !event.altKey && event.key !== ' ') {
          // Type a letter to jump to the next item that starts with it.
          const letter = event.key.toLowerCase();
          const order = [...all.slice(at + 1), ...all.slice(0, at + 1)];
          order.find((el) => el.textContent?.trim().toLowerCase().startsWith(letter))?.focus();
        } else {
          return;
        }
    }
    event.preventDefault();
    if (to >= 0) all[to]?.focus();
  }
</script>

{#snippet row(item: MenuItem, index: number, level: number)}
  {#if item.separated && index > 0}
    <li class="separator" role="separator"></li>
  {/if}
  <li role="none">
    <button
      type="button"
      role="menuitem"
      tabindex="-1"
      class={{ destructive: item.destructive }}
      aria-haspopup={item.items ? 'menu' : undefined}
      aria-expanded={item.items ? sub === index : undefined}
      onclick={() => activate(item, index, level)}
      onpointerenter={(event) => {
        (event.currentTarget as HTMLElement).focus({ preventScroll: true });
        if (level === 0) sub = item.items ? index : -1;
      }}
    >
      <span class="check">{#if item.checked}<Icon name="check" size={12} />{/if}</span>
      <span class="label truncate">{item.label}</span>
      {#if item.items}<Icon name="caret-right" size={12} />{/if}
    </button>
    {#if item.items && level === 0 && sub === index}
      <ul class={['menu submenu', { left: subLeft }]} role="menu" aria-label={item.label}>
        {#each item.items as child, i (i)}
          {@render row(child, i, 1)}
        {/each}
      </ul>
    {/if}
  </li>
{/snippet}

{#if shown}
  <!-- The layer catches the click that dismisses the menu, so it does not also act below. -->
  <div
    class={['layer', { open }]}
    role="presentation"
    onpointerdown={(event) => {
      if (event.target === event.currentTarget) close(false);
    }}
    oncontextmenu={(event) => {
      event.preventDefault();
      if (event.target === event.currentTarget) close(false);
    }}
  >
    <ul
      bind:this={root}
      class="menu"
      role="menu"
      aria-label={shown.label}
      style:left="{left}px"
      style:top="{top}px"
      style:transform-origin="{originX}px {originY}px"
      {@attach presence(() => ({ open, onclosed: () => (shown = null), kind: 'menu' }))}
      {onkeydown}
    >
      {#each shown.items as item, i (i)}
        {@render row(item, i, 0)}
      {/each}
    </ul>
  </div>
{/if}

<style>
  .layer {
    position: fixed;
    inset: 0;
    z-index: 60;
    pointer-events: none;
  }
  .layer.open {
    pointer-events: auto;
  }
  .menu {
    position: fixed;
    min-width: 180px;
    max-width: 300px;
    padding: 5px;
    border-radius: var(--r-m);
    background: var(--bg-raised);
    box-shadow: var(--shadow-popover);
    opacity: 0;
    will-change: transform, opacity;
  }
  .submenu {
    position: absolute;
    left: calc(100% - 2px);
    top: -5px;
    opacity: 1;
    max-height: 60vh;
    overflow-y: auto;
  }
  .submenu.left {
    left: auto;
    right: calc(100% - 2px);
  }
  li {
    position: relative;
  }
  button {
    display: flex;
    align-items: center;
    gap: var(--s-2);
    width: 100%;
    height: 26px;
    padding: 0 var(--s-4) 0 var(--s-2);
    border-radius: 5px;
    font: var(--body);
    text-align: left;
  }
  .check {
    display: grid;
    place-items: center;
    flex: none;
    width: 14px;
  }
  .label {
    flex: 1;
  }
  /* The highlighted item is the focused one, pointer or keyboard, in the accent like a system menu. */
  button:focus,
  button[aria-expanded='true'] {
    background: var(--accent);
    color: var(--on-accent);
    outline: none;
  }
  .separator {
    height: 1px;
    margin: 5px var(--s-4);
    background: var(--separator);
  }
  @media (forced-colors: active) {
    .menu {
      border: 1px solid CanvasText;
    }
    button:focus,
    button[aria-expanded='true'] {
      background: Highlight;
      color: HighlightText;
      forced-color-adjust: none;
    }
  }
</style>
