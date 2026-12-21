import type { GraphEdge, GraphIndexing, GraphNode, GraphVia } from '@omniviewdev/runtime/models';
import { typeVisualKey } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';
import { neighbourhood, node } from '../../../graph/testing';
import { relationshipsOf } from './model';
import { link, NAMES } from './testing';

// What the Relationships section says of the links that keys make, as data: how a row matched, which rows are only probable, what the caller may not read, and what the host's index of keys says of the connections the links are made from. Invented
// resources and an invented kind of key (`acme.serial`): the section knows no plugin.

const alpha = node('widgets', 'alpha', 0);
const gadget = node('gadgets', 'g', 1);

/** A node of another plugin and another connection: the resource of the page is `acme`'s, this one is `cloud`'s. */
const abroad = (type: string, id: string, depth = 1, plugin = 'cloud', connection = 'c1'): GraphNode => {
  const held = node(type, id, depth);
  const { address } = held.resource.reference;
  return { ...held, resource: { ...held.resource, pluginID: plugin, route: { connection }, reference: { address: { ...address, provider: plugin } } } };
};

const via = (over: Partial<GraphVia> = {}): GraphVia => ({ kind: 'acme.serial', value: 'S-1', rule: 'uses-acme.serial', strength: 'strong', ...over });
const keyed = (target: number, over: Partial<GraphEdge> = {}): GraphEdge => link(0, target, 'uses', { origin: 'keys', via: via(), ...over });

describe('the rows that keys made', () => {
  it('names the key that joined a row, the rule that made the link, how sure it is and since when', () => {
    const model = relationshipsOf(neighbourhood([alpha, gadget], [keyed(1, { from: '1700000000000000' })]), NAMES);

    const [group] = model.groups;
    expect(group?.type).toBe('uses');
    const [row] = group?.rows ?? [];
    expect(row?.links).toEqual([{ kind: 'acme.serial', value: 'S-1', rule: 'uses-acme.serial', strength: 'strong', also: undefined, conflict: false, since: { kind: 'age', at: expect.any(Number) as number } }]);
    expect(row?.probable).toBe(false);
    expect(row?.since).toEqual(row?.links[0]?.since);
  });

  it('has no value for a link whose value the host does not tell, no start for one joined from the live index, and the second key of a rule of a pair', () => {
    const model = relationshipsOf(neighbourhood([alpha, gadget], [keyed(1, { from: '', via: via({ value: '', with: { kind: 'acme.origin', value: '' } }) })]), NAMES);

    expect(model.groups[0]?.rows[0]?.links).toEqual([{ kind: 'acme.serial', value: undefined, rule: 'uses-acme.serial', strength: 'strong', also: { kind: 'acme.origin', value: undefined }, conflict: false, since: undefined }]);
  });

  it('keeps one entry for each key that joins the same two resources, and says a conflict', () => {
    const second = via({ kind: 'acme.tag', value: 'T-1', rule: 'uses-acme.tag' });
    const model = relationshipsOf(neighbourhood([alpha, gadget], [keyed(1), keyed(1, { via: second, conflict: true }), keyed(1)]), NAMES);

    const [row] = model.groups[0]?.rows ?? [];
    expect(row?.links.map((one) => [one.kind, one.conflict])).toEqual([['acme.serial', false], ['acme.tag', true]]);
    expect(model.groups[0]?.count).toBe(1);
  });

  it('is probable only when every way the resource is reached is a weak link', () => {
    const weak = via({ strength: 'weak', rule: 'uses-acme.shared' });
    const probable = (edges: readonly GraphEdge[]) => relationshipsOf(neighbourhood([alpha, gadget], edges), NAMES).groups[0]?.rows[0]?.probable;

    expect(probable([keyed(1, { via: weak })])).toBe(true);
    expect(probable([keyed(1, { via: weak }), keyed(1)])).toBe(false);
    expect(probable([keyed(1, { via: weak }), link(0, 1, 'uses')])).toBe(false);
    expect(probable([link(0, 1, 'uses')])).toBe(false);
  });

  it('is a row of declared relationships exactly as before when no key made it', () => {
    const model = relationshipsOf(neighbourhood([alpha, gadget], [link(0, 1, 'uses')]), NAMES);

    expect(model.groups[0]?.rows[0]).toMatchObject({ links: [], probable: false });
    expect(model.stubs).toEqual([]);
    expect(model.indexing).toEqual([]);
    expect(model.relistable).toEqual([]);
    expect(model.unmatched).toBe(0);
    expect(model.exact).toBe(true);
  });
});

describe('a resource of another plugin', () => {
  it('opens under its own plugin and connection, never the page\'s', () => {
    const model = relationshipsOf(neighbourhood([alpha, abroad('balancers', 'lb-1')], [keyed(1)]), NAMES);

    const [row] = model.groups[0]?.rows ?? [];
    expect(row?.resource).toEqual({ plugin: 'cloud', connection: 'c1', reference: { address: { provider: 'cloud', type: 'balancers', scope: [], id: 'lb-1' } } });
    expect(row?.visual.type).toBe(typeVisualKey('cloud', 'balancers'));
  });

  it('is named by the page\'s plugin only for what the page\'s plugin named: another plugin\'s kind that shares a token keeps its own token', () => {
    const model = relationshipsOf(neighbourhood([alpha, abroad('gadgets', 'g-far'), gadget], [keyed(1), keyed(2)]), NAMES);

    const rows = model.groups[0]?.rows ?? [];
    expect(rows.map((row) => [row.name, row.kind])).toEqual([['g', 'Gadget'], ['g-far', 'gadgets']]);
  });
});

