import { describe, expect, it } from 'vitest';
import { frameLabels } from './frameLabels';
import { layoutGraph } from './layout';
import { buildModel } from './model';
import { shapeGraph, type ShapeInput } from './shape';
import type { CanvasEdge, CanvasNode, GraphFlowDirection, GraphLane } from './types';

const node = (id: string, more: Partial<CanvasNode> = {}): CanvasNode => ({
  id,
  kind: 'item',
  label: id,
  step: 1,
  state: 'present',
  ...more,
});
const line = (from: string, to: string, role: CanvasEdge['role'] = 'hierarchy'): CanvasEdge => ({
  id: `${from}:${to}`,
  from,
  to,
  role,
  state: 'present',
});

function draw(
  input: ShapeInput,
  lanes: readonly GraphLane[] = [],
  direction: GraphFlowDirection = 'right',
) {
  const original = buildModel(input.nodes, input.edges, input.centreId, false);
  const shaped = shapeGraph(input);
  const layout = layoutGraph(
    buildModel(shaped.nodes, shaped.edges, input.centreId, false),
    'flow',
    0,
    undefined,
    { direction, lanes, groups: shaped.groups, bundles: shaped.bundles },
  );
  return { original, shaped, layout };
}

describe('frame labels', () => {
  it('charges each original once through a stack, a dock, a controlled close and a protected member', () => {
    const leaves = ['one', 'two', 'three', 'four'].map((id) =>
      node(id, { groupId: 'child', activity: 'healthy', tier: 1 }),
    );
    const nodes = [
      node('root', { groupId: 'parent' }),
      ...leaves,
      node('note', { groupId: 'child', activity: 'progress', tier: 2 }),
      node('alert', { groupId: 'child', activity: 'error' }),
      node('one', { groupId: 'parent', activity: 'attention' }),
    ];
    const edges = [
      ...leaves.map(({ id }) => line('root', id)),
      line('one', 'note', 'reference'),
      line('root', 'alert'),
    ];
    const lanes = [
      { tier: 1, label: 'First' },
      { tier: 2, label: 'Second' },
    ];
    for (const collapsed of [false, true]) {
      const groups = [
        { id: 'child', parentId: 'parent', label: 'Inner', collapsed },
        { id: 'parent', label: 'Outer', kind: 'scope' },
      ] as const;
      const { layout, original, shaped } = draw({ nodes, edges, groups }, lanes);
      const labels = frameLabels(layout, original, groups, lanes, shaped);
      expect(labels.groups).toMatchObject([
        {
          id: 'parent',
          label: 'Outer',
          kind: 'scope',
          count: 7,
          activity: 'error',
          collapsed: false,
        },
        { id: 'child', label: 'Inner', kind: 'custom', count: 6, activity: 'error', collapsed },
      ]);
      expect(labels.byId.get('one')).toEqual({ frame: 'Outer / Inner', lane: 'First' });
      expect(labels.byId.get('note')).toEqual({ frame: 'Outer / Inner', lane: 'Second' });
      const holder = shaped.holder.get('one')!;
      expect(shaped.holder.get('note')).toBe(holder);
      expect(labels.byId.has(holder)).toBe(false);
      if (collapsed) {
        expect(labels.summaries.get(holder)).toEqual({
          label: 'Inner',
          count: 5,
          activity: 'progress',
        });
      } else {
        expect(shaped.nodes.find(({ id }) => id === holder)?.form).toBe('stack');
        expect(labels.summaries.size).toBe(0);
      }
    }
  });

  it.each(['unknown', 'unavailable'] as const)(
    'redacts %s members throughout the ancestry without dropping public verdicts',
    (state) => {
      const groups = [
        { id: 'outer', label: 'Private parent' },
        { id: 'inner', parentId: 'outer', label: 'Private value', sublabel: 'Private key' },
      ];
      const lanes = [{ tier: 1, label: 'First' }];
      const nodes = [
        node('public', { groupId: 'inner', activity: 'attention', tier: 1 }),
        node('hidden', {
          groupId: 'inner',
          label: 'Private member',
          stateLabel: 'Private detail',
          state,
          tier: 1,
          activity: 'error',
        }),
      ];
      const { layout, original, shaped } = draw({ nodes, groups, edges: [] }, lanes);
      const result = frameLabels(layout, original, groups, lanes, shaped);
      expect(
        result.groups.map(({ label, sublabel, count, activity }) => [
          label,
          sublabel,
          count,
          activity,
        ]),
      ).toEqual([
        ['Frame', undefined, 2, 'attention'],
        ['Frame', undefined, 2, 'attention'],
      ]);
      expect(result.byId.get('public')).toEqual({ frame: 'Frame / Frame', lane: 'First' });
      expect(result.byId.has('hidden')).toBe(false);
      expect(JSON.stringify([result.groups, ...result.byId.values()])).not.toContain('Private');
    },
  );

  it('keeps closed-only names out of summary cards and the original list without relying on a drawn frame', () => {
    const groups = [{ id: 'closed', label: 'Private name', collapsed: true }];
    const nodes = [
      node('a', { groupId: 'closed', activity: 'healthy' }),
      node('b', { groupId: 'closed', state: 'unknown', activity: 'progress' }),
    ];
    const { original, layout, shaped } = draw({ nodes, groups, edges: [] });
    const result = frameLabels(layout, original, groups, [], shaped);
    expect(result.groups).toEqual([]);
    expect(result.summaries.get(shaped.holder.get('a')!)).toEqual({
      label: 'Frame',
      count: 2,
      activity: 'healthy',
    });
    expect(frameLabels(undefined, original, groups).byId.get('a')?.frame).toBe('Frame');
  });

  it('keeps original breadcrumbs behind two drawn levels, including labels folded by shaping', () => {
    const groups = [
      { id: 'c', label: 'Leaf', parentId: 'b' },
      { id: 'b', label: 'Mid', parentId: 'a' },
      { id: 'a', label: 'Top' },
    ];
    const { original, layout, shaped } = draw({
      nodes: [node('member', { groupId: 'c', activity: 'healthy' })],
      groups,
      edges: [],
    });
    const result = frameLabels(layout, original, groups, [], shaped);
    expect(result.groups.map(({ id, count, activity }) => [id, count, activity])).toEqual([
      ['a', 1, 'healthy'],
      ['b', 1, 'healthy'],
    ]);
    expect(result.groups.at(1)?.label).toBe('Mid / Leaf');
    expect(result.byId.get('member')?.frame).toBe('Top / Mid / Leaf');
  });

  it('omits only unnamed singletons and resets a retained frame when its last member leaves', () => {
    const groups = [
      { id: 'a', label: '  ' },
      { id: 'b', label: 'Named' },
      { id: 'c', label: '' },
    ];
    const nodes = [
      node('one', { groupId: 'a' }),
      node('two', { groupId: 'b', activity: 'progress' }),
      node('three', { groupId: 'c' }),
      node('four', { groupId: 'c' }),
    ];
    const { layout, original } = draw({ nodes, groups, edges: [] });
    expect(
      frameLabels(layout, original, groups).groups.map(({ label, count }) => [label, count]),
    ).toEqual([
      ['Named', 1],
      ['Frame', 2],
    ]);
    const empty = buildModel([], [], undefined, false);
    expect(frameLabels(layout, empty, groups).groups.find(({ id }) => id === 'b')).toMatchObject({
      count: 0,
      activity: undefined,
    });
  });

  it('uses the latest verdict, independent of comparison signs, order and the observation used to place the frame', () => {
    const groups = [{ id: 'g', label: 'Team' }];
    const nodes = [
      node('a', { groupId: 'g', mark: 'removed' }),
      node('b', { groupId: 'g', mark: 'added' }),
    ];
    const { layout } = draw({ nodes, groups, edges: [] });
    const activities = [undefined, 'healthy', 'progress', 'attention', 'error'] as const;
    for (const [index, activity] of activities.entries()) {
      for (const worstId of ['a', 'b']) {
        const current = nodes.map((member) => ({
          ...member,
          activity: member.id === worstId ? activity : activities.at(Math.max(0, index - 1)),
        }));
        const model = buildModel(current, [], undefined, false);
        expect(frameLabels(layout, model, groups).groups.at(0)?.activity).toBe(activity);
      }
    }
  });
});
