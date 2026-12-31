<!--
  One album: artwork, title, artist, year, the format badge, Play and Shuffle, then its
  tracks, grouped by disc when there is more than one.
-->
<script lang="ts">
  import Artwork from '../components/Artwork.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import SpotifyLink from '../components/SpotifyLink.svelte';
  import Icon from '../components/Icon.svelte';
  import QualityBadge from '../components/QualityBadge.svelte';
  import TrackList from '../components/TrackList.svelte';
  import { api, type Track } from '$lib/api';
  import { trackMenu } from '$lib/actions';
  import { codecName, formatBadge, formatCount, formatTotal, joinArtists } from '$lib/format';
  import { canPlaySpotify } from '$lib/state/spotify.svelte';
  import { player } from '$lib/state/player.svelte';
  import { message, resource } from '$lib/state/resource.svelte';
  import { musicDetail, pathFor } from '$lib/router';
  import { router } from '$lib/state/router.svelte';

  let { id, fromSpotify = false }: { id: string; fromSpotify?: boolean } = $props();
  const playable = $derived(!fromSpotify || canPlaySpotify());

  const album = resource(() => `album:${id}`, () => fromSpotify ? api.spotify.album(id) : api.library.album(id), () => !fromSpotify);
  const data = $derived(album.value);
  const badge = $derived(formatBadge(data?.format ?? null));
  const discs = $derived.by(() => {
    const groups = new Map<number, Track[]>();
    for (const track of data?.tracks ?? []) {
      const disc = track.discNumber || 1;
      if (!groups.has(disc)) groups.set(disc, []);
      groups.get(disc)!.push(track);
    }
    return [...groups.entries()].sort((a, b) => a[0] - b[0]);
  });
  const artistName = $derived(data ? joinArtists(data.artists) : '');
  const play = (trackId = '', shuffle = false) => playable && player.play({ contextId: id, trackId, shuffle });
</script>

{#if album.error}
  <EmptyState icon="warning" error title="Could not open this album" detail={message(album.error)} action="Try Again" onaction={album.reload} />
{:else if data}
  <header class="album">
    <Artwork url={data.artworkUrl} size={208} source={data.source} glyph="vinyl-record" />
    <div class="text">
      <h1 class="large-title selectable">{data.title}</h1>
      <p class="title-3 artist">
        {#each data.artists as artist, i (artist.id)}
          {#if i > 0}<span class="secondary">, </span>{/if}
          <a
            href="#{pathFor(musicDetail('artist', artist.id))}"
            onclick={(event) => {
              event.preventDefault();
              router.go(musicDetail('artist', artist.id));
            }}>{artist.name}</a
          >
        {/each}
      </p>
      <p class="secondary meta">
        {[data.year || '', formatCount(data.trackCount, 'song'), formatTotal(data.durationMs)].filter(Boolean).join(' · ')}
      </p>
      {#if badge}
        <p class="quality">
          <QualityBadge {badge} />
          {#if data.format && data.format.lossless}<span class="codec">{codecName(data.format.codec)}</span>{/if}
        </p>
      {/if}
      {#if fromSpotify}<SpotifyLink href={data.externalUrl || undefined} />{/if}
      <div class="actions">
        <button type="button" class="btn primary large" disabled={!playable} onclick={() => play()}><Icon name="play-fill" size={14} />Play</button>
        <button type="button" class="btn large" disabled={!playable} onclick={() => play('', true)}><Icon name="shuffle" size={14} />Shuffle</button>
      </div>
    </div>
  </header>

  {#each discs as [disc, tracks] (disc)}
    {#if discs.length > 1}<h2 class="disc">Disc {disc}</h2>{/if}
    <TrackList
      label={discs.length > 1 ? `Disc ${disc}` : 'Tracks'}
      {tracks}
      showNumber
      albumArtist={artistName}
      onplay={(index) => tracks[index].playable && play(tracks[index].id)}
      menu={(index) => trackMenu(tracks[index], { play: () => play(tracks[index].id), hideAlbum: true })}
    />
  {/each}
{:else}
  <p role="status">Loading album…</p>
{/if}

<style>
  .album {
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
  .artist {
    font-weight: 400;
  }
  .meta {
    margin-top: var(--s-2);
  }
  .quality {
    display: flex;
    align-items: center;
    gap: var(--s-4);
    margin-top: var(--s-2);
  }
  .codec {
    padding: 1px 6px;
    border-radius: var(--r-xs);
    box-shadow: 0 0 0 1px var(--separator-strong) inset;
    font: var(--subheadline-strong);
    color: var(--text-2);
  }
  .actions {
    display: flex;
    gap: var(--s-4);
    margin-top: var(--s-5);
  }
  .actions .btn {
    min-width: 104px;
  }
  .disc {
    font: var(--headline);
    color: var(--text-2);
    margin: var(--s-6) 0 var(--s-3);
    padding: 0 var(--s-4);
  }
</style>
