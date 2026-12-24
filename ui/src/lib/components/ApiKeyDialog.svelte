<script lang="ts">
  // Adds, changes or removes one provider's API key on one node.
  import type { ProviderKey, SessionHost } from '#lib/api/types.ts';
  import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogHeader,
    DialogTitle,
  } from '#lib/components/ui/dialog/index.ts';
  import { Button } from '#lib/components/ui/button/index.ts';
  import { Input } from '#lib/components/ui/input/index.ts';
  import { Label } from '#lib/components/ui/label/index.ts';
  import { api } from '#lib/api/client.ts';
  import { agentNames, withArticle } from '#lib/util/apiKeys.ts';

  let {
    open = $bindable(false),
    provider,
    nodeName,
    host,
    onchanged,
  }: {
    open?: boolean;
    provider: ProviderKey;
    nodeName: string;
    host?: SessionHost;
    onchanged: (keys: ProviderKey[]) => void;
  } = $props();

  let draft = $state('');
  let busy = $state(false);
  let error = $state('');

  // Counts the openings, so a request that answers after its dialog was closed leaves the next one alone.
  let opening = 0;

  // Every opening starts empty, so a key typed for one provider never shows for the next.
  $effect(() => {
    if (!open) return;
    opening++;
    draft = '';
    error = '';
    busy = false;
  });

  async function change(request: () => Promise<ProviderKey[]>) {
    const startedIn = opening;
    busy = true;
    error = '';
    try {
      onchanged(await request());
      if (startedIn === opening) open = false;
    } catch (e) {
      if (startedIn === opening) error = e instanceof Error ? e.message : String(e);
    } finally {
      if (startedIn === opening) busy = false;
    }
  }
</script>

<Dialog bind:open>
  <DialogContent class="w-[calc(100%-2rem)] sm:max-w-md">
    <DialogHeader>
      <DialogTitle>
        {provider.has_key
          ? `Change the ${provider.name} key`
          : `Add ${withArticle(provider.name)} key`}
      </DialogTitle>
      <DialogDescription>On {nodeName}</DialogDescription>
    </DialogHeader>

    <form
      class="space-y-4"
      onsubmit={(e) => {
        e.preventDefault();
        if (draft.trim()) change(() => api.saveApiKey(provider.provider, draft, host));
      }}
    >
      <div class="space-y-1.5">
        <Label for="api-key">API key</Label>
        <Input
          id="api-key"
          type="password"
          bind:value={draft}
          placeholder={provider.key_example}
          autocomplete="off"
        />
        <p class="text-xs text-muted-foreground">
          {provider.has_key
            ? 'The new key takes the place of the one saved now.'
            : `Starts with ${provider.key_example}`}
        </p>
      </div>
      <div class="space-y-1 rounded-md border border-border bg-secondary/40 p-3">
        <div class="text-xs font-medium">What happens to it</div>
        <p class="text-xs text-muted-foreground">
          It is kept on this node. {agentNames(provider.used_by)} sessions here can use it, and the key
          itself never enters a session.
          {#if !provider.has_key && provider.read_at_start?.length}
            A {agentNames(provider.read_at_start)} session that is already running uses it once it is
            stopped and started.
          {/if}
        </p>
      </div>
      {#if error}<p class="text-xs text-destructive">{error}</p>{/if}
      <div class="flex items-center gap-2">
        <Button size="sm" type="submit" disabled={busy || !draft.trim()}>
          {provider.has_key ? 'Save key' : 'Add key'}
        </Button>
        <Button size="sm" type="button" variant="ghost" onclick={() => (open = false)}>
          Cancel
        </Button>
        {#if provider.has_key}
          <Button
            size="sm"
            type="button"
            variant="ghost"
            class="ml-auto text-destructive"
            disabled={busy}
            onclick={() => change(() => api.removeApiKey(provider.provider, host))}
          >
            Remove key
          </Button>
        {/if}
      </div>
    </form>
  </DialogContent>
</Dialog>
