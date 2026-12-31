<!--
  The signal path: source, what is sent to the device, and the device, each with its
  format, and either "Bit-perfect" or the plain reasons it is not, placed at the step where
  the change happens. For Bluetooth it shows the codec, lets the user choose it and the
  LDAC quality where the system allows, and says so plainly where it does not.
    <SignalPath path={player.state.signalPath} />
-->
<script lang="ts">
  import type { SignalPath } from '$lib/api';
  import { describeDevice, describeFormat, describeOutput, reasonStage, reasonText } from '$lib/format';
  import BluetoothControls from './BluetoothControls.svelte';
  import Icon from './Icon.svelte';

  let { path }: { path: SignalPath } = $props();

  const playing = $derived(path.quality !== '');
  const at = (stage: 'source' | 'output' | 'device') => path.reasons.filter((r) => reasonStage(r) === stage);
  const steps = $derived([
    { name: 'Source', value: describeFormat(path.source), reasons: at('source') },
    { name: 'Sent to device', value: describeOutput(path), reasons: at('output') },
    { name: path.device.name || 'Output device', value: describeDevice(path.device), reasons: at('device') },
  ]);
</script>

<div class="signal">
  <h2 class="title-3">Signal Path</h2>

  {#if !playing}
    <p class="idle">Nothing is playing. Start a track to see how its audio reaches the device.</p>
  {:else}
    <p class={['verdict', { ok: path.bitPerfect }]}>
      <Icon name={path.bitPerfect ? 'check-circle-fill' : 'warning-circle'} size={18} />
      <span>
        <strong>{path.bitPerfect ? 'Bit-perfect' : 'Not bit-perfect'}</strong>
        <span class="why">
          {path.bitPerfect
            ? 'The samples reach the device exactly as they are in the source.'
            : path.reasons.length === 1
              ? 'The audio is changed in one place on the way.'
              : `The audio is changed in ${path.reasons.length} places on the way.`}
        </span>
      </span>
    </p>

    <ol class="steps">
      {#each steps as step, i (i)}
        <li class={{ changed: step.reasons.length > 0 }}>
          <span class="node" aria-hidden="true"></span>
          <div class="text">
            <span class="name">{step.name}</span>
            {#if step.value}<span class="value">{step.value}</span>{/if}
            {#each step.reasons as reason (reason)}
              <span class="reason">{reasonText(reason, path)}</span>
            {/each}
          </div>
        </li>
      {/each}
    </ol>
  {/if}

  <BluetoothControls device={path.device} />
</div>

<style>
  .signal {
    padding: var(--s-6);
    display: flex;
    flex-direction: column;
    gap: var(--s-5);
  }
  .idle {
    color: var(--text-2);
    line-height: 1.45;
  }
  .verdict {
    display: flex;
    gap: var(--s-4);
    align-items: flex-start;
    padding: var(--s-4) var(--s-5);
    border-radius: var(--r-m);
    background: var(--fill);
    color: var(--caution);
  }
  .verdict.ok {
    color: var(--positive);
  }
  .verdict span {
    color: var(--text);
  }
  .verdict strong {
    display: block;
    font: var(--headline);
  }
  .verdict .why {
    display: block;
    margin-top: 2px;
    color: var(--text-2);
    font: var(--callout);
    line-height: 1.4;
  }
  .steps {
    display: flex;
    flex-direction: column;
  }
  .steps li {
    position: relative;
    display: flex;
    gap: var(--s-5);
    padding-bottom: var(--s-5);
  }
  .steps li:last-child {
    padding-bottom: 0;
  }
  /* The line that joins one step to the next: solid while nothing changes, dashed after a change. */
  .steps li:not(:last-child)::before {
    content: '';
    position: absolute;
    left: 5px;
    top: 16px;
    bottom: -2px;
    border-left: 2px solid var(--text-3);
  }
  .steps li.changed::before {
    border-left-style: dashed;
  }
  .node {
    flex: none;
    width: 12px;
    height: 12px;
    margin-top: 3px;
    border-radius: 50%;
    border: 2px solid var(--text-2);
    background: var(--bg-raised);
  }
  .changed .node {
    border-color: var(--caution);
    background: var(--caution);
  }
  .text {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  }
  .name {
    font: var(--headline);
  }
  .value {
    color: var(--text-2);
    user-select: text;
    -webkit-user-select: text;
  }
  .reason {
    margin-top: 2px;
    color: var(--text);
    font: var(--callout);
    line-height: 1.4;
  }
</style>
