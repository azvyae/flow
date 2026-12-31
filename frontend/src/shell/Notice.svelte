<!--
  The non-blocking message for something that went wrong: the error text as it came, a way
  to try again when there is one, and a way to dismiss it. It stays until dismissed (no
  timer), because people read at different speeds.
-->
<script lang="ts">
  import Icon from '../components/Icon.svelte';
  import { ui } from '$lib/state/ui.svelte';
</script>

{#if ui.notice}
  {const notice = $derived(ui.notice)}
  {#key notice.id}
    <div class="notice" role="alert">
      <span class="mark"><Icon name="warning" size={16} /></span>
      <p class="selectable">{notice.message}</p>
      {#if notice.retry}
        <button
          type="button"
          class="btn"
          onclick={() => {
            ui.dismissNotice();
            notice.retry?.();
          }}>Try Again</button
        >
      {/if}
      <button type="button" class="icon-btn" aria-label="Dismiss" title="Dismiss" onclick={() => ui.dismissNotice()}>
        <Icon name="x" size={14} />
      </button>
    </div>
  {/key}
{/if}

<style>
  .notice {
    display: flex;
    align-items: center;
    gap: var(--s-4);
    margin: var(--s-3) var(--s-6) 0;
    padding: var(--s-3) var(--s-3) var(--s-3) var(--s-5);
    border-radius: var(--r-m);
    background: var(--negative-soft);
    box-shadow: 0 0 0 0.5px var(--negative) inset;
    animation: arrive var(--spring-smooth-duration) var(--spring-smooth);
  }
  .mark {
    color: var(--negative);
  }
  p {
    flex: 1;
    min-width: 0;
    line-height: 1.4;
  }
  @keyframes arrive {
    from {
      opacity: 0;
      transform: translateY(-8px);
    }
  }
  @media (forced-colors: active) {
    .notice {
      border: 1px solid CanvasText;
    }
  }
</style>
