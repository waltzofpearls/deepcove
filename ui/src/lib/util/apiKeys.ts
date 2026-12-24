import type { ProviderKey } from '#lib/api/types.ts';

// agentNames lists the agents that can log in with a provider's key, as "Claude Code, Codex and Pi".
export function agentNames(agents: string[]): string {
  if (agents.length < 2) return agents.join('');
  return `${agents.slice(0, -1).join(', ')} and ${agents[agents.length - 1]}`;
}

// keyStatus says what a node holds for a provider.
export function keyStatus(key: Pick<ProviderKey, 'has_key' | 'key_ending'>): string {
  if (!key.has_key) return 'No key yet';
  return key.key_ending ? `Key ending ${key.key_ending}` : 'Key saved';
}

// withArticle puts "a" or "an" before a provider's name, as in "an Anthropic key".
export function withArticle(name: string): string {
  return `${/^[aeiou]/i.test(name) ? 'an' : 'a'} ${name}`;
}

// keyFor is the node's answer for the provider in a column. A node on another version may not know it.
export function keyFor(keys: ProviderKey[], provider: string): ProviderKey | undefined {
  return keys.find((key) => key.provider === provider);
}
