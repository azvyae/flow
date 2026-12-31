<!--
  A popover: a small transient panel that opens out of the control that owns it, points
  at it, and closes on Escape, on a click outside, or when its owner is clicked again.
    <button bind:this={anchor} aria-expanded={open} onclick={toggle}>…</button>
    <Popover {open} {anchor} label="Output" onclose={() => (open = false)}>…</Popover>
  One popover at a time: the owner keeps `open` in ui.popover.
-->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import { tick } from 'svelte';
  import { presence } from '$lib/motion/presence.svelte';
  import { trapTab } from '$lib/focus';

  interface Props {
    open: boolean;
    anchor: HTMLElement | null | undefined;
    label: string;
    width?: number;
    onclose: () => void;
    children: Snippet;
  }
  let { open, anchor, label, width = 320, onclose, children }: Props = $props();

  let mounted = $state(false);
  let panel = $state<HTMLDivElement>();
  let left = $state(0);
  let top = $state(0);
  let arrow = $state(0);
  let room = $state(560);
  const margin = 8;
  const gap = 10;

  function place() {
    if (!anchor || !panel) return;
    const box = anchor.getBoundingClientRect();
    const w = panel.offsetWidth;
    const centre = box.left + box.width / 2;
    left = Math.round(Math.max(margin, Math.min(window.innerWidth - w - margin, centre - w / 2)));
    top = Math.round(box.bottom + gap);
    room = Math.max(160, window.innerHeight - top - margin);
    // The arrow points at the middle of the control, wherever the panel had to shift to.
    arrow = Math.round(Math.max(18, Math.min(w - 18, centre - left)));
  }

  $effect(() => {
    if (open) mounted = true;
  });

  $effect(() => {
    if (!panel || !open) return;
    place();
    // Focus moves into the popover, as it does for a system one; Tab then reaches its controls.
    void tick().then(() => panel?.focus({ preventScroll: true }));
    const onResize = () => place();
    const onPointer = (event: PointerEvent) => {
      const target = event.target as Node;
      if (panel?.contains(target) || anchor?.contains(target)) return;
      onclose();
    };
    window.addEventListener('resize', onResize);
    document.addEventListener('pointerdown', onPointer, true);
    return () => {
      window.removeEventListener('resize', onResize);
      document.removeEventListener('pointerdown', onPointer, true);
    };
  });

  function onkeydown(event: KeyboardEvent) {
    if (event.key === 'Escape') {
      event.stopPropagation();
      onclose();
      anchor?.focus();
      return;
    }
    if (panel) trapTab(event, panel);
  }

  function closed() {
    mounted = false;
  }
</script>

{#if mounted}
  <div
    bind:this={panel}
    class="popover"
    role="dialog"
    aria-label={label}
    tabindex="-1"
    style:left="{left}px"
    style:top="{top}px"
    style:width="{width}px"
    style:transform-origin="{arrow}px -{gap}px"
    style:--arrow="{arrow}px"
    {@attach presence(() => ({ open, onclosed: closed, kind: 'popover' }))}
    {onkeydown}
  >
    <span class="arrow" aria-hidden="true"></span>
    <div class="body scroll" style:max-height="{room}px">
      {@render children()}
    </div>
  </div>
{/if}

<style>
  .popover {
    position: fixed;
    z-index: 40;
    max-width: calc(100vw - 16px);
    border-radius: var(--r-l);
    background: var(--bg-raised);
    box-shadow: var(--shadow-popover);
    opacity: 0;
    will-change: transform, opacity;
  }
  /* Focus rests on the panel so Tab starts inside it; the panel itself shows no ring. */
  .popover:focus-visible {
    outline: none;
  }
  .body {
    position: relative;
    border-radius: var(--r-l);
    background: var(--bg-raised);
  }
  .arrow {
    position: absolute;
    top: -6px;
    left: var(--arrow);
    width: 14px;
    height: 14px;
    margin-left: -7px;
    border-radius: 3px 0 0 0;
    background: var(--bg-raised);
    box-shadow: var(--shadow-popover);
    transform: rotate(45deg);
    clip-path: polygon(-50% -50%, 150% -50%, -50% 150%);
  }
  @media (forced-colors: active) {
    .popover {
      border: 1px solid CanvasText;
    }
    .arrow {
      display: none;
    }
  }
</style>
