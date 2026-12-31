<!--
  Every song in one table: 20,000 rows and more. Only the rows in view exist, each in a
  reused element; data arrives 200 rows at a time as it is scrolled to. Click a column
  heading to sort by it, again to reverse. Arrows, Page keys, Home and End move the
  selection; Enter (or a double click) plays from that song; the Menu key opens the menu.
-->
<script lang="ts">
  import EmptyState from '../components/EmptyState.svelte';
  import Icon from '../components/Icon.svelte';
  import ViewHeader from '../components/ViewHeader.svelte';
  import { api, type Track } from '$lib/api';
  import { setPlaySelection, trackMenu } from '$lib/actions';
  import { formatCount, formatShort, formatTime, joinArtists } from '$lib/format';
  import { cached, library, remember } from '$lib/state/library.svelte';
  import { Paged } from '$lib/state/paged.svelte';
  import { player } from '$lib/state/player.svelte';
  import { message } from '$lib/state/resource.svelte';
  import { ui } from '$lib/state/ui.svelte';
  import { createWindower } from '$lib/state/windower.svelte';
  import { moveIndex } from '$lib/virtual';

  const ROW = 32;
  const HEAD = 28;
  const columns = [
    { id: 'title', label: 'Title', sort: 'title' },
    { id: 'artist', label: 'Artist', sort: 'artist' },
    { id: 'album', label: 'Album', sort: 'album' },
    { id: 'time', label: 'Time', sort: 'duration' },
    { id: 'format', label: 'Format', sort: 'format' },
  ] as const;

  let sort = $state(cached<{ by: string; desc: boolean }>('songs:sort') ?? { by: 'title', desc: false });
  /** the selected row; -1 until the user picks one */
  let active = $state(-1);
  let focused = $state(false);
  const uid = $props.id();

  const songs = $derived.by(() => {
    const { by, desc } = sort;
    const key = `songs:${by}:${desc}@${library.revision}`;
    return (
      cached<Paged<Track>>(key) ??
      remember(key, new Paged<Track>((offset, limit) => api.library.tracks({ offset, limit, sort: by, desc, filter: '', losslessOnly: false })))
    );
  });
  const total = $derived(songs.total < 0 ? library.stats.tracks : songs.total);
  const win = createWindower({ rowHeight: () => ROW, count: () => total, overscan: 8 });

  $effect(() => songs.ensure(win.start, win.end));

  function sortBy(by: string) {
    sort = { by, desc: sort.by === by ? !sort.desc : false };
    remember('songs:sort', sort);
    active = -1;
    win.reveal(0, HEAD);
  }

  function play(index: number) {
    const track = songs.get(index);
    // The queue follows the order on screen.
    const order = sort.by === 'title' && !sort.desc ? '' : `:${sort.by}:${sort.desc ? 'desc' : 'asc'}`;
    if (track) player.play({ contextId: `local:songs${order}`, trackId: track.id });
  }

  function openMenu(event: MouseEvent | KeyboardEvent, index: number) {
    const track = songs.get(index);
    if (track) ui.openMenu(event, trackMenu(track, { play: () => play(index) }), track.title);
  }

  function onkeydown(event: KeyboardEvent) {
    if (event.metaKey || event.ctrlKey || event.altKey) return;
    if (event.key === 'Enter') {
      if (active >= 0) play(active);
    } else if (event.key === 'ContextMenu' || (event.key === 'F10' && event.shiftKey)) {
      // Open at the selected row, not at the corner of the table.
      const box = document.getElementById(`${uid}-${active}`)?.getBoundingClientRect();
      openMenu(event, active);
      if (box && ui.menu) ui.menu = { ...ui.menu, x: box.left + 96, y: box.bottom - 4 };
    } else {
      const next = active < 0 ? 0 : moveIndex(active, event.key, { count: total, pageRows: win.pageRows });
      if (next === active) return;
      active = next;
      win.reveal(next, HEAD);
    }
    event.preventDefault();
  }
</script>

<ViewHeader title="Songs" detail={formatCount(total, 'song')} />

