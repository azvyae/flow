<script lang="ts">
  import AlbumGrid from '../../components/AlbumGrid.svelte';
  import Artwork from '../../components/Artwork.svelte';
  import EmptyState from '../../components/EmptyState.svelte';
  import Icon from '../../components/Icon.svelte';
  import SpotifyLink from '../../components/SpotifyLink.svelte';
  import TrackList from '../../components/TrackList.svelte';
  import { api, type Track } from '$lib/api';
  import { trackMenu } from '$lib/actions';
  import { musicDetail, pathFor } from '$lib/router';
  import { player } from '$lib/state/player.svelte';
  import { message, resource } from '$lib/state/resource.svelte';
  import { router } from '$lib/state/router.svelte';
  import { canPlaySpotify } from '$lib/state/spotify.svelte';

  let { kind }: { kind: 'albums' | 'liked' | 'playlists' } = $props();
  const names = { albums: 'Saved Albums', liked: 'Liked Songs', playlists: 'Playlists' };
  const links = { albums: 'albums', liked: 'tracks', playlists: 'playlists' };
  const limit = 20;
  let offset = $state(0);
  const page = resource(
    () => `${kind}:${offset}`,
    async () => {
      switch (kind) {
        case 'albums': return { kind, ...await api.spotify.savedAlbums(offset, limit) };
        case 'liked': return { kind, ...await api.spotify.savedTracks(offset, limit) };
        case 'playlists': return { kind, ...await api.spotify.playlists(offset, limit) };
      }
    },
    () => false,
  );
  const play = (track: Track) => {
    if (canPlaySpotify() && track.playable) player.play({ contextId: 'spotify:collection', trackId: track.id });
  };
</script>

<header>
  <h1 class="large-title">{names[kind]}</h1>
  <SpotifyLink href="https://open.spotify.com/collection/{links[kind]}" />
</header>

{#if page.error}
  <EmptyState icon="warning" error title="Could not load {names[kind]}" detail={message(page.error)} action="Try Again" onaction={page.reload} />
{:else if page.value}
  {const data = $derived(page.value)}
  {#if data.items.length === 0}
    <EmptyState compact icon="music-note" title="No items on this page" />
  {:else if data.kind === 'albums'}
    <AlbumGrid label={names[kind]} count={data.items.length} get={(index) => data.items[index]} />
  {:else if data.kind === 'liked'}
    <button class="btn primary play" type="button" disabled={!canPlaySpotify()} onclick={() => player.play({ contextId: 'spotify:collection' })}>
      <Icon name="play-fill" size={14} />Play
    </button>
    <TrackList label={names[kind]} tracks={data.items} showArtwork showAlbum onplay={(index) => play(data.items[index])}
      menu={(index) => trackMenu(data.items[index], { play: () => play(data.items[index]) })} />
  {:else}
    <ul class="playlists">
      {#each data.items as playlist (playlist.id)}
        {const to = $derived(musicDetail('playlist', playlist.id))}
        <li>
          <a href="#{pathFor(to)}" onclick={(event) => { event.preventDefault(); router.go(to); }}>
            <Artwork url={playlist.artworkUrl} source="spotify" size={48} glyph="playlist" />
            <span class="truncate">{playlist.name}</span>
          </a>
        </li>
      {/each}
    </ul>
  {/if}
  {#if offset > 0 || offset + limit < data.total}
    <nav aria-label="{names[kind]} pages">
      <button class="btn" type="button" disabled={offset === 0} onclick={() => (offset -= limit)}>Previous Page</button>
      <span>Page {offset / limit + 1}</span>
      <button class="btn" type="button" disabled={offset + limit >= data.total} onclick={() => (offset += limit)}>Next Page</button>
    </nav>
  {/if}
{:else}
  <p role="status">Loading {names[kind]}…</p>
{/if}

<style>
  header { padding-block: var(--s-4); }
  .play { margin-bottom: var(--s-5); }
  nav { display: flex; align-items: center; gap: var(--s-5); margin-top: var(--s-6); }
  .playlists { display: grid; grid-template-columns: repeat(auto-fill, minmax(200px, 1fr)); gap: var(--s-4); }
  .playlists a { display: flex; align-items: center; gap: var(--s-5); padding: var(--s-3); border-radius: var(--r-m); }
  .playlists a:hover { background: var(--fill); }
</style>
