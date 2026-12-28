import type { GraphEdge, GraphNode } from '@omniviewdev/runtime/models';
import { describe, expect, it } from 'vitest';
import { COMPLETE, neighbourhood, node } from '../../../graph/testing';
import { relationshipsOf, type Group, type KindNames } from './model';

// The model of the Relationships section over invented resources: widgets, gadgets and sprockets. It is a function of what the hub answered, so each state of the section is a case here.

const NAMES: KindNames = new Map([
  ['widgets', 'Widget'],
  ['gadgets', 'Gadget'],
  ['sprockets', 'Sprocket'],
]);

const SINCE = '1700000000000000';

/** An edge as the hub answers it: it reads from `source` to `target`, in the sense its relationship has. */
const link = (
  source: number,
  target: number,
  type: string,
  over: Partial<GraphEdge> = {},
): GraphEdge => ({
  source,
  target,
  type,
  label: '',
  from: SINCE,
  to: '',
  sense: 'forward',
  origin: 'stored',
  ...over,
});

/** The resource the section is about: always the first node. */
const alpha = node('widgets', 'alpha', 0);

const textOf = (
  cell: { readonly kind: string; readonly text?: string } | undefined,
): string | undefined => (cell?.kind === 'ref' || cell?.kind === 'text' ? cell.text : undefined);

/** A group as a person reads it: its rows by name, each indented by how far under an owner it stands. */
const rowsOf = (group: Group | undefined): string[] =>
  (group?.rows ?? []).map((row) => `${'  '.repeat(row.depth)}${row.name}`);

const groupOf = (groups: readonly Group[], label: string): Group | undefined =>
  groups.find((group) => group.label === label);

describe('the groups of the section', () => {
  it('are one for each relationship and each way it reads, in the order of the vocabulary, with how many each holds', () => {
    const nodes: GraphNode[] = [
      alpha,
      node('gadgets', 'g2', -1),
      node('gadgets', 'g1', -1),
      node('sprockets', 's1', 1),
      node('widgets', 'owner', -1),
      node('gadgets', 'peer', 1),
      node('sprockets', 'needs', 1),
    ];
    const read = relationshipsOf(
      neighbourhood(nodes, [
        link(4, 0, 'owns', { sense: 'inverse' }),
        link(1, 0, 'uses'),
        link(2, 0, 'uses'),
        link(0, 3, 'uses'),
        link(0, 5, 'same_resource', { sense: 'symmetric' }),
        link(0, 6, 'acme.depends_on'),
      ]),
      NAMES,
    );

    expect(read.groups.map((group) => [group.label, group.count])).toEqual([
      ['Owned by', 1],
      ['Used by', 2],
      ['Uses', 1],
      ['Same as', 1],
      ['Depends on', 1],
    ]);
    expect(read.groups.map((group) => group.id)).toEqual([
      JSON.stringify(['owns', 'in']),
      JSON.stringify(['uses', 'in']),
      JSON.stringify(['uses', 'out']),
      JSON.stringify(['same_resource', 'symmetric']),
      JSON.stringify(['acme.depends_on', 'out']),
    ]);
    expect(read.count).toBe(6);
  });

  it('read the relationship from the resource the section is about, whichever end the history stored it on', () => {
    // `owns` reads from the owner: an edge the history stored on the owned resource comes back with its ends swapped, and the section's resource is its target, so it is owned.
    const read = relationshipsOf(
      neighbourhood(
        [alpha, node('widgets', 'owner', -1), node('gadgets', 'child', 1)],
        [link(1, 0, 'owns', { sense: 'inverse' }), link(0, 2, 'owns', { sense: 'inverse' })],
      ),
      NAMES,
    );

    expect(rowsOf(groupOf(read.groups, 'Owned by'))).toEqual(['owner']);
    expect(rowsOf(groupOf(read.groups, 'Owns'))).toEqual(['child']);
  });

  it('say a relationship this build has no words for by its own name, and a relation of a plugin by the part after its plugin', () => {
    const read = relationshipsOf(
      neighbourhood(
        [alpha, node('gadgets', 'g', -1), node('gadgets', 'h', 1)],
        [link(1, 0, 'acme.signs_in_as'), link(0, 2, 'other.hands_off_to')],
      ),
      NAMES,
    );

    // A plugin's own relations come after the core vocabulary, by their full name: the plugin, then the relation.
    expect(read.groups.map((group) => group.label)).toEqual([
      'Signs in as (incoming)',
      'Hands off to',
    ]);
  });

  it('leave out an edge that does not touch the resource, one from it to itself, and one that names a node the answer lacks', () => {
    const read = relationshipsOf(
      neighbourhood(
        [alpha, node('gadgets', 'g', 1), node('gadgets', 'h', 1)],
        [link(1, 2, 'uses'), link(0, 0, 'uses'), link(0, 9, 'uses'), link(0, 1, 'uses')],
      ),
      NAMES,
    );

    expect(read.groups.map((group) => [group.label, rowsOf(group)])).toEqual([['Uses', ['g']]]);
    expect(read.count).toBe(1);
  });
});

