import { describe, expect, it } from 'vitest';
import { agentLogoName, osLabel, osLogoName } from './brandLogos';

describe('osLogoName and osLabel', () => {
  it.each([
    { os: 'macOS', logo: 'apple', label: 'macOS' },
    { os: 'darwin', logo: 'apple', label: 'macOS' },
    { os: 'linux', logo: 'linux', label: 'Linux' },
    { os: 'windows', logo: 'windows', label: 'Windows' },
    { os: 'Windows', logo: 'windows', label: 'Windows' },
    { os: 'freebsd', logo: undefined, label: 'freebsd' },
    { os: undefined, logo: undefined, label: '' },
  ])('$os', ({ os, logo, label }) => {
    expect(osLogoName(os)).toBe(logo);
    expect(osLabel(os)).toBe(label);
  });
});

describe('agentLogoName', () => {
  it.each([
    { agent: 'claude', logo: 'claude' },
    { agent: 'codex', logo: 'openai' },
    { agent: 'pi', logo: 'pi' },
    { agent: 'something-new', logo: undefined },
  ])('$agent', ({ agent, logo }) => {
    expect(agentLogoName(agent)).toBe(logo);
  });
});
