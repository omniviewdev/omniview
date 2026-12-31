import type { GraphEdge, GraphIndexing, GraphNode, GraphVia } from '@omniviewdev/runtime/models';
import { stubNamesOf } from '@omniviewdev/runtime/api';
import { typeVisualKey } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it } from 'vitest';
import { neighbourhood, node } from '../../../graph/testing';
import { catalogKey, relationshipsOf, type Relationships } from './model';
import { link, NAMES } from './testing';

// What the Relationships section says of the links that keys make, as data: how a row matched, which rows are only probable, what the caller may not read, and what the host's index of keys says of the connections the links are made from. Invented
// resources and an invented kind of key (`acme.serial`): the section knows no plugin.

const alpha = node('widgets', 'alpha', 0);
const gadget = node('gadgets', 'g', 1);

/** A node of another plugin and another connection: the resource of the page is `acme`'s, this one is `cloud`'s. */
const abroad = (
  type: string,
  id: string,
  depth = 1,
  plugin = 'cloud',
  connection = 'c1',
): GraphNode => {
  const held = node(type, id, depth);
  const { address } = held.resource.reference;
  return {
    ...held,
    resource: {
      ...held.resource,
      pluginID: plugin,
      route: { connection },
      reference: { address: { ...address, provider: plugin } },
    },
  };
};

const via = (over: Partial<GraphVia> = {}): GraphVia => ({
  kind: 'acme.serial',
  value: 'S-1',
  rule: 'uses-acme.serial',
  strength: 'strong',
  ...over,
});
const keyed = (target: number, over: Partial<GraphEdge> = {}): GraphEdge =>
  link(0, target, 'uses', { origin: 'keys', via: via(), ...over });

