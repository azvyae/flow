<!--
  Cover art at a known size. Local artwork is requested at the displayed size (times the
  device pixel ratio); Spotify artwork is shown exactly as Spotify sends it: never cropped,
  nothing drawn over it, corners rounded 4 px (small) or 8 px (large) as its guidelines ask.
    <Artwork url={album.artworkUrl} size={176} source={album.source} />
    <Artwork url="" size={40} shape="circle" glyph="user" />      (placeholder)
  `fill` makes it as wide as its container; `size` is then only the size to request.
-->
<script lang="ts">
  import { artworkSrc } from '$lib/format';
  import type { IconName } from '$lib/icons/icons';
  import Icon from './Icon.svelte';

  interface Props {
    url: string;
    size: number;
    alt?: string;
    source?: string;
    shape?: 'square' | 'circle';
    glyph?: IconName;
    fill?: boolean;
  }
  let { url, size, alt = '', source = 'local', shape = 'square', glyph = 'music-note', fill = false }: Props = $props();

  let failedUrl = $state('');
  let visible = $state(false);
  let image = $state<{ url: string; src: string }>();
  const spotify = $derived(source === 'spotify');
  const src = $derived(spotify
    ? (image?.url === url ? image?.src : undefined)
    : artworkSrc(url, size, window.devicePixelRatio || 1));
  const show = $derived(Boolean(src) && failedUrl !== url);
  const radius = $derived(
    spotify ? (size >= 64 ? 8 : 4) : shape === 'circle' ? size : size >= 160 ? 8 : size >= 56 ? 6 : 4,
  );

  function observe(node: HTMLElement) {
    if (visible || !spotify || !url) return;
    const observer = new IntersectionObserver(([entry]) => {
      if (entry.isIntersecting) {
        visible = true;
        observer.disconnect();
      }
    }, { rootMargin: '100px' });
    observer.observe(node);
    return () => observer.disconnect();
  }

  $effect(() => {
    if (!spotify || !visible || !url) return;
    const requested = url;
    image = undefined;
    failedUrl = '';
    const controller = new AbortController();
    let objectUrl: string | undefined;
    // Spotify artwork can be cached by the webview for months on a normal image request.
    void fetch(requested, { cache: 'no-store', credentials: 'omit', signal: controller.signal })
      .then((response) => {
        if (!response.ok) throw new Error('Artwork unavailable');
        return response.blob();
      })
      .then((blob) => {
        if (controller.signal.aborted) return;
        objectUrl = URL.createObjectURL(blob);
        image = { url: requested, src: objectUrl };
      })
      .catch(() => {
        if (!controller.signal.aborted) failedUrl = requested;
      });
    return () => {
      controller.abort();
      if (objectUrl) URL.revokeObjectURL(objectUrl);
    };
  });
</script>

<div
  class={['artwork', { fill, spotify, placeholder: !show }]}
  {@attach observe}
  style:width={fill ? undefined : `${size}px`}
  style:height={fill ? undefined : `${size}px`}
  style:border-radius="{radius}px"
>
  {#if show}
    <img {src} {alt} width={size} height={size} loading="lazy" decoding="async" draggable="false" onerror={() => (failedUrl = url)} />
  {:else}
    <Icon name={glyph} size={Math.max(14, Math.round(size * 0.4))} label={alt} />
  {/if}
</div>

<style>
  .artwork {
    position: relative;
    flex: none;
    overflow: hidden;
    background: var(--fill-2);
    box-shadow: var(--shadow-artwork);
    contain: layout paint;
  }
  .artwork.fill {
    width: 100%;
    aspect-ratio: 1;
  }
  .placeholder {
    display: grid;
    place-items: center;
    color: var(--text-3);
  }
  img {
    width: 100%;
    height: 100%;
    object-fit: cover;
  }
  /* Spotify artwork: whole image, no edge drawn over it. */
  .spotify {
    box-shadow: none;
    background: transparent;
  }
  .spotify img {
    object-fit: contain;
  }
  @media (forced-colors: active) {
    .placeholder {
      border: 1px solid CanvasText;
    }
  }
</style>
