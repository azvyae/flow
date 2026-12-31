<!--
  The output popover: every device with the one in use checked, and the exclusive mode
  switch with one line that says what it does. Choosing a device takes effect at once and
  leaves the popover open, so the result can be seen.
-->
<script lang="ts">
  import BluetoothControls from '../components/BluetoothControls.svelte';
  import Icon from '../components/Icon.svelte';
  import Switch from '../components/Switch.svelte';
  import { describeDevice } from '$lib/format';
  import { roving } from '$lib/focus';
  import type { IconName } from '$lib/icons/icons';
  import { player } from '$lib/state/player.svelte';
  import { settings } from '$lib/state/settings.svelte';

  const icons: Record<string, IconName> = {
    builtin: 'laptop',
    headphones: 'headphones',
    usb: 'usb',
    hdmi: 'monitor',
    bluetooth: 'bluetooth',
    network: 'broadcast',
    virtual: 'waveform',
  };
  const chosen = $derived(settings.value.outputDeviceId);
  const systemDefault = $derived(player.devices.find((d) => d.isDefault));
  const selected = $derived(chosen ? player.devices.find((device) => device.id === chosen) : systemDefault);
  const id = $props.id();
</script>

<div class="output">
  <h2 class="title-3">Output</h2>
  <div class="devices" role="listbox" aria-label="Output device" {@attach roving({ selector: '[role="option"]' })}>
    <button type="button" role="option" aria-selected={chosen === ''} onclick={() => player.setDevice('')}>
      <span class="kind"><Icon name="speaker-hifi" size={18} /></span>
      <span class="text">
        <span class="name truncate">System Default</span>
        <span class="detail truncate">{systemDefault ? systemDefault.name : 'Follows the system setting'}</span>
      </span>
      <span class="mark">{#if chosen === ''}<Icon name="check" size={14} label="In use" />{/if}</span>
    </button>
    {#each player.devices as device (device.id)}
      <button type="button" role="option" aria-selected={chosen === device.id} onclick={() => player.setDevice(device.id)}>
        <span class="kind"><Icon name={icons[device.kind] ?? 'speaker-hifi'} size={18} /></span>
        <span class="text">
          <span class="name truncate">{device.name}</span>
          <span class="detail truncate">{describeDevice(device) || 'Unknown device'}</span>
        </span>
        <span class="mark">{#if chosen === device.id}<Icon name="check" size={14} label="In use" />{/if}</span>
      </button>
    {/each}
  </div>

  {#if selected?.bluetooth}<BluetoothControls device={selected} />{/if}

  <div class="exclusive">
    <div class="text">
      <span class="name" id="{id}-label">Exclusive Mode</span>
      <span class="detail" id="{id}-help">Gives Swara sole use of the device, so nothing else can change the audio.</span>
    </div>
    <Switch
      label="Exclusive mode"
      describedby="{id}-help"
      checked={settings.value.exclusive}
      onchange={(exclusive) => void settings.update({ exclusive })}
    />
  </div>
</div>

<style>
  .output {
    padding: var(--s-6) var(--s-4) var(--s-4);
    display: flex;
    flex-direction: column;
    gap: var(--s-4);
  }
  h2 {
    padding: 0 var(--s-4);
  }
  .devices {
    display: flex;
    flex-direction: column;
  }
  .devices button {
    display: flex;
    align-items: center;
    gap: var(--s-4);
    min-height: 44px;
    padding: var(--s-2) var(--s-4);
    border-radius: var(--r-m);
    text-align: left;
  }
  .devices button:hover {
    background: var(--fill);
  }
  .devices button:active {
    background: var(--fill-3);
  }
  .kind {
    color: var(--text-2);
  }
  .text {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .detail {
    color: var(--text-2);
    font: var(--callout);
    line-height: 1.4;
  }
  .mark {
    width: 16px;
    color: var(--accent-text);
  }
  .exclusive {
    display: flex;
    align-items: center;
    gap: var(--s-5);
    margin-top: var(--s-2);
    padding: var(--s-5) var(--s-4) var(--s-3);
    border-top: 1px solid var(--separator);
  }
  .exclusive .name {
    font: var(--headline);
  }
</style>
