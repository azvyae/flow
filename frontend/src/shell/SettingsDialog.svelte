<!--
  Settings, laid out as a Mac settings window: a fixed row of panes across the top, the
  title naming the pane in view, and the pane last used restored on reopening. It is a
  sheet over the main window because the app has one webview.
  Opened by Command-comma / Ctrl-comma, the app menu (macOS) or the sidebar (Windows, Linux).
-->
<script lang="ts">
  import Dialog from '../components/Dialog.svelte';
  import Icon from '../components/Icon.svelte';
  import Segmented from '../components/Segmented.svelte';
  import Switch from '../components/Switch.svelte';
  import { api, type Appearance } from '$lib/api';
  import { roving } from '$lib/focus';
  import { formatBytes, formatCount, formatNumber, formatTotal } from '$lib/format';
  import type { IconName } from '$lib/icons/icons';
  import { library } from '$lib/state/library.svelte';
  import { platform } from '$lib/state/platform.svelte';
  import { player } from '$lib/state/player.svelte';
  import { router } from '$lib/state/router.svelte';
  import { spotify } from '$lib/state/spotify.svelte';
  import { settings } from '$lib/state/settings.svelte';
  import { ui, type SettingsPane } from '$lib/state/ui.svelte';
  import icon from '../assets/brand/icon-rounded.svg';

  const panes: { id: SettingsPane; label: string; icon: IconName }[] = [
    { id: 'general', label: 'General', icon: 'gear-six' },
    { id: 'library', label: 'Library', icon: 'folder' },
    { id: 'playback', label: 'Playback', icon: 'speaker-hifi' },
    { id: 'spotify', label: 'Spotify', icon: 'plugs-connected' },
    { id: 'about', label: 'About', icon: 'info' },
  ];

  // The pane stays drawn while the sheet closes.
  let pane = $state<SettingsPane>('general');
  $effect(() => {
    if (ui.settings) {
      pane = ui.settings;
      ui.lastPane = ui.settings;
    }
  });
  const title = $derived(panes.find((p) => p.id === pane)?.label ?? 'Settings');
  const stats = $derived(library.stats);
  const dateFormat = new Intl.DateTimeFormat('en', { dateStyle: 'medium', timeStyle: 'short' });
  const open = (url: string) => api.app.openURL(url).catch((error) => ui.report(error));
</script>

