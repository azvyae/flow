// What each command does. The native menu (macOS), the keyboard and the buttons all end
// here, so a command behaves the same however it was asked for, and the dispatcher makes
// sure the menu and the keyboard never both run it for one key press.
import { api, type Track } from '$lib/api';
import { createDispatcher, type Command, type Origin } from './commands';
import { library } from './state/library.svelte';
import { player } from './state/player.svelte';
import { router } from './state/router.svelte';
import { canPlaySpotify } from './state/spotify.svelte';
import { musicDetail } from './router';
import { ui, type MenuItem } from './state/ui.svelte';

/** Lists that hold a selection register how to play it; the last one focused wins. */
let playSelection: (() => void) | null = null;
export function setPlaySelection(play: (() => void) | null) {
  playSelection = play;
}

export function newPlaylist(trackIds: string[] = []) {
  ui.ask({
    title: 'New Playlist',
    label: 'Name',
    value: '',
    confirm: 'Create',
    async onConfirm(name) {
      const playlist = await library.createPlaylist(name, trackIds);
      if (playlist && trackIds.length === 0) router.go({ view: 'playlist', id: playlist.id });
    },
  });
}

/** Closes the topmost transient thing. Returns false when nothing was open. */
export function dismiss(): boolean {
  if (ui.menu) ui.closeMenu();
  else if (ui.prompt) ui.prompt = null;
  else if (ui.popover) ui.popover = null;
  else if (ui.settings) ui.closeSettings();
  else return false;
  return true;
}

const actions: Record<Command, () => void> = {
  settings: () => ui.openSettings(),
  about: () => ui.openSettings('about'),
  'add-folder': () => void library.addFolder(),
  'new-playlist': () => newPlaylist(),
  search: () => {
    if (!ui.sidebarShown) ui.toggleSidebar();
    ui.searchFocus++;
  },
  'toggle-sidebar': () => ui.toggleSidebar(),
  'toggle-queue': () => ui.toggleQueue(),
  'toggle-play': () => player.togglePlay(),
  next: () => player.next(),
  previous: () => player.previous(),
  'volume-up': () => player.nudgeVolume(0.05),
  'volume-down': () => player.nudgeVolume(-0.05),
  'toggle-mute': () => player.toggleMute(),
  'toggle-shuffle': () => player.toggleShuffle(),
  'cycle-repeat': () => player.cycleRepeat(),
  'go-back': () => router.back(),
  'go-forward': () => router.forward(),
  'play-selection': () => playSelection?.(),
  escape: () => void dismiss(),
};

const dispatcher = createDispatcher((command) => actions[command]?.());

/** Runs a command that came from the native menu or from the keyboard. */
export function run(command: Command, origin: Origin): boolean {
  return dispatcher.dispatch(command, origin);
}

/** Starts listening for the native menu. Call once. */
export function listenToMenu(): () => void {
  return api.events.on('menu', (command) => {
    if (command in actions) run(command, 'menu');
  });
}

// ---------------------------------------------------------------- context menus

export interface TrackMenuOptions {
  /** how to play this track in its context (album, playlist, list) */
  play: () => void;
  allowPlay?: boolean;
  allowEnqueue?: boolean;
  /** extra items for the place the track is shown in, such as "Remove from Playlist" */
  extra?: MenuItem[];
  /** leave out "Show Album" on the album's own page, and so on */
  hideAlbum?: boolean;
  hideArtist?: boolean;
}

/** The context menu for one track. Items that do not apply are left out, not dimmed. */
export function trackMenu(track: Track, options: TrackMenuOptions): MenuItem[] {
  const local = track.source === 'local';
  const items: MenuItem[] = [];
  if (track.playable && (local || canPlaySpotify())) {
    if (options.allowPlay !== false) items.push({ label: 'Play', action: options.play });
    if (local && player.state.source !== 'spotify') items.push({ label: 'Play Next', action: () => player.playNext([track.id]) });
    if (options.allowEnqueue !== false && (!player.state.source || player.state.source === track.source)) {
      items.push({ label: 'Add to Queue', action: () => player.addToQueue([track.id]) });
    }
  }
  if (local) {
    items.push({
      label: 'Add to Playlist',
      separated: true,
      items: [
        ...library.playlists
          .filter((p) => p.editable)
          .map((p) => ({ label: p.name, action: () => void library.addToPlaylist(p.id, [track.id]) })),
        { label: 'New Playlist…', separated: library.playlists.length > 0, action: () => newPlaylist([track.id]) },
      ],
    });
  }
  const artist = track.artists[0];
  const show: MenuItem[] = [];
  if (!options.hideAlbum && track.album.id) {
    show.push({ label: 'Show Album', action: () => router.go(musicDetail('album', track.album.id)) });
  }
  if (!options.hideArtist && artist?.id) {
    show.push({ label: 'Show Artist', action: () => router.go(musicDetail('artist', artist.id)) });
  }
  if (show.length) {
    show[0].separated = true;
    items.push(...show);
  }
  if (!local && track.externalUrl) {
    items.push({ label: 'Open Spotify', separated: true, action: () => void api.app.openURL(track.externalUrl).catch((error) => ui.report(error)) });
  }
  if (options.extra?.length) {
    options.extra[0].separated = true;
    items.push(...options.extra);
  }
  return items;
}

/** The context menu for an album tile. */
export function albumMenu(album: { id: string; artists: { id: string }[]; externalUrl?: string }, onArtistPage = false): MenuItem[] {
  const items: MenuItem[] = [
    ...(!album.id.startsWith('spotify:') || canPlaySpotify() ? [
      { label: 'Play', action: () => player.play({ contextId: album.id, shuffle: false }) },
      { label: 'Shuffle', action: () => player.play({ contextId: album.id, shuffle: true }) },
    ] : []),
    { label: 'Show Album', separated: true, action: () => router.go(musicDetail('album', album.id)) },
  ];
  const artist = album.artists[0];
  if (artist?.id && !onArtistPage) {
    items.push({ label: 'Show Artist', action: () => router.go(musicDetail('artist', artist.id)) });
  }
  if (album.externalUrl) {
    const href = album.externalUrl;
    items.push({ label: 'Open Spotify', separated: true, action: () => void api.app.openURL(href).catch((error) => ui.report(error)) });
  }
  return items;
}
