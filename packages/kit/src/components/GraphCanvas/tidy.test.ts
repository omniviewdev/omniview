import { describe, expect, it } from 'vitest';
import type { GraphRect } from './engine';
import { flowBox, overlaps } from './geometry';
import { layoutGraph, tidyGraph, type FlowOptions, type GraphLayout } from './layout';
import { buildModel, type GraphModel } from './model';
import type { CanvasEdge, CanvasNode } from './types';

const node = (id: string, more: Partial<CanvasNode> = {}): CanvasNode => ({
  id,
  label: id,
  kind: 'item',
  state: 'present',
  step: 1,
  ...more,
});
const link = (from: string, to: string): CanvasEdge => ({
  id: `${from}>${to}`,
  from,
  to,
  role: 'hierarchy',
  state: 'present',
});
const graph = (nodes: readonly CanvasNode[], edges: readonly CanvasEdge[]) =>
  buildModel(nodes, edges, undefined, false);
const contains = (outer: GraphRect, box: GraphRect) =>
  outer.x0 <= box.x0 && outer.y0 <= box.y0 && box.x1 <= outer.x1 && box.y1 <= outer.y1;

function expectComplete(model: GraphModel, layout: GraphLayout): void {
  expect(layout.steady!.holes).toEqual([]);
  expect(layout.steady!.waiting.size).toBe(0);
  expect(layout.steady!.score).toBe(0);
  expect(layout.nodes.map(({ id }) => id).sort()).toEqual([...model.byId.keys()]);
  expect([...layout.flow!.rank.keys()].sort()).toEqual([...model.byId.keys()]);
  expect(layout.edges.map(({ id }) => id)).toEqual(model.edges.map(({ id }) => id));
  for (const [index, placed] of layout.nodes.entries()) {
    const box = flowBox(model.byId.get(placed.id)!);
    expect(placed.box).toEqual({
      x0: placed.x + box.x0,
      x1: placed.x + box.x1,
      y0: placed.y + box.y0,
      y1: placed.y + box.y1,
    });
    for (let i = index + 1; i < layout.nodes.length; i += 1) {
      const other = layout.nodes.at(i)!;
      expect(overlaps(placed.box, other.box), `${placed.id} and ${other.id}`).toBe(false);
    }
  }
}

