import { formatUnit } from '@omniviewdev/kit';
import { describe, expect, it } from 'vitest';
import { typeVisualKey } from '../visuals/keys';
import type { GraphHints, GraphSelector, VisualStyle } from '../visuals/types';
import { graphHintAttributes, graphLensChoices, nodeHint } from './hints';
import { graphLenses, type GraphLens } from './lenses';
import type { ReadNeighbourhood, ReadNode } from './read';

const target = { provider: 'factory', type: 'unit' };
const key = typeVisualKey(target.provider, target.type);

function node(provider: string, id: string): ReadNode {
  const address = { provider, authority: 'main', type: target.type, id, scope: [] };
  return {
    resource: {
      pluginID: 'reader',
      addressKey: id,
      reference: { address },
      route: { connection: 'one' },
    },
    depth: 0,
    state: 'live',
    unresolved: false,
  };
}

function read(...nodes: ReadNode[]): ReadNeighbourhood {
  return {
    nodes,
    edges: [],
    coverage: { unobserved: [] },
    truncation: { truncated: false, causes: [] },
  };
}

describe('recorded selectors', () => {
  it('requires every predicate and resolves fields independently in projection order, including tier zero', () => {
    const graph: GraphHints = {
      types: [
        {
          target,
          when: [
            { field: 'tags', op: 'in', values: ['gold', 'silver'] },
            { field: 'labels', key: 'team', op: 'eq', value: 'west' },
            { field: 'slots', op: 'in', values: [0, 1] },
            { field: 'blocked', op: 'eq', value: false },
          ],
          tier: 0,
          form: 'dot',
        },
        {
          target,
          when: [{ field: 'tags', op: 'eq', value: 'gold' }],
          tier: 2,
          fold: { atLeast: 3 },
        },
        {
          target: { ...target, type: '*' },
          tier: 5,
          form: 'card',
          fold: { atLeast: 8 },
          groupBy: { fact: 'team' },
        },
      ],
    };
    const facts = { tags: ['blue', 'gold'], labels: { team: 'west' }, slots: 0, blocked: false };
    expect(nodeHint(graph, facts)).toEqual({
      tier: 0,
      form: 'dot',
      fold: { atLeast: 3 },
      groupBy: { fact: 'team' },
    });
    expect(nodeHint(graph, { ...facts, slots: '0' })).toEqual({
      tier: 2,
      form: 'card',
      fold: { atLeast: 3 },
      groupBy: { fact: 'team' },
    });
    expect(nodeHint(graph, undefined)).toEqual({
      tier: 5,
      form: 'card',
      fold: { atLeast: 8 },
      groupBy: { fact: 'team' },
    });
  });

  it('distinguishes present empty or false values from missing, inherited and unrecorded fields', () => {
    const test = (selector: GraphSelector, facts: ReadNode['attributes']) =>
      nodeHint({ types: [{ target, when: [selector], tier: 1 }] }, facts);
    const present = { field: 'value', op: 'present' } as const;
    for (const value of [false, 0, '', [], {}]) {
      expect(test(present, { value })).toEqual({ tier: 1 });
    }
    for (const value of [undefined, null, Number.NaN, ['one', 2], { nested: {} }]) {
      expect(test(present, { value })).toBeUndefined();
    }
    expect(test({ ...present, field: 'constructor' }, {})).toBeUndefined();
    expect(test({ ...present, key: 'constructor' }, { value: {} })).toBeUndefined();
    expect(test({ ...present, key: 'flag' }, { value: { flag: '' } })).toEqual({ tier: 1 });
    expect(test({ ...present, key: 'flag' }, { value: { flag: false } })).toBeUndefined();
    expect(test({ ...present, key: '0' }, { value: ['first'] })).toBeUndefined();
    expect(
      test({ field: 'value', op: 'eq', value: 'west' }, { value: { team: 'west' } }),
    ).toBeUndefined();
    expect(test({ field: 'team.name', op: 'present' }, { team: { name: 'west' } })).toBeUndefined();
  });
});

