import type { GraphCoverage, GraphLinked } from '@omniviewdev/runtime/models';
import { describe, expect, it } from 'vitest';
import { holdsLink, linkedFor, wantsOf, type LinkedAnswer } from './extensionLinked';
import { linkedAnswerOf } from './extensionLinkedRows';

const covered: GraphCoverage = { partial: false, unobserved: [], unobservedTotal: 0, historyStart: '', beforeHistoryStart: false, skipped: [] };
const node = (plugin: string, connection: string, type: string, id: string, handle: string) => ({
  resource: { pluginID: plugin, route: { connection }, reference: { address: { provider: plugin, authority: 'a', type, scope: [], id } }, addressKey: `key-${id}`, handle },
  depth: 1, state: 'live', unresolved: false,
}) as unknown as GraphLinked['roots'][number]['nodes'][number];
const edge = (source: number, target: number, type: string, over: Partial<GraphLinked['roots'][number]['edges'][number]> = {}): GraphLinked['roots'][number]['edges'][number] => ({ source, target, type, label: '', from: '100', to: '', ...over });
const answered = (coverage: Partial<GraphCoverage> = {}): GraphLinked => ({
  roots: [{
    found: true, count: { n: 3, atLeast: false },
    nodes: [node('acme', 'north', 'groups', 'web', 'h1'), node('acme', 'north', 'certificates', 'tls', 'h2'), node('acme', 'south', 'groups', 'db', 'h3')],
    edges: [edge(0, 1, 'uses', { via: { kind: 'aws.arn', value: 'arn:1', rule: 'holds', strength: 'strong' } }), edge(2, 0, 'serves'), edge(0, 3, 'uses', { via: { kind: 'dns', value: '', rule: 'named', strength: 'weak' } })],
  }],
  coverage: { ...covered, ...coverage }, truncation: { truncated: false, causes: [] },
});
const labelOf = (_plugin: string, connection: string) => (connection === 'north' ? 'North' : connection);

describe('the rows of a contribution', () => {
  it('are each resource with what joined it, its handle, and no address', () => {
    const answer = linkedAnswerOf(answered(), labelOf);
    const linked = linkedFor(answer, { kinds: ['groups', 'certificates'], includeWeak: true });
    expect(linked.state).toBe('ready');
    expect(linked.state === 'ready' && linked.rows).toStrictEqual([
      { relationship: 'uses', sense: 'outgoing', via: { kind: 'aws.arn', rule: 'holds', strength: 'strong', value: 'arn:1' }, plugin: 'acme', type: 'groups', connectionLabel: 'North', name: 'web', displayName: 'web', handle: 'h1', interval: { from: '100', to: '' } },
      { relationship: 'serves', sense: 'incoming', plugin: 'acme', type: 'certificates', connectionLabel: 'North', name: 'tls', displayName: 'tls', handle: 'h2', interval: { from: '100', to: '' } },
      { relationship: 'uses', sense: 'outgoing', via: { kind: 'dns', rule: 'named', strength: 'weak' }, plugin: 'acme', type: 'groups', connectionLabel: 'south', name: 'db', displayName: 'db', handle: 'h3', interval: { from: '100', to: '' } },
    ]);
    expect(JSON.stringify(linked)).not.toMatch(/authority|addressKey|reference|route/);
  });

  it('are those the offer names: its kinds, its relationships, and weak links only when it asks', () => {
    const answer = linkedAnswerOf(answered(), labelOf);
    const names = (offer: Parameters<typeof linkedFor>[1]) => {
      const linked = linkedFor(answer, offer);
      return linked.state === 'ready' ? linked.rows.map(row => row.name) : linked.state;
    };

    expect(names({ kinds: ['groups'] })).toEqual(['web']);
    expect(names({ kinds: ['groups'], includeWeak: true })).toEqual(['web', 'db']);
    expect(names({ kinds: ['groups', 'certificates'], relationships: ['serves'] })).toEqual(['tls']);
    expect(linkedFor(undefined, { kinds: ['groups'] })).toEqual({ state: 'loading' });
  });
});

