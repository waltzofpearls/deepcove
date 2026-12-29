import type { RuntimesInfo, Session } from '#lib/api/types.ts';
import { describe, it, expect } from 'vitest';
import {
  RUNTIME_APPLEVF,
  RUNTIME_CLOUDHV,
  RUNTIME_OPENVMM,
  RUNTIME_SANDBOXLESS,
  bootsVMs,
  usableRuntimes,
  runtimeMissingReason,
  missingReasons,
  runtimeSetUpByDeepcove,
  runtimeSetupOffered,
  runtimeHint,
  runtimeLabel,
  runtimeSummary,
  runtimeMissingShort,
  runtimeTiles,
  findLastPick,
  machinePickHint,
  runtimePlaceOf,
  type RuntimeTile,
} from './runtime';

describe('runtimeLabel', () => {
  it('names each runtime the way it is talked about', () => {
    expect(runtimeLabel(RUNTIME_SANDBOXLESS)).toBe('No sandbox');
    expect(runtimeLabel(RUNTIME_APPLEVF)).toContain('Virtual machine');
    expect(runtimeLabel(RUNTIME_CLOUDHV)).toContain('Virtual machine');
    expect(runtimeLabel(RUNTIME_OPENVMM)).toContain('Virtual machine');
  });

  // A node may offer a runtime this build predates; showing its raw name beats showing nothing.
  it('falls through to the raw name for an unknown runtime', () => {
    expect(runtimeLabel('firecracker')).toBe('firecracker');
  });
});

describe('runtimeHint', () => {
  it('explains the tradeoff for each known runtime', () => {
    expect(runtimeHint(RUNTIME_SANDBOXLESS)).not.toBe('');
    expect(runtimeHint(RUNTIME_APPLEVF)).not.toBe('');
    // The hints have to differ, or the picker gives the user nothing to choose on.
    expect(runtimeHint(RUNTIME_SANDBOXLESS)).not.toBe(runtimeHint(RUNTIME_APPLEVF));
  });

  it('is empty for an unknown runtime rather than inventing a claim', () => {
    expect(runtimeHint('firecracker')).toBe('');
  });
});

describe('usableRuntimes', () => {
  const cases: {
    name: string;
    info: RuntimesInfo | null;
    want: string[];
  }[] = [
    { name: 'nothing asked yet', info: null, want: [] },
    {
      name: 'every registered runtime can host',
      info: { available: [RUNTIME_APPLEVF, RUNTIME_SANDBOXLESS], default: RUNTIME_APPLEVF },
      want: [RUNTIME_APPLEVF, RUNTIME_SANDBOXLESS],
    },
    {
      name: 'a down VM runtime leaves the other one',
      info: {
        available: [RUNTIME_APPLEVF, RUNTIME_SANDBOXLESS],
        default: RUNTIME_APPLEVF,
        unavailable: { [RUNTIME_APPLEVF]: "The virtual machine runtime isn't responding." },
      },
      want: [RUNTIME_SANDBOXLESS],
    },
    {
      name: 'nothing can host',
      info: {
        available: [RUNTIME_APPLEVF],
        default: RUNTIME_APPLEVF,
        unavailable: { [RUNTIME_APPLEVF]: "The virtual machine runtime isn't responding." },
      },
      want: [],
    },
    {
      name: 'a node that offers no runtime at all',
      info: { available: [], default: '' },
      want: [],
    },
  ];

  for (const tc of cases) {
    it(tc.name, () => {
      expect(usableRuntimes(tc.info)).toEqual(tc.want);
    });
  }
});

