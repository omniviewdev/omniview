import { describe, expect, it } from 'vitest';
import { boundaryChoices, boundaryRuns, type BoundaryRun } from './boundaryRuns';
import type { GraphRect } from './engine';
import { overlaps } from './geometry';
import { layoutGraph, type GraphLayout } from './layout';
import { buildModel } from './model';
import { shapeGraph } from './shape';
import type { CanvasEdge, CanvasNode, GraphBoundary, GraphFlowDirection, GraphGroup } from './types';

const node = (id: string, more: Partial<CanvasNode> = {}): CanvasNode => ({ id, kind: 'item', label: id, step: 1, state: 'present', ...more });
const edge = (from: string, to: string): CanvasEdge => ({ id: `${from}>${to}`, from, to, role: 'flow', state: 'present' });
const boundary = (id: string, memberIds: readonly string[], label = id): GraphBoundary => ({ id, label, kind: 'ownership', hue: 'purple', memberIds });

function draw(nodes: readonly CanvasNode[], direction: GraphFlowDirection, edges: readonly CanvasEdge[] = [], groups: readonly GraphGroup[] = [], aspect = direction === 'right' ? 0.2 : 25) {
  const model = buildModel(nodes, edges, undefined, false);
  return { model, layout: layoutGraph(model, 'flow', 0, undefined, { direction, groups, aspect }) };
}

const contains = (outer: GraphRect, inner: GraphRect) => outer.x0 <= inner.x0 && outer.y0 <= inner.y0 && outer.x1 >= inner.x1 && outer.y1 >= inner.y1;

function expectOnlyMembers(layout: GraphLayout, runs: readonly BoundaryRun[]) {
  for (const run of runs) {
    for (const { id, box } of layout.nodes) {
      if (run.memberIds.includes(id)) {
        expect(contains(run.box, box), `outline ${run.id} misses ${id}`).toBe(true);
      } else {
        expect(overlaps(run.box, box), `outline ${run.id} covers ${id}`).toBe(false);
      }

      const { x, y } = run.labelAt;
      expect(x > box.x0 && x < box.x1 && y > box.y0 && y < box.y1, `tag on ${id}`).toBe(false);
    }
  }
}

describe.each(['right', 'down'] as const)('boundary runs, direction %s', (direction) => {
  it('uses neighbouring footprints, not member order, without changing the layout', () => {
    const nodes = [node('a'), node('b', { form: 'stack' }), node('c'), node('d'), node('e', { form: 'summary' }), node('f'), node('g')];
    const { layout, model } = draw(nodes, direction);
    const ids = Object.freeze(['g', 'a', 'd', 'b', 'e', 'missing', 'a']);
    const choice = Object.freeze(boundary('cut', ids, 'Shared'));
    const input = Object.freeze([choice, choice]);
    const result = boundaryRuns(layout, input, { model, direction });
    expect(result.choices).toEqual([boundary('cut', ['a', 'b', 'd', 'e', 'g'], 'Shared')]);
    expect(result.runs.map(({ part, memberIds }) => [part, memberIds])).toEqual([[1, ['a', 'b']], [2, ['d', 'e']], [3, ['g']]]);
    for (const run of result.runs) {
      expect(run).toMatchObject({ id: 'cut', kind: 'ownership', hue: 'purple', parts: 3, label: 'Shared · 3 parts' });
    }

    expectOnlyMembers(layout, result.runs);
    const reversed = draw([...nodes].reverse(), direction);
    expect(boundaryRuns(reversed.layout, [boundary('cut', [...ids].reverse(), 'Shared')], { model: reversed.model })).toEqual(result);
    expect(layout).toEqual(reversed.layout);
  });

  it('keeps ranks and distinct frames with identical labels separate', () => {
    const groups: GraphGroup[] = ['one', 'two'].map((id) => ({ id, label: 'Frame', arrange: 'aligned' }));
    const nodes = [node('a', { groupId: 'one' }), node('b', { groupId: 'two' }), node('c', { groupId: 'one' }), node('d', { groupId: 'two' })];
    const { layout, model } = draw(nodes, direction, [edge('a', 'c'), edge('b', 'd')], groups);
    const { runs } = boundaryRuns(layout, [boundary('across', ['a', 'b', 'c', 'd'])], { model, direction });
    expect(runs.map((run) => run.memberIds)).toEqual([['a'], ['b'], ['c'], ['d']]);
    for (const run of runs) {
      const owner = model.byId.get(run.memberIds.at(0)!)!.groupId;
      expect(contains(layout.groups!.find((group) => group.id === owner)!.box, run.box)).toBe(true);
    }

    expectOnlyMembers(layout, runs);
  });

  it('does not span a wide gap left by two subtrees with consecutive parents', () => {
    const edges = ['a', 'b'].flatMap((id) => ['1', '2', '3'].map((suffix) => edge(id, id + suffix)));
    const { layout, model } = draw([node('a'), node('b'), ...edges.map(({ to }) => node(to))], direction, edges);
    const { runs } = boundaryRuns(layout, [boundary('parents', ['b', 'a'])], { model });
    expect(runs.map((run) => run.memberIds)).toEqual([['a'], ['b']]);
    expectOnlyMembers(layout, runs);
  });

  it('breaks a wrapped rank at physical row boundaries', () => {
    const nodes = Array.from({ length: 18 }, (_, i) => node(`leaf-${String(i)}`));
    const { layout, model } = draw(nodes, direction, [], [], direction === 'right' ? 4 : 0.25);
    const { runs } = boundaryRuns(layout, [boundary('all', nodes.map(({ id }) => id))], { model, direction });
    const main = direction === 'right' ? 'x' : 'y';
    const rows = new Set(layout.nodes.map((placed) => placed[main]));
    expect(rows.size).toBeGreaterThan(1);
    expect(runs).toHaveLength(rows.size);
    expectOnlyMembers(layout, runs);
  });
});

