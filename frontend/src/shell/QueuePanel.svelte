<!--
  The queue, as an inspector on the trailing side: what is playing, then what comes next.
  When the queue is editable its rows can be dragged, moved with Alt+Up / Alt+Down and
  removed; when it is not (Spotify), the panel says who decides the order.
  A very long queue shows its first hundred tracks and counts the rest.
-->
<script lang="ts">
  import Artwork from '../components/Artwork.svelte';
  import SpotifyLink from '../components/SpotifyLink.svelte';
  import TrackList from '../components/TrackList.svelte';
  import { trackMenu } from '$lib/actions';
  import { formatCount, joinArtists } from '$lib/format';
  import { player } from '$lib/state/player.svelte';
  import { moved } from '$lib/virtual';

  const SHOWN = 100;
  const queue = $derived(player.queue);
  const current = $derived(queue.current);
  const upcoming = $derived(queue.upcoming.slice(0, SHOWN));
  const more = $derived(queue.upcoming.length - upcoming.length);

  function move(from: number, to: number) {
    const item = queue.upcoming[from];
    // Show the new order at once; the backend's queue event confirms it.
    player.queue = { ...queue, upcoming: moved(queue.upcoming, from, to) };
    player.moveInQueue(item.uid, to);
  }
  function remove(index: number) {
    const item = queue.upcoming[index];
    player.queue = { ...queue, upcoming: queue.upcoming.filter((_, i) => i !== index) };
    player.removeFromQueue(item.uid);
  }
  function playFrom(index: number) {
    // Playing an upcoming track keeps the rest of the queue: everything before it is skipped.
    if (!queue.editable) return;
    const ids = queue.upcoming.slice(index).map((i) => i.track.id);
    player.play({ trackIds: ids, startIndex: 0 });
  }
</script>

<aside class="queue" aria-label="Queue">
  <header>
    <h2 class="title-3">Queue</h2>
    {#if queue.editable && queue.upcoming.length > 0}
      <button type="button" class="btn" onclick={player.clearQueue}>Clear</button>
    {/if}
  </header>

  <div class="body scroll">
    {#if !current}
      <p class="empty">Nothing is queued. Play an album, a playlist or a song to fill it.</p>
    {:else}
      <h3>Now Playing</h3>
      <div class="current">
        <Artwork url={current.track.artworkUrl} size={48} source={current.track.source} />
        <div class="text">
          <span class="title truncate" title={current.track.title}>{current.track.title}</span>
          <span class="artist truncate" title={joinArtists(current.track.artists)}>{joinArtists(current.track.artists)}</span>
        </div>
      </div>

      {#if queue.source === 'spotify'}<div class="attribution"><SpotifyLink href={current.track.externalUrl || undefined} /></div>{/if}
      <h3>Up Next</h3>
      {#if upcoming.length === 0}
        <p class="empty">Nothing after this track.</p>
      {:else}
        <TrackList
          label="Up next"
          tracks={upcoming.map((i) => i.track)}
          keys={upcoming.map((i) => i.uid)}
          showArtwork
          markPlaying={false}
          reorderable={queue.editable}
          onmove={queue.editable ? move : undefined}
          onremove={queue.editable ? remove : undefined}
          onplay={playFrom}
          menu={(index) =>
            trackMenu(upcoming[index].track, {
              play: () => playFrom(index),
              allowPlay: queue.editable,
              allowEnqueue: queue.editable,
              extra: queue.editable ? [{ label: 'Remove from Queue', action: () => remove(index) }] : [],
            })}
        />
        {#if more > 0}
          <p class="more">and {formatCount(more, 'more track')}</p>
        {/if}
      {/if}
      {#if !queue.editable}
        <p class="note">This queue is kept by Spotify. Tracks can be added to it, but not reordered here.</p>
      {/if}
    {/if}
  </div>
</aside>

<style>
  .queue {
    display: flex;
    flex-direction: column;
    width: var(--queue-width);
    height: 100%;
    background: var(--bg);
    box-shadow: 1px 0 0 var(--separator) inset;
  }
  header {
    flex: none;
    display: flex;
    align-items: center;
    justify-content: space-between;
    height: 44px;
    padding: 0 var(--s-5) 0 var(--s-6);
  }
  .body {
    flex: 1;
    min-height: 0;
    padding: 0 var(--s-4) var(--s-6);
  }
  h3 {
    margin: var(--s-5) 0 var(--s-3);
    padding: 0 var(--s-4);
    font: var(--subheadline-strong);
    color: var(--text-3);
  }
  .attribution { padding-inline: var(--s-4); }
  .current {
    display: flex;
    align-items: center;
    gap: var(--s-5);
    padding: var(--s-2) var(--s-4);
  }
  .text {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .title {
    font: var(--headline);
  }
  .artist {
    color: var(--text-2);
    font: var(--callout);
  }
  .empty,
  .note,
  .more {
    padding: var(--s-3) var(--s-4);
    color: var(--text-2);
    line-height: 1.45;
  }
  .note {
    margin-top: var(--s-4);
    font: var(--callout);
    line-height: 1.45;
  }
  @media (forced-colors: active) {
    .queue {
      border-left: 1px solid CanvasText;
    }
  }
</style>
