<!-- The sixty albums that arrived last, newest first. -->
<script lang="ts">
  import AlbumGrid from '../components/AlbumGrid.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import ViewHeader from '../components/ViewHeader.svelte';
  import { api } from '$lib/api';
  import { message, resource } from '$lib/state/resource.svelte';

  const recent = resource(() => 'recent', () => api.library.recentlyAdded(60));
  const albums = $derived(recent.value ?? []);
</script>

<ViewHeader title="Recently Added" detail="The latest albums in your library" />

{#if recent.error}
  <EmptyState icon="warning" error title="Could not load recent albums" detail={message(recent.error)} action="Try Again" onaction={recent.reload} />
{:else if recent.value}
  <AlbumGrid label="Recently added albums" count={albums.length} get={(i) => albums[i]} />
{/if}