describe('the words that say how a resource is related', () => {
  // A relationship is held by one end, which says it in its own words, from itself to the other end: the owned resource holds `owns` ("owned by"), the origin holds the rest ("mounts"). The edge says which end held it by its sense, and the section reads from one end.
  const detailOf = (group: Group | undefined): string | undefined => textOf(group?.rows[0]?.detail);

  it('are said when the resource the section is about holds the relationship, whichever way it reads: the words and the name of the group say it from the same end', () => {
    // alpha uses g and holds the relationship, which reads forward: "mounts", under "Uses".
    const uses = relationshipsOf(
      neighbourhood([alpha, node('gadgets', 'g', 1)], [link(0, 1, 'uses', { label: 'mounts' })]),
      NAMES,
    );
    expect(detailOf(groupOf(uses.groups, 'Uses'))).toBe('mounts');
    // alpha is owned by `owner` and holds the relationship, which reads inverse (the edge comes back from the owner to alpha): "owned by", under "Owned by".
    const owned = relationshipsOf(
      neighbourhood(
        [alpha, node('widgets', 'owner', -1)],
        [link(1, 0, 'owns', { sense: 'inverse', label: 'owned by' })],
      ),
      NAMES,
    );
    expect(detailOf(groupOf(owned.groups, 'Owned by'))).toBe('owned by');
  });

  it('are left out when the other end holds the relationship, since they would say it the other way round from the name of the group: "Owns" is not over "owned by"', () => {
    // `child` is owned by alpha and holds the relationship, which reads inverse: its "owned by" is not for alpha's "Owns".
    const owns = relationshipsOf(
      neighbourhood(
        [alpha, node('gadgets', 'child', 1)],
        [link(0, 1, 'owns', { sense: 'inverse', label: 'owned by' })],
      ),
      NAMES,
    );
    expect(detailOf(groupOf(owns.groups, 'Owns'))).toBeUndefined();
    // `user` uses alpha and holds the relationship, which reads forward: its "mounts" is not for alpha's "Used by".
    const used = relationshipsOf(
      neighbourhood(
        [alpha, node('gadgets', 'user', -1)],
        [link(1, 0, 'uses', { label: 'mounts' })],
      ),
      NAMES,
    );
    expect(detailOf(groupOf(used.groups, 'Used by'))).toBeUndefined();
  });

  it('are said for a relationship that reads both ways, which has no end that holds it', () => {
    const read = relationshipsOf(
      neighbourhood(
        [alpha, node('gadgets', 'twin', 1)],
        [link(0, 1, 'same_resource', { sense: 'symmetric', label: 'is the same thing as' })],
      ),
      NAMES,
    );

    expect(detailOf(groupOf(read.groups, 'Same as'))).toBe('is the same thing as');
  });

  it('are those of the edges that hold it from the right end, when a resource is related both ways', () => {
    // g holds one `uses` of alpha ("mounts"), and alpha holds one of g ("reads variables from"): each is said under the group that reads from its holder.
    const read = relationshipsOf(
      neighbourhood(
        [alpha, node('gadgets', 'g', 0)],
        [
          link(1, 0, 'uses', { label: 'mounts' }),
          link(0, 1, 'uses', { label: 'reads variables from' }),
        ],
      ),
      NAMES,
    );

    expect(detailOf(groupOf(read.groups, 'Used by'))).toBeUndefined();
    expect(detailOf(groupOf(read.groups, 'Uses'))).toBe('reads variables from');
  });

  it("are the owner's own, when the owner recorded the relationship too: the owned resource's words for it are left out of the row, which stands once", () => {
    // The owner recorded `owns` as well, forward, in words of its own ("owns"): both edges are one row of "Owns", and only the words of the end the group reads from are its.
    const read = relationshipsOf(
      neighbourhood(
        [alpha, node('gadgets', 'child', 1)],
        [
          link(0, 1, 'owns', { sense: 'inverse', label: 'owned by' }),
          link(0, 1, 'owns', { label: 'owns' }),
        ],
      ),
      NAMES,
    );

    expect(read.groups.map((group) => [group.label, group.count])).toEqual([['Owns', 1]]);
    expect(detailOf(groupOf(read.groups, 'Owns'))).toBe('owns');
  });
});

