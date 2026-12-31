<!--
  A one-field sheet for naming something ("New Playlist", "Rename Playlist").
  Opened with ui.ask({...}); Return confirms, Escape cancels.
-->
<script lang="ts">
  import { tick } from 'svelte';
  import Dialog from '../components/Dialog.svelte';
  import { ui, type PromptRequest } from '$lib/state/ui.svelte';

  // The request is kept while the sheet closes, so its text stays drawn during the motion.
  let request = $state.raw<PromptRequest | null>(null);
  let value = $state('');
  let field = $state<HTMLInputElement>();

  $effect(() => {
    const next = ui.prompt;
    if (!next) return;
    request = next;
    value = next.value;
    void tick().then(() => {
      field?.focus();
      field?.select();
    });
  });

  function confirm(event: SubmitEvent) {
    event.preventDefault();
    const text = value.trim();
    if (!text || !request) return;
    ui.prompt = null;
    request.onConfirm(text);
  }
</script>

<Dialog open={ui.prompt !== null} title={request?.title ?? ''} width={360} onclose={() => (ui.prompt = null)}>
  {#if request}
    <form onsubmit={confirm}>
      <label>
        <span class="visually-hidden">{request.label}</span>
        <input class="field" bind:this={field} bind:value type="text" placeholder={request.label} autocomplete="off" spellcheck="false" />
      </label>
      <div class="buttons">
        <button type="button" class="btn" onclick={() => (ui.prompt = null)}>Cancel</button>
        <button type="submit" class="btn primary" disabled={!value.trim()}>{request.confirm}</button>
      </div>
    </form>
  {/if}
</Dialog>

<style>
  form {
    display: flex;
    flex-direction: column;
    gap: var(--s-7);
    padding: var(--s-5) var(--s-7) var(--s-7);
  }
  input {
    width: 100%;
  }
  .buttons {
    display: flex;
    justify-content: flex-end;
    gap: var(--s-4);
  }
  .btn {
    min-width: 76px;
  }
</style>
