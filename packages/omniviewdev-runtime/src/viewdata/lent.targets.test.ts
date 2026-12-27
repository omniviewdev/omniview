import { describe, expect, it } from 'vitest';
import type { HostRecord } from '../resource/v2/host';
import { lentTargets, type LentSelection } from './lent';
import type { LentRow } from './lentReader';

const record = (name: string) => ({ addressKey: `key-${name}`, record: { reference: { address: { provider: 'acme', authority: 'saved', type: 'claims', scope: [], id: name } } } }) as unknown as HostRecord;
const lending = { binding: { source: 'resources', plugin: 'kubernetes', connection: 'west', type: 'claims' }, contributor: 'karpenter', connection: 'west' } as unknown as LentSelection;

describe('a lent row', () => {
  it('is given a link that names no connection, which the host reads back, and stays the same object while the host says the same', () => {
    const rows = new Map<string, LentRow>();
    const reader = { contributor: 'karpenter', rows };
    const given = [record('one'), record('two')];
    const first = lentTargets(given, lending, reader);
    expect(first.map(row => row.target)).toEqual([{ linked: 'lent:key-one' }, { linked: 'lent:key-two' }]);
    expect(rows.get('lent:key-one')).toEqual({ plugin: 'kubernetes', connection: 'west', reference: given[0].record.reference });
    expect(JSON.stringify(first.map(row => row.target))).not.toContain('west');
    expect(lentTargets(given, lending, reader)).toBe(first);
    expect(lentTargets(given[0], lending, reader)).toBe(first[0]);
    expect(lentTargets(given, lending, { contributor: 'karpenter' })).toBe(given);
  });

  it('opens nothing once an answer of its list takes it back, and leaves the rows of another list', () => {
    const rows = new Map<string, LentRow>();
    const reader = { contributor: 'karpenter', rows };
    const pools = { ...lending, binding: { ...lending.binding, type: 'pools' } } as unknown as LentSelection;
    lentTargets([record('one'), record('two')], lending, reader);
    lentTargets([record('pool')], pools, reader);
    lentTargets([record('two')], lending, reader);
    expect([...rows.keys()].sort()).toEqual(['lent:key-pool', 'lent:key-two']);
  });
});
