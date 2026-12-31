<!--
  The window: sidebar, then a column with the toolbar (navigation and playback) above the
  content, and the queue as an inspector on the trailing side. This file also owns the
  things there is one of: routing, keyboard shortcuts, scroll restoration, start-up.
-->
<script lang="ts">
  import { onMount, tick } from 'svelte';
  import EmptyState from './components/EmptyState.svelte';
  import Menu from './components/Menu.svelte';
  import Notice from './shell/Notice.svelte';
  import PlaybackBar from './shell/PlaybackBar.svelte';
  import PromptDialog from './shell/PromptDialog.svelte';
  import QueuePanel from './shell/QueuePanel.svelte';
  import SettingsDialog from './shell/SettingsDialog.svelte';
  import Sidebar from './shell/Sidebar.svelte';
  import Album from './views/Album.svelte';
  import Albums from './views/Albums.svelte';
  import Artist from './views/Artist.svelte';
  import Artists from './views/Artists.svelte';
  import FirstRun from './views/FirstRun.svelte';
  import Playlist from './views/Playlist.svelte';
  import RecentlyAdded from './views/RecentlyAdded.svelte';
  import Search from './views/Search.svelte';
  import Songs from './views/Songs.svelte';
  import Spotify from './views/spotify';
  import { dismiss, listenToMenu, run } from '$lib/actions';
  import { commandForKey } from '$lib/commands';
  import { isTyping, usesSpace } from '$lib/focus';
  import { slide } from '$lib/motion/slide.svelte';
  import { perfMode, runSongsScroll } from '$lib/perf';
  import { homePath, type Route } from '$lib/router';
  import { library, loadLibrary } from '$lib/state/library.svelte';
  import { loadPlatform, platform } from '$lib/state/platform.svelte';
  import { loadPlayer } from '$lib/state/player.svelte';
  import { router } from '$lib/state/router.svelte';
  import { loadSettings } from '$lib/state/settings.svelte';
  import { listenToSpotify } from '$lib/state/spotify.svelte';
  import { NARROW, ui } from '$lib/state/ui.svelte';

  let scroller: HTMLElement;
  let page: HTMLElement;
  let scrolled = $state(false);
  /** the offset still to be restored for the entry just navigated to, or -1 */
  let restoring = -1;
  let restoreUntil = 0;

  const route = $derived(router.route);
  const firstRun = $derived(library.empty && route.view !== 'spotify' && route.view !== 'search');

  const titles: Record<Route['view'], string> = {
    recent: 'Recently Added',
    albums: 'Albums',
    album: 'Album',
    artists: 'Artists',
    artist: 'Artist',
    songs: 'Songs',
    playlist: 'Playlist',
    search: 'Search',
    spotify: 'Spotify',
    'not-found': 'Swara',
  };
  $effect(() => {
    // The window is named after what it shows, not after the app.
    document.title = titles[route.view];
  });

  function start() {
    Promise.all([loadPlatform(), loadSettings(), loadPlayer(), loadLibrary()])
      .then(() => {
        // For tools that take pictures or measure: the first data is on screen.
        void tick().then(() => (document.documentElement.dataset.ready = 'true'));
        if (perfMode === 'songs') {
          router.go({ view: 'songs' });
          runSongsScroll();
        }
      })
      .catch((error) => ui.report(error, start));
  }

  onMount(() => {
    router.scroller = scroller;
    start();
    const stopMenu = listenToMenu();
    const stopSpotify = listenToSpotify();
    const onResize = () => {
      const narrow = window.innerWidth < NARROW;
      if (narrow !== ui.narrow) {
        ui.narrow = narrow;
        ui.sidebarOver = false;
      }
    };
    window.addEventListener('resize', onResize);
    // The user took over the scrolling: stop trying to put the page somewhere else.
    const cancelRestore = () => (restoring = -1);
    for (const type of ['wheel', 'pointerdown', 'keydown']) scroller.addEventListener(type, cancelRestore, { passive: true });
    // Content that grows after navigation (data arriving) gets its scroll offset then.
    const observer = new ResizeObserver(restore);
    observer.observe(page);
    return () => {
      stopMenu();
      stopSpotify();
      window.removeEventListener('resize', onResize);
      observer.disconnect();
    };
  });

  // ---- scroll restoration ----
  function restore() {
    if (restoring < 0) return;
    if (performance.now() > restoreUntil) {
      restoring = -1;
      return;
    }
    scroller.scrollTop = restoring;
    if (Math.abs(scroller.scrollTop - restoring) < 1) restoring = -1;
  }
  $effect(() => {
    void router.path;
    restoring = router.savedScroll;
    restoreUntil = performance.now() + 2000;
    void tick().then(() => {
      if (restoring <= 0) {
        scroller.scrollTop = 0;
        restoring = -1;
      } else {
        restore();
      }
    });
  });

  function onscroll() {
    const now = scroller.scrollTop > 0;
    if (now !== scrolled) scrolled = now;
  }
  // ---- keyboard ----
  function onkeydown(event: KeyboardEvent) {
    if (event.defaultPrevented) return;
    if (event.key === 'Escape') {
      if (dismiss()) event.preventDefault();
      else if (ui.narrow && ui.sidebarOver) ui.sidebarOver = false;
      return;
    }
    // While a sheet or a menu is open, shortcuts belong to it.
    if (ui.menu || ui.prompt) return;
    const command = commandForKey(event, {
      os: platform.os,
      typing: isTyping(event.target),
      onControl: usesSpace(event.target),
    });
    if (!command) return;
    event.preventDefault();
    run(command, 'key');
  }

  function oncontextmenu(event: MouseEvent) {
    // The webview's own menu (Reload, Inspect) has no place in the app; text fields keep theirs.
    if (!isTyping(event.target)) event.preventDefault();
  }
