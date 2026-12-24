<script lang="ts">
  // Full interactive xterm.js terminal attached to the session's
  // PTY WebSocket. Used in the /sessions/[id] route (full view).
  //
  // Wire protocol matches the server's deepcove.pty.v1:
  //   - binary frames in both directions for terminal I/O
  //   - text frames carry JSON control messages (resize today)
  //
  // Reconnect behaviour: a socket that closes within a few seconds of opening means the sandbox is
  // still starting up (typical after a stop → start cycle, where the guest runs its setup again), so
  // retry quickly a handful of times. A socket that worked and then dropped means the
  // server went away, so wait for the session to be up again and attach from scratch. See
  // #lib/util/reconnect.

  import '@xterm/xterm/css/xterm.css';
  import { flushSync, untrack } from 'svelte';
  import type { Terminal as XTerm } from '@xterm/xterm';
  import { terminalColorPalette } from '#lib/util/terminalColorPalette.ts';
  import { api } from '#lib/api/client.ts';
  import {
    moveTouchScroll,
    startTouchScroll,
    wheelSteps,
    type TouchScroll,
  } from '#lib/util/wheel.ts';
  import {
    isSearchShortcut,
    searchMessage,
    searchReply,
    type SearchDirection,
  } from '#lib/util/terminalSearch.ts';
  import TerminalSearch from './TerminalSearch.svelte';
  import { reconnectAction } from '#lib/util/reconnect.ts';
  import type { DeepcoveSocket } from '#lib/api/transport.ts';
  import type { BootstrapStatus, SessionHost } from '#lib/api/types.ts';
  import Loader2 from '@lucide/svelte/icons/loader-2';
  import TriangleAlert from '@lucide/svelte/icons/triangle-alert';
  import Check from '@lucide/svelte/icons/check';
  import MobileKeyBar from './MobileKeyBar.svelte';
  import { onScreenKeyboard } from '#lib/stores/onScreenKeyboard.svelte.ts';
  import {
    mobileKeySequence,
    nextCtrlState,
    touchPrimaryQuery,
    withCtrl,
    type CtrlState,
    type MobileKey,
  } from '#lib/util/mobileKeyBar.ts';

  // tmuxWindow optionally targets a specific tmux window in the
  // session. Omit/undefined → follow the session's current window
  // (legacy behavior). Used by the Agent/Shell tabs
  // and Split mode to pin each attached terminal to its own
  // window without affecting other clients.
  //
  // host is the node that owns the session, set for sessions living on a remote node. The PTY stream
  // (and the bootstrap poll) then route to that node directly over WASM, keeping the dashboard node out
  // of the stream path. Omit/undefined for a local session.
  let {
    sessionId,
    tmuxWindow,
    host,
    onWorkspaceVM = false,
  }: {
    sessionId: string;
    tmuxWindow?: string;
    host?: SessionHost;
    onWorkspaceVM?: boolean;
  } = $props();

  // The host's MagicDNS name as a memoized derived. The attach effect depends on THIS, not on `host`
  // directly: in web node mode the sessions poll hands us a fresh `host` object every few seconds
  // (same dns_name, new reference), and an effect that read `host` would re-run on every poll,
  // tearing down and recreating the WS + xterm, which is the periodic flicker. A $derived only
  // propagates when its value actually changes (===), so the effect stays put unless the session
  // genuinely moves nodes.
  const hostDns = $derived(host?.dns_name);

  let container: HTMLDivElement;
  let status = $state<'connecting' | 'open' | 'closed' | 'error'>('connecting');
  // Upload indicator for terminal-focused file paste/drop. uploading is a
  // count (sequential, but a count keeps the {#if} simple); uploadPct is the
  // live XHR progress; uploadNote/uploadOk drive the brief done/error flash.
  let uploading = $state(0);
  let uploadLabel = $state('');
  let uploadPct = $state(0);
  let uploadNote = $state('');
  let uploadOk = $state(true);
  let uploadNoteTimer: ReturnType<typeof setTimeout> | undefined;
  function flashNote(msg: string, ok: boolean) {
    uploadNote = msg;
    uploadOk = ok;
    clearTimeout(uploadNoteTimer);
    uploadNoteTimer = setTimeout(() => (uploadNote = ''), ok ? 1500 : 3500);
  }
  // Plain http on the tailnet has no navigator.clipboard. The old copy command still works there, but only
  // during a key press. Safari runs it only when beforecopy is cancelled.
  async function writeClipboard(text: string) {
    if (navigator.clipboard) return navigator.clipboard.writeText(text);
    const allow = (event: Event) => event.preventDefault();
    const answer = (event: ClipboardEvent) => {
      event.clipboardData?.setData('text/plain', text);
      event.preventDefault();
    };
    document.addEventListener('beforecopy', allow, true);
    document.addEventListener('copy', answer, true);
    const copied = document.execCommand('copy');
    document.removeEventListener('beforecopy', allow, true);
    document.removeEventListener('copy', answer, true);
    if (!copied) throw new Error('the browser refused the copy');
  }
  // While bootstrap is "installing" we don't open the WS; opening before tmux is up
  // errors in a tight retry loop.
  let bootstrap = $state<BootstrapStatus>('installing');
  let bootstrapLog = $state('');
  // Auto-scroll the log <pre> to bottom on every update.
  let logPreEl = $state<HTMLPreElement | undefined>(undefined);
  $effect(() => {
    if (!logPreEl || !bootstrapLog) return;
    logPreEl.scrollTop = logPreEl.scrollHeight;
  });

  let touchPrimary = $state(false);
  $effect(() => {
    const query = matchMedia(touchPrimaryQuery);
    touchPrimary = query.matches;
    const onChange = (event: MediaQueryListEvent) => (touchPrimary = event.matches);
    query.addEventListener('change', onChange);
    return () => query.removeEventListener('change', onChange);
  });
  let ctrl = $state<CtrlState>('off');
  // Set once the terminal exists, so the mobile key bar only shows with something to type into.
  let pressKey = $state<((key: MobileKey) => void) | undefined>(undefined);
  let toggleKeyboard = $state<(() => void) | undefined>(undefined);

  // Searching the history runs in tmux, over this terminal's own stream.
  let isSearchOpen = $state(false);
  let searchProblem = $state<string | undefined>(undefined);
  // searchID numbers each search sent, and moves on when the text changes, so a late answer is dropped.
  let searchID = 0;
  let searchBar = $state<{ focus: () => void } | undefined>(undefined);
  // sendControl and focusTerminal reach the attached terminal, and are set while it is attached.
  let sendControl: ((message: string) => void) | undefined;
  let focusTerminal: (() => void) | undefined;

  // Draws the bar now, so its field takes focus inside the key press or click. Svelte's autofocus only
  // takes focus when nothing holds it, and the terminal or the header button always does here.
  export function openSearch() {
    isSearchOpen = true;
    flushSync();
    searchBar?.focus();
  }

  function searchHistory(text: string, direction: SearchDirection) {
    searchID++;
    const message = searchMessage(text, direction, searchID);
    if (message) sendControl?.(message);
    else searchProblem = 'Search text is too long';
  }

  function forgetSearchAnswer() {
    searchID++;
    searchProblem = undefined;
  }

  // The server ends an open search with the stream, so a new stream starts with none.
  function dropSearch() {
    isSearchOpen = false;
    forgetSearchAnswer();
  }

  // Closing leaves tmux's copy mode, so the terminal is live again.
  function closeSearch() {
    dropSearch();
    sendControl?.(JSON.stringify({ type: 'search-close' }));
    focusTerminal?.();
  }

  const maxReconnectAttempts = 8;
  const earlyCloseThresholdMs = 3000;
  const bootstrapPollMs = 1000;

  $effect(() => {
    // Synchronous reads of reactive props so Svelte tracks them as
    // dependencies of this effect. The actual WS URL is built from
    // them inside connect(), which runs async after the xterm
    // dynamic import, and async reads aren't tracked, so without these
    // lines the effect would never re-run on session/window switch
    // and the terminal would keep streaming the previous attach
    // while the toolbar (which uses its own reactive state) showed
    // the new target. Capturing into locals gives the closure
    // stable values for the lifetime of this effect run.
    const id = sessionId;
    const win = tmuxWindow;
    // Depend on the host's stable identity (its MagicDNS name), NOT the object reference. In web node
    // mode the sessions poll rebuilds the host object every few seconds; depending on the object would
    // re-run this whole effect each poll, tearing down and recreating the WS + xterm, which shows up
    // as a periodic flicker. dns_name only changes if the session actually moves nodes, which is when we
    // genuinely do want to re-attach. The object itself is read untracked.
    void hostDns;
    const node = untrack(() => host);

    let term: XTerm | undefined;
    let fit: any;
    let ws: DeepcoveSocket | undefined;
    let ro: ResizeObserver | undefined;
    let onPaste: ((e: ClipboardEvent) => void) | undefined;
    let onDragOver: ((e: DragEvent) => void) | undefined;
    let onDrop: ((e: DragEvent) => void) | undefined;
    let onTouchStart: ((event: TouchEvent) => void) | undefined;
    let onTouchMove: ((event: TouchEvent) => void) | undefined;
    let resizeTimer: ReturnType<typeof setTimeout> | undefined;
    let reconnectTimer: ReturnType<typeof setTimeout> | undefined;
    let bootstrapTimer: ReturnType<typeof setTimeout> | undefined;
    let lastCols = 0;
    let lastRows = 0;
    let disposed = false;
    let attempts = 0;
    let everConnected = false;
    // Aborts any in-flight bootstrap fetch when this effect tears down. Each
    // leaked fetch holds a keep-alive connection slot until the server
    // responds, and only takes a few to push past Firefox's per-origin
    // connection cap. See client.ts for the full story.
    const bootstrapAC = new AbortController();

    async function pollBootstrap(): Promise<BootstrapStatus> {
      while (!disposed) {
        try {
          const resp = await api.sessionBootstrap(id, node, bootstrapAC.signal);
          if (disposed) return 'errored';
          bootstrap = resp.status;
          bootstrapLog = resp.log;
          if (resp.status !== 'installing') return resp.status;
        } catch {
          // Aborts and transient errors both land here.
        }
        await new Promise<void>((resolve) => {
          bootstrapTimer = setTimeout(resolve, bootstrapPollMs);
        });
      }
      return 'errored';
    }

    const sendResize = () => {
      if (!term || ws?.readyState !== 1) return;
      const { cols, rows } = term;
      if (cols === lastCols && rows === lastRows) return;
      lastCols = cols;
      lastRows = rows;
      ws.send(JSON.stringify({ type: 'resize', cols, rows }));
    };
    // A session open in a background tab is not being looked at, so a turn that finishes there stays Done.
    const sendVisibility = () => {
      if (ws?.readyState !== 1) return;
      ws.send(
        JSON.stringify({ type: 'visibility', visible: document.visibilityState === 'visible' }),
      );
    };
    document.addEventListener('visibilitychange', sendVisibility);

    // reattach waits for the session to be usable again, then opens a new stream. The bootstrap poll
    // does double duty: it holds until setup finishes, and its fetch refreshes the local token, which
    // a restart invalidates.
    async function reattach() {
      attempts = 0;
      const final = await pollBootstrap();
      if (disposed) return;
      if (final === 'errored') {
        status = 'closed';
        return;
      }
      connect();
    }

    function connect() {
      if (disposed) return;
      status = 'connecting';
      ws = api.openAttachSocket(id, win, node, document.visibilityState);
      ws.binaryType = 'arraybuffer';

      const openedAt = Date.now();
      let everOpened = false;

      ws.onopen = () => {
        // If this effect run was already cleaned up (e.g. user
        // switched to another session before the WS finished its
        // handshake), don't touch the shared status. The new run
        // owns it now. Without this guard, an in-flight old WS
        // settling AFTER the new one opens can clobber status.
        if (disposed) return;
        everOpened = true;
        everConnected = true;
        attempts = 0;
        status = 'open';
        sendResize();
        sendVisibility();
        // A touch device only shows its keyboard for a tap, so focusing here would leave the mobile key bar
        // saying the keyboard is up while it is not.
        if (!touchPrimary) term?.focus();
      };
      ws.onerror = () => {
        // Browsers fire onerror right before onclose; let onclose
        // decide whether to retry.
      };
      ws.onclose = () => {
        // Same disposed-guard as onopen: if a new effect run has
        // already taken over (session switch), the old WS closing
        // must NOT write to the shared status. Previously this fell
        // through to `status = 'closed'`, which intermittently
        // clobbered the new run's `'open'` and showed a spurious
        // "disconnected" overlay over a working terminal.
        if (disposed) return;
        dropSearch();
        const action = reconnectAction({
          everOpened,
          everConnected,
          lifetimeMs: Date.now() - openedAt,
          attempts,
          maxAttempts: maxReconnectAttempts,
          earlyCloseThresholdMs,
        });
        if (action === 'give-up') {
          status = 'closed';
          return;
        }
        status = 'connecting';
        if (action === 'retry') {
          attempts++;
          // Backoff: 500ms, 700ms, 900ms, ... up to ~2s.
          const delay = Math.min(500 + attempts * 200, 2000);
          reconnectTimer = setTimeout(connect, delay);
          return;
        }
        void reattach();
      };
      ws.onmessage = (e) => {
        if (e.data instanceof ArrayBuffer) {
          term?.write(new Uint8Array(e.data));
          return;
        }
        const reply = searchReply(e.data);
        if (reply?.searchId === searchID) searchProblem = reply.problem;
      };
    }

    (async () => {
      const final = await pollBootstrap();
      if (disposed || final === 'errored') return;

      // xterm.js measures cell width at init using whatever font is currently
      // resolvable; waiting for the webfont avoids locking in Menlo's metrics.
      try {
        await document.fonts.load('13px "JetBrains Mono"');
      } catch {
        /* not supported in this browser; fall through */
      }
      if (disposed) return;

      const [{ Terminal }, { FitAddon }, { WebLinksAddon }, { Unicode11Addon }] = await Promise.all(
        [
          import('@xterm/xterm'),
          import('@xterm/addon-fit'),
          import('@xterm/addon-web-links'),
          import('@xterm/addon-unicode11'),
        ],
      );
      if (disposed) return;

      term = new Terminal({
        fontFamily: '"JetBrains Mono", Menlo, "Cascadia Code", Consolas, monospace',
        fontSize: 13,
        cursorBlink: true,
        cursorStyle: 'block',
        scrollback: 10_000,
        allowProposedApi: true,
        // tmux gets the mouse, so Option drag on a Mac (Shift drag elsewhere) is the way to select natively.
        macOptionClickForcesSelection: true,
        theme: readTheme(),
      });
      fit = new FitAddon();
      term.loadAddon(fit);
      term.loadAddon(new WebLinksAddon());
      term.loadAddon(new Unicode11Addon());
      term.unicode.activeVersion = '11';
      // tmux asks for the mouse, so a drag goes to tmux as it does in a real terminal. Claude selects and
      // scrolls its own transcript, and a shell pane uses tmux copy mode. Either one copies with OSC 52 on
      // release.
      // That copy waits here until the user presses Cmd+C, so output alone never fills the clipboard.
      // Reading the clipboard is never answered.
      let pendingCopy = '';
      const copyKeyLabel = /Mac/.test(navigator.userAgent) ? '⌘C' : 'Ctrl+Shift+C';
      term.parser.registerOscHandler(52, (data) => {
        const encoded = data.slice(data.indexOf(';') + 1);
        if (encoded === '?') return true;
        try {
          const bytes = Uint8Array.from(atob(encoded), (char) => char.charCodeAt(0));
          pendingCopy = new TextDecoder().decode(bytes);
          // A click that moves one cell copies a blank, which is not worth a note.
          if (pendingCopy.trim() !== '') flashNote(`Press ${copyKeyLabel} to copy`, true);
        } catch {
          // Not base64, so there is nothing to copy.
        }
        return true;
      });
      // No @xterm/addon-webgl on purpose; its sprite atlas can't draw many glyphs
      // Claude's TUI uses and falls back to underline placeholders. DOM renderer
      // delegates to browser text rendering, which handles everything correctly.
      term.open(container);
      fit.fit();

      // 1-based terminal cell under a pixel offset, clamped to the grid.
      const cellIndex = (offset: number, size: number, cells: number) =>
        Math.min(cells, Math.max(1, Math.ceil((offset / size) * cells)));

      const enc = new TextEncoder();
      const send = (s: string) => {
        if (ws?.readyState === 1) ws.send(enc.encode(s));
      };
      // xterm.js sends Shift+Enter as a plain Enter, which submits. Ctrl+J is a newline in both Claude
      // Code and Codex, so Shift+Enter sends that instead.
      term.attachCustomKeyEventHandler((event) => {
        if (isSearchShortcut(event)) {
          if (event.type === 'keydown') {
            event.preventDefault();
            openSearch();
          }
          return false;
        }
        // Ctrl+C stops the agent, so other systems copy with Ctrl+Shift+C like most terminals.
        const isCopyKey =
          event.key.toLowerCase() === 'c' && (event.metaKey || (event.ctrlKey && event.shiftKey));
        const isCopyOfAgentSelection = isCopyKey && !term?.hasSelection() && pendingCopy !== '';
        if (isCopyOfAgentSelection) {
          if (event.type === 'keydown') {
            event.preventDefault();
            writeClipboard(pendingCopy)
              .then(() => flashNote('Copied', true))
              .catch(() => flashNote('The browser blocked the copy', false));
          }
          return false;
        }
        const shiftEnter =
          event.key === 'Enter' &&
          event.shiftKey &&
          !event.ctrlKey &&
          !event.altKey &&
          !event.metaKey;
        if (!shiftEnter) return true;
        if (event.type === 'keydown') send('\n');
        return false;
      });
      // A Ctrl held on the mobile key bar applies to the next key typed on the on-screen keyboard. Data that
      // starts with ESC is the terminal answering a query, so it passes untouched.
      term.onData((data) => {
        if (ctrl === 'off' || data.startsWith('\x1b')) {
          send(data);
          return;
        }
        send(withCtrl(data));
        if (ctrl === 'once') ctrl = 'off';
      });
      sendControl = (message) => {
        if (ws?.readyState === 1) ws.send(message);
      };
      focusTerminal = () => term?.focus();
      pressKey = (key) => {
        if (!term) return;
        const applicationCursorKeys = term.modes.applicationCursorKeysMode;
        send(mobileKeySequence(key, { applicationCursorKeys, ctrl: ctrl !== 'off' }));
        if (ctrl === 'once') ctrl = 'off';
      };
      toggleKeyboard = () => {
        // In a split, the other pane may be the one holding focus, and that keeps the keyboard up.
        if (onScreenKeyboard.shown) {
          if (document.activeElement instanceof HTMLElement) document.activeElement.blur();
          return;
        }
        // iOS keeps the terminal focused when its own hide key closes the keyboard, and focusing an element
        // that already has focus does not bring the keyboard back. Hence the blur first.
        term?.blur();
        term?.focus();
      };

      // Make the wheel scroll instead of walking the agent's prompt history.
      //
      // tmux always runs on the alternate screen, where xterm.js keeps no scrollback of its own; its
      // fallback there is to translate a wheel notch into an arrow key, which is why scrolling up replayed
      // past prompts (and past shell commands in the Shell tab).
      //
      // So hand the wheel to tmux as an SGR mouse report and let ITS defaults decide: forward to a TUI
      // that grabbed the mouse (the agent scrolls its own transcript), or scroll tmux's scrollback for a
      // shell pane. The wheel stays ours rather than xterm.js's, which turns a trackpad nudge into arrows.
      const WHEEL_UP = 64;
      const WHEEL_DOWN = 65;
      // tmux picks the target pane from the coordinates, so a split has to report where the pointer
      // actually is rather than a fixed corner.
      const scrollTmux = (steps: number, clientX: number, clientY: number) => {
        // With mouse reporting off, the reports would reach the pane as typed garbage.
        if (!term || steps === 0 || term.modes.mouseTrackingMode === 'none') return;
        const rect = container.getBoundingClientRect();
        const col = cellIndex(clientX - rect.left, rect.width, term.cols);
        const row = cellIndex(clientY - rect.top, rect.height, term.rows);
        const button = steps < 0 ? WHEEL_UP : WHEEL_DOWN;
        send(`\x1b[<${button};${col};${row}M`.repeat(Math.abs(steps)));
      };
      let wheelCarry = 0;
      term.attachCustomWheelEventHandler((ev) => {
        // On the normal screen xterm's own scrollback is the right thing; leave it alone.
        if (term?.buffer.active.type !== 'alternate') return true;

        const { steps, carry } = wheelSteps(ev.deltaY, ev.deltaMode, wheelCarry);
        wheelCarry = carry;
        scrollTmux(steps, ev.clientX, ev.clientY);
        // Handled either way: letting a sub-step trackpad nudge fall through would fire the arrow-key
        // fallback and jump the prompt history.
        return false;
      });

      // Terminal-focused paste/drop of files & images. Upload each into the
      // sandbox and inject its in-sandbox path into the prompt (the
      // native-Claude path-paste UX; the chip isn't reproducible in a Linux
      // guest). Plain-text paste falls through to xterm untouched.
      async function uploadAndInject(files: File[]) {
        for (const file of files) {
          uploading += 1;
          uploadLabel = file.name || 'file';
          uploadPct = 0;
          try {
            const { path } = await api.uploadFile(id, file, (pct) => (uploadPct = pct), node);
            term?.paste(path + ' ');
            flashNote(`Uploaded ${file.name || 'file'}`, true);
          } catch (err) {
            flashNote(`Upload failed: ${err instanceof Error ? err.message : String(err)}`, false);
          } finally {
            uploading -= 1;
          }
        }
      }
      // Capture phase + stopPropagation so xterm's own (text-only) paste
      // handler doesn't also fire on a file paste.
      onPaste = (e: ClipboardEvent) => {
        const files = filesFrom(e.clipboardData);
        if (files.length === 0) return; // text paste → let xterm handle it
        e.preventDefault();
        e.stopPropagation();
        void uploadAndInject(files);
      };
      onDragOver = (e: DragEvent) => e.preventDefault();
      onDrop = (e: DragEvent) => {
        const files = filesFrom(e.dataTransfer);
        if (files.length === 0) return;
        e.preventDefault();
        void uploadAndInject(files);
      };
      // A finger swipe makes no wheel events, and xterm.js has no touch scrolling of its own, so a vertical
      // drag scrolls tmux the way the wheel does. The reports name where the finger came down, so a swipe
      // that crosses into another pane or onto the status line keeps scrolling the pane it started in.
      let touchScroll: TouchScroll | undefined;
      onTouchStart = (event: TouchEvent) => {
        const touch = event.touches[0];
        touchScroll =
          event.touches.length === 1 ? startTouchScroll(touch.clientX, touch.clientY) : undefined;
      };
      onTouchMove = (event: TouchEvent) => {
        // A second finger, even one that landed off the terminal, ends the swipe, so lifting it never
        // turns the distance moved meanwhile into scrolling.
        if (event.touches.length !== 1) touchScroll = undefined;
        if (!touchScroll) return;
        if (term?.buffer.active.type !== 'alternate') return;
        const touch = event.touches[0];
        const moved = moveTouchScroll(touchScroll, touch.clientX, touch.clientY);
        touchScroll = moved.scroll;
        if (!touchScroll.isScrolling) return;
        event.preventDefault();
        scrollTmux(moved.steps, touchScroll.startX, touchScroll.startY);
      };
      container.addEventListener('touchstart', onTouchStart, { passive: true });
      container.addEventListener('touchmove', onTouchMove, { passive: false });
      container.addEventListener('paste', onPaste, { capture: true });
      container.addEventListener('dragover', onDragOver);
      container.addEventListener('drop', onDrop);

      ro = new ResizeObserver(() => {
        clearTimeout(resizeTimer);
        resizeTimer = setTimeout(() => {
          try {
            fit.fit();
            sendResize();
          } catch {
            /* xterm not yet mounted */
          }
        }, 150);
      });
      ro.observe(container);

      connect();
    })();

    return () => {
      disposed = true;
      bootstrapAC.abort();
      clearTimeout(resizeTimer);
      clearTimeout(reconnectTimer);
      clearTimeout(bootstrapTimer);
      if (onPaste) container.removeEventListener('paste', onPaste, { capture: true });
      if (onDragOver) container.removeEventListener('dragover', onDragOver);
      if (onDrop) container.removeEventListener('drop', onDrop);
      if (onTouchStart) container.removeEventListener('touchstart', onTouchStart);
      if (onTouchMove) container.removeEventListener('touchmove', onTouchMove);
      pressKey = undefined;
      toggleKeyboard = undefined;
      sendControl = undefined;
      focusTerminal = undefined;
      dropSearch();
      document.removeEventListener('visibilitychange', sendVisibility);
      ro?.disconnect();
      ws?.close();
      term?.dispose();
    };
  });

  // filesFrom collects File objects from a paste/drop, covering both real
  // files and pasted image bytes (clipboard items of kind "file").
  function filesFrom(dt: DataTransfer | null): File[] {
    if (!dt) return [];
    const out: File[] = [];
    for (const item of dt.items ?? []) {
      if (item.kind === 'file') {
        const f = item.getAsFile();
        if (f) out.push(f);
      }
    }
    if (out.length === 0) {
      for (const f of dt.files ?? []) out.push(f);
    }
    return out;
  }

  function readTheme() {
    const s = getComputedStyle(document.documentElement);
    const v = (n: string, fb: string) => s.getPropertyValue(n).trim() || fb;
    return {
      background: v('--term-bg', '#0b0d10'),
      foreground: v('--term-fg', '#e6e6e6'),
      cursor: v('--term-cursor', '#e6e6e6'),
      selectionBackground: v('--term-sel', '#264f78'),
      ...terminalColorPalette,
    };
  }