describe('chips', () => {
  it('formats milliseconds as seconds and compares the original value, not the rounded display value', () => {
    const graph: GraphHints = {
      types: [
        {
          target,
          chips: [
            { fact: 'lag', format: 'duration', attentionAbove: 1000 },
            { fact: 'size', format: 'bytes', attentionAbove: 1024 },
            { fact: 'busy', format: 'ratio' },
            { fact: 'rate', format: 'count_per_second' },
          ],
        },
      ],
    };
    expect(
      nodeHint(graph, { lag: 1001, size: 1024, busy: 0.42, rate: 0 }, formatUnit)?.chips,
    ).toEqual([
      { id: 'lag', text: '1 s', tone: 'warning' },
      { id: 'size', text: '1 KiB' },
      { id: 'busy', text: '42%' },
      { id: 'rate', text: '0/s' },
    ]);
    expect(nodeHint(graph, { lag: 250 }, formatUnit)?.chips).toEqual([
      { id: 'lag', text: '250 ms' },
    ]);
    expect(
      nodeHint(graph, { lag: '1001', size: null, busy: Infinity, rate: false }, formatUnit),
    ).toBeUndefined();
    expect(nodeHint(graph, { lag: 1001 })).toBeUndefined();
    expect(nodeHint(graph, undefined, formatUnit)).toBeUndefined();
  });

  it('does not reinterpret an invalid measurement as text through a lower-priority default', () => {
    const graph: GraphHints = {
      types: [
        { target, chips: [{ fact: 'lag', format: 'duration' }] },
        { target: { ...target, type: '*' }, chips: [{ fact: 'lag' }] },
      ],
    };
    expect(nodeHint(graph, { lag: '1250' }, formatUnit)).toBeUndefined();
  });

  it('keeps four distinct recorded chips in declaration order, with the first format of a repeated fact', () => {
    const graph: GraphHints = {
      types: [
        {
          target,
          when: [{ field: 'role', op: 'present' }],
          chips: [{ fact: 'missing' }, { fact: 'role' }, { fact: 'load', format: 'percent' }],
        },
        {
          target,
          chips: [
            { fact: 'load', format: 'ratio' },
            { fact: 'enabled' },
            { fact: 'count' },
            { fact: 'overflow' },
          ],
        },
      ],
    };
    const facts = {
      role: 'responsible team',
      load: 15,
      enabled: false,
      count: 1200,
      overflow: 'next',
    };
    expect(nodeHint(graph, facts, formatUnit)?.chips).toEqual([
      { id: 'role', text: 'responsible team' },
      { id: 'load', text: '15%' },
      { id: 'enabled', text: 'false' },
      { id: 'count', text: '1,200' },
    ]);
    expect(
      nodeHint(graph, { role: ' ', count: ['one'], enabled: {}, overflow: null }, formatUnit),
    ).toBeUndefined();
  });
});