<Dialog open={ui.settings !== null} title="{title} Settings" hideTitle width={620} onclose={() => ui.closeSettings()}>
  <div class="settings">
    <div class="head">
      <div class="tabs" role="tablist" aria-label="Settings" {@attach roving({ selector: '[role="tab"]', horizontal: true })}>
        {#each panes as p (p.id)}
          <button
            type="button"
            role="tab"
            id="settings-tab-{p.id}"
            aria-selected={pane === p.id}
            aria-controls="settings-pane"
            onclick={() => ui.openSettings(p.id)}
          >
            <Icon name={p.icon} size={22} />
            <span>{p.label}</span>
          </button>
        {/each}
      </div>
      <button type="button" class="icon-btn close" aria-label="Close" title="Close" onclick={() => ui.closeSettings()}>
        <Icon name="x" size={14} />
      </button>
    </div>

    <div class="pane scroll" id="settings-pane" role="tabpanel" aria-labelledby="settings-tab-{pane}" tabindex="-1">
      {#if pane === 'general'}
        <div class="row">
          <div class="label">
            <span class="name">Appearance</span>
            <span class="help">Automatic follows the system setting.</span>
          </div>
          <Segmented
            label="Appearance"
            value={settings.appearance}
            options={[
              { value: 'auto', label: 'Automatic' },
              { value: 'light', label: 'Light' },
              { value: 'dark', label: 'Dark' },
            ] satisfies { value: Appearance; label: string }[]}
            onchange={(appearance) => void settings.update({ appearance })}
          />
        </div>
      {:else if pane === 'library'}
        <h3>Music Folders</h3>
        {#if library.folders.length === 0}
          <p class="help block">No folders yet. Add the folder that holds your music; Swara reads it and never changes your files.</p>
        {:else}
          <ul class="folders">
            {#each library.folders as folder (folder.path)}
              <li>
                <span class="folder-icon"><Icon name={folder.missing ? 'warning' : 'folder'} size={18} /></span>
                <div class="label">
                  <span class="name truncate selectable" title={folder.path}>{folder.path}</span>
                  <span class="help">
                    {#if folder.missing}
                      This folder cannot be found. Reconnect the drive, or remove the folder.
                    {:else}
                      {formatCount(folder.trackCount, 'track')}{folder.lastScanAt ? ` · scanned ${dateFormat.format(folder.lastScanAt)}` : ''}
                    {/if}
                  </span>
                </div>
                <button type="button" class="btn" aria-label="Remove {folder.path}" onclick={() => void library.removeFolder(folder.path)}>Remove</button>
              </li>
            {/each}
          </ul>
        {/if}
        <div class="actions">
          <button type="button" class="btn" onclick={library.addFolder}>Add Folder…</button>
          <button type="button" class="btn" disabled={library.scan.running || library.folders.length === 0} onclick={library.rescan}>
            <Icon name="arrows-clockwise" size={14} />Rescan
          </button>
        </div>

        {#if library.scan.running}
          <div class="scan" role="status">
            <div class="scan-line">
              <span>Scanning {formatNumber(library.scan.done)} of {formatNumber(library.scan.total)} files</span>
              <span class="help">{Math.round(library.scanProgress * 100)}%</span>
            </div>
            <div class="progress" role="progressbar" aria-label="Scan progress" aria-valuemin={0} aria-valuemax={100} aria-valuenow={Math.round(library.scanProgress * 100)}>
              <span style:transform="scaleX({library.scanProgress})"></span>
            </div>
            <span class="help truncate" title={library.scan.current}>{library.scan.current}</span>
          </div>
        {/if}

        <h3>In the Library</h3>
        <dl class="stats">
          <div><dt>Tracks</dt><dd>{formatNumber(stats.tracks)}</dd></div>
          <div><dt>Lossless</dt><dd>{formatNumber(stats.losslessTracks)}</dd></div>
          <div><dt>Albums</dt><dd>{formatNumber(stats.albums)}</dd></div>
          <div><dt>Artists</dt><dd>{formatNumber(stats.artists)}</dd></div>
          <div><dt>Playing time</dt><dd>{stats.durationMs ? formatTotal(stats.durationMs) : '0 min'}</dd></div>
          <div><dt>Size on disk</dt><dd>{formatBytes(stats.sizeBytes)}</dd></div>
        </dl>
      {:else if pane === 'playback'}
        <div class="row">
          <div class="label">
            <label class="name" for="settings-device">Output Device</label>
            <span class="help">System Default follows the device chosen in the system's sound settings.</span>
          </div>
          <select id="settings-device" class="field select" value={settings.value.outputDeviceId} onchange={(event) => player.setDevice(event.currentTarget.value)}>
            <option value="">System Default</option>
            {#each player.devices as device (device.id)}
              <option value={device.id}>{device.name}</option>
            {/each}
          </select>
        </div>
        <div class="row">
          <div class="label">
            <span class="name">Exclusive Mode</span>
            <span class="help" id="settings-exclusive">Gives Swara sole use of the device, so nothing else can change the audio. Other apps are silent while music plays.</span>
          </div>
          <Switch label="Exclusive mode" describedby="settings-exclusive" checked={settings.value.exclusive} onchange={(exclusive) => void settings.update({ exclusive })} />
        </div>
        <div class="row">
          <div class="label">
            <span class="name">Resume on Start</span>
            <span class="help" id="settings-resume">Restores the last local track and queue, paused where you left them.</span>
          </div>
          <Switch label="Resume on start" describedby="settings-resume" checked={settings.value.resumeOnStart} onchange={(resumeOnStart) => void settings.update({ resumeOnStart })} />
        </div>
      {:else if pane === 'spotify'}
        <div class="spotify-settings">
          <Icon name="plugs-connected" size={32} />
          <p class="name">{spotify.status?.loggedIn ? "Signed in to Spotify" : "Connect Spotify"}</p>
          <p class="help">Manage your Spotify app, Soloist player and account.</p>
          <button
            type="button"
            class="btn"
            onclick={() => {
              ui.closeSettings();
              router.go({ view: 'spotify', path: 'connect' });
            }}>Open Spotify Setup</button
          >
        </div>
      {:else}
        <div class="about">
          <img class="mark" src={icon} width="64" height="64" alt="" />
          <div>
            <p class="title-2">{platform.info?.name ?? 'Swara'}</p>
            <p class="help selectable">
              {[`Version ${platform.info?.version ?? '…'}${platform.info?.commit ? ` (${platform.info.commit})` : ''}`, platform.info ? `${platform.info.os}/${platform.info.arch}` : ''].filter(Boolean).join(' · ')}
            </p>
          </div>
        </div>
        <p class="help block">A music player for local lossless files and Spotify that keeps audio unchanged from the source to the device, and shows when it cannot.</p>
        <p class="help block">Open source under the MIT licence. Icons by Phosphor Icons (MIT).</p>
        <div class="actions">
          <button type="button" class="btn" onclick={() => open('https://github.com/azvyae/swara')}>Source Code<Icon name="arrow-square-out" size={13} /></button>
          <button type="button" class="btn" onclick={() => open('https://github.com/azvyae/swara/blob/main/LICENSE')}>Licence<Icon name="arrow-square-out" size={13} /></button>
          <button type="button" class="btn" onclick={() => open('https://github.com/azvyae/swara/issues')}>Report a Problem<Icon name="arrow-square-out" size={13} /></button>
        </div>
      {/if}
    </div>
  </div>
</Dialog>

<style>
  .settings {
    display: flex;
    flex-direction: column;
    min-height: 0;
  }
  .head {
    position: relative;
    display: flex;
    justify-content: center;
    padding: var(--s-5) var(--s-9) var(--s-4);
    border-bottom: 1px solid var(--separator);
  }
  .tabs {
    display: flex;
    gap: var(--s-2);
  }
  .tabs button {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 3px;
    min-width: 76px;
    padding: var(--s-3) var(--s-4) var(--s-2);
    border-radius: var(--r-m);
    color: var(--text-2);
    font: var(--callout);
  }
  .tabs button:hover {
    background: var(--fill);
  }
  .tabs button[aria-selected='true'] {
    background: var(--fill-2);
    color: var(--accent-text);
    font-weight: 500;
  }
  .tabs button:active {
    background: var(--fill-3);
  }
  .close {
    position: absolute;
    top: var(--s-4);
    right: var(--s-4);
  }
  .pane {
    height: 420px;
    padding: var(--s-7) var(--s-8) var(--s-8);
    display: flex;
    flex-direction: column;
    gap: var(--s-6);
  }
  .row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: var(--s-8);
  }
  .label {
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
    flex: 1;
  }
  .name {
    font: var(--headline);
  }
  .help {
    color: var(--text-2);
    font: var(--callout);
    line-height: 1.45;
  }
  .help.block {
    max-width: 56ch;
  }
  h3 {
    font: var(--headline);
    margin: 0;
  }
  h3:not(:first-child) {
    margin-top: var(--s-4);
  }
  .folders {
    display: flex;
    flex-direction: column;
    border-radius: var(--r-m);
    box-shadow: 0 0 0 1px var(--separator) inset;
  }
  .folders li {
    display: flex;
    align-items: center;
    gap: var(--s-5);
    padding: var(--s-4) var(--s-5);
  }
  .folders li + li {
    border-top: 1px solid var(--separator);
  }
  .folder-icon {
    color: var(--text-2);
  }
  .folders .name {
    font: var(--body);
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: var(--s-4);
  }
  .scan {
    display: flex;
    flex-direction: column;
    gap: var(--s-3);
  }
  .scan-line {
    display: flex;
    justify-content: space-between;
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
  .stats {
    display: grid;
    grid-template-columns: repeat(3, 1fr);
    gap: var(--s-5) var(--s-8);
    margin: 0;
  }
  .stats dt {
    color: var(--text-2);
    font: var(--callout);
  }
  .stats dd {
    margin: 2px 0 0;
    font: var(--title-3);
  }
  .select {
    max-width: 240px;
    padding-right: var(--s-2);
  }
  .spotify-settings {
    flex: 1;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    gap: var(--s-3);
    text-align: center;
    color: var(--text-3);
  }
  .spotify-settings .name {
    color: var(--text);
  }
  .spotify-settings .help {
    max-width: 44ch;
  }
  .spotify-settings .btn {
    margin-top: var(--s-4);
    color: var(--text);
  }
  .about {
    display: flex;
    align-items: center;
    gap: var(--s-6);
  }
  .mark {
    flex: none;
  }
</style>
