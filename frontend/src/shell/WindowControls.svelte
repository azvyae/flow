<!--
  Minimise, maximise and close, drawn by the app on Windows and Linux (the native title
  bar is hidden). macOS keeps its own traffic lights, so this renders nothing there.
  Windows: 46 x 32 caption buttons flush with the corner, red close on hover.
  Linux: round buttons in the manner of GNOME header bars.
-->
<script lang="ts">
  import { api } from '$lib/api';
  import { platform } from '$lib/state/platform.svelte';
  import { ui } from '$lib/state/ui.svelte';

  const call = (action: () => Promise<void>) => action().catch((error) => ui.report(error));
</script>

{#if platform.os !== 'darwin'}
  <div class="controls {platform.os}" role="group" aria-label="Window">
    <button type="button" aria-label="Minimize" title="Minimize" onclick={() => call(api.app.windowMinimise)}>
      <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true"><path d="M0 5h10" stroke="currentColor" fill="none" /></svg>
    </button>
    <button type="button" aria-label="Maximize" title="Maximize" onclick={() => call(api.app.windowToggleMaximise)}>
      <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true"><rect x="0.5" y="0.5" width="9" height="9" rx="1" stroke="currentColor" fill="none" /></svg>
    </button>
    <button type="button" class="close" aria-label="Close" title="Close" onclick={() => call(api.app.windowClose)}>
      <svg width="10" height="10" viewBox="0 0 10 10" aria-hidden="true"><path d="M0.5 0.5l9 9M9.5 0.5l-9 9" stroke="currentColor" fill="none" /></svg>
    </button>
  </div>
{/if}

<style>
  .controls {
    display: flex;
    flex: none;
    align-self: flex-start;
    --wails-draggable: no-drag;
  }
  button {
    display: grid;
    place-items: center;
    color: var(--text);
  }

  .windows button {
    width: 46px;
    height: 32px;
    transition: background-color var(--press-out);
  }
  .windows button:hover {
    background: var(--fill-2);
    transition: none;
  }
  .windows button:active {
    background: var(--fill-3);
  }
  .windows .close:hover {
    background: #c42b1c;
    color: #ffffff;
  }
  .windows .close:active {
    background: #b3271a;
    color: #ffffff;
  }
  .windows button:focus-visible {
    outline-offset: -3px;
  }

  .linux {
    align-self: center;
    gap: var(--s-4);
    padding: 0 var(--s-5) 0 var(--s-3);
  }
  .linux button {
    width: 24px;
    height: 24px;
    border-radius: 50%;
    background: var(--fill-2);
    transition: background-color var(--press-out);
  }
  .linux button:hover {
    background: var(--fill-3);
    transition: none;
  }
  .linux button:active {
    opacity: 0.7;
  }
  .linux svg {
    width: 8px;
    height: 8px;
    stroke-width: 1.4;
  }
  @media (forced-colors: active) {
    button {
      border: 1px solid ButtonText;
    }
  }
</style>
