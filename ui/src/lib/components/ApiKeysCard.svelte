<script lang="ts">
  // The Settings card for API keys: a row for each of your nodes, a column for each model provider.
  import ApiKeysRow from '#lib/components/ApiKeysRow.svelte';
  import { agentNames } from '#lib/util/apiKeys.ts';
  import type { NodeInfo, ProviderKey } from '#lib/api/types.ts';

  let { nodes }: { nodes: NodeInfo[] } = $props();

  // The columns are the providers the nodes answer with. The longest answer wins, so a node on a newer
  // version shows what it adds.
  let providers = $state<ProviderKey[]>([]);
</script>

<section
  id="api-keys"
  class="scroll-mt-4 space-y-3 rounded-xl border border-border bg-card p-4 md:col-span-2"
  style={`--api-key-columns: repeat(${Math.max(providers.length, 1)}, minmax(0, 1fr))`}
>
  <h2 class="text-sm font-medium text-muted-foreground">API keys</h2>
  <p class="text-xs text-muted-foreground">
    Add a key once on a node. Sessions there can use it, and the key itself never enters a session.
  </p>
  {#if nodes.length === 0}
    <p class="text-xs text-muted-foreground">Loading…</p>
  {:else}
    {#if providers.length > 0}
      <div
        class="hidden gap-4 text-xs text-muted-foreground sm:grid sm:[grid-template-columns:minmax(0,1fr)_var(--api-key-columns)]"
      >
        <div>Node</div>
        {#each providers as provider (provider.provider)}
          <div>
            <div class="font-medium text-foreground">{provider.name}</div>
            <div>Used by {agentNames(provider.used_by)}</div>
          </div>
        {/each}
      </div>
    {/if}
    {#each nodes as node (node.stable_node_id || node.hostname)}
      <ApiKeysRow
        {node}
        {providers}
        onloaded={(keys) => {
          if (keys.length > providers.length) providers = keys;
        }}
      />
    {/each}
    <p class="border-t border-border pt-3 text-xs text-muted-foreground">
      A key stays on the node you add it to. Account sign ins, such as ChatGPT, are not keys: they
      are set up in each agent's section.
    </p>
  {/if}
</section>