describe('the rows of a group', () => {
  it('stand in the order a person looks for one: by the name of the kind, then where it is, then its name, numbers as numbers', () => {
    const read = relationshipsOf(
      neighbourhood(
        [
          alpha,
          node('widgets', 'w10', 1, 'live', [['bay', 'east']]),
          node('sprockets', 's', 1),
          node('widgets', 'w2', 1, 'live', [['bay', 'east']]),
          node('widgets', 'w1', 1, 'live', [['bay', 'west']]),
          node('gadgets', 'g', 1),
        ],
        [
          link(0, 1, 'uses'),
          link(0, 2, 'uses'),
          link(0, 3, 'uses'),
          link(0, 4, 'uses'),
          link(0, 5, 'uses'),
        ],
      ),
      NAMES,
    );

    expect(rowsOf(groupOf(read.groups, 'Uses'))).toEqual(['g', 's', 'w2', 'w10', 'w1']);
  });

  it('say the kind, and where it is and how it is related, in the words the plugin gave the relationship, once each', () => {
    const read = relationshipsOf(
      neighbourhood(
        [
          alpha,
          node('gadgets', 'g', 1, 'live', [
            ['bay', 'east'],
            ['row', '3'],
          ]),
        ],
        [
          link(0, 1, 'uses', { label: 'reads variables from' }),
          link(0, 1, 'uses', { label: 'mounts' }),
          link(0, 1, 'uses', { label: 'mounts' }),
        ],
      ),
      NAMES,
    );

    const [row, ...rest] = groupOf(read.groups, 'Uses')?.rows ?? [];
    expect(rest).toEqual([]);
    expect(row?.name).toBe('g');
    expect(row?.kind).toBe('Gadget');
    expect(row?.detail).toEqual({ kind: 'text', text: 'east / 3 · mounts · reads variables from' });
    expect(groupOf(read.groups, 'Uses')?.count).toBe(1);
  });

  it('say a kind by its token when its plugin gave it no name', () => {
    const read = relationshipsOf(
      neighbourhood([alpha, node('cogs', 'c', 1)], [link(0, 1, 'uses')]),
      NAMES,
    );

    expect(read.groups[0]?.rows[0]?.kind).toBe('cogs');
  });

  it('say since when the history has recorded the relationship, the earliest of them as an age, and nothing for one read live', () => {
    const read = relationshipsOf(
      neighbourhood(
        [alpha, node('gadgets', 'recorded', 1), node('gadgets', 'live', 1)],
        [
          link(0, 1, 'uses', { from: '1700000005000000' }),
          link(0, 1, 'uses', { from: '1700000002500000' }),
          link(0, 2, 'uses', { origin: 'live', from: '', to: '' }),
        ],
      ),
      NAMES,
    );

    // The rows stand by name: "live" before "recorded".
    const [live, recorded] = groupOf(read.groups, 'Uses')?.rows ?? [];
    expect(live?.name).toBe('live');
    expect(live?.since).toBeUndefined();
    expect(recorded?.since).toEqual({ kind: 'age', at: 1_700_000_002_500 });
  });

  it("name the visual of the resource and the visual of its kind in the window's store", () => {
    const read = relationshipsOf(
      neighbourhood([alpha, node('gadgets', 'g', 1)], [link(0, 1, 'uses')]),
      NAMES,
    );

    const [row] = read.groups[0]?.rows ?? [];
    expect(row?.visual.visual).toMatch(/^res:/);
    expect(row?.visual.type).toMatch(/^type:acme\/gadgets$/);
  });
});

