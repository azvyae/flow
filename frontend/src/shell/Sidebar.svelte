<!--
  The source list: search, then Library, Playlists and Spotify. Arrow keys move through the
  items and Tab leaves the list (one tab stop). On Windows and Linux, Settings sits at the
  foot; on macOS it lives in the app menu (Command-comma), as Mac apps do.
-->
<script lang="ts">
  import Icon from '../components/Icon.svelte';
  import { newPlaylist } from '$lib/actions';
  import { shortcutLabel } from '$lib/commands';
  import { roving } from '$lib/focus';
  import { formatNumber } from '$lib/format';
  import type { IconName } from '$lib/icons/icons';
  import { pathFor, type Route } from '$lib/router';
  import { library } from '$lib/state/library.svelte';
  import { platform } from '$lib/state/platform.svelte';
  import { spotify } from '$lib/state/spotify.svelte';
  import { router } from '$lib/state/router.svelte';
  import { ui } from '$lib/state/ui.svelte';

  let { onnavigate }: { onnavigate?: () => void } = $props();

  let field: HTMLInputElement;
  let query = $state('');
  let timer = 0;

  const libraryItems: { label: string; icon: IconName; route: Route }[] = [
    { label: 'Recently Added', icon: 'clock-counter-clockwise', route: { view: 'recent' } },
    { label: 'Albums', icon: 'squares-four', route: { view: 'albums' } },
    { label: 'Artists', icon: 'microphone-stage', route: { view: 'artists' } },
    { label: 'Songs', icon: 'music-note', route: { view: 'songs' } },
  ];

  const route = $derived(router.route);
  /** The sidebar item a route belongs to: detail pages keep their section lit. */
  const here = $derived(
    route.view === 'album' ? '/library/albums' : route.view === 'artist' ? '/library/artists' : router.path,
  );

  // The field follows the route, so Back to a search shows what was searched.
  $effect(() => {
    const r = router.route;
    if (r.view === 'search') {
      if (document.activeElement !== field) query = r.query;
    } else if (document.activeElement !== field) {
      query = '';
    }
  });

  $effect(() => {
    if (ui.searchFocus > 0) {
      field.focus();
      field.select();
    }
  });

  function search(text: string) {
    clearTimeout(timer);
    // Results follow the typing; a short pause keeps one request per burst of keys.
    timer = window.setTimeout(() => {
      const to: Route = { view: 'search', query: text.trim() };
      if (router.route.view === 'search') router.replace(to);
      else if (text.trim()) router.go(to);
    }, 120);
  }

  function go(event: MouseEvent, to: Route) {
    event.preventDefault();
    router.go(to);
    onnavigate?.();
  }

  function playlistMenu(event: MouseEvent | KeyboardEvent, id: string, name: string) {
    ui.openMenu(
      event,
      [
        {
          label: 'Rename…',
          action: () =>
            ui.ask({ title: 'Rename Playlist', label: 'Name', value: name, confirm: 'Rename', onConfirm: (next) => void library.renamePlaylist(id, next) }),
        },
        {
          label: 'Delete Playlist',
          separated: true,
          destructive: true,
          action: () => {
            void library.deletePlaylist(id);
            router.forget(pathFor({ view: 'playlist', id }));
          },
        },
      ],
      name,
    );
  }
</script>