describe('runtimeMissingReason', () => {
  const cases: { name: string; code: string; want: string }[] = [
    {
      name: 'no kernel says what is not downloaded',
      code: 'no_kernel',
      want: 'The Linux kernel it boots sessions with is not downloaded yet.',
    },
    {
      name: 'no guest init',
      code: 'no_guest_init',
      want: 'Part of deepcove is missing. Reinstall deepcove to fix it.',
    },
    {
      name: 'no kvm says the machine cannot run VMs',
      code: 'no_kvm',
      want: "KVM is missing, or this user can't use it. If /dev/kvm exists, add this user to the kvm group, then reboot.",
    },
    {
      name: 'no tmux says the user has to install it',
      code: 'no_tmux',
      want: 'tmux is not installed, and deepcove cannot install it for you. Install it, then restart deepcove.',
    },
    {
      name: 'a runtime that would not start points at the log',
      code: 'start_failed',
      want: 'It could not start. The reason is in deepcove\'s output, or run "deepcove service status" if it runs as a service.',
    },
    {
      name: 'no host binaries',
      code: 'no_host_binaries',
      want: 'The programs it runs virtual machines with are not downloaded yet.',
    },
    // A newer node can report a reason this build has never seen; it must still say something true.
    {
      name: 'an unknown code still explains itself',
      code: 'something_new',
      want: 'It needs to be set up before it can run sessions.',
    },
  ];

  for (const tc of cases) {
    it(tc.name, () => {
      expect(runtimeMissingReason(tc.code)).toBe(tc.want);
    });
  }
});

describe('runtimeSummary', () => {
  const cases: { name: string; info: RuntimesInfo | null; want: string }[] = [
    { name: 'a machine nobody has asked yet says nothing', info: null, want: '' },
    {
      name: 'what it can host',
      info: { available: ['cloudhv', 'sandboxless'], default: 'cloudhv' },
      want: 'Virtual machine · No sandbox',
    },
    {
      name: 'a runtime whose backend is down',
      info: {
        available: ['cloudhv', 'sandboxless'],
        default: 'sandboxless',
        unavailable: { cloudhv: "The virtual machine runtime isn't responding." },
      },
      want: 'Virtual machine (not responding) · No sandbox',
    },
    {
      name: 'a runtime waiting to be installed comes last',
      info: {
        available: ['sandboxless'],
        default: 'sandboxless',
        missing: { cloudhv: 'no_kernel' },
      },
      want: 'No sandbox · Virtual machine (needs setup)',
    },
    {
      name: 'a machine that cannot run VMs says why',
      info: { available: ['sandboxless'], default: '', missing: { cloudhv: 'no_kvm' } },
      want: 'No sandbox · Virtual machine (no KVM)',
    },
    {
      name: 'the status sits apart from the name, so No sandbox never reads as a verdict',
      info: {
        available: ['sandboxless'],
        default: 'sandboxless',
        unavailable: { sandboxless: 'down' },
      },
      want: 'No sandbox (not responding)',
    },
    {
      name: 'a machine with nothing to run on says so',
      info: { available: [], default: '' },
      want: 'Nothing to run sessions on',
    },
    {
      name: 'No sandbox says it needs tmux',
      info: { available: ['cloudhv'], default: 'cloudhv', missing: { sandboxless: 'no_tmux' } },
      want: 'Virtual machine · No sandbox (no tmux)',
    },
    {
      name: 'a machine whose only runtime is waiting for setup',
      info: { available: [], default: '', missing: { cloudhv: 'no_kernel' } },
      want: 'Virtual machine (needs setup)',
    },
  ];

  for (const tc of cases) {
    it(tc.name, () => {
      expect(runtimeSummary(tc.info)).toBe(tc.want);
    });
  }
});