describe('neighbourhood demand', () => {
  const centre = node('factory', 'centre');
  const neighbour = node('mill', 'neighbour');
  const lens: GraphLens = {
    ...graphLenses.ownership,
    groupBy: [{ by: 'fact', name: 'zone' }],
    boundaries: [{ by: 'fact', name: 'owner' }],
  };

  const mill = { ...target, provider: 'mill' };
  const visuals = new Map<string, VisualStyle>([
    [
      key,
      {
        id: 1,
        graph: {
          types: [
            {
              target,
              when: [{ field: 'labels', key: 'tag', op: 'present' }],
              groupBy: { fact: 'batch' },
              chips: [{ fact: 'batch' }, { fact: 'z' }, { fact: 'a' }, { fact: 'b' }],
            },
            {
              target,
              when: [{ field: 'owner', op: 'present' }],
              chips: [{ fact: 'c' }, { fact: 'd' }, { fact: 'e' }, { fact: 'f' }],
            },
          ],
        },
      },
    ],
    [
      typeVisualKey(mill.provider, mill.type),
      {
        id: 2,
        graph: {
          types: [
            {
              target: mill,
              when: [{ field: 'ready', op: 'eq', value: true }],
              groupBy: { fact: 'area' },
              chips: [{ fact: 'g' }, { fact: 'h' }, { fact: 'i' }],
            },
          ],
        },
      },
    ],
  ]);

  it('reserves the limited read for status, lens and conditions before grouping and chips, independent of traversal order', () => {
    // No lens and no choice of the person decides the frames, so the types' own grouping does.
    const expected = [
      'status',
      'statusRole',
      'labels',
      'owner',
      'ready',
      'batch',
      'area',
      'z',
      'a',
      'b',
      'c',
      'd',
      'e',
      'f',
      'g',
      'h',
    ];
    expect(graphHintAttributes(undefined, true, read(centre, neighbour), visuals)).toEqual(
      expected,
    );
    expect(
      graphHintAttributes(
        undefined,
        true,
        read(neighbour, centre, node('factory', 'other')),
        visuals,
      ),
    ).toEqual(expected);
    expect(graphHintAttributes(undefined, false, read(centre, neighbour), visuals)).toEqual([
      ...expected.slice(2),
      'i',
    ]);
    expect(graphHintAttributes(lens, true, undefined, visuals)).toEqual([
      'status',
      'statusRole',
      'zone',
      'owner',
    ]);
    expect(graphHintAttributes(lens, true, read(centre, neighbour))).toEqual([
      'status',
      'statusRole',
      'zone',
      'owner',
    ]);
  });

  it('reads the fact a type groups by only while no lens and no choice of the person replaces the types’ grouping', () => {
    const asked = (frames: Pick<GraphLens, 'groupBy' | 'boundaries'> | undefined) =>
      graphHintAttributes(frames, false, read(centre, neighbour), visuals);
    expect(asked(undefined)).toContain('area');
    // The frames of a lens, of the person, and the person's choice of none are all the frames drawn: the fact of a type would be read for nothing.
    expect(asked(lens)).toEqual([
      'zone',
      'owner',
      'labels',
      'ready',
      'batch',
      'z',
      'a',
      'b',
      'c',
      'd',
      'e',
      'f',
      'g',
      'h',
      'i',
    ]);
    expect(asked({ groupBy: [{ by: 'kind' }] })).not.toContain('area');
    expect(asked({ groupBy: [] })).not.toContain('area');
    expect(asked(graphLenses.dependencies)).not.toContain('area');
    // The boundaries are never replaced, and a chip still names its own fact.
    expect(asked({ groupBy: [], boundaries: [{ by: 'fact', name: 'owner' }] })).toEqual(
      expect.arrayContaining(['owner', 'batch']),
    );
  });

  it('requests missing predicate and chip facts for lensless flow, never through a stub or an unresolved endpoint', () => {
    const visuals = new Map<string, VisualStyle>([
      [
        key,
        {
          id: 3,
          graph: {
            types: [
              { target, when: [{ field: 'family', op: 'present' }], chips: [{ fact: 'role' }] },
            ],
          },
        },
      ],
    ]);
    expect(graphHintAttributes(undefined, true, read(centre), visuals)).toEqual([
      'status',
      'statusRole',
      'family',
      'role',
    ]);
    const stub = { ...centre, stub: { plugin: 'factory', type: 'unit' } };
    expect(
      graphHintAttributes(
        undefined,
        false,
        read(stub, { ...centre, unresolved: true }, neighbour),
        visuals,
      ),
    ).toEqual([]);
    visuals.clear();
    expect(graphHintAttributes(undefined, true, read(centre), visuals)).toEqual([
      'status',
      'statusRole',
    ]);
  });

  it('offers only the centre’s additional lenses and never substitutes a visible neighbour for a hidden centre', () => {
    const extra = { ...lens, id: 'factory.batch', label: 'Batch' };
    const visuals = new Map<string, VisualStyle>([[key, { id: 4, graph: { lenses: [extra] } }]]);
    const presets = Object.values(graphLenses);
    expect(graphLensChoices(read(centre, neighbour), visuals)).toEqual([...presets, extra]);
    expect(graphLensChoices(read(neighbour, centre), visuals)).toEqual(presets);
    expect(
      graphLensChoices(
        read({ ...centre, stub: { plugin: 'factory', type: 'unit' } }, centre),
        visuals,
      ),
    ).toEqual(presets);
    visuals.clear();
    expect(graphLensChoices(read(centre), visuals)).toEqual(presets);
  });
});
