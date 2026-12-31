<!--
  Elapsed time, the scrubber, remaining time. The position is not polled: it is worked out
  from the last (positionMs, positionAt) on each frame, and only while playing and visible.
  Between state changes nothing here touches Svelte state except once a second, for the
  value that assistive technology reads.
-->
<script lang="ts">
  import Slider from '../components/Slider.svelte';
  import { formatTime, formatTimeSpoken } from '$lib/format';
  import { player, ticker } from '$lib/state/player.svelte';

  let slider: Slider;
  let elapsed: HTMLSpanElement;
  let remaining: HTMLSpanElement;
  /** whole seconds, for aria-valuenow and aria-valuetext */
  let second = $state(0);
  /** a seek was sent and the backend has not answered yet: do not snap back meanwhile */
  let awaiting = false;
  let shownElapsed = '';
  let shownRemaining = '';

  const duration = $derived(player.state.durationMs);
  const active = $derived(player.track !== null && duration > 0);

  function write(positionMs: number) {
    const a = active ? formatTime(positionMs) : '';
    const b = active ? formatTime(positionMs - duration) : '';
    // Text nodes change once a second, not once a frame.
    if (a !== shownElapsed) elapsed.textContent = shownElapsed = a;
    if (b !== shownRemaining) remaining.textContent = shownRemaining = b;
  }

  $effect(() => {
    // A new state from the backend ends the wait for a seek.
    void player.state;
    awaiting = false;
  });

  $effect(() => {
    const total = duration;
    const isActive = active;
    return ticker.subscribe((positionMs) => {
      if (awaiting || slider.isDragging()) return;
      slider.set(isActive ? positionMs / total : 0);
      write(positionMs);
      const s = Math.floor(positionMs / 1000);
      if (s !== second) second = s;
    });
  });
</script>

<div class={['scrubber', { idle: !active }]}>
  <span class="time" bind:this={elapsed} aria-hidden="true"></span>
  <div class="track">
    <Slider
      bind:this={slider}
      label="Playback position"
      quiet
      disabled={!active || !player.state.canSeek}
      value={active ? (second * 1000) / duration : 0}
      valueText={active ? `${formatTimeSpoken(second * 1000)} of ${formatTimeSpoken(duration)}` : 'Nothing is playing'}
      step={Math.min(0.05, 5000 / Math.max(1, duration))}
      oninput={(v) => write(v * duration)}
      onchange={(v) => {
        awaiting = true;
        player.seek(v * duration);
      }}
    />
  </div>
  <span class="time end" bind:this={remaining} aria-hidden="true"></span>
</div>

<style>
  .scrubber {
    display: flex;
    align-items: center;
    gap: var(--s-4);
    height: var(--scrubber-height);
    padding: 0 var(--s-6) 2px;
    --wails-draggable: no-drag;
  }
  .track {
    flex: 1;
    min-width: 0;
  }
  .time {
    flex: none;
    min-width: 38px;
    font: var(--subheadline);
    color: var(--text-2);
  }
  .end {
    text-align: right;
  }
  .idle .time {
    visibility: hidden;
  }
</style>