describe('a resource that is owned by another of the group', () => {
  const claim = node('widgets', 'claim', 0);
  const used = (nodes: readonly GraphNode[], edges: readonly GraphEdge[]) =>
    relationshipsOf(neighbourhood([claim, ...nodes], edges), NAMES);

  it('is drawn under its owner, from the sense of the owns edge, and counts with the rest', () => {
    // The owner (a sprocket) and the two gadgets it owns all use the claim: the gadgets stand under the sprocket, and a gadget that nothing of the group owns stands on its own.
    const read = used(
      [
        node('sprockets', 'ss', -1),
        node('gadgets', 'g-0', -1),
        node('gadgets', 'g-1', -1),
        node('gadgets', 'loose', -1),
      ],
      [
        link(1, 0, 'uses'),
        link(2, 0, 'uses'),
        link(3, 0, 'uses'),
        link(4, 0, 'uses'),
        link(1, 2, 'owns', { sense: 'inverse' }),
        link(1, 3, 'owns', { sense: 'inverse' }),
      ],
    );

    const group = groupOf(read.groups, 'Used by');
    expect(rowsOf(group)).toEqual(['loose', 'ss', '  g-0', '  g-1']);
    expect(group?.count).toBe(4);
    expect(read.count).toBe(4);
  });

  it('stands on its own when its owner is not one of the group, and an owns edge does not make a group of the resource it names', () => {
    const read = used(
      [node('gadgets', 'g', -1), node('sprockets', 'ss', 0)],
      [link(1, 0, 'uses'), link(2, 1, 'owns', { sense: 'inverse' })],
    );

    expect(read.groups.map((group) => [group.label, rowsOf(group)])).toEqual([['Used by', ['g']]]);
  });

  it('is drawn under the first of its owners, and as far down as the chain goes, the indent stopping at three', () => {
    const chain = Array.from({ length: 6 }, (_, index) => node('gadgets', `n${String(index)}`, -1));
    const read = used(
      [...chain, node('sprockets', 'also', -1)],
      [
        ...chain.map((_, index) => link(index + 1, 0, 'uses')),
        link(7, 0, 'uses'),
        // n0 owns n1 owns n2 ... n5, and `also` (a sprocket, which comes after the gadgets) owns n1 too.
        ...chain
          .slice(1)
          .map((_, index) => link(index + 1, index + 2, 'owns', { sense: 'inverse' })),
        link(7, 2, 'owns', { sense: 'inverse' }),
      ],
    );

    expect(groupOf(read.groups, 'Used by')?.rows.map((row) => [row.name, row.depth])).toEqual([
      ['n0', 0],
      ['n1', 1],
      ['n2', 2],
      ['n3', 3],
      ['n4', 3],
      ['n5', 3],
      ['also', 0],
    ]);
  });

  it('stands on its own when it and its owner own one another', () => {
    const read = used(
      [node('gadgets', 'a', -1), node('gadgets', 'b', -1)],
      [
        link(1, 0, 'uses'),
        link(2, 0, 'uses'),
        link(1, 2, 'owns', { sense: 'inverse' }),
        link(2, 1, 'owns', { sense: 'inverse' }),
      ],
    );

    expect(rowsOf(groupOf(read.groups, 'Used by'))).toEqual(['a', 'b']);
  });
});

describe('what stands of a resource', () => {
  const read = (target: GraphNode, coverage = {}) =>
    relationshipsOf(neighbourhood([alpha, target], [link(0, 1, 'uses')], coverage), NAMES).groups[0]
      ?.rows[0];

  it('is nothing for one that exists', () => {
    expect(read(node('gadgets', 'g', 1))?.states).toEqual([]);
  });

  it('says a resource that only a relationship names, and whether anything of that name exists now', () => {
    expect(read(node('gadgets', 'g', 1, 'live', [], true))?.states).toEqual(['only-referenced']);
    const missing = read(node('gadgets', 'g', 1, 'removed', [], true));
    expect(missing?.states).toEqual(['not-found']);
    expect(missing?.removed).toBe(true);
  });

  it('says a resource that only a live read cited is only referenced, whatever the hub marked it with, and never struck: the walk did not check that nothing of that name exists', () => {
    const cited = relationshipsOf(
      neighbourhood(
        [alpha, node('gadgets', 'g', 1, 'removed', [], true)],
        [link(0, 1, 'uses', { origin: 'live', from: '' })],
      ),
      NAMES,
    ).groups[0]?.rows[0];

    expect(cited?.states).toEqual(['only-referenced']);
    expect(cited?.removed).toBe(false);
  });

  it('says a resource that was removed, and one whose name holds another object, and strikes only the first', () => {
    const gone = read(node('gadgets', 'g', 1, 'removed'));
    expect(gone?.states).toEqual(['removed']);
    expect(gone?.removed).toBe(true);
    const replaced = read(node('gadgets', 'g', 1, 'historical'));
    expect(replaced?.states).toEqual(['replaced']);
    expect(replaced?.removed).toBe(false);
  });

  it('says a resource of a population that was not observed is as it was last known, and a resource only referenced is not', () => {
    const coverage = {
      partial: true,
      unobserved: [{ type: 'gadgets', scope: 'bay=east' }],
      unobservedTotal: 1,
    };
    expect(read(node('gadgets', 'g', 1, 'live', [['bay', 'east']]), coverage)?.states).toEqual([
      'last-known',
    ]);
    expect(read(node('gadgets', 'g', 1, 'live', [['bay', 'west']]), coverage)?.states).toEqual([]);
    expect(
      read(node('gadgets', 'g', 1, 'live', [['bay', 'east']], true), coverage)?.states,
    ).toEqual(['only-referenced']);
  });
});

