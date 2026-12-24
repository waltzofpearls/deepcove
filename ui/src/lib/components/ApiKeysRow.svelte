<script lang="ts">
  // One node's row in the API keys card. The keys live on that node, so every read and save goes to it.
  import { untrack } from 'svelte';
  import { api, ApiError } from '#lib/api/client.ts';
  import { nodeHost } from '#lib/api/sessions.ts';
  import { apiKeyChanges } from '#lib/stores/apiKeys.svelte.ts';
  import { preferences } from '#lib/stores/preferences.svelte.ts';
  import { usePolling } from '#lib/polling.ts';
  import ApiKeyDialog from '#lib/components/ApiKeyDialog.svelte';
  import { Button } from '#lib/components/ui/button/index.ts';
  import { keyFor, keyStatus } from '#lib/util/apiKeys.ts';
  import { machineName } from '#lib/util/tailnet.ts';
  import type { NodeInfo, ProviderKey } from '#lib/api/types.ts';

  let {
    node,
    providers,
    onloaded,
  }: {
    node: NodeInfo;
    providers: ProviderKey[];
    onloaded: (keys: ProviderKey[]) => void;
  } = $props();

  let keys = $state<ProviderKey[] | null>(null);
  let loadError = $state('');
  let removing = $state(false);
  let removeError = $state('');
  let dialogOpen = $state(false);
  let edited = $state<ProviderKey | null>(null);

  // The node list is rebuilt on every poll, so the polling below keys on these values, not the object.
  const nodeKey = $derived(`${node.stable_node_id}|${node.dns_name}|${node.online}`);
  // This node rides the transport that served the page, like the Nodes page does.
  const host = $derived.by(() => {
    void nodeKey;
    return untrack(() => (node.self ? undefined : nodeHost(node)));
  });
  const nodeName = $derived(machineName(node.dns_name) || node.hostname);
  // A remote node with no address would fall back to this node, so it is shown but never asked.
  const reachable = $derived(node.self || !!node.dns_name);

  // Bumped by every change made here, so a poll that began before one never shows over its answer.
  let changesMade = 0;

  function changed(next: ProviderKey[]) {
    changesMade++;
    keys = next;
    apiKeyChanges.count++;
  }

  function edit(key: ProviderKey) {
    edited = key;
    dialogOpen = true;
  }

  async function remove(key: ProviderKey) {
    removing = true;
    removeError = '';
    try {
      changed(await api.removeApiKey(key.provider, host));
    } catch (e) {
      removeError = e instanceof Error ? e.message : String(e);
    } finally {
      removing = false;
    }
  }

  $effect(() => {
    void nodeKey;
    // Asks again after every change: two saves can answer out of order, and only the node knows which
    // key it ended up with.
    void apiKeyChanges.count;
    const online = untrack(() => node.online && reachable);
    const target = host;
    if (!online) return;
    const ac = new AbortController();
    const stop = usePolling(
      async () => {
        const changesBefore = changesMade;
        try {
          const answer = await api.apiKeys(target, ac.signal);
          if (changesBefore !== changesMade) return;
          keys = answer;
          loadError = '';
          onloaded(answer);
        } catch (e) {
          if ((e as Error)?.name === 'AbortError') return;
          loadError =
            e instanceof ApiError && e.status === 404 && !e.code
              ? 'This node runs an earlier deepcove. Update it to manage its keys here.'
              : e instanceof Error
                ? e.message
                : String(e);
        }
      },
      () => preferences.pollIntervalMs,
    );
    return () => {
      ac.abort();
      stop();
    };
  });
</script>

<div
  class="grid gap-3 border-t border-border pt-3 sm:items-center sm:gap-4 sm:[grid-template-columns:minmax(0,1fr)_var(--api-key-columns)]"
>
  <div class="min-w-0">
    <div class="truncate text-sm font-medium" title={nodeName}>{nodeName}</div>
    {#if node.self}<div class="text-xs text-muted-foreground">This machine</div>{/if}
  </div>
  {#if !node.online || !reachable}
    <p class="text-xs text-muted-foreground sm:col-span-full sm:col-start-2">
      {node.online ? "Can't reach this node" : 'Offline'}
    </p>
  {:else if keys === null}
    <p class={['text-xs sm:col-span-full sm:col-start-2', { 'text-destructive': !!loadError }]}>
      {loadError || 'Loading…'}
    </p>
  {:else}
    {#each providers as provider (provider.provider)}
      {const key = $derived(keyFor(keys, provider.provider))}
      <div class="flex min-w-0 flex-wrap items-center justify-between gap-2 sm:justify-start">
        <div class="min-w-0">
          <div class="text-sm font-medium sm:hidden">{provider.name}</div>
          {#if key}
            <div class={`text-sm text-muted-foreground ${key.has_key ? '' : 'sm:hidden'}`}>
              {keyStatus(key)}
            </div>
          {/if}
        </div>
        {#if key?.has_key}
          <div class="flex shrink-0 items-center gap-1">
            <Button
              size="sm"
              variant="outline"
              aria-label={`Change the ${provider.name} key on ${nodeName}`}
              disabled={removing}
              onclick={() => edit(key)}
            >
              Change
            </Button>
            <Button
              size="sm"
              variant="ghost"
              class="hidden sm:inline-flex"
              aria-label={`Remove the ${provider.name} key on ${nodeName}`}
              disabled={removing}
              onclick={() => remove(key)}
            >
              Remove
            </Button>
          </div>
        {:else if key}
          <Button
            size="sm"
            variant="outline"
            class="shrink-0"
            aria-label={`Add ${provider.name} key on ${nodeName}`}
            onclick={() => edit(key)}
          >
            Add key
          </Button>
        {/if}
      </div>
    {/each}
    {#if removeError}
      <p class="text-xs text-destructive sm:col-span-full sm:col-start-2">{removeError}</p>
    {/if}
  {/if}
</div>

{#if edited}
  <ApiKeyDialog bind:open={dialogOpen} provider={edited} {nodeName} {host} onchanged={changed} />
{/if}
