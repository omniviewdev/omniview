import { describe, expect, it } from 'vitest';
import { sourceNameOf } from './condition';

const names: Record<string, string> = { alpha: 'Alpha', gamma: 'Gamma' };
const host = { nameOfPlugin: (id: string) => names[id] ?? id } as unknown as Parameters<
  typeof sourceNameOf
>[0];
const row = (sourceName: string) =>
  ({
    source: 'checks',
    key: 'f:1',
    sourceName,
    subject: { plugin: 'alpha', connection: 'a' },
  }) as unknown as Parameters<typeof sourceNameOf>[1];

describe('who a finding row is from', () => {
  it('is the plugin of the check where that is a plugin lent the type', () => {
    expect(sourceNameOf(host, row('gamma'))).toBe('Gamma');
  });

  it('is the plugin of the connection for its own checks', () => {
    expect(sourceNameOf(host, row('alpha'))).toBe('Alpha');
  });
});
