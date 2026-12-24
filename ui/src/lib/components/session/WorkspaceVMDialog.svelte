<script lang="ts">
  import type { SessionHost } from '#lib/api/types.ts';
  import { untrack } from 'svelte';
  // Create or edit the workspace VM. A dialog rather than a form on the page, because the Nodes page
  // lists several machines and a form under them reads as belonging to the last one.
  import {
    Dialog,
    DialogContent,
    DialogDescription,
    DialogHeader,
    DialogTitle,
  } from '#lib/components/ui/dialog/index.ts';
  import { Button } from '#lib/components/ui/button/index.ts';
  import WorkspaceVMFields from './WorkspaceVMFields.svelte';
  import { Label } from '#lib/components/ui/label/index.ts';
  import { api, preflightTimeoutMs } from '#lib/api/client.ts';
  import { cleanPath, looksLikePath } from '#lib/util/path.ts';
  import {
    DEFAULT_VM_SIZE,
    describeVMSize,
    formatRunningSize,
    isPickedVMSize,
    sameVMSize,
  } from '#lib/util/vmSize.ts';
  import { folderAwaitingRestart, sizeAwaitingRestart } from '#lib/util/pendingRestart.ts';
  import type { RuntimesInfo, SandboxView, SessionResources, WorkspaceVM } from '#lib/api/types.ts';

  let {
    open = $bindable(false),
    vm = null,
    onsaved,
    host,
  }: {
    open?: boolean;
    vm?: WorkspaceVM | null;
    host?: SessionHost;
    onsaved?: () => void;
  } = $props();

  // The sizes the VM's own machine can have, asked on open: they scale with that machine's memory.
  let nodeRuntimes = $state<RuntimesInfo | null>(null);
  let sizesError = $state(false);
  $effect(() => {
    if (!open) return;
    nodeRuntimes = null;
    sizesError = false;
    // The WASM transport ignores the abort, so a late answer from an earlier open is dropped here.
    let cancelled = false;
    const ac = new AbortController();
    api
      .preflight(
        untrack(() => host),
        ac.signal,
        preflightTimeoutMs,
      )
      .then((p) => {
        if (!cancelled) nodeRuntimes = p.runtimes;
      })
      .catch(() => {
        if (!cancelled) sizesError = true;
      });
    return () => {
      cancelled = true;
      ac.abort();
    };
  });
  const sizeChoices = $derived(nodeRuntimes?.workspace_vm_sizes);
  // Nothing to save until the machine says which sizes it has, and none when it has none.
  const sizesReady = $derived((sizeChoices?.length ?? 0) > 0);

  let hostRoot = $state('');
  let resources = $state<SessionResources>({ size: DEFAULT_VM_SIZE });
  let setupScript = $state('');
  let error = $state<string | null>(null);
  let saving = $state(false);

  // The dialog's own element, focused on open so the folder field does not take it.
  let contentRef = $state<HTMLElement | null>(null);

  // The record as last saved, kept here so a save without a restart shows what is waiting for one.
  let savedVM = $state<WorkspaceVM | null>(null);
  // The VM as it runs right now. Null when it is not running.
  let runningSandbox = $state<SandboxView | null>(null);

  async function loadRunningSandbox() {
    try {
      const views = await api.runtimes(host);
      runningSandbox =
        views.runtimes
          .flatMap((view) => view.sandboxes)
          .find((sandbox) => sandbox.is_workspace_vm && sandbox.state === 'running') ?? null;
    } catch {
      runningSandbox = null;
    }
  }

  const sessionsOnVM = $derived(runningSandbox?.sessions.length ?? 0);
  const sessionsToInterrupt = $derived(
    sessionsOnVM === 1 ? 'the 1 session' : `all ${sessionsOnVM} sessions`,
  );
  const changed = $derived(
    Boolean(savedVM) &&
      (cleanPath(hostRoot) !== savedVM?.host_root ||
        !sameVMSize(resources, savedVM?.resources) ||
        setupScript.trim() !== (savedVM?.setup_script ?? '')),
  );
  // A change only reaches a running VM when it restarts, so then you pick when.
  const offerRestart = $derived(changed && Boolean(runningSandbox));

  const sizeWaiting = $derived(
    sizeAwaitingRestart(runningSandbox?.resources, savedVM?.resources, sizeChoices),
  );
  const folderWaiting = $derived(
    savedVM !== null &&
      folderAwaitingRestart(runningSandbox?.shared_folders, savedVM.host_root, savedVM.guest_root),
  );

  // Seeded on open rather than on mount: the dialog outlives each use, so a stale form would show the
  // previous machine. Editing starts from what the machine is; creating starts from the default size.
  //
  // Only `open` is tracked. Reading `vm` here would re-seed on every poll that hands us a new object,
  // wiping what the user typed.
  $effect(() => {
    if (!open) return;
    untrack(() => {
      hostRoot = vm?.host_root ?? '';
      resources =
        vm?.resources && isPickedVMSize(vm.resources) ? vm.resources : { size: DEFAULT_VM_SIZE };
      setupScript = vm?.setup_script ?? '';
      error = null;
      savedVM = vm;
    });
    untrack(() => void loadRunningSandbox());
  });

  let restarting = $state(false);
  const busy = $derived(saving || restarting);

  async function saveRecord(): Promise<WorkspaceVM | null> {
    try {
      return await api.saveWorkspaceVM(
        {
          host_root: hostRoot.trim(),
          setup_script: setupScript.trim() || undefined,
          resources,
        },
        host,
      );
    } catch (e) {
      error = e instanceof Error ? e.message : String(e);
      return null;
    }
  }

  // Not running, or nothing to restart for: the change is saved and that is all there is.
  async function save() {
    if (saving) return;
    saving = true;
    error = null;
    const saved = await saveRecord();
    saving = false;
    if (!saved) return;
    open = false;
    onsaved?.();
  }

  // Kept open, so the warning and its Restart now button show what is still waiting.
  async function saveForLater() {
    if (saving) return;
    saving = true;
    error = null;
    const saved = await saveRecord();
    saving = false;
    if (!saved) return;
    savedVM = saved;
    onsaved?.();
    await loadRunningSandbox();
  }

  async function restartVM() {
    if (!savedVM || !runningSandbox) return;
    restarting = true;
    error = null;
    try {
      await api.restartSandbox(savedVM.runtime, runningSandbox.sandbox_id, host);
      await loadRunningSandbox();
      onsaved?.();
    } catch (e) {
      error = e instanceof Error ? e.message : String(e);
    } finally {
      restarting = false;
    }
  }

  async function saveAndRestart() {
    if (saving) return;
    saving = true;
    error = null;
    const saved = await saveRecord();
    if (saved) {
      savedVM = saved;
      onsaved?.();
    }
    const sandboxID = runningSandbox?.sandbox_id;
    if (saved && sandboxID) {
      restarting = true;
      try {
        await api.restartSandbox(saved.runtime, sandboxID, host);
        await loadRunningSandbox();
      } catch (e) {
        error = `Saved, but the restart failed: ${e instanceof Error ? e.message : String(e)}`;
      }
      restarting = false;
    }
    saving = false;
    if (!saved || error) return;
    open = false;
  }
