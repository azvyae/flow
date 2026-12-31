<!--
  A segmented control: a few exclusive choices in one row (a radio group).
    <Segmented label="Appearance" value={v} options={[{ value: 'auto', label: 'Automatic' }, ...]} onchange={...} />
  Arrow keys move the choice; the highlight slides on a live spring.
-->
<script lang="ts" generics="T extends string">
  import { createSpringValue, type SpringValue } from '$lib/motion/spring-value';
  import { untrack } from 'svelte';
  import { ios } from '$lib/motion/ios';

  interface Props {
    label: string;
    value: T;
    options: { value: T; label: string }[];
    onchange: (value: T) => void;
  }
  let { label, value, options, onchange }: Props = $props();

  let highlight: HTMLSpanElement;
  let spring: SpringValue | undefined;
  const index = $derived(Math.max(0, options.findIndex((o) => o.value === value)));

  $effect(() => {
    // Created once: depending on the index would replace the spring on every change.
    const initial = untrack(() => index);
    spring = createSpringValue(initial, (x) => (highlight.style.transform = `translateX(${x * 100}%)`), {
      spring: ios.segment,
      epsilon: 0.001,
    });
    spring.set(initial);
    return () => spring?.stop();
  });
  $effect(() => {
    const next = index;
    if (spring && spring.target !== next) spring.to(next);
  });

  function onkeydown(event: KeyboardEvent) {
    const step = event.key === 'ArrowRight' || event.key === 'ArrowDown' ? 1 : event.key === 'ArrowLeft' || event.key === 'ArrowUp' ? -1 : 0;
    if (!step) return;
    event.preventDefault();
    const next = options[(index + step + options.length) % options.length];
    onchange(next.value);
    const buttons = (event.currentTarget as HTMLElement).querySelectorAll<HTMLElement>('[role="radio"]');
    buttons[options.indexOf(next)]?.focus();
  }
</script>

<div class="segmented" role="radiogroup" aria-label={label} tabindex="-1" {onkeydown}>
  <span class="highlight" bind:this={highlight} style:width="calc((100% - 4px) / {options.length})"></span>
  {#each options as option (option.value)}
    <button
      type="button"
      role="radio"
      aria-checked={option.value === value}
      tabindex={option.value === value ? 0 : -1}
      onclick={() => onchange(option.value)}
    >
      {option.label}
    </button>
  {/each}
</div>

<style>
  .segmented {
    position: relative;
    display: inline-grid;
    grid-auto-flow: column;
    grid-auto-columns: 1fr;
    padding: 2px;
    border-radius: var(--r-m);
    background: var(--fill-2);
  }
  .highlight {
    position: absolute;
    top: 2px;
    bottom: 2px;
    left: 2px;
    border-radius: var(--r-s);
    background: var(--bg-raised);
    box-shadow: var(--shadow-thumb);
    will-change: transform;
  }
  :global([data-theme='dark']) .highlight {
    background: rgb(255 255 255 / 0.2);
  }
  button {
    position: relative;
    min-width: 72px;
    height: 24px;
    padding: 0 var(--s-5);
    border-radius: var(--r-s);
    font: var(--body);
    color: var(--text-2);
    white-space: nowrap;
  }
  button[aria-checked='true'] {
    color: var(--text);
    font-weight: 500;
  }
  button:active {
    opacity: 0.6;
  }
  @media (forced-colors: active) {
    .segmented {
      border: 1px solid ButtonText;
    }
    button[aria-checked='true'] {
      background: Highlight;
      color: HighlightText;
      forced-color-adjust: none;
    }
    .highlight {
      display: none;
    }
  }
</style>
