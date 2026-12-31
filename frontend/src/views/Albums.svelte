<!-- Every album in the library, as a grid. Sorted by artist unless the menu says otherwise. -->
<script lang="ts">
  import AlbumGrid from '../components/AlbumGrid.svelte';
  import EmptyState from '../components/EmptyState.svelte';
  import Icon from '../components/Icon.svelte';
  import ViewHeader from '../components/ViewHeader.svelte';
  import { api, type Album } from '$lib/api';
  import { formatCount } from '$lib/format';
  import { cached, library, remember } from '$lib/state/library.svelte';
  import { Paged } from '$lib/state/paged.svelte';
  import { message } from '$lib/state/resource.svelte';
  import { ui } from '$lib/state/ui.svelte';

  const sorts = [
    { id: 'artist', label: 'Artist', desc: false },
    { id: 'title', label: 'Title', desc: false },
    { id: 'year', label: 'Year', desc: true },
    { id: 'added', label: 'Date Added', desc: true },
  ];
  let sort = $state(cached<string>('albums:sort') ?? 'artist');
  const chosen = $derived(sorts.find((s) => s.id === sort) ?? sorts[0]);

  const albums = $derived.by(() => {
    const key = `albums:${chosen.id}@${library.revision}`;
    const { id, desc } = chosen;
    return (
      cached<Paged<Album>>(key) ??
      remember(key, new Paged<Album>((offset, limit) => api.library.albums({ offset, limit, sort: id, desc, filter: '', losslessOnly: false })))
    );
  });
  const total = $derived(albums.total < 0 ? library.stats.albums : albums.total);
</script>

<ViewHeader title="Albums" detail={formatCount(total, 'album')}>
  <button
    type="button"
    class="btn"
    aria-haspopup="menu"
    onclick={(event) =>
      ui.openMenu(
        event,
        sorts.map((s) => ({
          label: s.label,
          checked: s.id === sort,
          action: () => {
            sort = s.id;
            remember('albums:sort', s.id);
          },
        })),
        'Sort albums by',
      )}
  >
    <Icon name="sort-ascending" size={14} />Sort by {chosen.label}
  </button>
</ViewHeader>

{#if albums.error}
  <EmptyState icon="warning" error title="Could not load albums" detail={message(albums.error)} action="Try Again" onaction={() => albums.retry(0, 1)} />
{:else}
  {#key albums}
    <AlbumGrid label="Albums" count={total} get={(i) => albums.get(i)} onrange={(a, b) => albums.ensure(a, b)} />
  {/key}
{/if}