</script>

<Dialog bind:open>
  <DialogContent
    class="max-h-[90vh] w-[calc(100%-2rem)] overflow-y-auto sm:max-w-2xl"
    bind:ref={contentRef}
    tabindex={-1}
    onOpenAutoFocus={(e) => {
      // Focus would land on the folder field, whose suggestions then cover the dialog.
      e.preventDefault();
      contentRef?.focus();
    }}
  >
    <DialogHeader>
      <DialogTitle>{vm ? 'Edit the workspace VM' : 'Create a workspace VM'}</DialogTitle>
      <DialogDescription>
        One VM your sessions share, each working in its own folder inside the folder you pick.
      </DialogDescription>
    </DialogHeader>

    <div class="space-y-4">
      <WorkspaceVMFields
        bind:hostRoot
        bind:resources
        {host}
        sizes={sizeChoices}
        limits={nodeRuntimes?.vm_limits}
      />
      <div class="space-y-2">
        <Label for="workspace-setup">Setup script</Label>
        <textarea
          id="workspace-setup"
          bind:value={setupScript}
          rows="3"
          spellcheck="false"
          placeholder="Leave blank for the agent's default"
          class="w-full rounded-md border border-input bg-transparent px-3 py-2 font-mono text-xs shadow-xs focus:outline-none focus:ring-1 focus:ring-ring"></textarea>
        <p class="text-xs text-muted-foreground">
          Runs once when the machine is built, and installs the agent. Sessions on it have none of
          their own.
        </p>
      </div>

      {#if error}
        <p class="text-sm text-destructive">{error}</p>
      {/if}
      {#if (sizeWaiting || folderWaiting) && runningSandbox && savedVM}
        <div
          class="flex items-start justify-between gap-4 rounded-md border border-warning/40 bg-warning/5 px-3 py-2 text-sm"
          role="status"
        >
          <div class="space-y-1">
            <div class="font-medium">Saved changes are not in use yet.</div>
            <p class="text-xs text-muted-foreground">
              {#if sizeWaiting}
                The VM still runs with {formatRunningSize(runningSandbox.resources)}, not
                {describeVMSize(savedVM.resources, sizeChoices)}.
              {/if}
              {#if folderWaiting}
                It still shares {runningSandbox.shared_folders?.[0]?.host_path}, not {savedVM.host_root}.
              {/if}
              Restarting applies them and interrupts {sessionsToInterrupt} on this VM.
            </p>
          </div>
          <Button size="sm" class="shrink-0" disabled={busy} onclick={restartVM}>
            {restarting ? 'Restarting…' : 'Restart now'}
          </Button>
        </div>
      {/if}
      {#if sizesError}
        <p class="text-xs text-destructive">
          Couldn't reach {host?.hostname ?? 'this machine'} to read its VM sizes. Close this and open
          it again to retry.
        </p>
      {/if}
      {#if offerRestart}
        <p class="text-xs text-muted-foreground">
          A change takes effect when the VM restarts. Restarting interrupts {sessionsToInterrupt} on this
          VM.
        </p>
      {/if}
      <div class="flex items-center gap-2">
        {#if offerRestart}
          <Button
            size="sm"
            onclick={saveAndRestart}
            disabled={busy || !sizesReady || !looksLikePath(hostRoot)}
          >
            {restarting ? 'Restarting…' : saving ? 'Saving…' : 'Save and restart'}
          </Button>
          <Button
            size="sm"
            variant="secondary"
            onclick={saveForLater}
            disabled={busy || !sizesReady || !looksLikePath(hostRoot)}
          >
            Save, restart later
          </Button>
        {:else}
          <Button
            size="sm"
            onclick={save}
            disabled={busy || !sizesReady || !looksLikePath(hostRoot)}
          >
            {saving ? 'Saving…' : 'Save'}
          </Button>
        {/if}
        <Button size="sm" variant="ghost" onclick={() => (open = false)}>Cancel</Button>
      </div>
    </div>
  </DialogContent>
</Dialog>
