<!-- One artist: name, counts, Play and Shuffle, then their albums, newest first. -->
<script lang="ts">
  import AlbumGrid from '../components/AlbumGrid.svelte';
  import Artwork from '../components/Artwork.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import SpotifyLink from '../components/SpotifyLink.svelte';
  import Icon from '../components/Icon.svelte';
  import { api } from '$lib/api';
  import { formatCount } from '$lib/format';
  import { canPlaySpotify } from '$lib/state/spotify.svelte';
  import { player } from '$lib/state/player.svelte';
  import { message, resource } from '$lib/state/resource.svelte';

  let { id, fromSpotify = false }: { id: string; fromSpotify?: boolean } = $props();
  const playable = $derived(!fromSpotify || canPlaySpotify());

  const artist = resource(() => `artist:${id}`, () => fromSpotify ? api.spotify.artist(id) : api.library.artist(id), () => !fromSpotify);
  const data = $derived(artist.value);
  const albums = $derived(data?.albums ?? []);
</script>

{#if artist.error}
  <EmptyState icon="warning" error title="Could not open this artist" detail={message(artist.error)} action="Try Again" onaction={artist.reload} />
{:else if data}
  <header class="artist">
    <Artwork url={data.artworkUrl} size={96} shape="circle" glyph="user" source={data.source} />
    <div class="text">
      <h1 class="large-title selectable">{data.name}</h1>
      <p class="secondary">{formatCount(data.albumCount, 'album')} · {formatCount(data.trackCount, 'song')}</p>
      {#if fromSpotify}<SpotifyLink href={data.externalUrl || undefined} />{/if}
      <div class="actions">
        <button type="button" class="btn primary large" disabled={!playable} onclick={() => player.play({ contextId: id, shuffle: false })}><Icon name="play-fill" size={14} />Play</button>
        <button type="button" class="btn large" disabled={!playable} onclick={() => player.play({ contextId: id, shuffle: true })}><Icon name="shuffle" size={14} />Shuffle</button>
      </div>
    </div>
  </header>

  <h2 class="section-title">Albums</h2>
  <AlbumGrid label="Albums by {data.name}" count={albums.length} get={(i) => albums[i]} onArtistPage showYear />
{:else}
  <p role="status">Loading artist…</p>
{/if}

<style>
  .artist {
    display: flex;
    align-items: center;
    gap: var(--s-7);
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