describe.each(['right', 'down'] as const)('Tidy flowing %s', (direction) => {
  const main = direction === 'down' ? 'y' : 'x';
  const cross = direction === 'down' ? 'x' : 'y';
  const options: FlowOptions = {
    direction,
    groups: [],
    spareSlots: 0,
    aspect: direction === 'down' ? 30 : 0.05,
  };

  it('closes just the vacancy, keeping the live ranks and a disconnected descendant in place', () => {
    const children = ['z', 'retired', 'a', 'b'].map((id, tier) => node(id, { tier: tier + 1 }));
    const nodes = [node('parent'), ...children, node('end')];
    const edges = children.map(({ id }) => link('parent', id));
    const before = layoutGraph(
      graph(nodes, [...edges, link('b', 'end')]),
      'flow',
      0,
      undefined,
      options,
    );
    const next = graph(
      nodes.filter(({ id }) => id !== 'retired'),
      edges,
    );
    const live = layoutGraph(next, 'flow', 0, before, options);
    const tidy = tidyGraph(next, live, options);
    expectComplete(next, tidy);
    expect(tidy.flow!.rank).toEqual(live.flow!.rank);
    expect(tidy.flow!.rank.get('end')).toBe(2);
    expect(tidy.flow!.parent).toEqual(live.flow!.parent);
    expect(tidy.nodes.map(({ id }) => id)).toEqual(live.nodes.map(({ id }) => id));
    expect(tidy.byId.get('a')![cross]).toBe(before.byId.get('retired')![cross]);
    expect(tidy.byId.get('b')![cross]).toBe(before.byId.get('a')![cross]);
    for (const id of ['parent', 'z', 'end']) {
      expect(tidy.byId.get(id)!.box).toEqual(before.byId.get(id)!.box);
    }

    expect(live.byId.get('a')!.box).toEqual(before.byId.get('a')!.box);
    expect(tidyGraph(next, tidy, options).nodes).toEqual(tidy.nodes);
    expect(layoutGraph(next, 'flow', 0, tidy, options).nodes).toEqual(tidy.nodes);
  });

  it('keeps wrapped siblings in their physical rows and preserves the other rows', () => {
    const wrapped: FlowOptions = { ...options, aspect: direction === 'down' ? 0.4 : 3 };
    const leaves = Array.from({ length: 36 }, (_, i) => node(`item-${i}`));
    const nodes = [node('parent'), ...leaves];
    const edges = leaves.map(({ id }) => link('parent', id));
    const before = layoutGraph(graph(nodes, edges), 'flow', 0, undefined, wrapped);
    const firstRow = before.byId.get(leaves.at(0)!.id)![main];
    const row = before.nodes.filter((item) => item[main] === firstRow);
    expect(row.length).toBeGreaterThan(2);
    expect(row.length).toBeLessThan(leaves.length);
    const retire = row.at(1)!;
    const next = graph(
      nodes.filter(({ id }) => id !== retire.id),
      edges,
    );
    const live = layoutGraph(next, 'flow', 0, before, wrapped);
    const tidy = tidyGraph(next, live, wrapped);
    expectComplete(next, tidy);
    expect(tidy.byId.get(row.at(2)!.id)!.box).toEqual(retire.box);
    for (const item of live.nodes) {
      const placed = tidy.byId.get(item.id)!;
      expect(placed[main]).toBe(item[main]);
      if (item[main] !== firstRow) {
        expect(placed[cross]).toBe(item[cross]);
      }
    }
  });

  it('closes an empty physical row without merging the following row into another rank', () => {
    const wrapped: FlowOptions = { ...options, aspect: direction === 'down' ? 0.4 : 3 };
    const leaves = Array.from({ length: 36 }, (_, i) => node(`item-${i}`));
    const nodes = [node('parent'), ...leaves];
    const edges = leaves.map(({ id }) => link('parent', id));
    const before = layoutGraph(graph(nodes, edges), 'flow', 0, undefined, wrapped);
    const rows = [...new Set(leaves.map(({ id }) => before.byId.get(id)![main]))].sort(
      (a, b) => a - b,
    );
    expect(rows.length).toBeGreaterThan(2);
    const next = graph(
      nodes.filter(({ id }) => before.byId.get(id)![main] !== rows.at(1)),
      edges,
    );
    const live = layoutGraph(next, 'flow', 0, before, wrapped);
    const tidy = tidyGraph(next, live, wrapped);
    expectComplete(next, tidy);
    for (const item of live.nodes) {
      const placed = tidy.byId.get(item.id)!;
      expect(placed[cross]).toBe(item[cross]);
      if (item[main] === rows.at(2)) {
        expect(placed[main]).toBe(rows.at(1));
        expect(tidy.flow!.rank.get(item.id)).toBe(before.flow!.rank.get(item.id));
      }
    }
  });

  it('opens a blocked, nested frame for waiting siblings without bringing a withdrawn one back', () => {
    const framed: FlowOptions = {
      ...options,
      groups: [
        { id: 'left', label: 'Left', arrange: 'aligned' },
        { id: 'middle', label: 'Middle', arrange: 'aligned' },
        { id: 'inside', label: 'Inside', parentId: 'middle' },
        { id: 'new', label: 'New', parentId: 'inside' },
        { id: 'right', label: 'Right', arrange: 'aligned' },
      ],
    };
    const nodes: CanvasNode[] = [];
    const edges: CanvasEdge[] = [];
    for (const groupId of ['left', 'inside', 'right']) {
      const parent = `${groupId}-parent`;
      nodes.push(node(parent, { groupId }));
      for (const name of ['a', 'b']) {
        const id = `${groupId}-${name}`;
        nodes.push(node(id, { groupId }));
        edges.push(link(parent, id));
      }
    }

    const before = layoutGraph(graph(nodes, edges), 'flow', 0, undefined, framed);
    const forms = ['stack', 'dot', 'card', 'pill', 'summary', 'card', 'stack', 'card'] as const;
    for (const [i, form] of forms.entries()) {
      const id = `added-${i}`;
      nodes.push(node(id, { groupId: 'inside', form, label: `New member ${i}` }));
      edges.push(link('inside-parent', id));
    }

    nodes.push(node('new-child', { groupId: 'new', form: 'stack' }));
    edges.push(link('inside-parent', 'new-child'));
    const live = layoutGraph(graph(nodes, edges), 'flow', 0, before, framed);
    const waiting = live.steady!.waiting.get('inside-parent')!;
    expect(waiting.length).toBeGreaterThan(1);
    const next = graph(
      nodes.filter(({ id }) => id !== waiting.at(0)),
      edges,
    );
    const tidy = tidyGraph(next, live, framed);
    expectComplete(next, tidy);
    expect(tidy.nodes.filter(({ id }) => live.byId.has(id)).map(({ id }) => id)).toEqual(
      live.nodes.map(({ id }) => id),
    );
    for (const id of waiting.slice(1)) {
      expect(tidy.groupPaths!.get(id)).toEqual(
        id === 'new-child' ? ['Middle', 'Inside', 'New'] : ['Middle', 'Inside'],
      );
      expect(tidy.flow!.rank.get(id)).toBe(before.flow!.rank.get('inside-a'));
    }

    const frames = new Map(tidy.groups!.map((group) => [group.id, group.box]));
    expect(contains(frames.get('middle')!, frames.get('inside')!)).toBe(true);
    expect(contains(frames.get('inside')!, frames.get('new')!)).toBe(true);
    expect(overlaps(frames.get('left')!, frames.get('middle')!)).toBe(false);
    expect(overlaps(frames.get('middle')!, frames.get('right')!)).toBe(false);
    for (const { id, box } of tidy.nodes) {
      const group = next.byId.get(id)!.groupId!;
      expect(contains(frames.get(group)!, box), id).toBe(true);
      expect(overlaps(frames.get('middle')!, box)).toBe(group === 'inside' || group === 'new');
      expect(overlaps(frames.get('new')!, box)).toBe(group === 'new');
    }

    const seeded = layoutGraph(next, 'flow', 0, tidy, framed);
    expect(seeded.nodes).toEqual(tidy.nodes);
    expect(seeded.byId.has(waiting.at(0)!)).toBe(false);
  });
});
