<!--
  What a view shows when it has nothing to list: one icon, one short title, one sentence,
  and at most one or two actions. Also used for an inline error with a retry.
    <EmptyState icon="magnifying-glass" title="No results" detail="Nothing in your library matches “xyz”." />
    <EmptyState icon="warning" title="Could not load this album" detail={message} action="Try Again" onaction={reload} />
-->
<script lang="ts">
  import type { Snippet } from 'svelte';
  import type { IconName } from '$lib/icons/icons';
  import Icon from './Icon.svelte';

  interface Props {
    icon?: IconName;
    title: string;
    detail?: string;
    action?: string;
    onaction?: () => void;
    /** an error is announced at once; other empty states politely */
    error?: boolean;
    compact?: boolean;
    children?: Snippet;
  }
  let { icon, title, detail = '', action = '', onaction, error = false, compact = false, children }: Props = $props();
</script>

<div class={['empty', { compact }]} role={error ? 'alert' : 'status'}>
  {#if icon}<span class="icon"><Icon name={icon} size={compact ? 24 : 36} /></span>{/if}
  <h2 class="title-2">{title}</h2>
  {#if detail}<p class="detail selectable">{detail}</p>{/if}
  {#if children}{@render children()}{/if}
  {#if action && onaction}
    <button type="button" class={['btn large', { primary: !error }]} onclick={onaction}>{action}</button>
  {/if}
</div>

<style>
  .empty {
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: var(--s-4);
    min-height: 60vh;
    padding: var(--s-9) var(--s-8);
    text-align: center;
  }
  .empty.compact {
    min-height: 0;
    padding: var(--s-8);
  }
  .icon {
    color: var(--text-3);
    margin-bottom: var(--s-2);
  }
  .detail {
    max-width: 44ch;
    color: var(--text-2);
    font: var(--body);
    line-height: 1.45;
  }
  .btn {
    margin-top: var(--s-4);
  }
</style>
