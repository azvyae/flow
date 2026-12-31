<script lang="ts">
  import EmptyState from '../../components/EmptyState.svelte';
  import Switch from '../../components/Switch.svelte';
  import { api, type SpotifyConfig } from '$lib/api';
  import { message } from '$lib/state/resource.svelte';
  import { settings } from '$lib/state/settings.svelte';
  import { refreshSpotify, spotify } from '$lib/state/spotify.svelte';

  const dashboard = 'https://developer.spotify.com/dashboard';
  const downloads = 'https://developer.spotify.com/documentation/soloist/reference/downloads-and-updates';
  const redirect = 'http://127.0.0.1:19836/callback';
  const expiryDate = new Intl.DateTimeFormat(undefined, { dateStyle: 'long' });
  let draft = $state<SpotifyConfig | null>(null);
  let key = $state('');
  type Section = 'configuration' | 'key' | 'account' | 'player';
  let section = $state<Section>('configuration');
  let busy = $state('');
  let error = $state('');
  let feedback = $state('');
  let signingIn = $state(false);
  const status = $derived(spotify.status);
  const config = $derived(draft ?? {
    clientId: status?.clientId ?? '',
    soloistPath: status?.soloistPath ?? '',
    deviceName: status?.deviceName || 'Swara',
  });

  function edit(fields: Partial<SpotifyConfig>) {
    draft = { ...config, ...fields };
  }

  async function run(target: Section, label: string, action: () => Promise<void>) {
    section = target;
    if (busy) return;
    busy = label;
    error = '';
    feedback = '';
    try {
      await action();
    } catch (reason) {
      error = message(reason);
    } finally {
      busy = '';
    }
  }

  function open(target: Section, url: string) {
    return run(target, 'Opening browser…', () => api.app.openURL(url));
  }

  async function configure() {
    spotify.status = await api.spotify.configure({
      clientId: config.clientId.trim(),
      soloistPath: config.soloistPath.trim(),
      deviceName: config.deviceName.trim() || 'Swara',
    });
    draft = null;
  }

  function save() {
    return run('configuration', 'Saving settings…', async () => {
      await configure();
      feedback = 'Spotify settings saved.';
    });
  }

  function saveKey() {
    return run('key', 'Saving API key…', async () => {
      const submitted = key.trim();
      key = '';
      try {
        await api.spotify.setupSoloistAPIKey(submitted);
      } catch {
        // A third-party process can include its input in an error.
        throw new Error('Soloist could not save the API key. Check the selected build and the key, then try again.');
      }
      feedback = 'API key saved in Soloist.';
      await refreshSpotify();
    });
  }
</script>

