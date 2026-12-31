<!--
  What the content area shows while the library is empty: an invitation to add a folder,
  or, once one is being read for the first time, how far the scan has come.
-->
<script lang="ts">
  import { formatCount, formatNumber } from '$lib/format';
  import { library } from '$lib/state/library.svelte';
  import glyph from '../assets/brand/glyph.svg?raw';

  const scan = $derived(library.scan);
  const percent = $derived(Math.round(library.scanProgress * 100));
</script>

<div class="first">
  <span class="mark" aria-hidden="true">{@html glyph}</span>
  {#if scan.running}
    <h1 class="title-1">Reading your music</h1>
    <p class="detail">You can start listening as soon as the first albums appear.</p>
    <div class="scan" role="status">
      <div
        class="progress"
        role="progressbar"
        aria-label="Scan progress"
        aria-valuemin={0}
        aria-valuemax={100}
        aria-valuenow={percent}
        aria-valuetext="{formatNumber(scan.done)} of {formatNumber(scan.total)} files"
      >
        <span style:transform="scaleX({library.scanProgress})"></span>
      </div>
      <p class="count"><span>{formatNumber(scan.done)} of {formatNumber(scan.total)} files</span><span>{percent}%</span></p>
      <p class="path truncate" title={scan.current}>{scan.current}</p>
      {#if scan.errors > 0}
        <p class="errors">{formatCount(scan.errors, 'file')} could not be read and {scan.errors === 1 ? 'was' : 'were'} skipped.</p>
      {/if}
    </div>
  {:else if library.folders.length > 0}
    <h1 class="title-1">No music found yet</h1>
    <p class="detail">The folders you added hold no files Swara can play. Add another folder, or scan again.</p>
    <div class="actions">
      <button type="button" class="btn primary large" onclick={library.addFolder}>Add Folder…</button>
      <button type="button" class="btn large" onclick={library.rescan}>Scan Again</button>
    </div>
  {:else}
    <h1 class="title-1">Add your music</h1>
    <p class="detail">Choose the folder that holds your music. Swara reads it and never changes your files.</p>
    <div class="actions">
      <button type="button" class="btn primary large" onclick={library.addFolder}>Add Folder…</button>
    </div>
  {/if}
</div>

<style>
  .first {
    min-height: 100%;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: var(--s-4);
    padding: var(--s-10) var(--s-8);
    text-align: center;
  }
  .mark {
    margin-bottom: var(--s-4);
    color: var(--text-3);
  }
  .mark :global(svg) {
    width: 64px;
    height: 64px;
  }
  .detail {
    max-width: 42ch;
    color: var(--text-2);
    line-height: 1.45;
  }
  .actions {
    display: flex;
    gap: var(--s-4);
    margin-top: var(--s-5);
  }
  .scan {
    width: min(420px, 100%);
    margin-top: var(--s-6);
    display: flex;
    flex-direction: column;
    gap: var(--s-3);
  }
  .progress {
    height: 6px;
    border-radius: 3px;
    background: var(--track);
    overflow: hidden;
  }
  .progress span {
    display: block;
    height: 100%;
    background: var(--accent);
    transform-origin: left;
    transition: transform 0.2s linear;
  }
  .count {
    display: flex;
    justify-content: space-between;
  }
  .path,
  .errors {
    color: var(--text-2);
    font: var(--callout);
  }
  @media (forced-colors: active) {
    .progress {
      border: 1px solid CanvasText;
    }
    .progress span {
      background: Highlight;
    }
  }
</style>
