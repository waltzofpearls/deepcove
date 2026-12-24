import type { Agent, LoginMode } from '#lib/api/types.ts';

// LoginChoice is one row of the login picker.
export interface LoginChoice {
  mode: LoginMode;
  label: string;
  detail: string;
  // Set when the row shows but cannot be picked yet, saying what is missing.
  unavailable?: string;
}

// Where the session runs decides its choices: one login for a whole workspace VM, or the machine's own
// login with no sandbox.
export type LoginPlace = 'session_vm' | 'workspace_vm' | 'no_sandbox';

// loginChoices lists the ways a session can log in, safest first, from what the agent allows and what
// this node has set up.
export function loginChoices(
  agent: Pick<Agent, 'login_modes' | 'login_hint' | 'shared_login_label' | 'shared_login_detail'>,
  place: LoginPlace,
  setup: {
    proxyUrl: string;
    // What the node says its shared login holds, for an agent that shares more than one account.
    sharedLoginDetail?: string;
    apiKeyProvider?: string;
    hasApiKey: boolean;
    apiKeyEnding: string;
  },
): LoginChoice[] {
  const choices: LoginChoice[] = [];
  const allows = (mode: LoginMode) => agent.login_modes.includes(mode);
  if (place === 'workspace_vm') {
    if (allows('shared')) {
      choices.push({
        mode: 'shared',
        label: "The workspace VM's login",
        detail: 'Every session on this VM uses one login, set by your default in Settings.',
      });
    } else if (allows('in_session')) {
      // An agent with no login to share, such as Pi, still has its own, which the VM's sessions share.
      choices.push({
        mode: 'in_session',
        label: "The workspace VM's login",
        detail: `Every session on this VM uses one login. ${agent.login_hint}`,
      });
    }
  } else {
    if (allows('shared') && place === 'session_vm') {
      choices.push({
        mode: 'shared',
        label: agent.shared_login_label ?? 'My shared login',
        detail:
          setup.sharedLoginDetail ??
          agent.shared_login_detail ??
          'Log in once, and every session that shares uses it.',
      });
    }
    if (allows('in_session')) {
      choices.push(
        place === 'no_sandbox'
          ? {
              mode: 'in_session',
              label: 'The login on this machine',
              detail: 'Whatever this machine is already logged in as.',
            }
          : {
              mode: 'in_session',
              label: 'Its own login',
              detail: `For this session only. ${agent.login_hint}`,
            },
      );
    }
  }
  if (allows('api_key')) {
    choices.push({
      mode: 'api_key',
      label: 'My API key',
      detail: setup.hasApiKey ? `${savedApiKey(setup)} Change it in Settings, API keys.` : '',
      unavailable: setup.hasApiKey
        ? undefined
        : `No ${setup.apiKeyProvider ?? 'API'} key on this node yet. Add one in Settings, API keys.`,
    });
  }
  if (allows('llm_proxy') && setup.proxyUrl) {
    choices.push({
      mode: 'llm_proxy',
      label: 'LLM proxy',
      detail: `${setup.proxyUrl} supplies the key.`,
    });
  }
  return choices;
}

// takesWholeRow says whether a choice fills a row of the picker's two columns: the first of an odd number
// does, so the last is not left alone in half a row.
export function takesWholeRow(index: number, count: number): boolean {
  return index === 0 && count % 2 === 1;
}

// The words in a choice's line that lead to where API keys are added.
const addKeyWords = 'Add an API key in Settings';

// withAddKeyLink splits a choice's line around those words, so the picker can make them a link. It is
// null for a line without them.
export function withAddKeyLink(
  detail: string,
): { before: string; link: string; after: string } | null {
  const at = detail.indexOf(addKeyWords);
  if (at < 0) return null;
  return {
    before: detail.slice(0, at),
    link: addKeyWords,
    after: detail.slice(at + addKeyWords.length),
  };
}

// savedApiKey names the key a node holds for the agent's provider.
export function savedApiKey(setup: { apiKeyProvider?: string; apiKeyEnding: string }): string {
  const key = `The ${setup.apiKeyProvider ?? 'API'} key on this node`;
  return setup.apiKeyEnding ? `${key}, ending ${setup.apiKeyEnding}.` : `${key}.`;
}

// changesAgentEnv mirrors the Go rule: moving to or from a mode the agent reads at start restarts it.
export function changesAgentEnv(
  agent: Pick<Agent, 'shared_login_set_at_start'> | null,
  from: LoginMode,
  to: LoginMode,
): boolean {
  const setAtStart = (mode: LoginMode) =>
    mode === 'api_key' ||
    mode === 'llm_proxy' ||
    (mode === 'shared' && !!agent?.shared_login_set_at_start);
  return from !== to && (setAtStart(from) || setAtStart(to));
}

// loginFallsBack says whether a mode is unusable among choices, so the session gets its own login instead.
export function loginFallsBack(mode: LoginMode, choices: LoginChoice[]): boolean {
  const choice = choices.find((candidate) => candidate.mode === mode);
  return mode !== 'in_session' && (!choice || !!choice.unavailable);
}

// hasLoginSettings says whether an agent gets a login section in Settings: it has a login to share or it
// can log in with an API key.
export function hasLoginSettings(agent: Pick<Agent, 'login_modes'>): boolean {
  return agent.login_modes.includes('shared') || agent.login_modes.includes('api_key');
}