describe('runtimeTiles', () => {
  const cases: { name: string; info: RuntimesInfo; want: RuntimeTile[] }[] = [
    {
      name: 'a VM and No sandbox, the VM is the default',
      info: { available: [RUNTIME_APPLEVF, RUNTIME_SANDBOXLESS], default: RUNTIME_APPLEVF },
      want: [
        {
          place: 'session_vm',
          runtime: RUNTIME_APPLEVF,
          isDefault: true,
          needsSetup: false,
          blocked: '',
        },
        {
          place: 'workspace_vm',
          runtime: RUNTIME_APPLEVF,
          isDefault: false,
          needsSetup: false,
          blocked: '',
        },
        {
          place: 'no_sandbox',
          runtime: RUNTIME_SANDBOXLESS,
          isDefault: false,
          needsSetup: false,
          blocked: '',
        },
      ],
    },
    {
      name: 'a node told to default to No sandbox keeps that',
      info: { available: [RUNTIME_CLOUDHV, RUNTIME_SANDBOXLESS], default: RUNTIME_SANDBOXLESS },
      want: [
        {
          place: 'session_vm',
          runtime: RUNTIME_CLOUDHV,
          isDefault: false,
          needsSetup: false,
          blocked: '',
        },
        {
          place: 'workspace_vm',
          runtime: RUNTIME_CLOUDHV,
          isDefault: false,
          needsSetup: false,
          blocked: '',
        },
        {
          place: 'no_sandbox',
          runtime: RUNTIME_SANDBOXLESS,
          isDefault: true,
          needsSetup: false,
          blocked: '',
        },
      ],
    },
    {
      name: 'a VM that needs the download is still the default',
      info: {
        available: [RUNTIME_SANDBOXLESS],
        default: '',
        missing: { [RUNTIME_CLOUDHV]: 'no_kernel' },
      },
      want: [
        {
          place: 'session_vm',
          runtime: RUNTIME_CLOUDHV,
          isDefault: true,
          needsSetup: true,
          blocked: '',
        },
        {
          place: 'workspace_vm',
          runtime: RUNTIME_CLOUDHV,
          isDefault: false,
          needsSetup: true,
          blocked: '',
        },
        {
          place: 'no_sandbox',
          runtime: RUNTIME_SANDBOXLESS,
          isDefault: false,
          needsSetup: false,
          blocked: '',
        },
      ],
    },
    {
      name: 'a VM deepcove cannot set up is blocked with the reason',
      info: {
        available: [RUNTIME_SANDBOXLESS],
        default: '',
        missing: { [RUNTIME_CLOUDHV]: 'no_kvm' },
      },
      want: [
        {
          place: 'session_vm',
          runtime: RUNTIME_CLOUDHV,
          isDefault: false,
          needsSetup: false,
          blocked: runtimeMissingReason('no_kvm'),
        },
        {
          place: 'workspace_vm',
          runtime: RUNTIME_CLOUDHV,
          isDefault: false,
          needsSetup: false,
          blocked: runtimeMissingReason('no_kvm'),
        },
        {
          place: 'no_sandbox',
          runtime: RUNTIME_SANDBOXLESS,
          isDefault: false,
          needsSetup: false,
          blocked: '',
        },
      ],
    },
    {
      name: 'a VM that stopped answering is blocked with what the node said',
      info: {
        available: [RUNTIME_APPLEVF],
        default: RUNTIME_APPLEVF,
        unavailable: { [RUNTIME_APPLEVF]: 'not responding' },
      },
      want: [
        {
          place: 'session_vm',
          runtime: RUNTIME_APPLEVF,
          isDefault: true,
          needsSetup: false,
          blocked: 'not responding',
        },
        {
          place: 'workspace_vm',
          runtime: RUNTIME_APPLEVF,
          isDefault: false,
          needsSetup: false,
          blocked: 'not responding',
        },
      ],
    },
    {
      name: 'No sandbox without tmux is blocked',
      info: {
        available: [RUNTIME_APPLEVF],
        default: RUNTIME_APPLEVF,
        missing: { [RUNTIME_SANDBOXLESS]: 'no_tmux' },
      },
      want: [
        {
          place: 'session_vm',
          runtime: RUNTIME_APPLEVF,
          isDefault: true,
          needsSetup: false,
          blocked: '',
        },
        {
          place: 'workspace_vm',
          runtime: RUNTIME_APPLEVF,
          isDefault: false,
          needsSetup: false,
          blocked: '',
        },
        {
          place: 'no_sandbox',
          runtime: RUNTIME_SANDBOXLESS,
          isDefault: false,
          needsSetup: false,
          blocked: runtimeMissingReason('no_tmux'),
        },
      ],
    },
    { name: 'nothing to run on', info: { available: [], default: '' }, want: [] },
  ];
  for (const tc of cases) {
    it(tc.name, () => {
      expect(runtimeTiles(tc.info)).toEqual(tc.want);
    });
  }
});

