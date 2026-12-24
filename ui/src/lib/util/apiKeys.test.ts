import { describe, expect, it } from 'vitest';
import { agentNames, keyFor, keyStatus, withArticle } from './apiKeys';
import type { ProviderKey } from '#lib/api/types.ts';

describe('agentNames', () => {
  const cases: { name: string; agents: string[]; want: string }[] = [
    { name: 'no agent', agents: [], want: '' },
    { name: 'one agent', agents: ['Claude Code'], want: 'Claude Code' },
    { name: 'two agents', agents: ['Claude Code', 'Pi'], want: 'Claude Code and Pi' },
    {
      name: 'three agents',
      agents: ['Claude Code', 'Codex', 'Pi'],
      want: 'Claude Code, Codex and Pi',
    },
  ];
  for (const tc of cases) {
    it(tc.name, () => expect(agentNames(tc.agents)).toBe(tc.want));
  }
});

describe('keyStatus', () => {
  const cases: { name: string; has_key: boolean; key_ending: string; want: string }[] = [
    { name: 'no key', has_key: false, key_ending: '', want: 'No key yet' },
    { name: 'a key', has_key: true, key_ending: '4f2a', want: 'Key ending 4f2a' },
    { name: 'a key too short to show an ending', has_key: true, key_ending: '', want: 'Key saved' },
  ];
  for (const tc of cases) {
    it(tc.name, () => expect(keyStatus(tc)).toBe(tc.want));
  }
});

describe('withArticle', () => {
  const cases: { name: string; want: string }[] = [
    { name: 'Anthropic', want: 'an Anthropic' },
    { name: 'OpenAI API', want: 'an OpenAI API' },
    { name: 'Gemini', want: 'a Gemini' },
  ];
  for (const tc of cases) {
    it(tc.name, () => expect(withArticle(tc.name)).toBe(tc.want));
  }
});

describe('keyFor', () => {
  const anthropic: ProviderKey = {
    provider: 'anthropic',
    name: 'Anthropic',
    key_example: 'sk-ant-…',
    used_by: ['Claude Code'],
    has_key: true,
    key_ending: '4f2a',
  };
  it('finds the provider', () => expect(keyFor([anthropic], 'anthropic')).toBe(anthropic));
  it('has nothing for a provider the node does not know', () =>
    expect(keyFor([anthropic], 'gemini')).toBeUndefined());
});
