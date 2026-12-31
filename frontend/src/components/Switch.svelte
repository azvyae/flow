<!--
  An on/off switch for a setting that takes effect at once.
    <Switch label="Exclusive mode" checked={on} onchange={(v) => ...} />
  `label` names it for assistive technology; put the visible label next to it.
  The thumb travels on a live spring, so flipping it back mid-way keeps its speed.
-->
<script lang="ts">
  import { createSpringValue, type SpringValue } from '$lib/motion/spring-value';
  import { ios } from '$lib/motion/ios';

  interface Props {
    label: string;
    checked: boolean;
    disabled?: boolean;
    describedby?: string;
    onchange: (checked: boolean) => void;
  }
  let { label, checked, disabled = false, describedby, onchange }: Props = $props();

  let thumb: HTMLSpanElement;
  let value: SpringValue | undefined;
  const travel = 14;

  $effect(() => {
    value = createSpringValue(checked ? travel : 0, (x) => (thumb.style.transform = `translateX(${x}px)`), {
      spring: ios.switchTravel,
    });
    return () => value?.stop();
  });
  $effect(() => {
    const target = checked ? travel : 0;
    if (value && value.target !== target) value.to(target);
  });
</script>

<button
  class="switch"
  type="button"
  role="switch"
  aria-checked={checked}
  aria-label={label}
  aria-describedby={describedby}
  {disabled}
  onclick={() => onchange(!checked)}
>
  <span class="thumb" bind:this={thumb}></span>
</button>

<style>
  .switch {
    position: relative;
    flex: none;
    width: 36px;
    height: 22px;
    border-radius: var(--r-full);
    background: var(--fill-3);
    box-shadow: 0 0 0 0.5px var(--control-border) inset;
    transition: background-color 0.2s linear;
  }
  .switch[aria-checked='true'] {
    background: var(--accent);
  }
  .switch:disabled {
    opacity: 0.45;
  }
  .thumb {
    position: absolute;
    top: 2px;
    left: 2px;
    width: 18px;
    height: 18px;
    border-radius: 50%;
    background: #ffffff;
    box-shadow: var(--shadow-thumb);
    will-change: transform;
  }
  .switch:active:not(:disabled) .thumb {
    opacity: 0.85;
  }
  @media (forced-colors: active) {
    .switch {
      border: 1px solid ButtonText;
    }
    .thumb {
      background: ButtonText;
    }
    .switch[aria-checked='true'] .thumb {
      background: HighlightText;
    }
  }
</style>
