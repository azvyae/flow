<!--
  A modal sheet over the window: the rest is dimmed and cannot be used until it closes.
  Built on <dialog>, so focus is trapped and returned by the browser, and Escape closes it.
    <Dialog open={show} title="New Playlist" onclose={() => (show = false)}>…</Dialog>
  It arrives from scale 1.2 with a fade and leaves with a fade only.
-->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import { presence } from '$lib/motion/presence.svelte';

  interface Props {
    open: boolean;
    title: string;
    /** hide the title visually when the content shows its own */
    hideTitle?: boolean;
    width?: number;
    onclose: () => void;
    children: Snippet;
  }
  let { open, title, hideTitle = false, width = 420, onclose, children }: Props = $props();

  let mounted = $state(false);
  let dialog = $state<HTMLDialogElement>();
  const id = $props.id();

  $effect(() => {
    if (open) mounted = true;
  });
  $effect(() => {
    if (dialog && open && !dialog.open) dialog.showModal();
  });

  function closed() {
    dialog?.close();
    mounted = false;
  }
</script>

{#if mounted}
  <dialog
    bind:this={dialog}
    aria-labelledby="{id}-title"
    oncancel={(event) => {
      // Escape: run the closing motion instead of vanishing.
      event.preventDefault();
      onclose();
    }}
    onpointerdown={(event) => {
      if (event.target === event.currentTarget || (event.target as HTMLElement).classList.contains('scrim')) onclose();
    }}
  >
    <div class={['scrim', { open }]}></div>
    <!-- svelte-ignore a11y_autofocus -->
    <div class="panel" tabindex="-1" autofocus style:width="{width}px" {@attach presence(() => ({ open, onclosed: closed, kind: 'dialog' }))}>
      <h2 id="{id}-title" class={['title-3', { 'visually-hidden': hideTitle }]}>{title}</h2>
      {@render children()}
    </div>
  </dialog>
{/if}

<style>
  dialog {
    position: fixed;
    inset: 0;
    width: 100vw;
    height: 100vh;
    max-width: none;
    max-height: none;
    margin: 0;
    padding: 0;
    border: 0;
    background: transparent;
    color: inherit;
    display: grid;
    place-items: center;
    overflow: hidden;
  }
  dialog:not([open]) {
    display: none;
  }
  dialog::backdrop {
    background: transparent;
  }
  .scrim {
    position: absolute;
    inset: 0;
    background: var(--bg-scrim);
    opacity: 0;
    transition: opacity 0.2s linear;
  }
  .scrim.open {
    opacity: 1;
  }
  @starting-style {
    .scrim.open {
      opacity: 0;
    }
  }
  .panel {
    position: relative;
    max-width: calc(100vw - 48px);
    max-height: calc(100vh - 48px);
    display: flex;
    flex-direction: column;
    border-radius: var(--r-xl);
    background: var(--bg-raised);
    box-shadow: var(--shadow-dialog);
    opacity: 0;
    will-change: transform, opacity;
    overflow: hidden;
  }
  .panel:focus-visible {
    outline: none;
  }
  h2:not(.visually-hidden) {
    padding: var(--s-7) var(--s-7) 0;
  }
  @media (forced-colors: active) {
    .panel {
      border: 1px solid CanvasText;
    }
  }
</style>
