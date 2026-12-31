<!--
  A grid of albums: artwork with the title and artist under it. Only the rows in view are
  in the DOM, so it serves a shelf of twelve and a library of thousands alike.
    <AlbumGrid label="Albums" count={total} get={(i) => albums.get(i)} onrange={(a, b) => albums.ensure(a, b)} />
  Keyboard: arrows, Home, End, Page keys move; Enter opens the album; the Menu key (or a
  right click) offers Play, Shuffle and the rest.
-->
<script lang="ts">
  import type { Album } from '$lib/api';
  import { albumMenu } from '$lib/actions';
  import { joinArtists } from '$lib/format';
  import { musicDetail } from '$lib/router';
  import { router } from '$lib/state/router.svelte';
  import { ui } from '$lib/state/ui.svelte';
  import { createWindower } from '$lib/state/windower.svelte';
  import { gridMetrics, moveIndex } from '$lib/virtual';
  import Artwork from './Artwork.svelte';

  interface Props {
    label: string;
    count: number;
    get: (index: number) => Album | undefined;
    /** called with the item range in view, to load its pages */
    onrange?: (start: number, end: number) => void;
    /** leave "Show Artist" out of the menu on the artist's own page */
    onArtistPage?: boolean;
    /** show the year under the title instead of the artist */
    showYear?: boolean;
  }
  let { label, count, get, onrange, onArtistPage = false, showYear = false }: Props = $props();

  const GAP = 20;
  const MIN_TILE = 152;
  const TEXT = 46;
  let width = $state(0);
  let active = $state(0);
  let focused = $state(false);
  const uid = $props.id();

  const metrics = $derived(gridMetrics(width, MIN_TILE, GAP));
  const rowHeight = $derived(metrics.tile + TEXT + GAP);
  const rowCount = $derived(Math.ceil(count / metrics.columns));
  const win = createWindower({ rowHeight: () => rowHeight, count: () => rowCount, overscan: 2 });

  $effect(() => {
    if (width > 0) onrange?.(win.start * metrics.columns, win.end * metrics.columns);
  });

  function measure(node: HTMLElement) {
    const observer = new ResizeObserver(([entry]) => (width = Math.floor(entry.contentRect.width)));
    observer.observe(node);
    return () => observer.disconnect();
  }

  const open = (album: Album) => router.go(musicDetail('album', album.id));

  function onkeydown(event: KeyboardEvent) {
    if (event.metaKey || event.ctrlKey || event.altKey) return;
    const album = get(active);
    if (event.key === 'Enter') {
      if (album) open(album);
    } else if (event.key === 'ContextMenu' || (event.key === 'F10' && event.shiftKey)) {
      if (album) ui.openMenu(event, albumMenu(album, onArtistPage), album.title);
    } else {
      const next = moveIndex(active, event.key, { count, columns: metrics.columns, pageRows: win.pageRows });
      if (next === active) return;
      active = next;
      win.reveal(Math.floor(next / metrics.columns));
    }
    event.preventDefault();
  }
</script>

<div
  class="grid"
  role="grid"
  tabindex="0"
  aria-label={label}
  aria-rowcount={rowCount}
  aria-colcount={metrics.columns}
  aria-activedescendant={count > 0 ? `${uid}-${active}` : undefined}
  style:height="{Math.max(0, rowCount * rowHeight - GAP)}px"
  {@attach measure}
  {@attach win.attach}
  {onkeydown}
  onfocus={(event) => (focused = event.currentTarget.matches(':focus-visible'))}
  onblur={() => (focused = false)}
>
  {#if width > 0}
    {#each win.slots as row, slot (slot)}
      {#if row >= 0}
        <div class="row" role="row" aria-rowindex={row + 1} style:transform="translateY({row * rowHeight}px)" style:gap="{GAP}px">
          {#each { length: metrics.columns } as _, column (column)}
            {const index = $derived(row * metrics.columns + column)}
            {const album = $derived(index < count ? get(index) : undefined)}
            {#if index < count}
              <!-- svelte-ignore a11y_click_events_have_key_events -->
              <div
                class={['cell', { active: focused && index === active }]}
                role="gridcell"
                tabindex="-1"
                id="{uid}-{index}"
                aria-colindex={column + 1}
                style:width="{metrics.tile}px"
                onclick={() => {
                  active = index;
                  if (album) open(album);
                }}
                oncontextmenu={(event) => {
                  active = index;
                  if (album) ui.openMenu(event, albumMenu(album, onArtistPage), album.title);
                }}
              >
                {#if album}
                  <Artwork url={album.artworkUrl} size={metrics.tile} source={album.source} glyph="vinyl-record" />
                  <span class="title truncate" title={album.title || 'Unknown Album'}>{album.title || 'Unknown Album'}</span>
                  <span class="artist truncate" title={joinArtists(album.artists)}>{showYear ? album.year || '' : joinArtists(album.artists)}</span>
                {:else}
                  <span class="blank" style:height="{metrics.tile}px"></span>
                {/if}
              </div>
            {/if}
          {/each}
        </div>
      {/if}
    {/each}
  {/if}
</div>

<style>
  .grid {
    position: relative;
    border-radius: var(--r-m);
    contain: layout style;
  }
  .grid:focus-visible {
    outline: none;
  }
  .row {
    position: absolute;
    top: 0;
    left: 0;
    display: flex;
    will-change: transform;
  }
  .cell {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .cell:active :global(.artwork) {
    opacity: 0.8;
  }
  /* The keyboard's place in the grid: the system ring around the artwork. */
  .cell.active :global(.artwork) {
    outline: 3px solid var(--focus-ring);
    outline-offset: 2px;
  }
  .title {
    margin-top: var(--s-4);
    font-weight: 500;
  }
  .artist {
    color: var(--text-2);
    font: var(--callout);
  }
  .blank {
    border-radius: var(--r-m);
    background: var(--fill);
  }
  @media (forced-colors: active) {
    .cell.active :global(.artwork) {
      outline-color: Highlight;
    }
  }
</style>
