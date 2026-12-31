<!-- Every artist, A to Z, as a windowed list. Enter or a click opens the artist. -->
<script lang="ts">
  import EmptyState from '../components/EmptyState.svelte';
  import Artwork from '../components/Artwork.svelte';
  import ViewHeader from '../components/ViewHeader.svelte';
  import { api, type Artist } from '$lib/api';
  import { formatCount } from '$lib/format';
  import { cached, library, remember } from '$lib/state/library.svelte';
  import { Paged } from '$lib/state/paged.svelte';
  import { message } from '$lib/state/resource.svelte';
  import { router } from '$lib/state/router.svelte';
  import { createWindower } from '$lib/state/windower.svelte';
  import { moveIndex } from '$lib/virtual';

  const ROW = 52;
  const artists = $derived.by(() => {
    const key = `artists@${library.revision}`;
    return (
      cached<Paged<Artist>>(key) ??
      remember(key, new Paged<Artist>((offset, limit) => api.library.artists({ offset, limit, sort: 'title', desc: false, filter: '', losslessOnly: false })))
    );
  });
  const total = $derived(artists.total < 0 ? library.stats.artists : artists.total);
  const win = createWindower({ rowHeight: () => ROW, count: () => total });
  let active = $state(0);
  let focused = $state(false);
  const uid = $props.id();

  $effect(() => artists.ensure(win.start, win.end));

  const open = (artist: Artist | undefined) => artist && router.go({ view: 'artist', id: artist.id });

  function onkeydown(event: KeyboardEvent) {
    if (event.metaKey || event.ctrlKey || event.altKey) return;
    if (event.key === 'Enter') {
      open(artists.get(active));
    } else {
      const next = moveIndex(active, event.key, { count: total, pageRows: win.pageRows });
      if (next === active) return;
      active = next;
      win.reveal(next);
    }
    event.preventDefault();
  }
</script>

<ViewHeader title="Artists" detail={formatCount(total, 'artist')} />

{#if artists.error}
  <EmptyState icon="warning" error title="Could not load artists" detail={message(artists.error)} action="Try Again" onaction={() => artists.retry(0, 1)} />
{:else}
  <div
    class="list"
    role="listbox"
    tabindex="0"
    aria-label="Artists"
    aria-activedescendant={total > 0 ? `${uid}-${active}` : undefined}
    style:height="{total * ROW}px"
    {@attach win.attach}
    {onkeydown}
    onfocus={(event) => (focused = event.currentTarget.matches(':focus-visible'))}
    onblur={() => (focused = false)}
  >
    {#each win.slots as index, slot (slot)}
      {#if index >= 0}
        {const artist = $derived(artists.get(index))}
        <!-- svelte-ignore a11y_click_events_have_key_events -->
        <div
          class={['row', { active: focused && index === active }]}
          role="option"
          tabindex="-1"
          id="{uid}-{index}"
          aria-selected={index === active}
          aria-posinset={index + 1}
          aria-setsize={total}
          style:transform="translateY({index * ROW}px)"
          onclick={() => {
            active = index;
            open(artist);
          }}
        >
          {#if artist}
            <Artwork url={artist.artworkUrl} size={36} shape="circle" glyph="user" source={artist.source} />
            <span class="text">
              <span class="name truncate">{artist.name}</span>
              <span class="detail truncate">{formatCount(artist.albumCount, 'album')} · {formatCount(artist.trackCount, 'song')}</span>
            </span>
          {/if}
        </div>
      {/if}
    {/each}
  </div>
{/if}

<style>
  .list {
    position: relative;
    contain: layout style;
  }
  .list:focus-visible {
    outline: none;
  }
  .row {
    position: absolute;
    top: 0;
    left: 0;
    right: 0;
    height: 52px;
    display: flex;
    align-items: center;
    gap: var(--s-5);
    padding: 0 var(--s-4);
    border-radius: var(--r-m);
    will-change: transform;
  }
  .row:hover {
    background: var(--fill);
  }
  .row:active {
    background: var(--fill-3);
  }
  .row.active {
    outline: 3px solid var(--focus-ring);
    outline-offset: -3px;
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
</style>
