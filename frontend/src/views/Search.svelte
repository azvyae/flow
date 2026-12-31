<!--
  Search results. Two sections that are never merged: "Library" (local files) and
  "Spotify". Spotify's rules forbid mixing its content with other sources, so its results
  get their own section, with their own attribution, below the library's.
-->
<script lang="ts">
  import AlbumGrid from '../components/AlbumGrid.svelte';
  import Artwork from '../components/Artwork.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Icon from '../components/Icon.svelte';
  import SpotifyLink from '../components/SpotifyLink.svelte';
  import TrackList from '../components/TrackList.svelte';
  import { api, type SearchResults } from '$lib/api';
  import { trackMenu } from '$lib/actions';
  import { formatCount } from '$lib/format';
  import { musicDetail } from '$lib/router';
  import { spotify } from '$lib/state/spotify.svelte';
  import { player } from '$lib/state/player.svelte';
  import { message, resource } from '$lib/state/resource.svelte';
  import { router } from '$lib/state/router.svelte';

  let { query }: { query: string } = $props();

  const results = resource(() => `search:${query}`, () => query ? api.library.search(query, 8) : Promise.resolve(undefined));
  const data = $derived(results.value);
  const spotifyResults = resource(
    () => spotify.status?.loggedIn ? query : '',
    () => spotify.status?.loggedIn && query ? api.spotify.search(query, 8) : Promise.resolve(undefined),
    () => false,
  );
  function empty(data: SearchResults) {
    return data.tracks.length + data.albums.length + data.artists.length + data.playlists.length === 0;
  }

  function play(data: SearchResults, index: number) {
    const track = data.tracks[index];
    if (!track.playable) return;
    if (track.source === 'spotify') {
      player.play({ contextId: track.id });
    } else {
      player.play({ trackIds: data.tracks.map((item) => item.id), startIndex: index });
    }
  }
</script>

{#snippet resultsList(data: SearchResults)}
  {#if data.tracks.length}
    <h3>Songs</h3>
    <TrackList
      label="Songs"
      tracks={data.tracks}
      showArtwork
      showAlbum
      onplay={(index) => play(data, index)}
      menu={(index) => trackMenu(data.tracks[index], { play: () => play(data, index) })}
    />
  {/if}
  {#if data.albums.length}
    <h3>Albums</h3>
    <AlbumGrid label="Albums" count={data.albums.length} get={(i) => data.albums[i]} />
  {/if}
  {#if data.artists.length}
    <h3>Artists</h3>
    <ul class="links">
      {#each data.artists as artist (artist.id)}
        <li>
          <button type="button" onclick={() => router.go(musicDetail('artist', artist.id))}>
            <Artwork url={artist.artworkUrl} size={36} shape="circle" glyph="user" source={artist.source} />
            <span class="text">
              <span class="name truncate" title={artist.name}>{artist.name}</span>
              {#if artist.source !== 'spotify'}<span class="detail">{formatCount(artist.albumCount, 'album')}</span>{/if}
            </span>
          </button>
        </li>
      {/each}
    </ul>
  {/if}
  {#if data.playlists.length}
    <h3>Playlists</h3>
    <ul class="links">
      {#each data.playlists as playlist (playlist.id)}
        <li>
          <button type="button" onclick={() => router.go(musicDetail('playlist', playlist.id))}>
            <Artwork url={playlist.artworkUrl} size={36} glyph="playlist" source={playlist.source} />
            <span class="text">
              <span class="name truncate" title={playlist.name}>{playlist.name}</span>
              <span class="detail">{formatCount(playlist.trackCount, 'song')}</span>
            </span>
          </button>
        </li>
      {/each}
    </ul>
  {/if}
{/snippet}

{#if !query}
  <EmptyState icon="magnifying-glass" title="Search your music" detail="Type a title, an artist or an album." />
{:else}
  <h1 class="large-title heading truncate">Results for “{query}”</h1>

  <section aria-labelledby="search-library">
    <h2 id="search-library" class="source">Library</h2>
    {#if results.error}
      <EmptyState compact icon="warning" error title="Could not search the library" detail={message(results.error)} action="Try Again" onaction={results.reload} />
    {:else if data && empty(data)}
      <p class="nothing">Nothing in your library matches “{query}”.</p>
    {:else if data}
      {@render resultsList(data)}
    {:else}
      <p role="status">Searching the library…</p>
    {/if}
  </section>

  <section class="spotify" aria-labelledby="search-spotify">
    <h2 id="search-spotify" class="source">Spotify</h2>
    {#if spotify.status?.loggedIn}
      <SpotifyLink href={`https://open.spotify.com/search/${encodeURIComponent(query)}`} />
      {#if spotifyResults.error}
        <EmptyState compact icon="warning" error title="Could not search Spotify" detail={message(spotifyResults.error)} action="Try Again" onaction={spotifyResults.reload} />
      {:else if spotifyResults.value && empty(spotifyResults.value)}
        <p class="nothing">Nothing on Spotify matches “{query}”.</p>
      {:else if spotifyResults.value}
        {@render resultsList(spotifyResults.value)}
      {:else}
        <p role="status">Searching Spotify…</p>
      {/if}
    {:else}
      <div class="connect">
        <Icon name="plugs-connected" size={22} />
        <p>Sign in to search the Spotify catalogue.</p>
        <button type="button" class="btn" onclick={() => router.go({ view: 'spotify', path: 'connect' })}>Spotify Setup</button>
      </div>
    {/if}
  </section>
{/if}

<style>
  .heading {
    padding: var(--s-4) 0 var(--s-6);
  }
  section + section {
    margin-top: var(--s-9);
    padding-top: var(--s-7);
    border-top: 1px solid var(--separator);
  }
  .source {
    font: var(--title-1);
    margin-bottom: var(--s-5);
  }
  h3 {
    font: var(--headline);
    color: var(--text-2);
    margin: var(--s-7) 0 var(--s-4);
  }
  h3:first-of-type {
    margin-top: 0;
  }
  .nothing {
    color: var(--text-2);
  }
  .links {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(240px, 1fr));
    gap: var(--s-2) var(--s-6);
  }
  .links button {
    display: flex;
    align-items: center;
    gap: var(--s-5);
    width: 100%;
    padding: var(--s-3) var(--s-4);
    border-radius: var(--r-m);
    text-align: left;
  }
  .links button:hover {
    background: var(--fill);
  }
  .links button:active {
    background: var(--fill-3);
  }
  .text {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .name {
    font-weight: 500;
  }
  .detail {
    color: var(--text-2);
    font: var(--callout);
  }
  .connect {
    display: flex;
    align-items: center;
    gap: var(--s-5);
    padding: var(--s-5) var(--s-6);
    border-radius: var(--r-l);
    background: var(--fill);
    color: var(--text-2);
  }
  .connect p {
    flex: 1;
    color: var(--text);
  }
</style>
