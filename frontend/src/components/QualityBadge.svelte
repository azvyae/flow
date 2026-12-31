<!--
  The quality label: "Lossless", "Hi-Res Lossless 24-bit/96 kHz", a lossy codec, or the
  Bluetooth codec. Text and a glyph carry the meaning; colour only repeats it.
    <QualityBadge badge={formatBadge(album.format)} />                     (a stored format)
    <QualityBadge badge={playbackBadge(path)} bitPerfect={path.bitPerfect} />   (what plays now)
  With `bitPerfect` given it also shows whether the path is bit-perfect.
-->
<script lang="ts">
  import type { QualityBadge } from '$lib/format';
  import Icon from './Icon.svelte';

  interface Props {
    badge: QualityBadge;
    bitPerfect?: boolean | null;
    /** label only, without the detail */
    compact?: boolean;
  }
  let { badge, bitPerfect = null, compact = false }: Props = $props();
  const lossless = $derived(badge.kind === 'hires' || badge.kind === 'lossless');
</script>

<span class={['badge', { lossless }]}>
  {#if badge.kind === 'bluetooth'}
    <Icon name="bluetooth" size={13} />
  {:else if lossless}
    <Icon name="wave-sine" size={13} />
  {/if}
  <span class="label">{badge.label}</span>
  {#if badge.detail && !compact}<span class="detail">{badge.detail}</span>{/if}
  {#if bitPerfect === true}
    <span class="state ok"><Icon name="check-circle-fill" size={13} /></span>
  {:else if bitPerfect === false && lossless}
    <span class="state altered"><Icon name="warning-circle" size={13} /></span>
  {/if}
</span>

<style>
  .badge {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    min-width: 0;
    font: var(--subheadline-strong);
    letter-spacing: 0.01em;
    color: var(--text-2);
    white-space: nowrap;
  }
  .lossless {
    color: var(--text);
  }
  .detail {
    font-weight: 400;
    color: var(--text-2);
  }
  .state {
    display: inline-grid;
  }
  .ok {
    color: var(--positive);
  }
  .altered {
    color: var(--caution);
  }
</style>
