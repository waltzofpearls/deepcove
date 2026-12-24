import { describe, expect, it } from 'vitest';
import {
  changesAgentEnv,
  hasLoginSettings,
  loginChoices,
  loginFallsBack,
  takesWholeRow,
  withAddKeyLink,
  type LoginPlace,
} from './loginMode';
import type { LoginMode } from '#lib/api/types.ts';

const claude = {
  login_modes: ['in_session', 'shared', 'api_key', 'llm_proxy'] as LoginMode[],
  login_hint: 'Run /login inside it.',
};

describe('loginChoices', () => {
  const cases: {
    name: string;
    place: LoginPlace;
    proxyUrl?: string;
    hasApiKey?: boolean;
    apiKeyEnding?: string;
    want: string[];
  }[] = [
    {
      name: 'a session VM with nothing set up',
      place: 'session_vm',
      want: ['shared', 'in_session', 'api_key!'],
    },
    {
      name: 'a session VM with a key and a proxy',
      place: 'session_vm',
      proxyUrl: 'http://proxy:9000',
      hasApiKey: true,
      apiKeyEnding: 'wxyz',
      want: ['shared', 'in_session', 'api_key', 'llm_proxy'],
    },
    {
      name: 'the workspace VM',
      place: 'workspace_vm',
      hasApiKey: true,
      apiKeyEnding: 'wxyz',
      want: ['shared', 'api_key'],
    },
    {
      name: 'a key too short to show an ending',
      place: 'session_vm',
      hasApiKey: true,
      want: ['shared', 'in_session', 'api_key'],
    },
    {
      name: 'no sandbox',
      place: 'no_sandbox',
      proxyUrl: 'http://proxy:9000',
      hasApiKey: true,
      want: ['in_session', 'api_key', 'llm_proxy'],
    },
  ];
  for (const tc of cases) {
    it(tc.name, () => {
      const got = loginChoices(claude, tc.place, {
        proxyUrl: tc.proxyUrl ?? '',
        hasApiKey: tc.hasApiKey ?? false,
        apiKeyEnding: tc.apiKeyEnding ?? '',
      }).map((choice) => choice.mode + (choice.unavailable ? '!' : ''));
      expect(got).toEqual(tc.want);
    });
  }

  it('offers only what the agent allows', () => {
    const got = loginChoices({ login_modes: ['in_session'], login_hint: '' }, 'session_vm', {
      proxyUrl: 'http://proxy:9000',
      hasApiKey: true,
      apiKeyEnding: 'wxyz',
    });
    expect(got.map((choice) => choice.mode)).toEqual(['in_session']);
  });

  it('keeps its own login on the workspace VM for an agent with no login to share', () => {
    const pi = { login_modes: ['in_session', 'llm_proxy'] as LoginMode[], login_hint: '' };
    const got = loginChoices(pi, 'workspace_vm', {
      proxyUrl: 'http://proxy:9000',
      hasApiKey: false,
      apiKeyEnding: '',
    });
    expect(got.map((choice) => choice.mode)).toEqual(['in_session', 'llm_proxy']);
    expect(got[0].label).toBe("The workspace VM's login");
  });

  it('names the shared login the way the agent does', () => {
    const pi = {
      login_modes: ['in_session', 'shared'] as LoginMode[],
      login_hint: '',
      shared_login_label: "Pi's shared keys and logins",
      shared_login_detail: 'The same logins as your other Pi sessions on this node.',
    };
    const got = loginChoices(pi, 'session_vm', {
      proxyUrl: '',
      hasApiKey: false,
      apiKeyEnding: '',
    });
    expect(got[0]).toMatchObject({
      mode: 'shared',
      label: pi.shared_login_label,
      detail: pi.shared_login_detail,
    });
  });

  it('tells you how to log in to this agent inside the session', () => {
    const codex = {
      login_modes: ['in_session'] as LoginMode[],
      login_hint: 'Sign in with a device code.',
    };
    const got = loginChoices(codex, 'session_vm', {
      proxyUrl: '',
      hasApiKey: false,
      apiKeyEnding: '',
    });
    expect(got[0].detail).toBe('For this session only. Sign in with a device code.');
  });
});

describe('withAddKeyLink', () => {
  const cases: { name: string; detail: string; want: [string, string, string] | null }[] = [
    {
      name: 'the line for a node with nothing set up',
      detail:
        'Nothing is set up on this node yet. Add an API key in Settings, or run /login in the session to sign in to ChatGPT.',
      want: [
        'Nothing is set up on this node yet. ',
        'Add an API key in Settings',
        ', or run /login in the session to sign in to ChatGPT.',
      ],
    },
    {
      name: 'a line that does not send you to Settings',
      detail: 'Your API keys and ChatGPT sign in on this node. Ready now: Anthropic key.',
      want: null,
    },
    { name: 'an empty line', detail: '', want: null },
  ];
  for (const tc of cases) {
    it(tc.name, () => {
      const got = withAddKeyLink(tc.detail);
      expect(got && [got.before, got.link, got.after]).toEqual(tc.want);
    });
  }
});

