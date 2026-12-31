<!--
  The unified toolbar: window dragging, navigation, and playback in one band at the top of
  the content column (the HIG asks Mac apps to keep controls off the bottom edge of a
  window). Leading: sidebar, back, forward. Centre: transport and what is playing.
  Trailing: quality badge, shuffle, repeat, volume, output, queue, then the window buttons
  on Windows and Linux. The scrubber runs along its lower edge.
  As the window narrows, the volume slider folds into a popover and the badge drops its detail.
-->
<script lang="ts">
  import Artwork from '../components/Artwork.svelte';
  import Icon from '../components/Icon.svelte';
  import Popover from '../components/Popover.svelte';
  import QualityBadge from '../components/QualityBadge.svelte';
  import SignalPath from '../components/SignalPath.svelte';
  import SpotifyLink from '../components/SpotifyLink.svelte';
  import Slider from '../components/Slider.svelte';
  import OutputPanel from './OutputPanel.svelte';
  import Scrubber from './Scrubber.svelte';
  import WindowControls from './WindowControls.svelte';
  import { shortcutLabel } from '$lib/commands';
  import { badgeSpoken, joinArtists, playbackBadge } from '$lib/format';
  import type { IconName } from '$lib/icons/icons';
  import { musicDetail } from '$lib/router';
  import { platform } from '$lib/state/platform.svelte';
  import { player } from '$lib/state/player.svelte';
  import { router } from '$lib/state/router.svelte';
  import { ui } from '$lib/state/ui.svelte';

  let { scrolled = false, sidebarShown = true }: { scrolled?: boolean; sidebarShown?: boolean } = $props();

  let width = $state(1200);
  let badgeButton = $state<HTMLButtonElement>();
  let outputButton = $state<HTMLButtonElement>();
  let volumeButton = $state<HTMLButtonElement>();

  const playback = $derived(player.state);
  const track = $derived(playback.track);
  const badge = $derived(playbackBadge(player.signalPath));
  const volumeInline = $derived(width >= 960);
  const badgeCompact = $derived(width < 860);
  const key = (command: Parameters<typeof shortcutLabel>[0]) => {
    const label = shortcutLabel(command, platform.os);
    return label ? ` (${label})` : '';
  };

  const volumeIcon = $derived<IconName>(
    playback.muted || playback.volume === 0 ? 'speaker-x' : playback.volume < 0.5 ? 'speaker-low' : 'speaker-high',
  );
  const deviceIcons: Record<string, IconName> = {
    builtin: 'laptop',
    headphones: 'headphones',
    usb: 'usb',
    hdmi: 'monitor',
    bluetooth: 'bluetooth',
    network: 'broadcast',
    virtual: 'waveform',
  };
  const deviceIcon = $derived<IconName>(deviceIcons[player.device.kind] ?? 'speaker-hifi');
  const repeatLabel = $derived({ off: 'Repeat', all: 'Repeat All', one: 'Repeat One' }[playback.repeat]);
  const volumeText = $derived(playback.muted ? 'Muted' : `${Math.round(playback.volume * 100)}%`);

  function measure(node: HTMLElement) {
    const observer = new ResizeObserver(([entry]) => (width = entry.contentRect.width));
    observer.observe(node);
    return () => observer.disconnect();
  }
</script>

