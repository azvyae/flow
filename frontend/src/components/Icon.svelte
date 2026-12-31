<!--
  One icon from the inlined set (lib/icons/icons.ts). Decorative unless `label` is given.
    <Icon name="play-fill" size={18} />
    <Icon name="warning" label="Warning" />
-->
<script lang="ts">
  import { icons, type IconName } from '$lib/icons/icons';

  let { name, size = 16, label = '' }: { name: IconName; size?: number; label?: string } = $props();
</script>

<svg
  width={size}
  height={size}
  viewBox="0 0 256 256"
  fill="currentColor"
  role={label ? 'img' : undefined}
  aria-label={label || undefined}
  aria-hidden={label ? undefined : 'true'}
>
  <path d={icons[name]} />
</svg>

<style>
  svg {
    flex: none;
  }
</style>