describe('the API key choice', () => {
  const cases: {
    name: string;
    apiKeyProvider?: string;
    hasApiKey: boolean;
    apiKeyEnding: string;
    wantDetail: string;
    wantUnavailable?: string;
  }[] = [
    {
      name: 'a saved key',
      apiKeyProvider: 'Anthropic',
      hasApiKey: true,
      apiKeyEnding: '4f2a',
      wantDetail: 'The Anthropic key on this node, ending 4f2a. Change it in Settings, API keys.',
    },
    {
      name: 'a saved key too short to show an ending',
      apiKeyProvider: 'OpenAI API',
      hasApiKey: true,
      apiKeyEnding: '',
      wantDetail: 'The OpenAI API key on this node. Change it in Settings, API keys.',
    },
    {
      name: 'no key yet',
      apiKeyProvider: 'Anthropic',
      hasApiKey: false,
      apiKeyEnding: '',
      wantDetail: '',
      wantUnavailable: 'No Anthropic key on this node yet. Add one in Settings, API keys.',
    },
    {
      name: 'a node on an earlier version, which names no provider',
      hasApiKey: false,
      apiKeyEnding: '',
      wantDetail: '',
      wantUnavailable: 'No API key on this node yet. Add one in Settings, API keys.',
    },
  ];
  for (const tc of cases) {
    it(tc.name, () => {
      const choice = loginChoices(claude, 'session_vm', { proxyUrl: '', ...tc }).find(
        (candidate) => candidate.mode === 'api_key',
      );
      expect(choice?.detail).toBe(tc.wantDetail);
      expect(choice?.unavailable).toBe(tc.wantUnavailable);
    });
  }
});

describe('changesAgentEnv', () => {
  const pi = { shared_login_set_at_start: true };
  const cases: [string, typeof pi | null, LoginMode, LoginMode, boolean][] = [
    ['claude', null, 'shared', 'in_session', false],
    ['claude', null, 'shared', 'api_key', true],
    ['claude', null, 'llm_proxy', 'shared', true],
    ['claude', null, 'api_key', 'api_key', false],
    // Pi gets the stand-ins for the node's keys when it starts.
    ['pi', pi, 'shared', 'in_session', true],
    ['pi', pi, 'in_session', 'shared', true],
    ['pi', pi, 'shared', 'shared', false],
    ['pi', pi, 'in_session', 'in_session', false],
  ];
  for (const [name, agent, from, to, want] of cases) {
    it(`${name}: ${from} to ${to}`, () => expect(changesAgentEnv(agent, from, to)).toBe(want));
  }
});

describe('the shared login choice', () => {
  const pi = {
    login_modes: ['in_session', 'shared'] as LoginMode[],
    login_hint: '',
    shared_login_label: "Pi's shared keys and logins",
    shared_login_detail: 'Your API keys and ChatGPT sign in on this node.',
  };
  const cases: { name: string; sharedLoginDetail?: string; want: string }[] = [
    {
      name: 'says what the node has ready',
      sharedLoginDetail:
        'Your API keys and ChatGPT sign in on this node. Ready now: Anthropic key, ChatGPT sign in.',
      want: 'Your API keys and ChatGPT sign in on this node. Ready now: Anthropic key, ChatGPT sign in.',
    },
    {
      name: "falls back to the agent's own line for a node on an earlier version",
      want: 'Your API keys and ChatGPT sign in on this node.',
    },
  ];
  for (const tc of cases) {
    it(tc.name, () => {
      const got = loginChoices(pi, 'session_vm', {
        proxyUrl: '',
        sharedLoginDetail: tc.sharedLoginDetail,
        hasApiKey: false,
        apiKeyEnding: '',
      });
      expect(got[0]).toMatchObject({ mode: 'shared', detail: tc.want });
    });
  }
});

describe('loginFallsBack', () => {
  const choices = loginChoices(claude, 'session_vm', {
    proxyUrl: '',
    hasApiKey: false,
    apiKeyEnding: '',
  });
  const cases: [LoginMode, boolean][] = [
    ['shared', false],
    ['in_session', false],
    ['api_key', true],
    ['llm_proxy', true],
  ];
  for (const [mode, want] of cases) {
    it(`${mode} with no key and no proxy`, () => expect(loginFallsBack(mode, choices)).toBe(want));
  }
});

describe('hasLoginSettings', () => {
  const cases: { name: string; modes: LoginMode[]; want: boolean }[] = [
    { name: 'a login to share', modes: ['in_session', 'shared'], want: true },
    { name: 'an API key to save', modes: ['in_session', 'api_key'], want: true },
    {
      name: 'its own login and the LLM proxy, like Pi',
      modes: ['in_session', 'llm_proxy'],
      want: false,
    },
  ];
  for (const tc of cases) {
    it(tc.name, () => {
      expect(hasLoginSettings({ login_modes: tc.modes })).toBe(tc.want);
    });
  }
});

describe('takesWholeRow', () => {
  const cases: { name: string; index: number; count: number; want: boolean }[] = [
    { name: 'the first of three', index: 0, count: 3, want: true },
    { name: 'the second of three', index: 1, count: 3, want: false },
    { name: 'the first of four', index: 0, count: 4, want: false },
    { name: 'the first of two', index: 0, count: 2, want: false },
    { name: 'the only one', index: 0, count: 1, want: true },
  ];
  for (const tc of cases) {
    it(tc.name, () => expect(takesWholeRow(tc.index, tc.count)).toBe(tc.want));
  }
});