describe('what the caller may not read', () => {
  /** What the hub sends for a resource the caller may not read: its plugin and kind, and a resource that holds nothing else that could be told. */
  const hidden = (plugin: string, type: string): GraphNode => ({ ...node('gadgets', 'secret-name', 1, 'live'), stub: { plugin, type } });
  const toStub = (target: number): GraphEdge => keyed(target, { sense: 'symmetric', via: via({ value: '' }) });

  it('is a stub that says its plugin\'s mark and its kind, and no row of a group', () => {
    const model = relationshipsOf(neighbourhood([alpha, hidden('cloud', 'balancers')], [toStub(1)]), NAMES);

    expect(model.groups).toEqual([]);
    expect(model.stubs).toEqual([{ key: expect.any(String) as string, type: typeVisualKey('cloud', 'balancers'), kind: 'balancers' }]);
    expect(model.count).toBe(0);
    expect(model.visible).toBe(true);
  });

  it('is one stub for each resource a link reaches, once however many links reach it, and nothing of what it is', () => {
    const nodes = [alpha, hidden('cloud', 'balancers'), hidden('cloud', 'balancers'), hidden('cloud', 'groups'), hidden('other', 'balancers')];
    const model = relationshipsOf(neighbourhood(nodes, [toStub(1), toStub(1), toStub(2), toStub(3), toStub(4)]), NAMES);

    expect(model.stubs.map((stub) => stub.type)).toEqual([typeVisualKey('cloud', 'balancers'), typeVisualKey('cloud', 'balancers'), typeVisualKey('other', 'balancers'), typeVisualKey('cloud', 'groups')]);
    expect(new Set(model.stubs.map((stub) => stub.key)).size).toBe(4);
    expect(JSON.stringify(model)).not.toMatch(/alpha|secret-name|S-1|acme\.serial/u);
  });

  it('is named by the page\'s plugin only when it is a kind of the page\'s plugin', () => {
    const model = relationshipsOf(neighbourhood([alpha, hidden('cloud', 'gadgets'), hidden('acme', 'gadgets')], [toStub(1), toStub(2)]), NAMES);

    expect(model.stubs.map((stub) => stub.kind).sort()).toEqual(['Gadget', 'gadgets']);
  });

  it('makes no link mark and no row of the stub, even for the links that reach a resource that can be read', () => {
    const model = relationshipsOf(neighbourhood([alpha, gadget, hidden('cloud', 'balancers')], [keyed(1), toStub(2)]), NAMES);

    expect(model.groups.flatMap((group) => group.rows.map((row) => row.name))).toEqual(['g']);
    expect(model.stubs).toHaveLength(1);
  });
});

describe('what the index of keys says', () => {
  const indexing = (...entries: ReadonlyArray<Partial<GraphIndexing>>): GraphIndexing[] => entries.map((entry) => ({ plugin: 'cloud', connection: 'c1', type: 'groups', state: 'indexed', ...entry }));
  const read = (entries: readonly GraphIndexing[], edges: readonly GraphEdge[] = []) => relationshipsOf(neighbourhood(edges.length === 0 ? [alpha] : [alpha, gadget], edges, { indexing: entries }), NAMES);

  it('says a connection is being indexed when no list landed or one is under way, which is not that it has no links, in one mark that names no connection', () => {
    const model = read(indexing({ state: 'cold' }, { type: 'balancers', state: 'listing' }, { plugin: 'other', connection: 'c2', state: 'cold' }));

    expect(model.indexing).toEqual([{ key: 'building', state: 'building', stale: false, listedAt: undefined }]);
    expect(model.visible).toBe(true);
    expect(model.exact).toBe(false);
    expect(model.groups).toEqual([]);
    expect(model.relistable).toEqual([]);
  });

  it('says a connection with no source of updates is as of its oldest list, and offers to list it again', () => {
    const model = read(indexing({ polled: true, listedAt: '1700000000000000' }, { type: 'balancers', polled: true, listedAt: '1699999000000000' }), [keyed(1)]);

    const [mark] = model.indexing;
    expect(mark).toMatchObject({ state: 'as-of', stale: false, listedAt: { kind: 'age', at: 1_699_999_000_000 } });
    expect(model.relistable).toEqual([{ plugin: 'cloud', connection: 'c1' }]);
    expect(model.exact).toBe(true);
  });

  it('says nothing of a connection that is as of its last list while there is nothing else to say, and says a list that is too old', () => {
    const fresh = read(indexing({ polled: true, listedAt: '1700000000000000' }));
    expect(fresh.visible).toBe(false);

    const stale = read(indexing({ polled: true, stale: true, listedAt: '1700000000000000' }));
    expect(stale.visible).toBe(true);
    expect(stale.exact).toBe(false);
    expect(stale.indexing[0]?.stale).toBe(true);
  });

  it('says a list that failed before one that is under way, and counts the references that matched nothing without naming one', () => {
    const model = relationshipsOf(neighbourhood([alpha], [], { indexing: indexing({ state: 'failed' }, { type: 'balancers', state: 'cold' }), dangling: [{ kind: 'acme.serial', rule: 'r', count: 2 }, { kind: 'acme.tag', rule: 's', count: 1 }] }), NAMES);

    expect(model.indexing[0]?.state).toBe('failed');
    expect(model.unmatched).toBe(3);
    expect(JSON.stringify(model)).not.toMatch(/acme\.serial|acme\.tag/u);
  });
});
