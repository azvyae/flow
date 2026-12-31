<!--
  A list of tracks that is short enough to render whole: an album, a playlist, the queue,
  search results. (The 20,000-row Songs table is views/Songs.svelte, which is windowed.)
    <TrackList label="Tracks" {tracks} onplay={(i) => ...} menu={(i) => items} showNumber />
    <TrackList ... showArtwork reorderable onmove={(from, to) => ...} onremove={(i) => ...} />
  Keyboard: arrows, Home and End move; Enter plays; the Menu key opens the context menu;
  when editable, Delete removes and Alt+Up / Alt+Down move the row. Rows can be dragged.
  The owner applies moves and removals to `tracks` at once (and tells the backend), so
  nothing jumps while the backend answers.
-->
<script lang="ts">
  import { tick } from 'svelte';
  import type { Track } from '$lib/api';
  import { setPlaySelection } from '$lib/actions';
  import { formatShort, formatTime, joinArtists } from '$lib/format';
  import { createSpringValue, createVelocityTracker, type SpringValue } from '$lib/motion/spring-value';
  import { ios } from '$lib/motion/ios';
  import { ui, type MenuItem } from '$lib/state/ui.svelte';
  import { player } from '$lib/state/player.svelte';
  import { dropIndex, moveIndex } from '$lib/virtual';
  import Artwork from './Artwork.svelte';
  import Icon from './Icon.svelte';

  interface Props {
    label: string;
    tracks: Track[];
    /** stable keys when the same track can appear twice (queue uids, playlist positions) */
    keys?: string[];
    onplay: (index: number) => void;
    menu?: (index: number) => MenuItem[];
    showNumber?: boolean;
    showArtwork?: boolean;
    showAlbum?: boolean;
    showFormat?: boolean;
    /** hide the artist line when it only repeats the album artist */
    albumArtist?: string;
    reorderable?: boolean;
    onmove?: (from: number, to: number) => void;
    onremove?: (index: number) => void;
    /** mark the playing track; off for the queue, where every row is "upcoming" */
    markPlaying?: boolean;
  }
  let {
    label,
    tracks,
    keys,
    onplay,
    menu,
    showNumber = false,
    showArtwork = false,
    showAlbum = false,
    showFormat = false,
    albumArtist,
    reorderable = false,
    onmove,
    onremove,
    markPlaying = true,
  }: Props = $props();

  const rowHeight = $derived(showArtwork ? 48 : 36);
  let list: HTMLDivElement;
  /** the selected row; -1 until the user picks one */
  let active = $state(-1);
  const hintId = $props.id();

  // ---- drag to reorder ----
  let dragFrom = $state(-1);
  let dragTo = $state(-1);
  /** true for the frame in which the new order lands, so rows do not animate back from their shifted places */
  let frozen = $state(false);
  let pending: { index: number; y: number; id: number; row: HTMLElement } | null = null;
  let offset: SpringValue | undefined;
  const speed = createVelocityTracker();

  const rows = () => [...list.querySelectorAll<HTMLElement>('[role="option"]')];

  function focusRow(index: number) {
    active = Math.max(0, Math.min(tracks.length - 1, index));
    void tick().then(() => rows()[active]?.focus());
  }

  function openMenu(event: MouseEvent | KeyboardEvent, index: number) {
    const items = menu?.(index);
    if (items?.length) ui.openMenu(event, items, tracks[index].title);
  }

  function onkeydown(event: KeyboardEvent, index: number) {
    if (event.key === 'Enter') {
      event.preventDefault();
      onplay(index);
    } else if (event.key === 'ContextMenu' || (event.key === 'F10' && event.shiftKey)) {
      openMenu(event, index);
    } else if (onremove && (event.key === 'Delete' || event.key === 'Backspace')) {
      event.preventDefault();
      onremove(index);
      focusRow(Math.min(index, tracks.length - 2));
    } else if (reorderable && onmove && event.altKey && (event.key === 'ArrowUp' || event.key === 'ArrowDown')) {
      event.preventDefault();
      const to = index + (event.key === 'ArrowUp' ? -1 : 1);
      if (to >= 0 && to < tracks.length) {
        onmove(index, to);
        focusRow(to);
      }
    } else if (!event.altKey && !event.metaKey && !event.ctrlKey) {
      const to = moveIndex(index, event.key, { count: tracks.length });
      if (to !== index) {
        event.preventDefault();
        focusRow(to);
      }
    }
  }

  function onpointerdown(event: PointerEvent, index: number) {
    if (!reorderable || event.button !== 0 || (event.target as HTMLElement).closest('button')) return;
    pending = { index, y: event.clientY, id: event.pointerId, row: event.currentTarget as HTMLElement };
  }

  function onpointermove(event: PointerEvent) {
    if (!pending) return;
    const travelled = event.clientY - pending.y;
    if (dragFrom < 0) {
      // A drag begins after 6 px, so a click or a double click is never mistaken for one.
      if (Math.abs(travelled) < 6) return;
      const row = pending.row;
      row.setPointerCapture(pending.id);
      dragFrom = dragTo = pending.index;
      pending.y = event.clientY;
      offset = createSpringValue(0, (y) => (row.style.transform = `translateY(${y}px)`), { spring: ios.sliderRelease });
      offset.hold();
      speed.reset();
      return;
    }
    speed.add(event.clientY);
    offset?.drag(travelled); // 1:1 under the pointer
    dragTo = dropIndex(dragFrom, travelled, rowHeight, tracks.length);
  }

  function onpointerup() {
    const from = dragFrom;
    const to = dragTo;
    const row = pending?.row;
    pending = null;
    if (from < 0 || !offset || !row) return;
    // Settle into the slot at the speed the hand had, then hand the new order to the owner.
    offset.to((to - from) * rowHeight, {
      fingerVelocity: speed.read(),
      onRest: () => {
        offset?.stop();
        offset = undefined;
        frozen = true;
        requestAnimationFrame(() => requestAnimationFrame(() => (frozen = false)));
        dragFrom = dragTo = -1;
        row.style.transform = '';
        if (to !== from) {
          onmove?.(from, to);
          active = to;
        }
      },
    });
  }

  /** How far a row steps aside while another is dragged across it. */
  function shift(index: number): number {
    if (dragFrom < 0 || index === dragFrom) return 0;
    if (dragFrom < dragTo && index > dragFrom && index <= dragTo) return -rowHeight;
    if (dragFrom > dragTo && index >= dragTo && index < dragFrom) return rowHeight;
    return 0;
  }
