<script lang="ts">
  import { api } from '$lib/api';
  import { ui } from '$lib/state/ui.svelte';
  import black from '../assets/brand/spotify-black.svg';
  import white from '../assets/brand/spotify-white.svg';

  let { href = 'https://open.spotify.com/', compact = false }: { href?: string; compact?: boolean } = $props();
</script>

<a href={href} class={{ compact }} aria-label="Open Spotify" title="Open Spotify" onclick={(event) => {
  event.preventDefault();
  void api.app.openURL(href).catch((error) => ui.report(error));
}}>
  <img class="light" src={black} alt="" width="70" />
  <img class="dark" src={white} alt="" width="70" />
  {#if !compact}<span>Open Spotify</span>{/if}
</a>

<style>
  a {
    display: inline-flex;
    align-items: center;
    gap: var(--s-5);
    width: fit-content;
    padding-block: var(--s-3);
    color: var(--text-2);
  }
  a:hover span {
    text-decoration: underline;
  }
  img {
    display: block;
    flex: none;
  }
  .dark, :global([data-theme='dark']) .light {
    display: none;
  }
  :global([data-theme='dark']) .dark {
    display: block;
  }
  .compact {
    padding-block: 2px;
  }
</style>
