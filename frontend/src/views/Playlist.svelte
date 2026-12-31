<!--
  One playlist: its name, length, Play and Shuffle, and its tracks. A local playlist can be
  reordered (drag, or Alt+Up / Alt+Down) and tracks removed (Delete, or the menu).
-->
<script lang="ts">
  import Artwork from '../components/Artwork.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import SpotifyLink from '../components/SpotifyLink.svelte';
  import Icon from '../components/Icon.svelte';
  import TrackList from '../components/TrackList.svelte';
  import { api } from '$lib/api';
  import { trackMenu } from '$lib/actions';
  import { formatCount, formatTotal } from '$lib/format';
  import { canPlaySpotify } from '$lib/state/spotify.svelte';
  import { player } from '$lib/state/player.svelte';
  import { message, resource } from '$lib/state/resource.svelte';
  import { ui } from '$lib/state/ui.svelte';
  import { moved } from '$lib/virtual';

  let { id, fromSpotify = false }: { id: string; fromSpotify?: boolean } = $props();
  const playable = $derived(!fromSpotify || canPlaySpotify());

  let offset = $state(0);
  const pageSize = 20;
  const playlist = resource(() => `playlist:${id}:${offset}`, () => fromSpotify ? api.spotify.playlist(id, offset, pageSize) : api.library.playlist(id), () => !fromSpotify);
  const data = $derived(playlist.value);
  const tracks = $derived(data?.tracks ?? []);
  // By position, not by track: a playlist may hold the same track twice.
  const play = (index: number) => {
    const track = tracks[index];
    if (!playable || !track?.playable) return;
    if (fromSpotify) player.play({ contextId: id, trackId: track.id });
    else player.play({ contextId: id, startIndex: index });
  };

  function move(from: number, to: number) {
    if (!data) return;
    // The new order shows at once; the backend is told, and its answer confirms it.
    playlist.value = { ...data, tracks: moved(data.tracks, from, to) };
    api.library.movePlaylistTrack(id, from, to).catch((error) => {
      ui.report(error);
      playlist.reload();
    });
  }
  function remove(index: number) {
    if (!data) return;
    const next = data.tracks.filter((_, i) => i !== index);
    playlist.value = { ...data, tracks: next, trackCount: next.length, durationMs: next.reduce((sum, t) => sum + t.durationMs, 0) };
    api.library.removeFromPlaylist(id, [index]).catch((error) => {
      ui.report(error);
      playlist.reload();
    });
  }
</script>

{#if playlist.error}
  <EmptyState icon="warning" error title="Could not open this playlist" detail={message(playlist.error)} action="Try Again" onaction={playlist.reload} />
{:else if data}
  <header class="playlist">
    <Artwork url={data.artworkUrl} size={144} source={data.source} glyph="playlist" />
    <div class="text">
      <h1 class="large-title selectable">{data.name}</h1>
      <p class="secondary">
        {[formatCount(fromSpotify ? data.trackCount : tracks.length, 'song'), tracks.length ? formatTotal(tracks.reduce((sum, t) => sum + t.durationMs, 0)) : ''].filter(Boolean).join(' · ')}
      </p>
      {#if fromSpotify}<SpotifyLink href={data.externalUrl || undefined} />{/if}
      <div class="actions">
        <button type="button" class="btn primary large" disabled={!playable || (fromSpotify ? data.trackCount === 0 : tracks.length === 0)} onclick={() => player.play({ contextId: id, shuffle: false })}>
          <Icon name="play-fill" size={14} />Play
        </button>
        <button type="button" class="btn large" disabled={!playable || (fromSpotify ? data.trackCount === 0 : tracks.length === 0)} onclick={() => player.play({ contextId: id, shuffle: true })}>
          <Icon name="shuffle" size={14} />Shuffle
        </button>
      </div>
    </div>
  </header>

  {#if tracks.length === 0}
    <EmptyState compact icon="playlist" title="This playlist is empty" detail={fromSpotify ? "No tracks are available to browse on this page." : "Right-click a song and choose Add to Playlist to put it here."} />
  {:else}
    <TrackList
      label="Tracks in {data.name}"
      {tracks}
      showArtwork
      showAlbum
      reorderable={data.editable}
      onmove={data.editable ? move : undefined}
      onremove={data.editable ? remove : undefined}
      onplay={play}
      menu={(index) =>
        trackMenu(tracks[index], {
          play: () => play(index),
          extra: data.editable ? [{ label: 'Remove from Playlist', action: () => remove(index) }] : [],
        })}
    />
  {/if}
  {#if fromSpotify && (offset > 0 || (tracks.length > 0 && offset + pageSize < data.trackCount))}
    <div class="actions">
      <button type="button" class="btn" disabled={offset === 0} onclick={() => (offset -= pageSize)}>Previous Page</button>
      <button type="button" class="btn" disabled={offset + pageSize >= data.trackCount} onclick={() => (offset += pageSize)}>Next Page</button>
    </div>
  {/if}
{:else}
  <p role="status">Loading playlist…</p>
{/if}

<style>
  .playlist {
    display: flex;
    align-items: flex-end;
    gap: var(--s-8);
    padding: var(--s-4) 0 var(--s-8);
  }
  .text {
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: var(--s-2);
  }
  .actions {
    display: flex;
    gap: var(--s-4);
    margin-top: var(--s-4);
  }
  .actions .btn {
    min-width: 104px;
  }
</style>
