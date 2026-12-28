import { describe, expect, it } from 'vitest';
import { graphRows } from './rows';
import { shapeGraph } from './shape';
import type { CanvasNode, GraphGroup } from './types';

const member = (id: string, groupId: string): CanvasNode => ({
  id,
  groupId,
  label: id,
  kind: 'host',
  state: 'present',
  step: 1,
});

describe('flow frame depth', () => {
  it('folds only occupied paths into the second frame, not into the original list', () => {
    const groups: GraphGroup[] = [
      { id: 'inner', label: 'Inner', parentId: 'root', arrange: 'packed' },
      { id: 'root', label: 'Root' },
      { id: 'empty', label: 'Unused', parentId: 'inner' },
      { id: 'west', label: 'West', parentId: 'inner' },
      { id: 'east', label: 'East', parentId: 'inner' },
    ];
    const nodes = [
      member('a', 'west'),
      member('b', 'east'),
      member('c', 'east'),
      member('d', 'root'),
    ];
    const input = { nodes, groups, edges: [] };
    const shaped = shapeGraph(input);
    expect(shaped.groups).toEqual([
      { id: 'inner', label: 'Inner / East +1', parentId: 'root', arrange: 'packed' },
      { id: 'root', label: 'Root' },
    ]);
    expect(shaped.nodes.map(({ id, groupId }) => [id, groupId])).toEqual([
      ['a', 'inner'],
      ['b', 'inner'],
      ['c', 'inner'],
      ['d', 'root'],
    ]);
    expect(
      shapeGraph({ ...input, nodes: [...nodes].reverse(), groups: [...groups].reverse() }),
    ).toEqual(shaped);
    const rows = graphRows({ ...input, layout: 'flow', kinds: {} });
    expect(rows.find(({ node }) => node.id === 'a')?.group).toBe('Root / Inner / West');
    expect(rows.find(({ node }) => node.id === 'b')?.group).toBe('Root / Inner / East');
  });

  it('cuts long drawn labels in the middle without cutting the original names in the list', () => {
    const label = `${'leaf-'.repeat(80)}distinct-end`;
    const groups = [
      { id: 'root', label: 'Root' },
      { id: 'inner', label: 'Inner', parentId: 'root' },
      { id: 'leaf', label, parentId: 'inner' },
    ];
    const input = { groups, nodes: [member('one', 'leaf')], edges: [] };
    const inner = shapeGraph(input).groups.find((group) => group.id === 'inner')!;
    expect(inner.label).toMatch(/^Inner \/ leaf-.*….*distinct-end$/);
    expect(inner.label.length).toBeLessThanOrEqual(96);
    expect(graphRows({ ...input, layout: 'flow', kinds: {} }).at(0)?.group).toBe(
      `Root / Inner / ${label}`,
    );
  });

  it('breaks a cycle at the same link in both views and keeps a self-parent as a root', () => {
    const groups = [
      { id: 'b', label: 'B', parentId: 'c' },
      { id: 'c', label: 'C', parentId: 'a' },
      { id: 'a', label: 'A', parentId: 'b' },
      { id: 'self', label: 'Self', parentId: 'self' },
    ];
    const input = { groups, nodes: [member('first', 'a'), member('second', 'self')], edges: [] };
    const shaped = shapeGraph(input);
    expect(shaped.groups).toEqual([
      { id: 'b', label: 'B / A', parentId: 'c' },
      { id: 'c', label: 'C', parentId: undefined },
      { id: 'self', label: 'Self', parentId: undefined },
    ]);
    expect(shaped.nodes.map(({ groupId }) => groupId)).toEqual(['b', 'self']);
    const rows = graphRows({ ...input, layout: 'flow', kinds: {} });
    expect(rows.map(({ group }) => group).sort()).toEqual(['C / B / A', 'Self']);
  });

  it('keeps deep summary identity and the full original breadcrumb when a nested frame closes', () => {
    const groups = [
      { id: 'root', label: 'Root' },
      { id: 'inner', label: 'Inner', parentId: 'root' },
      { id: 'middle', label: 'Middle', parentId: 'inner' },
      { id: 'closed', label: 'Closed', parentId: 'middle', collapsed: true },
      { id: 'end', label: 'End', parentId: 'closed' },
    ];
    const input = { groups, nodes: [member('one', 'end'), member('two', 'end')], edges: [] };
    const shaped = shapeGraph(input);
    expect(shaped.nodes).toMatchObject([{ groupId: 'inner', form: 'summary', label: 'Closed' }]);
    expect(shaped.groupForSummary.get(shaped.nodes.at(0)!.id)).toBe('closed');
    const rows = graphRows({ ...input, layout: 'flow', kinds: {} });
    expect(rows.map(({ node }) => node.id)).toEqual(['one', 'two']);
    for (const row of rows) {
      expect(row.group).toBe('Root / Inner / Middle / Closed / End');
      expect(row.reduction).toContain('Collapsed group: Root / Inner / Middle / Closed');
    }
  });

  it('keeps the root and the distinct leaf of a 20,000-frame chain without unbounded labels or breadcrumbs', () => {
    const depth = 20_000;
    const groups = Array.from({ length: depth }, (_, i) => ({
      id: String(depth - i),
      label: `Level ${i}`,
      parentId: i === 0 ? undefined : String(depth - i + 1),
    }));
    const input = { groups, nodes: [member('one', '1'), member('two', '2')], edges: [] };
    const shaped = shapeGraph(input);
    expect(shaped.groups.map(({ id }) => id)).toEqual(['19999', '20000']);
    expect(shaped.nodes.map(({ groupId }) => groupId)).toEqual(['19999', '19999']);
    const inner = shaped.groups.at(0)!;
    expect(inner.label).toMatch(/^Level 1 \/ .*Level 19999$/);
    expect(inner.label.length).toBeLessThanOrEqual(96);
    const rows = graphRows({ ...input, layout: 'flow', kinds: {} });
    expect(rows.map(({ node }) => node.groupId).sort()).toEqual(['1', '2']);
    for (const { node, group } of rows) {
      expect(group).toMatch(/^Level 0 \/ Level 1 \/ /);
      expect(group?.endsWith(node.id === 'one' ? 'Level 19999' : 'Level 19998')).toBe(true);
      expect(group!.length).toBeLessThan(256);
    }
  });
});