describe('the rows that keys made', () => {
  it('names the key that joined a row, the rule that made the link, how sure it is and since when', () => {
    const model = relationshipsOf(
      neighbourhood([alpha, gadget], [keyed(1, { from: '1700000000000000' })]),
      NAMES,
    );

    const [group] = model.groups;
    expect(group?.type).toBe('uses');
    const [row] = group?.rows ?? [];
    expect(row?.links).toEqual([
      {
        kind: 'acme.serial',
        value: 'S-1',
        rule: 'uses-acme.serial',
        strength: 'strong',
        also: undefined,
        conflict: false,
        since: { kind: 'age', at: expect.any(Number) as number },
      },
    ]);
    expect(row?.probable).toBe(false);
    expect(row?.since).toEqual(row?.links[0]?.since);
  });

  it('has no value for a link whose value the host does not tell, no start for one joined from the live index, and the second key of a rule of a pair', () => {
    const model = relationshipsOf(
      neighbourhood(
        [alpha, gadget],
        [keyed(1, { from: '', via: via({ value: '', with: { kind: 'acme.origin', value: '' } }) })],
      ),
      NAMES,
    );

    expect(model.groups[0]?.rows[0]?.links).toEqual([
      {
        kind: 'acme.serial',
        value: undefined,
        rule: 'uses-acme.serial',
        strength: 'strong',
        also: { kind: 'acme.origin', value: undefined },
        conflict: false,
        since: undefined,
      },
    ]);
  });

  it('keeps one entry for each key that joins the same two resources, and says a conflict', () => {
    const second = via({ kind: 'acme.tag', value: 'T-1', rule: 'uses-acme.tag' });
    const model = relationshipsOf(
      neighbourhood(
        [alpha, gadget],
        [keyed(1), keyed(1, { via: second, conflict: true }), keyed(1)],
      ),
      NAMES,
    );

    const [row] = model.groups[0]?.rows ?? [];
    expect(row?.links.map((one) => [one.kind, one.conflict])).toEqual([
      ['acme.serial', false],
      ['acme.tag', true],
    ]);
    expect(model.groups[0]?.count).toBe(1);
  });

  it('is probable only when every way the resource is reached is a weak link', () => {
    const weak = via({ strength: 'weak', rule: 'uses-acme.shared' });
    const probable = (edges: readonly GraphEdge[]) =>
      relationshipsOf(neighbourhood([alpha, gadget], edges), NAMES).groups[0]?.rows[0]?.probable;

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
  it("opens under its own plugin and connection, never the page's", () => {
    const model = relationshipsOf(
      neighbourhood([alpha, abroad('balancers', 'lb-1')], [keyed(1)]),
      NAMES,
    );

    const [row] = model.groups[0]?.rows ?? [];
    expect(row?.resource).toEqual({
      plugin: 'cloud',
      connection: 'c1',
      reference: { address: { provider: 'cloud', type: 'balancers', scope: [], id: 'lb-1' } },
    });
    expect(row?.visual.type).toBe(typeVisualKey('cloud', 'balancers'));
  });

  it("is named by its own plugin's catalog when the window has it, and by its token when it has none: the page's plugin's names are not its", () => {
    const answer = neighbourhood([alpha, abroad('gadgets', 'g-far'), gadget], [keyed(1), keyed(2)]);
    const rowsOf = (model: Relationships) =>
      (model.groups[0]?.rows ?? []).map((row) => [row.name, row.kind]);

    expect(rowsOf(relationshipsOf(answer, NAMES))).toEqual([
      ['g', 'Gadget'],
      ['g-far', 'gadgets'],
    ]);
    expect(
      rowsOf(
        relationshipsOf(
          answer,
          NAMES,
          new Map([[catalogKey('cloud', 'c1'), new Map([['gadgets', 'Cloud gadget']])]]),
        ),
      ),
    ).toEqual([
      ['g-far', 'Cloud gadget'],
      ['g', 'Gadget'],
    ]);
  });

  it("names a row by the catalog of its own connection and never by another connection's of the same plugin: a connection with no catalog says the token", () => {
    const answer = neighbourhood(
      [
        alpha,
        abroad('gadgets', 'near', 1, 'cloud', 'c1'),
        abroad('gadgets', 'far', 1, 'cloud', 'c2'),
      ],
      [keyed(1), keyed(2)],
    );
    const model = relationshipsOf(
      answer,
      NAMES,
      new Map([[catalogKey('cloud', 'c1'), new Map([['gadgets', 'North gadget']])]]),
    );

    expect((model.groups[0]?.rows ?? []).map((row) => [row.name, row.kind])).toEqual([
      ['far', 'gadgets'],
      ['near', 'North gadget'],
    ]);
  });
});

describe('what the caller may not read', () => {
  /** What the hub sends for a resource the caller may not read: its plugin and kind, and a resource that holds nothing else that could be told. */
  const hidden = (plugin: string, type: string): GraphNode => ({
    ...node('gadgets', 'secret-name', 1, 'live'),
    stub: { plugin, type },
  });
  const toStub = (target: number): GraphEdge =>
    keyed(target, { sense: 'symmetric', via: via({ value: '' }) });

  it("is a stub that says its plugin's mark and its kind, and no row of a group", () => {
    const model = relationshipsOf(
      neighbourhood([alpha, hidden('cloud', 'balancers')], [toStub(1)]),
      NAMES,
    );

    expect(model.groups).toEqual([]);
    expect(model.stubs).toEqual([
      {
        key: expect.any(String) as string,
        type: typeVisualKey('cloud', 'balancers'),
        kind: 'balancers',
      },
    ]);
    expect(model.count).toBe(0);
    expect(model.visible).toBe(true);
  });

  it('is one row for each stub the hub returns, which is one for each rule and kind of key that reaches it and not one for each resource, and keeps no count of what stands behind it', () => {
    const nodes = [
      alpha,
      hidden('cloud', 'balancers'),
      hidden('cloud', 'balancers'),
      hidden('cloud', 'groups'),
      hidden('other', 'balancers'),
    ];
    const edges = [
      keyed(1, { sense: 'symmetric', via: via({ value: '', rule: 'rule-one' }) }),
      keyed(2, { sense: 'symmetric', via: via({ value: '', rule: 'rule-two' }) }),
      toStub(3),
      toStub(4),
    ];
    const model = relationshipsOf(neighbourhood(nodes, edges), NAMES);

    expect(model.stubs.map((stub) => stub.type)).toEqual([
      typeVisualKey('cloud', 'balancers'),
      typeVisualKey('cloud', 'balancers'),
      typeVisualKey('other', 'balancers'),
      typeVisualKey('cloud', 'groups'),
    ]);
    expect(stubNamesOf(nodes, edges).size).toBe(4);
    expect(model.stubs.map((stub) => stub.key).sort()).toEqual(
      [...stubNamesOf(nodes, edges).values()].sort(),
    );
    expect(JSON.stringify(model)).not.toMatch(/secret-name|S-1/u);
    expect(JSON.stringify(model.stubs.map(({ type, kind }) => ({ type, kind })))).not.toMatch(
      /alpha|acme\.serial/u,
    );
  });

  it('names a stub by what can be seen of it, and not by its place in the read: the same stub in another order is the same row', () => {
    const edges = [
      keyed(1, { sense: 'symmetric', via: via({ value: '', rule: 'rule-one' }) }),
      keyed(2, { sense: 'symmetric', via: via({ value: '', rule: 'rule-two' }) }),
    ];
    const forward = relationshipsOf(
      neighbourhood([alpha, hidden('cloud', 'balancers'), hidden('cloud', 'groups')], edges),
      NAMES,
    );
    const turned = relationshipsOf(
      neighbourhood(
        [alpha, hidden('cloud', 'groups'), hidden('cloud', 'balancers')],
        [edges[1], edges[0]].map((edge, at) => ({ ...edge, target: at + 1 })),
      ),
      NAMES,
    );

    const keyOfKind = (model: Relationships, kind: string) =>
      model.stubs.find((stub) => stub.kind === kind)?.key;
    expect(keyOfKind(forward, 'balancers')).toBeDefined();
    expect(keyOfKind(turned, 'balancers')).toBe(keyOfKind(forward, 'balancers'));
    expect(keyOfKind(turned, 'groups')).toBe(keyOfKind(forward, 'groups'));
  });

  it('is never an exact count: what stands behind a stub is not counted, so the count of what is listed is at least that', () => {
    const model = relationshipsOf(
      neighbourhood([alpha, gadget, hidden('cloud', 'balancers')], [keyed(1), toStub(2)]),
      NAMES,
    );

    expect(model.exact).toBe(false);
    expect(model.count).toBe(1);
  });

  it("is named by the page's plugin's catalog only when it is a kind of the page's plugin, and by its own plugin's catalog otherwise", () => {
    const answer = neighbourhood(
      [alpha, hidden('cloud', 'gadgets'), hidden('acme', 'gadgets')],
      [toStub(1), toStub(2)],
    );

    expect(
      relationshipsOf(answer, NAMES)
        .stubs.map((stub) => stub.kind)
        .sort(),
    ).toEqual(['Gadget', 'gadgets']);
  });

  it('is named by a catalog of a connection of its plugin that the answer holds, and by its token once none is: a catalog of a connection that left is not used', () => {
    const catalogs = new Map([[catalogKey('cloud', 'c1'), new Map([['gadgets', 'Cloud gadget']])]]);
    const stubbed = [hidden('cloud', 'gadgets')];
    const present = relationshipsOf(
      neighbourhood(
        [alpha, abroad('balancers', 'lb', 1, 'cloud', 'c1'), ...stubbed],
        [keyed(1), toStub(2)],
      ),
      NAMES,
      catalogs,
    );
    const left = relationshipsOf(neighbourhood([alpha, ...stubbed], [toStub(1)]), NAMES, catalogs);

    expect(present.stubs.map((stub) => stub.kind)).toEqual(['Cloud gadget']);
    expect(left.stubs.map((stub) => stub.kind)).toEqual(['gadgets']);
  });

  it('makes no link mark and no row of the stub, even for the links that reach a resource that can be read', () => {
    const model = relationshipsOf(
      neighbourhood([alpha, gadget, hidden('cloud', 'balancers')], [keyed(1), toStub(2)]),
      NAMES,
    );

    expect(model.groups.flatMap((group) => group.rows.map((row) => row.name))).toEqual(['g']);
    expect(model.stubs).toHaveLength(1);
  });
});

describe('how far the index of keys reaches', () => {
  it('is incomplete when the answer caps the entries it lists: the ones left out may be cold or failed', () => {
    const entries: GraphIndexing[] = [
      { plugin: 'cloud', connection: 'c1', type: 'groups', state: 'indexed' },
    ];
    const capped = relationshipsOf(
      neighbourhood([alpha, gadget], [keyed(1)], { indexing: entries, indexingTotal: 40 }),
      NAMES,
    );
    const whole = relationshipsOf(
      neighbourhood([alpha, gadget], [keyed(1)], { indexing: entries }),
      NAMES,
    );

    expect(capped.exact).toBe(false);
    expect(capped.indexing.map((mark) => mark.state)).toContain('building');
    expect(whole.exact).toBe(true);
  });

  it('draws the section for references that matched nothing, whatever else it holds: a count of them is something to say', () => {
    const dangling = [{ kind: 'acme.serial', rule: 'some-rule', count: 2 }];

    expect(relationshipsOf(neighbourhood([alpha], [], { dangling }), NAMES).visible).toBe(true);
    expect(relationshipsOf(neighbourhood([alpha], []), NAMES).visible).toBe(false);
  });
});

describe('what the index of keys says', () => {
  const indexing = (...entries: ReadonlyArray<Partial<GraphIndexing>>): GraphIndexing[] =>
    entries.map((entry) => ({
      plugin: 'cloud',
      connection: 'c1',
      type: 'groups',
      state: 'indexed',
      ...entry,
    }));
  const read = (entries: readonly GraphIndexing[], edges: readonly GraphEdge[] = []) =>
    relationshipsOf(
      neighbourhood(edges.length === 0 ? [alpha] : [alpha, gadget], edges, { indexing: entries }),
      NAMES,
    );

  it('says a connection is being indexed when no list landed or one is under way, which is not that it has no links, in one mark that names no connection', () => {
    const model = read(
      indexing(
        { state: 'cold' },
        { type: 'balancers', state: 'listing' },
        { plugin: 'other', connection: 'c2', state: 'cold' },
      ),
    );

    expect(model.indexing).toEqual([
      { key: 'building', state: 'building', stale: false, listedAt: undefined },
    ]);
    expect(model.visible).toBe(true);
    expect(model.exact).toBe(false);
    expect(model.groups).toEqual([]);
    expect(model.relistable).toEqual([]);
  });

  it('says a connection with no source of updates is as of its oldest list, and offers to list it again', () => {
    const model = read(
      indexing(
        { polled: true, listedAt: '1700000000000000' },
        { type: 'balancers', polled: true, listedAt: '1699999000000000' },
      ),
      [keyed(1)],
    );

    const [mark] = model.indexing;
    expect(mark).toMatchObject({
      state: 'as-of',
      stale: false,
      listedAt: { kind: 'age', at: 1_699_999_000_000 },
    });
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
    const model = relationshipsOf(
      neighbourhood([alpha], [], {
        indexing: indexing({ state: 'failed' }, { type: 'balancers', state: 'cold' }),
        dangling: [
          { kind: 'acme.serial', rule: 'r', count: 2 },
          { kind: 'acme.tag', rule: 's', count: 1 },
        ],
      }),
      NAMES,
    );

    expect(model.indexing[0]?.state).toBe('failed');
    expect(model.unmatched).toBe(3);
    expect(JSON.stringify(model)).not.toMatch(/acme\.serial|acme\.tag/u);
  });

  it('draws the resources of a type as of its last whole list, and says so once, where nothing keeps the type current', () => {
    const answer = (over: Partial<GraphIndexing>) =>
      relationshipsOf(
        neighbourhood([alpha, node('groups', 'g', 1)], [link(0, 1, 'owns')], {
          partial: true,
          unobserved: [{ type: 'groups', scope: '' }],
          unobservedTotal: 1,
          indexing: indexing({ polled: true, listedAt: '1700000000000000', ...over }),
        }),
        NAMES,
      );
    const listed = answer({});
    expect(listed).toMatchObject({ notRead: [], partial: false, exact: true });
    expect(listed.groups[0]?.rows[0]?.states).toEqual([]);
    expect(listed.indexing).toMatchObject([
      { state: 'as-of', resources: true, listedAt: { at: 1_700_000_000_000 } },
    ]);

    // Listed again: the last list stands, and the links are not all known.
    const again = answer({ state: 'listing' });
    expect(again.notRead).toEqual([]);
    expect(again.indexing).toMatchObject([
      { state: 'building' },
      { state: 'as-of', resources: true, listedAt: { at: 1_700_000_000_000 } },
    ]);

    // Never listed, a list that failed or was cut, and a type that has updates and is not observed were not read.
    for (const unread of [
      { state: 'cold', listedAt: undefined },
      { state: 'failed' },
      { polled: false },
    ] as const) {
      expect(answer(unread)).toMatchObject({ exact: false, notRead: [{ reason: 'unobserved' }] });
      expect(answer(unread).groups[0]?.rows[0]?.states).toEqual(['last-known']);
    }
  });
});