{#snippet item(label: string, icon: IconName, to: Route)}
  {const path = $derived(pathFor(to))}
  <li>
    <a class="item" href="#{path}" aria-current={here === path ? 'page' : undefined} onclick={(event) => go(event, to)}>
      <Icon name={icon} size={17} />
      <span class="truncate">{label}</span>
    </a>
  </li>
{/snippet}

<div class="sidebar">
  <div class="top drag">
    {#if platform.os === 'darwin' && !platform.wails}
      <!-- A picture of the traffic lights for browser previews; the real ones are native. -->
      <span class="lights" aria-hidden="true"><i></i><i></i><i></i></span>
    {/if}
  </div>

  <div class="search" role="search">
    <span class="glass"><Icon name="magnifying-glass" size={14} /></span>
    <input
      bind:this={field}
      bind:value={query}
      type="text"
      role="searchbox"
      aria-label="Search"
      placeholder="Search"
      title="Search ({shortcutLabel('search', platform.os)})"
      autocomplete="off"
      autocapitalize="off"
      spellcheck="false"
      oninput={() => search(query)}
      onkeydown={(event) => {
        if (event.key === 'Escape') {
          event.stopPropagation();
          if (query) {
            query = '';
            search('');
          } else {
            field.blur();
          }
        }
      }}
    />
    {#if query}
      <button
        type="button"
        class="clear"
        aria-label="Clear search"
        onclick={() => {
          query = '';
          search('');
          field.focus();
        }}
      >
        <Icon name="x-circle-fill" size={14} />
      </button>
    {/if}
  </div>

  <nav class="lists scroll" aria-label="Sidebar" {@attach roving({ selector: '.item' })}>
    <h2 id="side-library">Library</h2>
    <ul aria-labelledby="side-library">
      {#each libraryItems as entry (entry.label)}
        {@render item(entry.label, entry.icon, entry.route)}
      {/each}
    </ul>

    <h2 id="side-playlists">Playlists</h2>
    <ul aria-labelledby="side-playlists">
      {#each library.playlists as playlist (playlist.id)}
        {const path = $derived(pathFor({ view: 'playlist', id: playlist.id }))}
        <li>
          <a
            class="item"
            href="#{path}"
            aria-current={here === path ? 'page' : undefined}
            onclick={(event) => go(event, { view: 'playlist', id: playlist.id })}
            oncontextmenu={(event) => playlistMenu(event, playlist.id, playlist.name)}
            onkeydown={(event) => {
              if (event.key === 'ContextMenu' || (event.key === 'F10' && event.shiftKey)) playlistMenu(event, playlist.id, playlist.name);
            }}
          >
            <Icon name="playlist" size={17} />
            <span class="truncate">{playlist.name}</span>
          </a>
        </li>
      {/each}
      <li>
        <button type="button" class="item quiet" onclick={() => newPlaylist()}>
          <Icon name="plus" size={17} />
          <span class="truncate">New Playlist</span>
        </button>
      </li>
    </ul>

    <h2 id="side-spotify">Spotify</h2>
    <ul aria-labelledby="side-spotify">
      {#if spotify.status?.loggedIn}
        {@render item('Saved Albums', 'squares-four', { view: 'spotify', path: 'albums' })}
        {@render item('Liked Songs', 'music-notes', { view: 'spotify', path: 'liked' })}
        {@render item('Playlists', 'playlist', { view: 'spotify', path: 'playlists' })}
      {/if}
      {@render item('Spotify Setup', 'plugs-connected', { view: 'spotify', path: 'connect' })}
    </ul>
  </nav>

  <div class="foot">
    {#if library.scan.running}
      <div class="scan" role="status">
        <div class="scan-text">
          <span>Scanning</span>
          <span class="count">{formatNumber(library.scan.done)} of {formatNumber(library.scan.total)}</span>
        </div>
        <div
          class="progress"
          role="progressbar"
          aria-label="Scanning the library"
          aria-valuemin={0}
          aria-valuemax={100}
          aria-valuenow={Math.round(library.scanProgress * 100)}
        >
          <span style:transform="scaleX({library.scanProgress})"></span>
        </div>
      </div>
    {/if}
    {#if platform.os !== 'darwin'}
      <button type="button" class="item" title="Settings ({shortcutLabel('settings', platform.os)})" onclick={() => ui.openSettings()}>
        <Icon name="gear-six" size={17} />
        <span>Settings</span>
      </button>
    {/if}
  </div>
</div>

<style>
  .sidebar {
    display: flex;
    flex-direction: column;
    width: var(--sidebar-width);
    height: 100%;
    background: var(--bg-sidebar);
    box-shadow: -1px 0 0 var(--separator) inset;
  }
  .top {
    flex: none;
    height: var(--toolbar-height);
    display: flex;
    align-items: center;
    padding: 0 var(--s-7);
  }
  /* Windows and Linux have nothing to show above the search field: give the space back. */
  :global(:root:not([data-os='darwin'])) .top {
    height: var(--s-5);
  }
  .lights {
    display: flex;
    gap: 8px;
  }
  .lights i {
    width: 12px;
    height: 12px;
    border-radius: 50%;
    background: #ff5f57;
    box-shadow: 0 0 0 0.5px rgb(0 0 0 / 0.18) inset;
  }
  .lights i:nth-child(2) {
    background: #febc2e;
  }
  .lights i:nth-child(3) {
    background: #28c840;
  }

  .search {
    position: relative;
    flex: none;
    margin: 0 var(--s-5) var(--s-3);
  }
  .glass {
    position: absolute;
    left: 8px;
    top: 7px;
    color: var(--text-2);
    pointer-events: none;
  }
  input {
    width: 100%;
    height: var(--control);
    padding: 0 26px 0 28px;
    border: 0;
    border-radius: var(--r-m);
    background: var(--fill-2);
    color: var(--text);
    user-select: text;
    -webkit-user-select: text;
    cursor: text;
  }
  input::placeholder {
    color: var(--text-2);
    opacity: 1;
  }
  .clear {
    position: absolute;
    right: 2px;
    top: 2px;
    width: 24px;
    height: 24px;
    display: grid;
    place-items: center;
    border-radius: 50%;
    color: var(--text-2);
  }
  .clear:active {
    opacity: 0.6;
  }

  .lists {
    flex: 1;
    min-height: 0;
    padding: 0 var(--s-4) var(--s-5);
  }
  h2 {
    margin: var(--s-6) 0 var(--s-2);
    padding: 0 var(--s-4);
    font: var(--subheadline-strong);
    color: var(--text-3);
  }
  .item {
    display: flex;
    align-items: center;
    gap: var(--s-4);
    width: 100%;
    height: 30px;
    padding: 0 var(--s-4);
    border-radius: var(--r-s);
    color: var(--text);
    text-decoration: none;
    text-align: left;
    cursor: default;
  }
  /* Sidebar icons take the accent colour; the selection itself stays neutral. */
  .item :global(svg) {
    color: var(--accent-text);
  }
  .item.quiet,
  .item.quiet :global(svg) {
    color: var(--text-2);
  }
  .item:hover {
    text-decoration: none;
  }
  .item:active {
    background: var(--fill-2);
  }
  .item[aria-current='page'] {
    background: var(--fill-3);
    font-weight: 500;
  }
  .item:focus-visible {
    outline-offset: -3px;
  }

  .foot {
    flex: none;
    padding: var(--s-3) var(--s-4) var(--s-4);
  }
  .foot .item :global(svg) {
    color: var(--text-2);
  }
  .scan {
    padding: var(--s-3) var(--s-4) var(--s-4);
    display: flex;
    flex-direction: column;
    gap: var(--s-3);
    font: var(--callout);
  }
  .scan-text {
    display: flex;
    justify-content: space-between;
  }
  .count {
    color: var(--text-2);
  }
  .progress {
    height: 4px;
    border-radius: 2px;
    background: var(--track);
    overflow: hidden;
  }
  .progress span {
    display: block;
    height: 100%;
    background: var(--accent);
    transform-origin: left;
    transition: transform 0.2s linear;
  }
  @media (forced-colors: active) {
    .item[aria-current='page'] {
      background: Highlight;
      color: HighlightText;
      forced-color-adjust: none;
    }
    .item[aria-current='page'] :global(svg) {
      color: HighlightText;
    }
    .sidebar {
      border-right: 1px solid CanvasText;
    }
  }
</style>