{#if songs.error}
  <EmptyState icon="warning" error title="Could not load songs" detail={message(songs.error)} action="Try Again" onaction={() => songs.retry(win.start, win.end)} />
{:else}
  <div
    class={['table', { focused }]}
    role="grid"
    tabindex="0"
    aria-label="Songs"
    aria-rowcount={total + 1}
    aria-colcount={columns.length}
    aria-activedescendant={active >= 0 ? `${uid}-${active}` : undefined}
    {onkeydown}
    onfocus={(event) => {
      focused = true;
      // Arriving by keyboard with nothing selected: start at the first row in view.
      if (active < 0 && event.currentTarget.matches(':focus-visible')) active = Math.min(total - 1, win.start + (win.start > 0 ? 8 : 0));
      setPlaySelection(() => active >= 0 && play(active));
    }}
    onblur={() => (focused = false)}
  >
    <div class="head" role="rowgroup">
      <div class="head-row" role="row" aria-rowindex={1}>
        {#each columns as column (column.id)}
          {const current = $derived(sort.by === column.sort)}
          <div class="cell {column.id}" role="columnheader" aria-sort={current ? (sort.desc ? 'descending' : 'ascending') : 'none'}>
            <button type="button" tabindex="-1" title="Sort by {column.label}" onclick={() => sortBy(column.sort)}>
              <span>{column.label}</span>
              {#if current}<Icon name={sort.desc ? 'caret-down' : 'caret-up'} size={10} />{/if}
            </button>
          </div>
        {/each}
      </div>
    </div>

    <div class="body" role="rowgroup" style:height="{total * ROW}px" {@attach win.attach}>
      {#each win.slots as index, slot (slot)}
        {#if index >= 0}
          {const track = $derived(songs.get(index))}
          <!-- svelte-ignore a11y_click_events_have_key_events -->
          <div
            class={['row song-row', { odd: index % 2 === 1, selected: index === active, playing: track !== undefined && player.track?.id === track.id }]}
            tabindex="-1"
            role="row"
            id="{uid}-{index}"
            aria-rowindex={index + 2}
            aria-selected={index === active}
            style:transform="translateY({index * ROW}px)"
            onclick={() => (active = index)}
            ondblclick={() => play(index)}
            oncontextmenu={(event) => {
              active = index;
              openMenu(event, index);
            }}
          >
            {#if track}
              <div class="cell title" role="gridcell"><span class="truncate">{track.title}</span>{#if track.explicit}<span class="tag" title="Explicit">E</span>{/if}</div>
              <div class="cell artist truncate" role="gridcell">{joinArtists(track.artists)}</div>
              <div class="cell album truncate" role="gridcell">{track.album.title}</div>
              <div class="cell time" role="gridcell">{formatTime(track.durationMs)}</div>
              <div class="cell format" role="gridcell">{formatShort(track.format)}</div>
            {:else}
              <div class="cell title" role="gridcell"><span class="pending"></span></div>
            {/if}
          </div>
        {/if}
      {/each}
    </div>
  </div>
{/if}

<style>
  .table {
    position: relative;
    margin: 0 calc(var(--s-4) * -1);
  }
  .table:focus-visible {
    outline: none;
  }
  .head {
    position: sticky;
    top: 0;
    z-index: 2;
    background: var(--bg);
    box-shadow: 0 1px 0 var(--separator);
  }
  .head-row,
  .row {
    display: flex;
    align-items: center;
    padding: 0 var(--s-4);
  }
  .head-row {
    height: 28px;
  }
  .head button {
    display: inline-flex;
    align-items: center;
    gap: var(--s-2);
    height: 28px;
    max-width: 100%;
    font: var(--subheadline-strong);
    color: var(--text-2);
  }
  .head [aria-sort='ascending'] button,
  .head [aria-sort='descending'] button {
    color: var(--text);
  }
  .head button:active {
    opacity: 0.6;
  }
  .body {
    position: relative;
    contain: layout style;
  }
  .row {
    position: absolute;
    top: 0;
    left: 0;
    right: 0;
    height: 32px;
    border-radius: var(--r-s);
    contain: layout style paint;
    will-change: transform;
  }
  .row.odd {
    background: var(--stripe);
  }
  .row.selected {
    background: var(--fill-2);
  }
  .focused .row.selected {
    background: var(--accent);
    color: var(--on-accent);
    --text-2: var(--on-accent);
    --accent-text: var(--on-accent);
    --fill-3: rgb(255 255 255 / 0.25);
  }
  .cell {
    min-width: 0;
    padding-right: var(--s-6);
  }
  .title {
    flex: 3 1 0;
    display: flex;
    align-items: center;
    gap: var(--s-3);
  }
  .playing .title {
    color: var(--accent-text);
    font-weight: 500;
  }
  .artist,
  .album {
    flex: 2 1 0;
    color: var(--text-2);
  }
  .head .artist,
  .head .album {
    color: inherit;
  }
  .time {
    flex: none;
    width: 72px;
    color: var(--text-2);
    text-align: right;
  }
  .head .time button {
    margin-left: auto;
  }
  .head .time {
    display: flex;
  }
  .format {
    flex: none;
    width: 124px;
    padding-right: 0;
    color: var(--text-2);
    font: var(--callout);
  }
  .pending {
    width: 38%;
    height: 8px;
    border-radius: 4px;
    background: var(--fill-2);
  }
  @media (forced-colors: active) {
    .row.selected {
      background: Highlight;
      color: HighlightText;
      forced-color-adjust: none;
    }
  }
</style>
