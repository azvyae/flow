<!--
  The title block at the top of a list view: a large title, one line of detail, and room
  at the trailing edge for the view's own control (a sort menu).
    <ViewHeader title="Albums" detail="1,738 albums">{...trailing...}</ViewHeader>
-->
<script lang="ts">
  import type { Snippet } from 'svelte';

  let { title, detail = '', children }: { title: string; detail?: string; children?: Snippet } = $props();
</script>

<header class="view-header">
  <div class="text">
    <h1 class="large-title truncate">{title}</h1>
    {#if detail}<p class="secondary">{detail}</p>{/if}
  </div>
  {#if children}<div class="trailing">{@render children()}</div>{/if}
</header>

<style>
  .view-header {
    display: flex;
    align-items: flex-end;
    justify-content: space-between;
    gap: var(--s-6);
    padding: var(--s-4) 0 var(--s-7);
  }
  .text {
    min-width: 0;
  }
  p {
    margin-top: var(--s-1);
  }
  .trailing {
    flex: none;
    display: flex;
    gap: var(--s-4);
    padding-bottom: 2px;
  }
</style>
