<script lang="ts">
  import {
    DropdownMenu,
    DropdownMenuContent,
    DropdownMenuRadioGroup,
    DropdownMenuRadioItem,
    DropdownMenuTrigger,
  } from '#lib/components/ui/dropdown-menu/index.ts';
  import BrandLogo from '#lib/components/BrandLogo.svelte';
  import type { NodeInfo } from '#lib/api/types.ts';
  import { osLabel, osLogoName } from '#lib/util/brandLogos.ts';
  import ChevronDown from '@lucide/svelte/icons/chevron-down';

  const NO_MACHINE = 'no machine picked';

  let {
    nodes,
    nodeId,
    onpick,
    isPickPending = false,
    disabled = false,
  }: {
    nodes: NodeInfo[];
    nodeId: string;
    onpick: (stableNodeId: string) => void;
    isPickPending?: boolean;
    disabled?: boolean;
  } = $props();

  const picked = $derived(
    isPickPending ? undefined : nodes.find((node) => node.stable_node_id === nodeId),
  );
</script>

{#snippet logoAndName(node: NodeInfo, nameClass: string)}
  {const logo = $derived(osLogoName(node.os))}
  {#if logo}
    <BrandLogo name={logo} class="size-4 shrink-0" />
  {/if}
  <span class={['flex-1 font-medium', nameClass]}>{node.hostname}</span>
{/snippet}

{#snippet osName(node: NodeInfo)}
  <span class="text-xs whitespace-nowrap text-muted-foreground">{osLabel(node.os)}</span>
{/snippet}

<DropdownMenu>
  <DropdownMenuTrigger
    {disabled}
    aria-label={picked ? `Machine: ${picked.hostname}` : 'Machine'}
    title={picked?.hostname}
    class={[
      'flex h-9 w-full items-center gap-2 rounded-md border bg-transparent px-3 text-left text-sm shadow-xs transition-colors focus:outline-none focus-visible:ring-1 focus-visible:ring-ring disabled:cursor-not-allowed disabled:opacity-50',
      isPickPending ? 'border-primary' : 'border-input',
    ]}
  >
    {#if picked}
      {@render logoAndName(picked, 'min-w-0 truncate')}
      {@render osName(picked)}
    {:else}
      <span class="flex-1 text-muted-foreground">Pick a machine</span>
    {/if}
    <ChevronDown class="size-4 shrink-0 text-muted-foreground" />
  </DropdownMenuTrigger>
  <DropdownMenuContent
    align="start"
    class="w-auto max-w-(--bits-dropdown-menu-content-available-width) min-w-(--bits-dropdown-menu-anchor-width)"
  >
    <DropdownMenuRadioGroup value={picked?.stable_node_id ?? NO_MACHINE} onValueChange={onpick}>
      {#each nodes as node (node.stable_node_id)}
        <DropdownMenuRadioItem value={node.stable_node_id} class="gap-2 py-2">
          {@render logoAndName(node, 'break-all')}
          {#if node.self}
            <span
              class="rounded-full border border-primary/50 px-1.5 text-[11px] font-semibold whitespace-nowrap text-primary"
            >
              This machine
            </span>
          {/if}
          {@render osName(node)}
        </DropdownMenuRadioItem>
      {/each}
    </DropdownMenuRadioGroup>
  </DropdownMenuContent>
</DropdownMenu>