{#snippet volumeSlider()}
  <Slider
    label="Volume"
    value={playback.muted ? 0 : playback.volume}
    valueText={volumeText}
    oninput={(v) => player.setVolume(v)}
  />
{/snippet}

<header class={['toolbar', { scrolled, inset: !sidebarShown }]}>
  <div class="bar drag" role="group" aria-label="Toolbar" {@attach measure}>
    <div class="group nav">
      <button
        type="button"
        class="icon-btn"
        aria-label={sidebarShown ? 'Hide Sidebar' : 'Show Sidebar'}
        title={sidebarShown ? 'Hide Sidebar' : 'Show Sidebar'}
        onclick={() => ui.toggleSidebar()}
      >
        <Icon name="sidebar-simple" size={18} />
      </button>
      <button type="button" class="icon-btn" aria-label="Back" title="Back{key('go-back')}" disabled={!router.canGoBack} onclick={router.back}>
        <Icon name="caret-left" size={16} />
      </button>
      <button type="button" class="icon-btn" aria-label="Forward" title="Forward{key('go-forward')}" disabled={!router.canGoForward} onclick={router.forward}>
        <Icon name="caret-right" size={16} />
      </button>
    </div>

    <div class="group transport">
      <button type="button" class="icon-btn" aria-label="Previous" title="Previous{key('previous')}" disabled={!playback.canPrevious} onclick={player.previous}>
        <Icon name="skip-back-fill" size={18} />
      </button>
      <button
        type="button"
        class="icon-btn play"
        aria-label={player.playing ? 'Pause' : 'Play'}
        title="{player.playing ? 'Pause' : 'Play'}{key('toggle-play')}"
        disabled={!track}
        onclick={player.togglePlay}
      >
        <Icon name={player.playing ? 'pause-fill' : 'play-fill'} size={22} />
      </button>
      <button type="button" class="icon-btn" aria-label="Next" title="Next{key('next')}" disabled={!playback.canNext} onclick={player.next}>
        <Icon name="skip-forward-fill" size={18} />
      </button>
    </div>

    <div class="now">
      {#if track}
        <button
          type="button"
          class="now-button"
          aria-label="Now playing: {track.title} by {joinArtists(track.artists)}. Show album."
          disabled={!track.album.id}
          onclick={() => router.go(musicDetail('album', track.album.id))}
        >
          <Artwork url={track.artworkUrl} size={36} source={track.source} />
          <span class="now-text">
            <span class="now-title truncate" title={track.title}>
              {track.title}{#if track.explicit}<span class="tag" title="Explicit">E</span>{/if}
            </span>
            <span class="now-artist truncate" title="{joinArtists(track.artists)}{track.album.title ? ` — ${track.album.title}` : ''}">{joinArtists(track.artists)}{track.album.title ? ` — ${track.album.title}` : ''}</span>
          </span>
        </button>
        {#if track.source === 'spotify'}<SpotifyLink href={track.externalUrl || undefined} compact />{/if}
      {:else}
        <span class="idle">Not Playing</span>
      {/if}
    </div>

    {#if badge}
      <button
        type="button"
        class="badge-button"
        bind:this={badgeButton}
        aria-haspopup="dialog"
        aria-expanded={ui.popover === 'signal'}
        aria-label="{badgeSpoken(badge, player.signalPath.bitPerfect)}. Signal path."
        title="Signal Path"
        onclick={() => ui.togglePopover('signal')}
      >
        <QualityBadge {badge} bitPerfect={player.signalPath.bitPerfect} compact={badgeCompact} />
      </button>
    {/if}

    <div class="group">
      <button
        type="button"
        class="icon-btn"
        aria-label="Shuffle"
        title="Shuffle"
        aria-pressed={playback.shuffle}
        onclick={player.toggleShuffle}
      >
        <Icon name="shuffle" size={16} />
      </button>
      <button
        type="button"
        class="icon-btn"
        aria-label={repeatLabel}
        title={repeatLabel}
        aria-pressed={playback.repeat !== 'off'}
        onclick={player.cycleRepeat}
      >
        <Icon name={playback.repeat === 'one' ? 'repeat-once' : 'repeat'} size={16} />
      </button>
    </div>

    <div class="group volume">
      <button
        type="button"
        class="icon-btn"
        bind:this={volumeButton}
        aria-label={volumeInline ? (playback.muted ? 'Unmute' : 'Mute') : `Volume, ${volumeText}`}
        title={volumeInline ? (playback.muted ? 'Unmute' : 'Mute') : 'Volume'}
        aria-haspopup={volumeInline ? undefined : 'dialog'}
        aria-expanded={volumeInline ? undefined : ui.popover === 'volume'}
        onclick={() => (volumeInline ? player.toggleMute() : ui.togglePopover('volume'))}
      >
        <Icon name={volumeIcon} size={18} />
      </button>
      {#if volumeInline}
        <div class="volume-track">{@render volumeSlider()}</div>
      {/if}
    </div>

    <div class="group">
      <button
        type="button"
        class="icon-btn"
        bind:this={outputButton}
        aria-label="Output: {player.device.name || 'System default'}"
        title="Output Device"
        aria-haspopup="dialog"
        aria-expanded={ui.popover === 'output'}
        onclick={() => ui.togglePopover('output')}
      >
        <Icon name={deviceIcon} size={18} />
      </button>
      <button
        type="button"
        class="icon-btn"
        aria-label={ui.queue ? 'Hide Queue' : 'Show Queue'}
        title={ui.queue ? 'Hide Queue' : 'Show Queue'}
        aria-pressed={ui.queue}
        onclick={() => ui.toggleQueue()}
      >
        <Icon name="queue" size={18} />
      </button>
    </div>

    <WindowControls />
  </div>

  <Scrubber />
</header>

<Popover open={ui.popover === 'signal'} anchor={badgeButton} label="Signal path" width={360} onclose={() => (ui.popover = null)}>
  <SignalPath path={player.signalPath} />
</Popover>

<Popover open={ui.popover === 'output'} anchor={outputButton} label="Output device" width={320} onclose={() => (ui.popover = null)}>
  <OutputPanel />
</Popover>

<Popover open={ui.popover === 'volume' && !volumeInline} anchor={volumeButton} label="Volume" width={236} onclose={() => (ui.popover = null)}>
  <div class="volume-popover">
    <button type="button" class="icon-btn" aria-label={playback.muted ? 'Unmute' : 'Mute'} title={playback.muted ? 'Unmute' : 'Mute'} onclick={player.toggleMute}>
      <Icon name={volumeIcon} size={18} />
    </button>
    <div class="volume-track wide">{@render volumeSlider()}</div>
  </div>
</Popover>

<style>
  .toolbar {
    position: relative;
    z-index: 5;
    flex: none;
    background: var(--bg);
  }
  /* The edge between toolbar and content appears only once content has scrolled under it. */
  .toolbar::after {
    content: '';
    position: absolute;
    left: 0;
    right: 0;
    bottom: 0;
    height: 1px;
    background: var(--separator);
    opacity: 0;
    transition: opacity 0.15s linear;
  }
  .toolbar.scrolled::after {
    opacity: 1;
  }
  .bar {
    display: flex;
    align-items: center;
    gap: var(--s-5);
    height: var(--toolbar-height);
    padding-left: var(--s-5);
  }
  .inset .bar {
    padding-left: calc(var(--s-5) + var(--window-inset-leading));
  }
  /* macOS has no window buttons of ours at the end, so the bar needs its own margin there. */
  :global([data-os='darwin']) .bar {
    padding-right: var(--s-5);
  }
  .group {
    display: flex;
    align-items: center;
    flex: none;
    gap: var(--s-1);
  }
  .play {
    width: 34px;
    height: 34px;
    border-radius: 50%;
    color: var(--text);
  }
  .transport .icon-btn:not(:disabled) {
    color: var(--text);
  }
  .now {
    flex: 1 1 0;
    min-width: 96px;
    display: flex;
    align-items: center;
  }
  .now-button {
    display: flex;
    align-items: center;
    gap: var(--s-4);
    min-width: 0;
    max-width: 100%;
    padding: 2px var(--s-4) 2px 2px;
    border-radius: var(--r-m);
    text-align: left;
    transition: background-color var(--press-out);
  }
  .now-button:hover:not(:disabled) {
    background: var(--fill);
    transition: background-color var(--hover-in);
  }
  .now-button:active:not(:disabled) {
    background: var(--fill-3);
    transition: none;
  }
  .now-text {
    display: flex;
    flex-direction: column;
    min-width: 0;
  }
  .now-title {
    font: var(--headline);
  }
  .now-title .tag {
    margin-left: var(--s-3);
    vertical-align: 1px;
  }
  .now-artist {
    font: var(--callout);
    color: var(--text-2);
  }
  .idle {
    align-self: center;
    padding-left: var(--s-2);
    color: var(--text-3);
  }
  .badge-button {
    flex: 0 1 auto;
    min-width: 0;
    display: flex;
    align-items: center;
    height: var(--control);
    padding: 0 var(--s-4);
    border-radius: var(--r-full);
    box-shadow: 0 0 0 1px var(--separator-strong) inset;
    transition: background-color var(--press-out);
  }
  .badge-button:hover,
  .badge-button[aria-expanded='true'] {
    background: var(--fill);
    transition: background-color var(--hover-in);
  }
  .badge-button:active {
    background: var(--fill-3);
    transition: none;
  }
  .volume {
    gap: var(--s-2);
  }
  .volume-track {
    width: 84px;
    margin-right: var(--s-3);
  }
  .volume-track.wide {
    flex: 1;
    width: auto;
  }
  .volume-popover {
    display: flex;
    align-items: center;
    gap: var(--s-3);
    padding: var(--s-4) var(--s-5) var(--s-4) var(--s-4);
  }
</style>