describe('bootsVMs', () => {
  const cases: { name: string; runtime: string; want: boolean }[] = [
    { name: 'apple virtualization', runtime: RUNTIME_APPLEVF, want: true },
    { name: 'cloud hypervisor', runtime: RUNTIME_CLOUDHV, want: true },
    { name: 'openvmm', runtime: RUNTIME_OPENVMM, want: true },
    { name: 'no sandbox', runtime: RUNTIME_SANDBOXLESS, want: false },
    { name: 'no runtime at all', runtime: '', want: false },
    { name: 'a runtime this build does not know', runtime: 'firecracker', want: false },
  ];
  for (const tc of cases) {
    it(tc.name, () => {
      expect(bootsVMs(tc.runtime)).toBe(tc.want);
    });
  }
});

describe('runtimeSetUpByDeepcove', () => {
  const cases: { name: string; code: string; want: boolean }[] = [
    { name: 'a missing kernel is downloaded', code: 'no_kernel', want: true },
    { name: 'missing host binaries are downloaded', code: 'no_host_binaries', want: true },
    { name: 'tmux is left to the user', code: 'no_tmux', want: false },
    { name: 'no download gives a machine KVM', code: 'no_kvm', want: false },
    { name: 'the guest init ships inside deepcove', code: 'no_guest_init', want: false },
    { name: 'a runtime that would not start', code: 'start_failed', want: false },
  ];
  for (const tc of cases) {
    it(tc.name, () => {
      expect(runtimeSetUpByDeepcove(tc.code)).toBe(tc.want);
    });
  }
});

describe('runtimeSetupOffered', () => {
  const cases: { name: string; info: RuntimesInfo | null; want: boolean }[] = [
    { name: 'nothing asked yet', info: null, want: false },
    { name: 'nothing missing', info: { available: ['cloudhv'], default: 'cloudhv' }, want: false },
    {
      name: 'a VM download deepcove can do',
      info: { available: [], default: '', missing: { cloudhv: 'no_kernel' } },
      want: true,
    },
    {
      name: 'only tmux, which is left to the user',
      info: { available: [], default: '', missing: { sandboxless: 'no_tmux' } },
      want: false,
    },
    {
      name: 'tmux and a VM download together',
      info: {
        available: [],
        default: '',
        missing: { sandboxless: 'no_tmux', applevf: 'no_kernel' },
      },
      want: true,
    },
  ];
  for (const tc of cases) {
    it(tc.name, () => {
      expect(runtimeSetupOffered(tc.info)).toBe(tc.want);
    });
  }
});

describe('runtimeMissingShort', () => {
  const cases: { name: string; code: string; want: string }[] = [
    { name: 'something deepcove downloads', code: 'no_kernel', want: 'needs setup' },
    { name: 'a machine without KVM', code: 'no_kvm', want: 'no KVM' },
    { name: 'a machine without tmux', code: 'no_tmux', want: 'no tmux' },
    { name: 'a build missing its guest init', code: 'no_guest_init', want: 'reinstall deepcove' },
    { name: 'a runtime that would not start', code: 'start_failed', want: 'failed to start' },
  ];
  for (const tc of cases) {
    it(tc.name, () => {
      expect(runtimeMissingShort(tc.code)).toBe(tc.want);
    });
  }
});

