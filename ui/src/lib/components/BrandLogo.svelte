<script lang="ts">
  import { brandLogos, type BrandLogo, type BrandLogoName } from '#lib/util/brandLogos.ts';

  let { name, class: className = 'size-4' }: { name: BrandLogoName; class?: string } = $props();
  const logo: BrandLogo = $derived(brandLogos[name]);
</script>

<svg viewBox={logo.viewBox} class={className} aria-hidden="true">
  {#each logo.paths as path (path.d)}
    <path d={path.d} fill={path.fill ?? 'currentColor'} />
  {/each}
</svg>