it('splits an otherwise adjacent pair around a box in the empty corner of its envelope', () => {
  const { layout, model } = draw([node('a'), node('b', { form: 'pill' }), node('c', { form: 'pill' })], 'right');
  const a = layout.byId.get('a')!;
  const b = layout.byId.get('b')!;
  const c = layout.byId.get('c')!;
  const width = c.box.x1 - c.box.x0;
  const beside = { ...c, x: a.box.x0 + width / 2, y: b.y, box: { ...b.box, x0: a.box.x0, x1: a.box.x0 + width } };
  const nodes = [a, b, beside];
  const shifted = { ...layout, nodes, byId: new Map(nodes.map((placed) => [placed.id, placed])) };
  const { runs } = boundaryRuns(shifted, [boundary('pair', ['a', 'b'])], { model });
  expect(runs.map((run) => run.memberIds)).toEqual([['a'], ['b']]);
  expectOnlyMembers(shifted, runs);
});

it('keeps overlapping outlines and tags distinct and limits only the requested choices', () => {
  const { layout, model } = draw([node('a'), node('b'), node('c')], 'right');
  const choices = [boundary('y', ['a', 'b']), boundary('z', ['b', 'c']), boundary('x', ['a', 'b']), boundary('w', ['a', 'b'])];
  const all = boundaryRuns(layout, choices, { model });
  expect(all.choices.map(({ id }) => id)).toEqual(['w', 'x', 'y', 'z']);
  expect(all.runs.map(({ id }) => id)).toEqual(['w', 'x', 'y']);
  expect(new Set(all.runs.map(({ box }) => box.x0)).size).toBe(3);
  expect(new Set(all.runs.map(({ labelAt }) => `${String(labelAt.x)},${String(labelAt.y)}`)).size).toBe(3);
  expect(boundaryRuns(layout, [...choices].reverse(), { model, visibleIds: new Set(['z', 'x', 'y', 'w']) })).toEqual(all);
  const selected = boundaryRuns(layout, choices, { model, visibleIds: new Set(['z', 'x']) });
  expect(selected.runs.map(({ id, memberIds }) => [id, memberIds])).toEqual([['x', ['a', 'b']], ['z', ['b', 'c']]]);
  expectOnlyMembers(layout, selected.runs);
  expect(boundaryRuns(layout, choices, { model, visibleIds: new Set() })).toEqual({ choices: all.choices, runs: [] });
});

it.each(['unknown', 'unavailable'] as const)('excludes %s members and never exposes a mixed name on a tag, choice or list row', (state) => {
  const { layout, model } = draw([node('a'), node('private-node', { state }), node('z')], 'right');
  const input = [boundary('mixed', ['private-node', 'a', 'z'], 'private-key=value'), boundary('only', ['private-node'], 'private-name')];
  const result = boundaryRuns(layout, input, { model });
  expect(result.choices).toEqual(boundaryChoices(input, model));
  expect(result.choices.map(({ label, memberIds }) => [label, memberIds])).toEqual([['Boundary', ['a', 'z']]]);
  expect(result.runs.map(({ label }) => label)).toEqual(['Boundary · 2 parts', 'Boundary · 2 parts']);
  expect(JSON.stringify(result)).not.toContain('private');
  expectOnlyMembers(layout, result.runs);
});

it('keeps safe original list membership but never draws hidden members or exposes a folded stub', () => {
  const groups = [{ id: 'closed', label: 'Closed', collapsed: true }];
  const nodes = [node('a'), node('hidden', { groupId: 'closed' }), node('stub', { groupId: 'closed', state: 'unknown' })];
  const model = buildModel(nodes, [], undefined, false);
  const shaped = shapeGraph({ nodes, groups, edges: [] });
  const { layout } = draw(shaped.nodes, 'right', shaped.edges, shaped.groups);
  const input = [boundary('mixed', ['stub', 'a'], 'private-key=value'), boundary('fold', ['hidden'], 'Folded'), boundary('open', ['a', 'hidden'], 'Public')];
  expect(boundaryChoices(input, model).map(({ label, memberIds }) => [label, memberIds])).toEqual([
    ['Folded', ['hidden']], ['Boundary', ['a']], ['Public', ['a', 'hidden']],
  ]);
  const result = boundaryRuns(layout, input, { model });
  expect(result.choices.map(({ label, memberIds }) => [label, memberIds])).toEqual([['Boundary', ['a']], ['Public', ['a']]]);
  expect(result.runs.map(({ label, memberIds }) => [label, memberIds])).toEqual([['Boundary', ['a']], ['Public', ['a']]]);
  expectOnlyMembers(layout, result.runs);
});

it('shortens only the drawn name, never the part count or the original public choice', () => {
  const { layout, model } = draw([node('a'), node('b'), node('c')], 'right');
  const name = 'A long description of the public set with matching ends';
  const result = boundaryRuns(layout, [boundary('both', ['a', 'c'], name)], { model });
  expect(result.choices.at(0)?.label).toBe(name);
  expect(result.runs.map(({ label }) => label)).toEqual([expect.stringMatching(/….* · 2 parts$/), expect.stringMatching(/….* · 2 parts$/)]);
});

it('uses neutral tags without state metadata and leaves rings without overlays', () => {
  const { layout } = draw([node('a')], 'right');
  const input = [boundary('mixed', ['a'], 'private-key=value')];
  expect(boundaryRuns(layout, input).runs.map(({ label }) => label)).toEqual(['Boundary']);
  const model = buildModel([node('a')], [], 'a');
  expect(boundaryRuns(layoutGraph(model, 'rings', 1), input, { model })).toEqual({ choices: [], runs: [] });
});