describe('the resource a row opens', () => {
  const rowOf = (target: GraphNode, edge: Partial<GraphEdge> = {}) =>
    relationshipsOf(neighbourhood([alpha, target], [link(0, 1, 'uses', edge)]), NAMES).groups[0]
      ?.rows[0];

  it('is the plugin that owns it, the connection it is in and its address as a link names it: what tells it apart, and no authority, which the host issues anew at each start', () => {
    const row = rowOf(node('gadgets', 'g', 1, 'live', [['bay', 'east']]));

    expect(row?.resource).toEqual({
      plugin: 'acme',
      connection: 'north',
      reference: {
        address: {
          provider: 'acme',
          type: 'gadgets',
          scope: [{ dimension: 'bay', value: 'east' }],
          id: 'g',
        },
      },
    });
    expect(row?.resource?.reference.address).not.toHaveProperty('authority');
  });

  it('is there for a resource that exists, and one that only a relationship names and something of that name exists now', () => {
    expect(rowOf(node('gadgets', 'g', 1))?.resource).toBeDefined();
    expect(rowOf(node('gadgets', 'g', 1, 'live', [], true))?.resource).toBeDefined();
  });

  it('is there for a resource that only a live read cited, whatever the hub marked it with: the walk did not check that nothing of that name exists', () => {
    expect(
      rowOf(node('gadgets', 'g', 1, 'removed', [], true), { origin: 'live', from: '' })?.resource,
    ).toBeDefined();
  });

  it('is not there for one that is gone: one that was removed, one that nothing of its name stands for, and one whose name holds another object, which opening it would open', () => {
    expect(rowOf(node('gadgets', 'g', 1, 'removed'))?.resource).toBeUndefined();
    expect(rowOf(node('gadgets', 'g', 1, 'removed', [], true))?.resource).toBeUndefined();
    expect(rowOf(node('gadgets', 'g', 1, 'historical'))?.resource).toBeUndefined();
  });
});

describe('a resource that a link reaches and the caller may not read', () => {
  // What the hub answers for it: the plugin and the type, and nothing else. A nil `Reference` is left out of the answer (the window's type for it says there is always one), so there is no address to name it, place it or order it by: it is no row. Rows for a stub are G5b's.
  const stub = (depth: number): GraphNode => ({
    resource: {
      pluginID: 'other',
      route: { connection: '' },
      addressKey: '',
    } as unknown as GraphNode['resource'],
    depth,
    state: 'live',
    unresolved: false,
    stub: { plugin: 'other', type: 'gadgets' },
  });

  it('is no row, and the answer is read without it: the groups, their rows and the count are the resources that can be read', () => {
    const read = relationshipsOf(
      neighbourhood(
        [alpha, node('gadgets', 'g', 1), stub(1), node('gadgets', 'h', 1)],
        // The stub is reached by a `uses` of the group that the two resources that can be read stand in, and by a link that keys made, a relationship of a group that only it would make.
        [
          link(0, 1, 'uses'),
          link(0, 2, 'uses'),
          link(0, 3, 'uses'),
          link(0, 2, 'same_resource', { sense: 'symmetric', origin: 'keys' }),
        ],
      ),
      NAMES,
    );

    // No row of it, and no group that only it makes.
    expect(read.groups.map((group) => [group.label, rowsOf(group), group.count])).toEqual([
      ['Uses', ['g', 'h'], 2],
    ]);
    expect(read.count).toBe(2);
  });
});