describe('missingReasons', () => {
  const cases: { name: string; info: RuntimesInfo; want: string[] }[] = [
    { name: 'nothing missing', info: { available: [], default: '' }, want: [] },
    {
      name: 'a VM reason is listed',
      info: { available: [], default: '', missing: { cloudhv: 'no_kvm' } },
      want: [
        "KVM is missing, or this user can't use it. If /dev/kvm exists, add this user to the kvm group, then reboot.",
      ],
    },
    {
      name: 'No sandbox is left out',
      info: { available: [], default: '', missing: { sandboxless: 'no_tmux' } },
      want: [],
    },
  ];
  for (const tc of cases) {
    it(tc.name, () => {
      expect(missingReasons(tc.info)).toEqual(tc.want);
    });
  }
});

describe('runtimePlaceOf', () => {
  const cases = [
    { name: 'its own VM', session: { runtime: RUNTIME_APPLEVF }, want: 'session_vm' },
    {
      name: 'the workspace VM',
      session: { runtime: RUNTIME_CLOUDHV, on_workspace_vm: true },
      want: 'workspace_vm',
    },
    { name: 'no sandbox', session: { runtime: RUNTIME_SANDBOXLESS }, want: 'no_sandbox' },
  ];
  for (const tc of cases) {
    it(tc.name, () => {
      expect(runtimePlaceOf(tc.session)).toBe(tc.want);
    });
  }
});

describe('findLastPick', () => {
  const session = (fields: Partial<Session>) =>
    ({
      agent: 'claude',
      runtime: RUNTIME_APPLEVF,
      resources: {},
      created_at: '2026-11-01T00:00:00Z',
      ...fields,
    }) as Session;
  const cases = [
    { name: 'no sessions', sessions: [], want: null },
    {
      name: 'the newest wins, whatever the list order',
      sessions: [
        session({
          created_at: '2026-11-02T00:00:00Z',
          runtime: RUNTIME_SANDBOXLESS,
          host: { stable_node_id: 'droplet', hostname: 'droplet' },
        }),
        session({ created_at: '2026-11-01T00:00:00Z' }),
      ],
      want: { nodeId: 'droplet', place: 'no_sandbox', resources: {} },
    },
    {
      name: 'a list with no node on it means this node',
      sessions: [session({ resources: { cpu: 2, memory_mb: 4096 } })],
      want: {
        nodeId: '',
        place: 'session_vm',
        resources: { cpu: 2, memory_mb: 4096 },
      },
    },
  ];
  for (const tc of cases) {
    it(tc.name, () => {
      expect(findLastPick(tc.sessions)).toEqual(tc.want);
    });
  }
});

describe('machinePickHint', () => {
  const tile = (needsSetup: boolean, blocked: string): RuntimeTile => ({
    place: 'session_vm',
    runtime: 'cloudhv',
    isDefault: false,
    needsSetup,
    blocked,
  });
  it.each([
    { name: 'a tile ready to use', tiles: [tile(false, '')], want: '' },
    {
      name: 'one ready, one blocked',
      tiles: [tile(false, 'no KVM'), tile(false, '')],
      want: '',
    },
    {
      name: 'the VM download is all it needs',
      tiles: [tile(true, '')],
      want: "This machine isn't set up for sessions yet. Pick it to set it up here, or try another machine.",
    },
    {
      name: 'blocked by something deepcove cannot fix',
      tiles: [tile(false, 'no KVM')],
      want: "This machine can't run sessions yet. Pick it to see what it needs, or try another machine.",
    },
    {
      name: 'needs a download and is blocked too',
      tiles: [tile(true, 'not enough memory')],
      want: "This machine can't run sessions yet. Pick it to see what it needs, or try another machine.",
    },
    {
      name: 'nothing at all',
      tiles: [],
      want: "This machine can't run sessions. Try another machine.",
    },
  ])('$name', ({ tiles, want }) => {
    expect(machinePickHint(tiles)).toBe(want);
  });
});
