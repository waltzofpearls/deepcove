<script lang="ts">
  import type { Session } from '#lib/api/types.ts';
  import { sessions } from '#lib/stores/sessions.svelte.ts';
  import {
    Tooltip,
    TooltipContent,
    TooltipProvider,
    TooltipTrigger,
  } from '#lib/components/ui/tooltip/index.ts';
  import RuntimeBadge from '#lib/components/session/RuntimeBadge.svelte';
  import { agentBadgeClass } from '#lib/util/agentBadge.ts';
  import { cn } from '#lib/utils.ts';
  import Bot from '@lucide/svelte/icons/bot';
  import Globe from '@lucide/svelte/icons/globe';
  import Waypoints from '@lucide/svelte/icons/waypoints';

  // Compact identity tags (agent + remote node + runtime), shared by the card and session view. Each tag
  // keeps its full text. layout "wrap" moves tags to the next line, and breaks a node name too long for
  // one; "row" keeps one line for a caller that scrolls it.
  // elevated raises the agent badge above the card's full-card nav link so its tooltip stays hoverable.
  let {
    session,
    elevated = false,
    layout = 'row',
    class: className = '',
  }: {
    session: Session;
    elevated?: boolean;
    layout?: 'wrap' | 'row';
    class?: string;
  } = $props();

  const remoteName = $derived(sessions.hostLabel(session));
</script>

<div class={cn('flex items-center gap-1.5', layout === 'wrap' && 'flex-wrap', className)}>
  <TooltipProvider>
    <Tooltip>
      <TooltipTrigger>
        {#snippet child({ props })}
          <span
            {...props}
            class={[
              'flex shrink-0 cursor-default items-center gap-1 rounded px-1.5 py-0.5 text-xs font-medium ring-1 ring-inset',
              agentBadgeClass(session.agent),
              elevated && 'relative z-20',
            ]}
          >
            <Bot class="size-3 shrink-0" />
            {session.agent}
          </span>
        {/snippet}
      </TooltipTrigger>
      <TooltipContent>Session {session.id}</TooltipContent>
    </Tooltip>
  </TooltipProvider>
  {#if remoteName}
    <span
      class={cn(
        'flex shrink-0 items-center gap-1 rounded bg-teal-500/15 px-1.5 py-0.5 text-xs text-teal-800 ring-1 ring-inset ring-teal-600/35 dark:bg-teal-500/15 dark:text-teal-300 dark:ring-teal-500/30',
        layout === 'wrap' && 'max-w-full',
      )}
    >
      <Globe class="size-3 shrink-0" />
      <span class={layout === 'wrap' ? 'min-w-0 break-all' : 'whitespace-nowrap'}>
        {remoteName}
      </span>
    </span>
  {/if}
  <RuntimeBadge runtime={session.runtime} shared={session.on_workspace_vm ?? false} />
  {#if session.login_mode === 'llm_proxy'}
    <TooltipProvider>
      <Tooltip>
        <TooltipTrigger>
          {#snippet child({ props })}
            <span
              {...props}
              class="flex shrink-0 cursor-default items-center gap-1 rounded bg-amber-500/10 px-1.5 py-0.5 text-xs text-amber-700 ring-1 ring-inset ring-amber-600/25 dark:bg-amber-500/15 dark:text-amber-300 dark:ring-amber-500/30"
            >
              <Waypoints class="size-3 shrink-0" />
              <span>LLM proxy</span>
            </span>
          {/snippet}
        </TooltipTrigger>
        <TooltipContent>
          This session's API requests go through this node's LLM proxy
        </TooltipContent>
      </Tooltip>
    </TooltipProvider>
  {/if}
</div>
