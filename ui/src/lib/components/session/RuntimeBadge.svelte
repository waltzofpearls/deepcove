<script lang="ts">
  import Box from '@lucide/svelte/icons/box';
  import ShieldOff from '@lucide/svelte/icons/shield-off';
  import { bootsVMs, runtimeHint, runtimeLabel, RUNTIME_SANDBOXLESS } from '#lib/util/runtime.ts';
  import {
    Tooltip,
    TooltipContent,
    TooltipProvider,
    TooltipTrigger,
  } from '#lib/components/ui/tooltip/index.ts';

  // Where a session runs, sat alongside the agent tag. Worth surfacing because
  // the isolation boundary changes what a session can do: a VM has its own kernel and sees only the
  // folders you share, a session with no sandbox runs on the machine itself.
  let { runtime, shared = false }: { runtime: string; shared?: boolean } = $props();

  const isVM = $derived(bootsVMs(runtime));
  const isSandboxless = $derived(runtime === RUNTIME_SANDBOXLESS);
  // Same words as the Nodes page: a VM belongs to the workspace or to one session, never just "VM".
  const label = $derived(isVM ? (shared ? 'Workspace VM' : 'Session VM') : runtimeLabel(runtime));
</script>

{#if runtime}
  <TooltipProvider>
    <Tooltip>
      <TooltipTrigger>
        {#snippet child({ props })}
          <span
            {...props}
            class="flex min-w-0 shrink-0 cursor-default items-center gap-1 rounded bg-sky-500/10 px-1.5 py-0.5 text-xs text-sky-700 ring-1 ring-inset ring-sky-600/25 dark:bg-sky-500/15 dark:text-sky-300 dark:ring-sky-500/30"
          >
            {#if isVM}
              <Box class="size-3 shrink-0" />
            {:else if isSandboxless}
              <ShieldOff class="size-3 shrink-0" />
            {/if}
            <span class="truncate">{label}</span>
          </span>
        {/snippet}
      </TooltipTrigger>
      <TooltipContent>
        {#if shared}
          The workspace VM, which your other sessions use too
        {:else if isVM}
          A virtual machine for this session alone
        {:else}
          {runtimeHint(runtime) || runtimeLabel(runtime)}
        {/if}
      </TooltipContent>
    </Tooltip>
  </TooltipProvider>
{/if}