</script>

<!-- In fullscreen the layout no longer sizes this pane, so the keyboard would cover the mobile key bar. -->
<div
  class="flex h-full w-full flex-col bg-[var(--term-bg)]"
  style:max-height={onScreenKeyboard.shown ? `${onScreenKeyboard.visibleHeight}px` : undefined}
>
  <div class="relative min-h-0 w-full flex-1">
    <!-- Vertical pans belong to the swipe scroll above, so the browser never starts one of its own. Pinch
         zoom stays with the browser. -->
    <div bind:this={container} class="h-full w-full touch-pan-x touch-pinch-zoom"></div>

    {#if isSearchOpen}
      <TerminalSearch
        bind:this={searchBar}
        problem={searchProblem}
        onSearch={searchHistory}
        onEdit={forgetSearchAnswer}
        onClose={closeSearch}
      />
    {/if}

    {#if uploading > 0 || uploadNote}
      <!-- Bottom bar overlaying the tmux status line. Left-aligned so it sits
           where the prompt/cursor and the user's attention already are, and it
           never covers Claude's output or the prompt where the path lands. -->
      <div
        class="pointer-events-none absolute inset-x-0 bottom-0 z-10 flex items-center gap-3 border-t border-border bg-card/95 px-3 py-2 text-sm backdrop-blur"
      >
        {#if uploading > 0}
          <Loader2 class="size-4 shrink-0 animate-spin text-primary" />
          <span class="min-w-0 truncate font-medium" title={uploadLabel}>{uploadLabel}</span>
          <div class="h-1.5 w-28 shrink-0 overflow-hidden rounded-full bg-secondary">
            {#if uploadPct < 0}
              <!-- Indeterminate: a remote (WASM) upload has no byte-level progress. -->
              <div class="h-full w-1/3 animate-pulse rounded-full bg-primary"></div>
            {:else}
              <div
                class="h-full rounded-full bg-primary transition-[width] duration-200"
                style="width: {Math.max(uploadPct, 4)}%"
              ></div>
            {/if}
          </div>
          <span class="shrink-0 text-xs tabular-nums text-muted-foreground">
            {uploadPct < 0 ? 'Uploading…' : `${uploadPct}%`}
          </span>
        {:else if uploadOk}
          <Check class="size-4 shrink-0 text-[var(--color-success)]" />
          <span class="min-w-0 truncate">{uploadNote}</span>
        {:else}
          <TriangleAlert class="size-4 shrink-0 text-destructive" />
          <span class="min-w-0 truncate">{uploadNote}</span>
        {/if}
      </div>
    {/if}

    {#if bootstrap === 'installing'}
      <div class="absolute inset-0 flex flex-col gap-4 bg-[var(--term-bg)] p-6 text-foreground">
        <div class="flex shrink-0 flex-col items-center gap-2">
          <div class="flex items-center gap-2 text-sm">
            <Loader2 class="size-4 animate-spin text-primary" />
            Setting up your session…
          </div>
          <p class="max-w-md text-center text-xs text-muted-foreground">
            Installing the coding agent and its dependencies. This is one-time per agent; future
            sessions of the same agent skip this step.
          </p>
        </div>
        {#if bootstrapLog}
          <pre
            bind:this={logPreEl}
            class="scrollbar-hide min-h-0 w-full flex-1 overflow-y-auto rounded-md border border-border bg-card/50 px-3 py-2 font-mono text-[11px] leading-tight text-muted-foreground">{bootstrapLog}</pre>
        {/if}
      </div>
    {:else if bootstrap === 'errored'}
      <div class="absolute inset-0 flex flex-col gap-4 bg-[var(--term-bg)] p-6 text-foreground">
        <div class="flex shrink-0 flex-col items-center gap-2">
          <div class="flex items-center gap-2 text-sm text-destructive">
            <TriangleAlert class="size-4" />
            Setup failed
          </div>
          <p class="max-w-md text-center text-xs text-muted-foreground">
            Setting up the session failed.{bootstrapLog ? ' See the log below.' : ''}
            {onWorkspaceVM
              ? "Restart the workspace VM from its node's page to try again."
              : 'Stop and start the session to try again.'}
          </p>
        </div>
        {#if bootstrapLog}
          <pre
            bind:this={logPreEl}
            class="scrollbar-hide min-h-0 w-full flex-1 overflow-y-auto rounded-md border border-destructive/50 bg-destructive/5 px-3 py-2 font-mono text-[11px] leading-tight">{bootstrapLog}</pre>
        {/if}
      </div>
    {:else if status === 'connecting'}
      <div
        class="pointer-events-none absolute inset-0 flex items-center justify-center bg-[var(--term-bg)]/80 text-sm text-muted-foreground"
      >
        connecting…
      </div>
    {:else if status === 'closed' || status === 'error'}
      <div
        class="pointer-events-none absolute inset-0 flex items-center justify-center bg-[var(--term-bg)]/80 text-sm text-muted-foreground"
      >
        {status === 'error' ? 'connection error' : 'disconnected'}
      </div>
    {/if}
  </div>

  {#if touchPrimary && pressKey && toggleKeyboard}
    <MobileKeyBar
      {ctrl}
      keyboardOpen={onScreenKeyboard.shown}
      onKey={pressKey}
      onCtrl={() => (ctrl = nextCtrlState(ctrl))}
      onKeyboard={toggleKeyboard}
    />
  {/if}
</div>

<style>
  :global(.xterm-viewport) {
    background: transparent !important;
  }
</style>