</script>

<div
  bind:this={list}
  class={['tracks', { art: showArtwork, dragging: dragFrom >= 0, frozen }]}
  role="listbox"
  aria-label={label}
  aria-describedby="{hintId}-hint"
  style:--row="{rowHeight}px"
  onfocusin={() => setPlaySelection(() => active >= 0 && onplay(active))}
>
  {#each tracks as track, index (keys?.[index] ?? `${track.id}:${index}`)}
    {const current = $derived(markPlaying && player.track?.id === track.id)}
    <!-- svelte-ignore a11y_click_events_have_key_events -->
    <div
      class={['row', { current, lifted: index === dragFrom, unplayable: !track.playable }]}
      role="option"
      aria-selected={index === active}
      tabindex={index === Math.max(0, active) ? 0 : -1}
      style:transform={index !== dragFrom && shift(index) ? `translateY(${shift(index)}px)` : undefined}
      onclick={() => (active = index)}
      ondblclick={() => onplay(index)}
      onfocus={() => (active = index)}
      oncontextmenu={(event) => {
        active = index;
        openMenu(event, index);
      }}
      onkeydown={(event) => onkeydown(event, index)}
      onpointerdown={(event) => onpointerdown(event, index)}
      {onpointermove}
      {onpointerup}
      onpointercancel={onpointerup}
    >
      {#if showNumber}
        <span class="lead">
          {#if current}
            <Icon name={player.playing ? 'speaker-high' : 'speaker-none'} size={14} label={player.playing ? 'Playing' : 'Paused'} />
          {:else}
            {track.trackNumber || index + 1}
          {/if}
        </span>
      {/if}
      {#if showArtwork}
        <Artwork url={track.artworkUrl} size={36} source={track.source} />
      {/if}
      <span class="main">
        <span class="title truncate" title={track.title}>
          {track.title}{#if track.explicit}<span class="tag" title="Explicit">E</span>{/if}
        </span>
        {#if showArtwork || (albumArtist !== undefined && joinArtists(track.artists) !== albumArtist)}
          <span class="artist truncate" title={joinArtists(track.artists)}>{joinArtists(track.artists)}</span>
        {/if}
      </span>
      {#if showAlbum}<span class="album truncate" title={track.album.title}>{track.album.title}</span>{/if}
      {#if showFormat}<span class="format">{formatShort(track.format)}</span>{/if}
      <span class="time">{formatTime(track.durationMs)}</span>
      {#if onremove}
        <!-- Pointer shortcut only: the keyboard and the context menu remove rows too. -->
        <button type="button" class="icon-btn remove" tabindex="-1" aria-hidden="true" title="Remove" onclick={() => onremove(index)}>
          <Icon name="x" size={12} />
        </button>
      {/if}
    </div>
  {/each}
</div>
<p id="{hintId}-hint" class="visually-hidden">
  Press Enter to play.{#if onremove} Press Delete to remove.{/if}{#if reorderable} Press Alt with Up or Down to move a track.{/if}
</p>

<style>
  .tracks {
    display: flex;
    flex-direction: column;
  }
  .row {
    display: flex;
    align-items: center;
    gap: var(--s-5);
    height: var(--row);
    padding: 0 var(--s-4);
    border-radius: var(--r-s);
    /* Rows step aside for a dragged one on the smooth spring. */
    transition: transform var(--spring-smooth-duration) var(--spring-smooth);
  }
  .row:nth-child(even) {
    background: var(--stripe);
  }
  .row:hover {
    background: var(--fill);
  }
  .row[aria-selected='true'] {
    background: var(--fill-2);
  }
  .row:focus-visible {
    outline-offset: -3px;
  }
  .tracks:focus-within .row[aria-selected='true'] {
    background: var(--accent);
    color: var(--on-accent);
    --text-2: var(--on-accent);
    --text-3: var(--on-accent);
    --accent-text: var(--on-accent);
    --fill-3: rgb(255 255 255 / 0.25);
  }
  .row.lifted {
    position: relative;
    z-index: 2;
    background: var(--bg-raised);
    box-shadow: var(--shadow-popover);
    transition: none;
    will-change: transform;
  }
  .dragging {
    cursor: grabbing;
  }
  .frozen .row {
    transition: none;
  }
  .unplayable {
    color: var(--text-disabled);
  }
  .lead {
    flex: none;
    width: 24px;
    display: grid;
    place-items: center end;
    color: var(--text-2);
    font: var(--callout);
  }
  .current .lead,
  .current .title {
    color: var(--accent-text);
  }
  .main {
    flex: 1 1 0;
    min-width: 0;
    display: flex;
    flex-direction: column;
    justify-content: center;
  }
  .art .title {
    font-weight: 500;
  }
  .title .tag {
    margin-left: var(--s-3);
    vertical-align: 1px;
  }
  .artist,
  .album,
  .format {
    color: var(--text-2);
    font: var(--callout);
  }
  .album {
    flex: 0 1 28%;
    min-width: 0;
  }
  .format {
    flex: none;
    width: 96px;
  }
  .time {
    flex: none;
    min-width: 40px;
    text-align: right;
    color: var(--text-2);
    font: var(--callout);
  }
  .remove {
    width: 22px;
    height: 22px;
    margin-left: calc(var(--s-3) * -1);
    opacity: 0;
  }
  .row:hover .remove,
  .row[aria-selected='true'] .remove {
    opacity: 1;
  }
  @media (forced-colors: active) {
    .row[aria-selected='true'] {
      background: Highlight;
      color: HighlightText;
      forced-color-adjust: none;
    }
  }
</style>
