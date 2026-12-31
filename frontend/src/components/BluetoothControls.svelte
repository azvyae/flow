<script lang="ts">
  import type { OutputDevice } from '$lib/api';
  import { ldacQualities, ldacQualityLabel } from '$lib/format';
  import { roving } from '$lib/focus';
  import { player } from '$lib/state/player.svelte';
  import Icon from './Icon.svelte';

  let { device }: { device: OutputDevice } = $props();
  const bt = $derived(device.kind === 'bluetooth' ? device.bluetooth : null);
</script>

{#if bt}
  <section class="bluetooth" aria-label="Bluetooth">
    <h3>Bluetooth Codec</h3>
    {#if bt.canSwitch && bt.available.length > 0}
      <div class="choices" role="radiogroup" aria-label="Bluetooth codec" {@attach roving({ selector: '[role="radio"]' })}>
        {#each bt.available as codec (codec.id)}
          <button
            type="button"
            role="radio"
            aria-checked={codec.id === bt.codec}
            onclick={() => player.setBluetoothCodec(device.id, codec.id)}
          >
            <span class="mark">{#if codec.id === bt.codec}<Icon name="check" size={12} />{/if}</span>
            <span class="choice">{codec.label}</span>
            {#if codec.bitrateKbps > 0}<span class="rate">up to {codec.bitrateKbps} kbps</span>{/if}
          </button>
        {/each}
      </div>
    {:else}
      <p class="fixed"><strong>{bt.codecLabel || 'Unknown'}</strong></p>
      <p class="note">This system chooses the Bluetooth codec itself.</p>
    {/if}

    {#if bt.codec === 'ldac' && bt.canSetLdacQuality}
      <h3>LDAC Quality</h3>
      <div class="choices" role="radiogroup" aria-label="LDAC quality" {@attach roving({ selector: '[role="radio"]' })}>
        {#each ldacQualities as quality (quality)}
          <button
            type="button"
            role="radio"
            aria-checked={quality === bt.ldacQuality}
            onclick={() => player.setLdacQuality(device.id, quality)}
          >
            <span class="mark">{#if quality === bt.ldacQuality}<Icon name="check" size={12} />{/if}</span>
            <span class="choice">{ldacQualityLabel(quality)}</span>
          </button>
        {/each}
      </div>
    {/if}
  </section>
{/if}

<style>
  .bluetooth {
    display: flex;
    flex-direction: column;
    gap: var(--s-3);
    padding-top: var(--s-5);
    border-top: 1px solid var(--separator);
  }
  h3 {
    font: var(--subheadline-strong);
    color: var(--text-2);
    margin: var(--s-2) 0 0;
  }
  .choices {
    display: flex;
    flex-direction: column;
  }
  .choices button {
    display: flex;
    align-items: center;
    gap: var(--s-3);
    min-height: var(--control);
    padding: 0 var(--s-4) 0 var(--s-2);
    border-radius: var(--r-s);
    text-align: left;
  }
  .choices button:hover {
    background: var(--fill);
  }
  .choices button:active {
    background: var(--fill-3);
  }
  .mark {
    display: grid;
    place-items: center;
    width: 16px;
    color: var(--accent-text);
  }
  .choice {
    flex: 1;
  }
  .rate {
    color: var(--text-2);
    font: var(--callout);
  }
  .fixed {
    font: var(--body);
  }
  .note {
    color: var(--text-2);
    line-height: 1.45;
  }
</style>