describe('where the answer was read from', () => {
  const nodes = [alpha, node('gadgets', 'a', 1), node('gadgets', 'b', 1)];

  it('is said once for the whole section when every relationship was read live, and on no row', () => {
    const read = relationshipsOf(
      neighbourhood(nodes, [
        link(0, 1, 'uses', { origin: 'live', from: '' }),
        link(0, 2, 'uses', { origin: 'live', from: '' }),
      ]),
      NAMES,
    );

    expect(read.live).toBe(true);
    expect(read.groups[0]?.rows.map((row) => row.live)).toEqual([false, false]);
  });

  it('is said on the rows that were read live when the rest was recorded', () => {
    const read = relationshipsOf(
      neighbourhood(nodes, [link(0, 1, 'uses'), link(0, 2, 'uses', { origin: 'live', from: '' })]),
      NAMES,
    );

    expect(read.live).toBe(false);
    expect(read.groups[0]?.rows.map((row) => row.live)).toEqual([false, true]);
  });

  it('is not said of a recorded answer, nor of an answer with no relationship', () => {
    expect(
      relationshipsOf(neighbourhood(nodes, [link(0, 1, 'uses'), link(0, 2, 'uses')]), NAMES).live,
    ).toBe(false);
    expect(relationshipsOf(neighbourhood([alpha], []), NAMES).live).toBe(false);
  });
});

describe('how far to trust the answer', () => {
  const some = [alpha, node('gadgets', 'g', 1)];
  const edges = [link(0, 1, 'uses')];

  it('is a cut only when a bound of how many it holds ended the read, not the depth it was asked for', () => {
    expect(relationshipsOf(neighbourhood(some, edges, {}, ['depth']), NAMES).cut).toEqual([]);
    expect(
      relationshipsOf(neighbourhood(some, edges, {}, ['depth', 'nodes', 'fanOut']), NAMES).cut,
    ).toEqual(['nodes', 'fanOut']);
    expect(relationshipsOf(neighbourhood(some, edges), NAMES).cut).toEqual([]);
  });

  it('names the kinds that were not read and why, the ones that will not be read first, with the name their plugin gave', () => {
    const read = relationshipsOf(
      neighbourhood(some, edges, {
        partial: true,
        unread: [
          { connection: 'north', type: 'widgets', reason: 'pending' },
          { connection: 'north', type: 'sprockets', reason: 'refused' },
          { connection: 'north', type: 'cogs', reason: 'refused' },
        ],
      }),
      NAMES,
    );

    expect(read.notRead.map((item) => [item.name, item.reason])).toEqual([
      ['cogs', 'refused'],
      ['Sprocket', 'refused'],
      ['Widget', 'pending'],
    ]);
    expect(read.partial).toBe(false);
  });

  it('names the kinds whose populations were not observed once each, after the ones that were not read, and says when there are more than it names', () => {
    const read = relationshipsOf(
      neighbourhood(some, edges, {
        partial: true,
        unread: [{ connection: 'north', type: 'widgets', reason: 'pending' }],
        unobserved: [
          { type: 'widgets', scope: 'bay=east' },
          { type: 'sprockets', scope: 'bay=east' },
          { type: 'sprockets', scope: 'bay=west' },
        ],
        unobservedTotal: 5,
      }),
      NAMES,
    );

    expect(read.notRead.map((item) => [item.name, item.reason])).toEqual([
      ['Widget', 'pending'],
      ['Sprocket', 'unobserved'],
    ]);
    expect(read.notReadAtLeast).toBe(true);
    expect(
      relationshipsOf(
        neighbourhood(some, edges, {
          partial: true,
          unobserved: [{ type: 'widgets', scope: '' }],
          unobservedTotal: 1,
        }),
        NAMES,
      ).notReadAtLeast,
    ).toBe(false);
  });

  it('is exact only when no bound cut the read and nothing was left unread, unobserved, skipped or partly observed', () => {
    expect(relationshipsOf(neighbourhood(some, edges), NAMES).exact).toBe(true);
    expect(relationshipsOf(neighbourhood(some, edges, {}, ['depth']), NAMES).exact).toBe(true);
    const answers = [
      neighbourhood(some, edges, {}, ['nodes']),
      neighbourhood(some, edges, { partial: true }),
      neighbourhood(some, edges, {
        partial: true,
        unread: [{ connection: 'north', type: 'widgets', reason: 'pending' }],
      }),
      neighbourhood(some, edges, {
        partial: true,
        unobserved: [{ type: 'widgets', scope: '' }],
        unobservedTotal: 1,
      }),
      neighbourhood(some, edges, {
        skipped: [{ plugin: 'acme', connection: 'north', reason: 'notObserved' }],
      }),
    ];

    expect(answers.map((answer) => relationshipsOf(answer, NAMES).exact)).toEqual([
      false,
      false,
      false,
      false,
      false,
    ]);
    // Nothing related, and not everything read: no total either.
    expect(relationshipsOf(neighbourhood([alpha], [], { partial: true }), NAMES)).toMatchObject({
      exact: false,
      visible: true,
      count: 0,
    });
  });

  it('says it was partly observed when it names no kind for it', () => {
    expect(relationshipsOf(neighbourhood(some, edges, { partial: true }), NAMES).partial).toBe(
      true,
    );
    expect(relationshipsOf(neighbourhood(some, edges), NAMES).partial).toBe(false);
  });

  it('counts the connections it did not read, for each reason the host gave', () => {
    const read = relationshipsOf(
      neighbourhood(some, edges, {
        skipped: [
          { plugin: 'acme', connection: 'north', reason: 'notObserved' },
          { plugin: 'acme', connection: 'south', reason: 'notObserved' },
          { plugin: 'acme', connection: 'east', reason: 'notPermitted' },
        ],
      }),
      NAMES,
    );

    expect(read.skipped).toEqual([
      { reason: 'notObserved', connections: 2 },
      { reason: 'notPermitted', connections: 1 },
    ]);
  });
});

