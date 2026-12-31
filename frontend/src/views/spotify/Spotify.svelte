<script lang="ts">
  import Album from '../Album.svelte';
  import Artist from '../Artist.svelte';
  import Playlist from '../Playlist.svelte';
  import Connect from './Connect.svelte';
  import Collection from './Collection.svelte';
  import EmptyState from '../../components/EmptyState.svelte';
  import { router } from '$lib/state/router.svelte';
  import { refreshSpotify, spotify } from '$lib/state/spotify.svelte';
  import { message } from '$lib/state/resource.svelte';

  let { path }: { path: string } = $props();
  const [kind, id] = $derived(path.split('/'));
</script>

{#if kind === 'connect'}
  <Connect />
{:else if spotify.error && !spotify.status}
  <EmptyState icon="warning" error title="Could not load Spotify" detail={message(spotify.error)} action="Try Again" onaction={refreshSpotify} />
{:else if !spotify.status}
  <p role="status">Loading Spotify…</p>
{:else if !spotify.status.loggedIn}
  <EmptyState icon="plugs-connected" title="Sign in to Spotify" action="Spotify Setup" onaction={() => router.go({ view: 'spotify', path: 'connect' })} />
{:else}
  {#key path}
    {#if kind === 'album' && id?.startsWith('spotify:album:')}
      <Album {id} fromSpotify />
    {:else if kind === 'artist' && id?.startsWith('spotify:artist:')}
      <Artist {id} fromSpotify />
    {:else if kind === 'playlist' && id?.startsWith('spotify:playlist:')}
      <Playlist {id} fromSpotify />
    {:else if kind === 'albums' || kind === 'liked' || kind === 'playlists'}
      <Collection {kind} />
    {:else}
      <EmptyState icon="warning" title="Spotify page unavailable" action="Spotify Setup" onaction={() => router.go({ view: 'spotify', path: 'connect' })} />
    {/if}
  {/key}
{/if}