</script>

<svelte:window {onkeydown} {oncontextmenu} />

<div class={['window', { narrow: ui.narrow }]}>
  <div class={['sidebar-slot', { open: ui.sidebarShown }]}>
    <div class="sidebar-panel" {@attach slide(() => ui.sidebarShown, 'left')}>
      <Sidebar onnavigate={() => (ui.sidebarOver = false)} />
    </div>
  </div>
  {#if ui.narrow && ui.sidebarOver}
    <button type="button" class="veil" aria-label="Close sidebar" tabindex="-1" onclick={() => (ui.sidebarOver = false)}></button>
  {/if}

  <div class="column">
    <PlaybackBar {scrolled} sidebarShown={ui.sidebarShown && !ui.narrow} />
    <Notice />
    <div class="split">
      <main
        bind:this={scroller}
        class="content content-scroll scroll"
        tabindex="-1"
        {onscroll}
      >
        <div class="page" bind:this={page}>
          {#key router.path}
            {#if !library.ready}
              <!-- Nothing to draw yet; the first answers arrive within a frame or two. -->
            {:else if firstRun}
              <FirstRun />
            {:else if route.view === 'albums'}
              <Albums />
            {:else if route.view === 'recent'}
              <RecentlyAdded />
            {:else if route.view === 'album'}
              <Album id={route.id} />
            {:else if route.view === 'artists'}
              <Artists />
            {:else if route.view === 'artist'}
              <Artist id={route.id} />
            {:else if route.view === 'songs'}
              <Songs />
            {:else if route.view === 'playlist'}
              <Playlist id={route.id} />
            {:else if route.view === 'search'}
              <Search query={route.query} />
            {:else if route.view === 'spotify'}
              <Spotify path={route.path} />
            {:else}
              <EmptyState icon="question" title="This page does not exist" action="Go to Albums" onaction={() => router.go(homePath)} />
            {/if}
          {/key}
        </div>
      </main>

      <div class={['queue-slot', { open: ui.queue }]}>
        <div class="queue-panel" {@attach slide(() => ui.queue, 'right')}>
          <QueuePanel />
        </div>
      </div>
    </div>
  </div>
</div>

<Menu />
<PromptDialog />
<SettingsDialog />

<style>
  .window {
    display: flex;
    height: 100%;
    overflow: hidden;
  }

  /* The slot takes the sidebar's width in the layout; the panel inside it slides.
     Width changes in one step (one layout), the movement is transform only. */
  .sidebar-slot {
    position: relative;
    flex: none;
    width: 0;
  }
  .sidebar-slot.open {
    width: var(--sidebar-width);
  }
  .sidebar-panel {
    position: absolute;
    top: 0;
    bottom: 0;
    left: 0;
    width: var(--sidebar-width);
    will-change: transform;
  }
  /* A narrow window: the sidebar opens over the content instead of beside it. */
  .narrow .sidebar-slot.open {
    width: 0;
  }
  .narrow .sidebar-panel {
    z-index: 20;
    background: var(--bg);
    box-shadow: var(--shadow-dialog);
  }
  .veil {
    position: absolute;
    inset: 0;
    z-index: 19;
    background: var(--bg-scrim);
  }

  .column {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    background: var(--bg);
  }
  .split {
    flex: 1;
    min-height: 0;
    display: flex;
    overflow: hidden;
  }
  .content {
    flex: 1;
    min-width: 0;
    /* A stable gutter keeps the layout from shifting when a page becomes scrollable. */
    scrollbar-gutter: stable;
  }
  .content:focus {
    outline: none;
  }
  .page {
    min-height: 100%;
    padding: var(--s-4) var(--content-pad) var(--s-10);
    display: flow-root;
  }

  .queue-slot {
    position: relative;
    flex: none;
    width: 0;
  }
  .queue-slot.open {
    width: var(--queue-width);
  }
  .queue-panel {
    position: absolute;
    top: 0;
    bottom: 0;
    right: 0;
    width: var(--queue-width);
    will-change: transform;
  }
</style>
