<!--
  A horizontal slider: a track that fills up to a thumb. Pointer and keyboard both work,
  and assistive technology hears `valueText`, not a bare number.
    <Slider label="Volume" value={0.8} valueText="80%" oninput={(v) => ...} onchange={(v) => ...} />
  `oninput` fires while dragging (live feedback), `onchange` once on release or key press.
  For a value that moves many times a second (the scrubber), leave `value` alone and call
  the exported `set(fraction)` instead: it moves the thumb without touching Svelte state.
  Only `transform` changes while it moves.
-->
<script lang="ts">
  import { untrack } from 'svelte';

  interface Props {
    label: string;
    /** 0..1 */
    value?: number;
    valueText: string;
    /** keyboard step as a fraction (arrow keys); Page keys move five steps */
    step?: number;
    disabled?: boolean;
    /** show the thumb only on hover, focus and drag */
    quiet?: boolean;
    oninput?: (value: number) => void;
    onchange?: (value: number) => void;
  }
  let { label, value = 0, valueText, step = 0.05, disabled = false, quiet = false, oninput, onchange }: Props = $props();

  let root: HTMLDivElement;
  let fill: HTMLDivElement;
  let rail: HTMLDivElement;
  let dragging = $state(false);
  let shown = 0;
  // Geometry is read once per drag, not on every move.
  let left = 0;
  let width = 1;

  const clamp = (v: number) => Math.min(1, Math.max(0, v));

  function draw(fraction: number) {
    shown = clamp(fraction);
    const shift = `translateX(${(shown - 1) * 100}%)`;
    fill.style.transform = shift;
    rail.style.transform = shift;
  }

  /** Moves the thumb to `fraction` unless the user is holding it. */
  export function set(fraction: number) {
    if (!dragging) draw(fraction);
  }
  /** True while the user holds the thumb. */
  export function isDragging() {
    return dragging;
  }

  // Follows `value` when it changes; a drag in progress is never overridden, and letting
  // go leaves the thumb where it was put until the owner reports the new value.
  $effect(() => {
    const next = value;
    untrack(() => set(next));
  });

  function fromPointer(event: PointerEvent) {
    return clamp((event.clientX - left) / width);
  }

  function onpointerdown(event: PointerEvent) {
    if (disabled || event.button !== 0) return;
    const box = root.getBoundingClientRect();
    left = box.left;
    width = Math.max(1, box.width);
    root.setPointerCapture(event.pointerId);
    dragging = true;
    draw(fromPointer(event));
    oninput?.(shown);
  }
  function onpointermove(event: PointerEvent) {
    if (!dragging) return;
    // 1:1 under the pointer: no easing between the hand and the thumb.
    draw(fromPointer(event));
    oninput?.(shown);
  }
  function onpointerup() {
    if (!dragging) return;
    dragging = false;
    onchange?.(shown);
  }
  function onpointercancel() {
    if (!dragging) return;
    dragging = false;
    draw(value);
  }

  function onkeydown(event: KeyboardEvent) {
    if (disabled || event.metaKey || event.ctrlKey || event.altKey) return;
    let next = shown;
    if (event.key === 'ArrowRight' || event.key === 'ArrowUp') next += step;
    else if (event.key === 'ArrowLeft' || event.key === 'ArrowDown') next -= step;
    else if (event.key === 'PageUp') next += step * 5;
    else if (event.key === 'PageDown') next -= step * 5;
    else if (event.key === 'Home') next = 0;
    else if (event.key === 'End') next = 1;
    else return;
    event.preventDefault();
    draw(next);
    oninput?.(shown);
    onchange?.(shown);
  }
</script>

<div
  bind:this={root}
  class={['slider', { quiet, dragging }]}
  role="slider"
  tabindex={disabled ? -1 : 0}
  aria-label={label}
  aria-orientation="horizontal"
  aria-valuemin={0}
  aria-valuemax={100}
  aria-valuenow={Math.round(value * 100)}
  aria-valuetext={valueText}
  aria-disabled={disabled}
  {onpointerdown}
  {onpointermove}
  {onpointerup}
  {onpointercancel}
  {onkeydown}
>
  <div class="track"><div class="fill" bind:this={fill}></div></div>
  <div class="rail" bind:this={rail}><div class="thumb"></div></div>
</div>

<style>
  .slider {
    position: relative;
    /* 20 px tall to click on (the macOS minimum), 4 px tall to look at. */
    height: 20px;
    display: flex;
    align-items: center;
    touch-action: none;
    border-radius: var(--r-xs);
  }
  .slider[aria-disabled='true'] {
    opacity: 0.4;
  }
  .track {
    position: relative;
    width: 100%;
    height: 4px;
    border-radius: 2px;
    background: var(--track);
    overflow: hidden;
  }
  .fill {
    position: absolute;
    inset: 0;
    background: var(--track-fill);
    transform: translateX(-100%);
    will-change: transform;
  }
  .rail {
    position: absolute;
    inset: 0;
    transform: translateX(-100%);
    pointer-events: none;
    will-change: transform;
  }
  .thumb {
    position: absolute;
    top: 50%;
    right: -6px;
    width: 12px;
    height: 12px;
    margin-top: -6px;
    border-radius: 50%;
    background: var(--thumb);
    box-shadow: var(--shadow-thumb);
    transition: opacity var(--press-out);
  }
  .quiet .thumb {
    opacity: 0;
  }
  .quiet:hover .thumb,
  .quiet:focus-visible .thumb,
  .quiet.dragging .thumb {
    opacity: 1;
    transition: opacity var(--hover-in);
  }
  .slider:hover .fill,
  .slider.dragging .fill,
  .slider:focus-visible .fill {
    background: var(--accent);
  }
  @media (forced-colors: active) {
    .track {
      border: 1px solid ButtonText;
      height: 6px;
    }
    .thumb {
      border: 2px solid ButtonText;
      background: ButtonFace;
    }
  }
</style>