describe('when a subject is linked', () => {
  const ready = (coverage: Partial<GraphCoverage> = {}, result = answered(coverage)) => linkedAnswerOf(result, labelOf);
  const none = (indexing: GraphCoverage['indexing']) => ready({}, { ...answered(), roots: [{ found: true, count: { n: 0, atLeast: false }, nodes: [], edges: [] }], coverage: { ...covered, indexing } });

  it('holds with a link of the kind, and fails for an indexed subject that has none', () => {
    expect(holdsLink(ready(), 'acme', 'groups', false)).toBe(true);
    expect(holdsLink(ready(), 'acme', 'volumes', false)).toBe(false);
    expect(holdsLink(none([{ plugin: 'acme', connection: 'north', type: 'groups', state: 'indexed' }]), 'acme', 'groups', false)).toBe(false);
  });

  it('holds while the index the kind comes from is not listed: what is not known is not absent', () => {
    for (const state of ['cold', 'listing', 'failed'] as const) {
      expect(holdsLink(none([{ plugin: 'acme', connection: 'north', type: 'groups', state }]), 'acme', 'groups', false)).toBe(true);
    }

    expect(holdsLink(none([{ plugin: 'other', connection: 'north', type: 'groups', state: 'cold' }]), 'acme', 'groups', false)).toBe(false);
    expect(holdsLink(none([{ plugin: 'acme', connection: 'north', type: 'volumes', state: 'cold' }]), 'acme', 'groups', false)).toBe(false);
  });

  it('counts a weak link only for an offer that asks for weak links', () => {
    const weak = ready({}, { ...answered(), roots: [{ found: true, count: { n: 1, atLeast: false }, nodes: [node('acme', 'north', 'groups', 'db', 'h')], edges: [edge(0, 1, 'uses', { via: { kind: 'dns', value: '', rule: 'named', strength: 'weak' } })] }] });
    expect(holdsLink(weak, 'acme', 'groups', false)).toBe(false);
    expect(holdsLink(weak, 'acme', 'groups', true)).toBe(true);
  });

  it('says nothing before the first answer and where the window reads no links; a read that failed is not an absence', () => {
    for (const [answer, holds] of [[undefined, false], [{ state: 'loading' }, false], [{ state: 'unavailable' }, false], [{ state: 'failed' }, true]] as Array<[LinkedAnswer | undefined, boolean]>) {
      expect(holdsLink(answer, 'acme', 'groups', false)).toBe(holds);
    }
  });
});

describe('one read for each contributor', () => {
  it('asks the union of the kinds its offers and their conditions name', () => {
    expect(wantsOf([
      { contributor: 'acme', linked: { kinds: ['groups'], relationships: ['uses'] }, when: undefined },
      { contributor: 'acme', linked: { kinds: ['certificates'], relationships: ['serves'], includeWeak: true }, when: [{ linked: 'groups' }, { field: 'kind', equals: 'x' }] },
      { contributor: 'other', linked: undefined, when: [{ linked: 'volumes' }] },
      { contributor: 'plain', linked: undefined, when: [{ field: 'kind', equals: 'x' }] },
    ])).toStrictEqual([
      { contributor: 'acme', kinds: ['certificates', 'groups'], relationships: undefined, includeWeak: true },
      { contributor: 'other', kinds: ['volumes'], relationships: undefined, includeWeak: false },
    ]);
    expect(wantsOf([
      { contributor: 'acme', linked: { kinds: ['groups'], relationships: ['uses'] }, when: undefined },
      { contributor: 'acme', linked: { kinds: ['groups'], relationships: ['serves'] }, when: undefined },
    ])[0]?.relationships).toEqual(['serves', 'uses']);
  });
});