{#snippet notice(target: Section)}
  {#if target === section}
    {#if busy || feedback}<p role="status">{busy || feedback}</p>{/if}
    {#if error}<p role="alert">{error}</p>{/if}
  {/if}
{/snippet}

<h1 class="large-title">Spotify Setup</h1>

{#if spotify.error && !status}
  <EmptyState icon="warning" error title="Could not load Spotify settings" detail={message(spotify.error)} action="Try Again" onaction={refreshSpotify} />
{:else if !status}
  <p role="status">Loading Spotify settings…</p>
{:else}
  <p class="intro">Spotify playback requires Spotify Premium and your own copy of Spotify Soloist.</p>

  <form onsubmit={(event) => { event.preventDefault(); void save(); }}>
    <fieldset disabled={Boolean(busy)}>
      <legend>Configuration</legend>
      <p>In the Spotify Developer Dashboard, create an app and register <code class="selectable">{redirect}</code> as a redirect URI.</p>
      <button class="btn" type="button" onclick={() => open('configuration', dashboard)}>Open Developer Dashboard</button>

      <label for="spotify-client-id">Client ID</label>
      <input class="field" id="spotify-client-id" value={config.clientId} spellcheck="false" autocomplete="off" oninput={(event) => edit({ clientId: event.currentTarget.value })} />

      <label for="soloist-path">Soloist executable</label>
      <div class="actions">
        <input class="field" id="soloist-path" value={config.soloistPath} spellcheck="false" placeholder="Search PATH automatically" oninput={(event) => edit({ soloistPath: event.currentTarget.value })} />
        <button class="btn" type="button" onclick={() => run('configuration', 'Choosing Soloist…', async () => {
          const path = await api.spotify.pickSoloist();
          if (path) edit({ soloistPath: path });
        })}>Choose…</button>
      </div>
      <p>Download and extract Soloist for your system. Each Soloist build expires 90 days after it was built.</p>
      <button class="btn" type="button" onclick={() => open('configuration', downloads)}>Soloist Downloads</button>

      <label for="spotify-device-name">Spotify Connect device name</label>
      <input class="field" id="spotify-device-name" value={config.deviceName} oninput={(event) => edit({ deviceName: event.currentTarget.value })} />
      <button class="btn primary" type="submit" disabled={!draft}>Save Settings</button>
    </fieldset>
    {@render notice('configuration')}
  </form>

  <form onsubmit={(event) => { event.preventDefault(); void saveKey(); }}>
    <fieldset disabled={Boolean(busy)}>
      <legend>Soloist API Key</legend>
      <p>Generate your private API key in the Spotify Developer Dashboard. Soloist stores the key in its own data directory.</p>
      <button class="btn" type="button" onclick={() => open('key', `${dashboard}/soloist`)}>Open Soloist API Keys</button>
      <label for="soloist-key">API key</label>
      <div class="actions">
        <input class="field" type="password" id="soloist-key" bind:value={key} autocomplete="off" spellcheck="false" />
        <button class="btn" type="submit" disabled={!status.soloistFound || !key.trim() || Boolean(draft)}>Save API Key</button>
      </div>
    </fieldset>
    {@render notice('key')}
  </form>

  <section aria-labelledby="spotify-account">
    <h2 id="spotify-account">Spotify Account</h2>
    {#if status.loggedIn}
      <p>Signed in{status.user?.displayName ? ` as ${status.user.displayName}` : ''}.</p>
      {#if status.user?.product && status.user.product !== 'premium'}<p>Spotify playback requires Spotify Premium.</p>{/if}
      <div class="actions">
        <button class="btn" type="button" disabled={Boolean(busy)} onclick={() => run('account', 'Disconnecting…', async () => {
          await api.spotify.logout();
          await refreshSpotify();
        })}>Disconnect</button>
        <button class="btn" type="button" onclick={() => open('account', 'https://www.spotify.com/account/apps/')}>Manage Spotify App Access</button>
      </div>
      <p>Disconnect removes Swara’s sign-in token. Soloist keeps its Spotify Connect session. To revoke access, remove the app from your Spotify account.</p>
    {:else}
      <p>Sign in to browse Spotify. Spotify may ask you to approve access again after six months.</p>
      <p>Spotify receives your searches and playback requests and handles your account data under its privacy policy. Swara uses no server or analytics and keeps your sign-in token in the OS keychain.</p>
      <div class="actions">
        <button class="btn" type="button" onclick={() => open('account', 'https://www.spotify.com/legal/privacy-policy/')}>Spotify Privacy Policy</button>
        <button class="btn" type="button" onclick={() => open('account', 'https://github.com/azvyae/swara/blob/main/PRIVACY.md')}>Swara Privacy Policy</button>
      </div>
      <button class="btn primary" type="button" disabled={!status.configured || Boolean(busy) || Boolean(draft)} onclick={() => run('account', 'Waiting for sign-in in your browser…', async () => {
        signingIn = true;
        try {
          await api.spotify.login();
        } finally {
          signingIn = false;
        }
        await refreshSpotify();
        if (spotify.status?.loggedIn) feedback = 'Signed in to Spotify.';
      })}>Sign In</button>
      {#if signingIn}
        <!-- Without this, closing the browser tab would leave the page waiting for five minutes. -->
        <button class="btn" type="button" onclick={() => void api.spotify.logout().catch(() => {})}>Cancel Sign-In</button>
      {/if}
    {/if}
    {@render notice('account')}
  </section>

  <section aria-labelledby="spotify-player">
    <h2 id="spotify-player">Soloist Player</h2>
    <p>
      {status.soloistRunning ? 'Soloist is running.' : status.soloistFound ? 'Soloist is stopped.' : 'Soloist was not found.'}
      {#if status.soloistVersion}Version {status.soloistVersion}.{/if}
      {#if status.soloistExpiresAt}
        This build {status.soloistExpiresAt <= Date.now() ? 'expired' : 'expires'} on {expiryDate.format(status.soloistExpiresAt)}.
      {/if}
    </p>
    {#if status.deviceLoggedIn}
      <p>{status.deviceName || 'Swara'} is paired with Spotify Connect.</p>
    {:else}
      <p>Once Soloist is running, open Spotify on a device on the same network and select “{status.deviceName || 'Swara'}” in the device picker.</p>
    {/if}
    <button class="btn" type="button" disabled={Boolean(busy) || !status.loggedIn || Boolean(draft)} onclick={() => run('player', 'Retrying Soloist…', async () => {
      await api.spotify.retrySoloist();
      await refreshSpotify();
      feedback = 'Requested a Soloist restart.';
    })}>Retry Soloist</button>
    <Switch label="Loudness normalization" checked={settings.value.normalization} onchange={(normalization) => void settings.update({ normalization })} />
    {@render notice('player')}
    {#if status.error}<p role="status">{status.error}</p>{/if}
  </section>
{/if}

<style>
  h1 { padding-top: var(--s-4); }
  .intro { margin-block: var(--s-5); }
  form, section { max-width: 60ch; margin-block: var(--s-7); }
  fieldset, section { display: grid; justify-items: start; gap: var(--s-4); }
  fieldset { width: 100%; min-width: 0; padding: var(--s-5); border: 1px solid var(--separator); border-radius: var(--r-m); }
  legend, h2 { font: var(--headline); }
  p { color: var(--text-2); }
  code { overflow-wrap: anywhere; }
  .field { width: 100%; min-width: 0; }
  .actions { display: flex; flex-wrap: wrap; align-items: center; gap: var(--s-4); }
  .actions:has(input) { width: 100%; flex-wrap: nowrap; }
  .actions input { flex: 1; }
  .actions button { flex: none; }
</style>