describe('the resource the section is about', () => {
  it('is said gone when it was removed, or when another object holds its name, and drawn for it though nothing is related', () => {
    expect(
      relationshipsOf(neighbourhood([node('widgets', 'alpha', 0, 'removed')]), NAMES),
    ).toMatchObject({ gone: 'removed', visible: true });
    expect(
      relationshipsOf(neighbourhood([node('widgets', 'alpha', 0, 'historical')]), NAMES),
    ).toMatchObject({ gone: 'replaced', visible: true });
    expect(relationshipsOf(neighbourhood([alpha]), NAMES)).toMatchObject({
      gone: undefined,
      visible: false,
    });
  });
});

describe('whether the section has something to say', () => {
  const alone = [alpha];
  const one = [alpha, node('gadgets', 'g', 1)];

  it('has nothing to say of an answer that is complete and has no relationship: empty because nothing is related', () => {
    expect(relationshipsOf(neighbourhood(alone, [], {}, ['depth']), NAMES).visible).toBe(false);
    expect(relationshipsOf(neighbourhood(alone), NAMES).visible).toBe(false);
  });

  it('has something to say of one with a relationship, and of an empty one that could not read everything: empty because nothing could be read', () => {
    expect(relationshipsOf(neighbourhood(one, [link(0, 1, 'uses')]), NAMES).visible).toBe(true);
    expect(
      relationshipsOf(
        neighbourhood(alone, [], {
          unread: [{ connection: 'north', type: 'gadgets', reason: 'refused' }],
          partial: true,
        }),
        NAMES,
      ).visible,
    ).toBe(true);
    expect(
      relationshipsOf(
        neighbourhood(alone, [], {
          unobserved: [{ type: 'gadgets', scope: '' }],
          unobservedTotal: 1,
          partial: true,
        }),
        NAMES,
      ).visible,
    ).toBe(true);
    expect(relationshipsOf(neighbourhood(alone, [], { partial: true }), NAMES).visible).toBe(true);
    expect(relationshipsOf(neighbourhood(alone, [], {}, ['nodes']), NAMES).visible).toBe(true);
    expect(
      relationshipsOf(
        neighbourhood(alone, [], {
          skipped: [{ plugin: 'acme', connection: 'north', reason: 'notConnected' }],
        }),
        NAMES,
      ).visible,
    ).toBe(true);
  });

  it('is built from nothing but the answer: the same answer is the same model', () => {
    const answer = neighbourhood(one, [link(0, 1, 'uses')], { ...COMPLETE });

    expect(relationshipsOf(answer, NAMES)).toEqual(relationshipsOf(answer, NAMES));
  });
});
