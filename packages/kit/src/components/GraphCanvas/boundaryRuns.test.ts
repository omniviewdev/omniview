import { describe, expect, it } from 'vitest';
import { boundaryChoices, boundaryRuns, type BoundaryRun } from './boundaryRuns';
import type { GraphRect } from './engine';
import { LABEL_ROW } from './flowFrames';
import { overlaps } from './geometry';
import { laneBands } from './laneBands';
import { layoutGraph, type GraphLayout } from './layout';
import { buildModel } from './model';
import { shapeGraph } from './shape';
import type {
  CanvasEdge,
  CanvasNode,
  GraphBoundary,
  GraphFlowDirection,
  GraphGroup,
} from './types';

const node = (id: string, more: Partial<CanvasNode> = {}): CanvasNode => ({
  id,
  kind: 'item',
  label: id,
  step: 1,
  state: 'present',
  ...more,
});
const edge = (from: string, to: string): CanvasEdge => ({
  id: `${from}>${to}`,
  from,
  to,
  role: 'flow',
  state: 'present',
});
const boundary = (id: string, memberIds: readonly string[], label = id): GraphBoundary => ({
  id,
  label,
  kind: 'ownership',
  hue: 'purple',
  memberIds,
});

function draw(
  nodes: readonly CanvasNode[],
  direction: GraphFlowDirection,
  edges: readonly CanvasEdge[] = [],
  groups: readonly GraphGroup[] = [],
  aspect = direction === 'right' ? 0.2 : 25,
) {
  const model = buildModel(nodes, edges, undefined, false);
  return { model, layout: layoutGraph(model, 'flow', 0, undefined, { direction, groups, aspect }) };
}

const contains = (outer: GraphRect, inner: GraphRect) =>
  outer.x0 <= inner.x0 && outer.y0 <= inner.y0 && outer.x1 >= inner.x1 && outer.y1 >= inner.y1;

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
      expect(overlaps(run.tag, box), `tag room over ${id}`).toBe(false);
      expect(
        (run.tag.x0 + run.tag.x1) / 2 === x && run.tag.y1 - 4 === y,
        `text off the middle of the tag of ${run.id}`,
      ).toBe(true);
    }
  }
}

describe.each(['right', 'down'] as const)('boundary runs, direction %s', (direction) => {
  it('uses neighbouring footprints, not member order, without changing the layout', () => {
    const nodes = [
      node('a'),
      node('b', { form: 'stack' }),
      node('c'),
      node('d'),
      node('e', { form: 'summary' }),
      node('f'),
      node('g'),
    ];
    const { layout, model } = draw(nodes, direction);
    const ids = Object.freeze(['g', 'a', 'd', 'b', 'e', 'missing', 'a']);
    const choice = Object.freeze(boundary('cut', ids, 'Shared'));
    const input = Object.freeze([choice, choice]);
    const result = boundaryRuns(layout, input, { model, direction });
    expect(result.choices).toEqual([boundary('cut', ['a', 'b', 'd', 'e', 'g'], 'Shared')]);
    expect(result.runs.map(({ part, memberIds }) => [part, memberIds])).toEqual([
      [1, ['a', 'b']],
      [2, ['d', 'e']],
      [3, ['g']],
    ]);
    for (const run of result.runs) {
      expect(run).toMatchObject({
        id: 'cut',
        kind: 'ownership',
        hue: 'purple',
        parts: 3,
        label: 'Shared · 3 parts',
      });
    }

    expectOnlyMembers(layout, result.runs);
    const reversed = draw([...nodes].reverse(), direction);
    expect(
      boundaryRuns(reversed.layout, [boundary('cut', [...ids].reverse(), 'Shared')], {
        model: reversed.model,
      }),
    ).toEqual(result);
    expect(layout).toEqual(reversed.layout);
  });

  it('keeps ranks and distinct frames with identical labels separate', () => {
    const groups: GraphGroup[] = ['one', 'two'].map((id) => ({
      id,
      label: 'Frame',
      arrange: 'aligned',
    }));
    const nodes = [
      node('a', { groupId: 'one' }),
      node('b', { groupId: 'two' }),
      node('c', { groupId: 'one' }),
      node('d', { groupId: 'two' }),
    ];
    const { layout, model } = draw(nodes, direction, [edge('a', 'c'), edge('b', 'd')], groups);
    const { runs } = boundaryRuns(layout, [boundary('across', ['a', 'b', 'c', 'd'])], {
      model,
      direction,
    });
    expect(runs.map((run) => run.memberIds)).toEqual([['a'], ['b'], ['c'], ['d']]);
    for (const run of runs) {
      const owner = model.byId.get(run.memberIds.at(0)!)!.groupId;
      expect(contains(layout.groups!.find((group) => group.id === owner)!.box, run.box)).toBe(true);
    }

    expectOnlyMembers(layout, runs);
  });

  it('does not span a wide gap left by two subtrees with consecutive parents', () => {
    const edges = ['a', 'b'].flatMap((id) =>
      ['1', '2', '3'].map((suffix) => edge(id, id + suffix)),
    );
    const { layout, model } = draw(
      [node('a'), node('b'), ...edges.map(({ to }) => node(to))],
      direction,
      edges,
    );
    const { runs } = boundaryRuns(layout, [boundary('parents', ['b', 'a'])], { model });
    expect(runs.map((run) => run.memberIds)).toEqual([['a'], ['b']]);
    expectOnlyMembers(layout, runs);
  });

  it('breaks a wrapped rank at physical row boundaries', () => {
    const nodes = Array.from({ length: 18 }, (_, i) => node(`leaf-${String(i)}`));
    const { layout, model } = draw(nodes, direction, [], [], direction === 'right' ? 4 : 0.25);
    const { runs } = boundaryRuns(
      layout,
      [
        boundary(
          'all',
          nodes.map(({ id }) => id),
        ),
      ],
      { model, direction },
    );
    const main = direction === 'right' ? 'x' : 'y';
    const rows = new Set(layout.nodes.map((placed) => placed[main]));
    expect(rows.size).toBeGreaterThan(1);
    expect(runs).toHaveLength(rows.size);
    expectOnlyMembers(layout, runs);
  });
});

it('splits an otherwise adjacent pair around a box in the empty corner of its envelope', () => {
  const { layout, model } = draw(
    [node('a'), node('b', { form: 'pill' }), node('c', { form: 'pill' })],
    'right',
  );
  const a = layout.byId.get('a')!;
  const b = layout.byId.get('b')!;
  const c = layout.byId.get('c')!;
  const width = c.box.x1 - c.box.x0;
  const beside = {
    ...c,
    x: a.box.x0 + width / 2,
    y: b.y,
    box: { ...b.box, x0: a.box.x0, x1: a.box.x0 + width },
  };
  const nodes = [a, b, beside];
  const shifted = { ...layout, nodes, byId: new Map(nodes.map((placed) => [placed.id, placed])) };
  const { runs } = boundaryRuns(shifted, [boundary('pair', ['a', 'b'])], { model });
  expect(runs.map((run) => run.memberIds)).toEqual([['a'], ['b']]);
  expectOnlyMembers(shifted, runs);
});

it('keeps overlapping outlines and tags distinct and limits only the requested choices', () => {
  const { layout, model } = draw([node('a'), node('b'), node('c')], 'right');
  const choices = [
    boundary('y', ['a', 'b']),
    boundary('z', ['b', 'c']),
    boundary('x', ['a', 'b']),
    boundary('w', ['a', 'b']),
  ];
  const all = boundaryRuns(layout, choices, { model });
  expect(all.choices.map(({ id }) => id)).toEqual(['w', 'x', 'y', 'z']);
  expect(all.runs.map(({ id }) => id)).toEqual(['w', 'x', 'y']);
  expect(new Set(all.runs.map(({ box }) => box.x0)).size).toBe(3);
  expect(
    new Set(all.runs.map(({ labelAt }) => `${String(labelAt.x)},${String(labelAt.y)}`)).size,
  ).toBe(3);
  expect(
    boundaryRuns(layout, [...choices].reverse(), {
      model,
      visibleIds: new Set(['z', 'x', 'y', 'w']),
    }),
  ).toEqual(all);
  const selected = boundaryRuns(layout, choices, { model, visibleIds: new Set(['z', 'x']) });
  expect(selected.runs.map(({ id, memberIds }) => [id, memberIds])).toEqual([
    ['x', ['a', 'b']],
    ['z', ['b', 'c']],
  ]);
  expectOnlyMembers(layout, selected.runs);
  expect(boundaryRuns(layout, choices, { model, visibleIds: new Set() })).toEqual({
    choices: all.choices,
    runs: [],
  });
});

it.each(['unknown', 'unavailable'] as const)(
  'excludes %s members and never exposes a mixed name on a tag, choice or list row',
  (state) => {
    const { layout, model } = draw(
      [node('a'), node('private-node', { state }), node('z')],
      'right',
    );
    const input = [
      boundary('mixed', ['private-node', 'a', 'z'], 'private-key=value'),
      boundary('only', ['private-node'], 'private-name'),
    ];
    const result = boundaryRuns(layout, input, { model });
    expect(result.choices).toEqual(boundaryChoices(input, model));
    expect(result.choices.map(({ label, memberIds }) => [label, memberIds])).toEqual([
      ['Boundary', ['a', 'z']],
    ]);
    expect(result.runs.map(({ label }) => label)).toEqual([
      'Boundary · 2 parts',
      'Boundary · 2 parts',
    ]);
    expect(JSON.stringify(result)).not.toContain('private');
    expectOnlyMembers(layout, result.runs);
  },
);

it('keeps safe original list membership but never draws hidden members or exposes a folded stub', () => {
  const groups = [{ id: 'closed', label: 'Closed', collapsed: true }];
  const nodes = [
    node('a'),
    node('hidden', { groupId: 'closed' }),
    node('stub', { groupId: 'closed', state: 'unknown' }),
  ];
  const model = buildModel(nodes, [], undefined, false);
  const shaped = shapeGraph({ nodes, groups, edges: [] });
  const { layout } = draw(shaped.nodes, 'right', shaped.edges, shaped.groups);
  const input = [
    boundary('mixed', ['stub', 'a'], 'private-key=value'),
    boundary('fold', ['hidden'], 'Folded'),
    boundary('open', ['a', 'hidden'], 'Public'),
  ];
  expect(boundaryChoices(input, model).map(({ label, memberIds }) => [label, memberIds])).toEqual([
    ['Folded', ['hidden']],
    ['Boundary', ['a']],
    ['Public', ['a', 'hidden']],
  ]);
  const result = boundaryRuns(layout, input, { model });
  expect(result.choices.map(({ label, memberIds }) => [label, memberIds])).toEqual([
    ['Boundary', ['a']],
    ['Public', ['a']],
  ]);
  expect(result.runs.map(({ label, memberIds }) => [label, memberIds])).toEqual([
    ['Boundary', ['a']],
    ['Public', ['a']],
  ]);
  expectOnlyMembers(layout, result.runs);
});

it('shortens only the drawn name, never the part count or the original public choice', () => {
  const { layout, model } = draw([node('a'), node('b'), node('c')], 'right');
  const name = 'A long description of the public set with matching ends';
  const result = boundaryRuns(layout, [boundary('both', ['a', 'c'], name)], { model });
  expect(result.choices.at(0)?.label).toBe(name);
  expect(result.runs.map(({ label }) => label)).toEqual([
    expect.stringMatching(/….* · 2 parts$/),
    expect.stringMatching(/….* · 2 parts$/),
  ]);
});

it('uses neutral tags without state metadata and leaves rings without overlays', () => {
  const { layout } = draw([node('a')], 'right');
  const input = [boundary('mixed', ['a'], 'private-key=value')];
  expect(boundaryRuns(layout, input).runs.map(({ label }) => label)).toEqual(['Boundary']);
  const model = buildModel([node('a')], [], 'a');
  expect(boundaryRuns(layoutGraph(model, 'rings', 1), input, { model })).toEqual({
    choices: [],
    runs: [],
  });
});

describe('boundary tags and the lane headers', () => {
  const lanes = [
    { tier: 0, label: 'Entry' },
    { tier: 1, label: 'Work' },
  ];

  function drawWithLanes(direction: GraphFlowDirection) {
    const nodes = [node('a', { tier: 0 }), node('b', { tier: 1 })];
    const model = buildModel(nodes, [edge('a', 'b')], undefined, false);
    const layout = layoutGraph(model, 'flow', 0, undefined, { direction, groups: [], lanes });
    return { model, layout, bands: laneBands(layout, lanes, direction) };
  }

  it('would put the tag of a top-row boundary into the header strip if the strip were not an obstacle', () => {
    const { layout, model, bands } = drawWithLanes('right');
    const tags = boundaryRuns(layout, [boundary('pair', ['a', 'b'])], {
      model,
      direction: 'right',
    }).runs.map(({ tag }) => tag);
    expect(tags.some((tag) => bands.some(({ heading }) => overlaps(heading, tag)))).toBe(true);
  });

  it.each(['right', 'down'] as const)(
    'keeps every tag clear of the headers when the lanes are given, flowing %s',
    (direction) => {
      const { layout, model, bands } = drawWithLanes(direction);
      const { runs } = boundaryRuns(layout, [boundary('pair', ['a', 'b'])], {
        model,
        direction,
        bands,
      });
      expect(runs.length).toBeGreaterThan(0);
      for (const { tag, id } of runs) {
        for (const { heading, label } of bands) {
          expect(overlaps(heading, tag), `${id} over the header of ${label}`).toBe(false);
        }
      }

      // The outline and the members are what they were: only a tag looks for another place.
      const bare = boundaryRuns(layout, [boundary('pair', ['a', 'b'])], { model, direction });
      expect(runs.map(({ box, memberIds, parts }) => [box, memberIds, parts])).toEqual(
        bare.runs.map(({ box, memberIds, parts }) => [box, memberIds, parts]),
      );
    },
  );
});

describe('a join in the corners beside a narrower member', () => {
  // The cards of a row are not the same size across it, and a join is the box of both outlines: it takes in what lies beside the smaller card.
  // One footprint is exact here, so that a card can stand in each corner without touching either outline.
  const right = { a: { x0: 0, y0: 0, x1: 40, y1: 20 }, b: { x0: -30, y0: 30, x1: 70, y1: 50 } };
  const down = { a: { x0: 0, y0: 0, x1: 20, y1: 40 }, b: { x0: 30, y0: -30, x1: 50, y1: 70 } };

  function onFootprints(
    direction: GraphFlowDirection,
    footprints: Readonly<Record<string, GraphRect>>,
  ) {
    const boxes = new Map(Object.entries(footprints));
    const ids = [...boxes.keys()];
    const { model, layout } = draw(
      ids.map((id) => node(id)),
      direction,
    );
    const nodes = layout.nodes.map((placed) => {
      const box = boxes.get(placed.id)!;
      // Every card is of one rank and on one line across the flow, as the members of a row are.
      return {
        ...placed,
        box,
        x: direction === 'right' ? 0 : (box.x0 + box.x1) / 2,
        y: direction === 'right' ? (box.y0 + box.y1) / 2 : 0,
      };
    });
    const flow = { ...layout.flow!, rank: new Map(ids.map((id) => [id, 0])) };
    return {
      model,
      layout: { ...layout, nodes, byId: new Map(nodes.map((placed) => [placed.id, placed])), flow },
    };
  }

  it.each([
    ['right', right, 'left of the narrow card', { x0: -36, y0: 0, x1: -20, y1: 20 }],
    ['right', right, 'right of the narrow card', { x0: 50, y0: 0, x1: 66, y1: 20 }],
    ['down', down, 'above the short card', { x0: -6, y0: -36, x1: 10, y1: -20 }],
    ['down', down, 'below the short card', { x0: -6, y0: 52, x1: 10, y1: 70 }],
  ] as const)(
    'does not join across a card that stands in a corner, flowing %s, %s',
    (direction, members, _where, corner) => {
      const choice = boundary('pair', ['a', 'b']);
      const free = onFootprints(direction, members);
      expect(
        boundaryRuns(free.layout, [choice], { model: free.model, direction }).runs.map(
          ({ memberIds }) => memberIds,
        ),
      ).toEqual([['a', 'b']]);

      const crowded = onFootprints(direction, { ...members, c: corner });
      const { runs } = boundaryRuns(crowded.layout, [choice], { model: crowded.model, direction });
      expect(runs.map(({ memberIds }) => memberIds)).toEqual([['a'], ['b']]);
      for (const { box } of runs) {
        expect(overlaps(box, corner)).toBe(false);
      }
    },
  );
});

it.each(['right', 'down'] as const)(
  'keeps every tag off the header strip of a frame, flowing %s',
  (direction) => {
    const groups: GraphGroup[] = [{ id: 'frame', label: 'Billing' }];
    const { layout, model } = draw(
      [node('a', { groupId: 'frame' }), node('b', { groupId: 'frame' })],
      direction,
      [],
      groups,
    );
    const { runs } = boundaryRuns(layout, [boundary('team', ['a', 'b'])], { model, direction });
    expect(runs.length).toBeGreaterThan(0);
    const [{ box } = { box: undefined }] = layout.groups!;
    for (const { tag } of runs) {
      // Clear of it, not merely touching.
      expect(overlaps(tag, { ...box!, y1: box!.y0 + LABEL_ROW + 1 })).toBe(false);
    }

    expectOnlyMembers(layout, runs);
  },
);

it.each(['right', 'down'] as const)(
  'keeps every tag a gap from each card, flowing %s',
  (direction) => {
    const groups: GraphGroup[] = [{ id: 'frame', label: 'Billing' }];
    const { layout, model } = draw(
      [node('a', { groupId: 'frame' }), node('b', { groupId: 'frame' })],
      direction,
      [],
      groups,
    );
    const { runs } = boundaryRuns(
      layout,
      [boundary('long', ['a'], 'A long name that reaches the far side'), boundary('team', ['b'])],
      { model, direction },
    );
    expect(runs).toHaveLength(2);
    for (const { tag, id } of runs) {
      for (const { box } of layout.nodes) {
        expect(
          overlaps(tag, { x0: box.x0, y0: box.y0 - 1, x1: box.x1, y1: box.y1 + 1 }),
          `tag of ${id} on or against a card`,
        ).toBe(false);
      }
    }
  },
);

it('sits on a docked row before it sits on a header, when both edges are taken', () => {
  const { layout, model } = draw(
    [node('a', { groupId: 'frame' })],
    'right',
    [],
    [{ id: 'frame', label: 'Billing' }],
  );
  const card = layout.byId.get('a')!.box;
  const docked = new Map([['a', ['one', 'two', 'three', 'four']]]);
  const [run] = boundaryRuns(
    layout,
    [boundary('team', ['a'], 'A name as wide as the card is, and wider')],
    { model, docked },
  ).runs;
  expect(run!.tag.y0).toBeGreaterThanOrEqual(card.y1);
});

it('takes a free edge before one with a docked row on it', () => {
  const { layout, model } = draw([node('a'), node('b')], 'right');
  const [above, below] = [...layout.nodes].sort((one, other) => one.box.y0 - other.box.y0);
  const docked = new Map([[above!.id, ['one', 'two', 'three', 'four']]]);
  const [run] = boundaryRuns(layout, [boundary('team', [below!.id])], { model, docked }).runs;
  expect(run!.tag.y0).toBeGreaterThanOrEqual(below!.box.y1);
});

describe.each(['right', 'down'] as const)(
  'tags beside frame borders and lines, flowing %s',
  (direction) => {
    const groups: GraphGroup[] = [
      { id: 'shop', label: 'Shop', arrange: 'aligned' },
      { id: 'billing', label: 'Billing', arrange: 'aligned' },
    ];
    const nodes = [
      node('cart'),
      node('checkout', { groupId: 'shop', step: 2 }),
      node('payments', { groupId: 'billing', step: 2 }),
      node('ledger', { groupId: 'billing', step: 3 }),
      node('orders', { groupId: 'shop', step: 3 }),
    ];
    const edges = [
      edge('cart', 'checkout'),
      edge('cart', 'payments'),
      edge('payments', 'ledger'),
      edge('checkout', 'orders'),
    ];

    it('keeps a tag off the lower border of its frame', () => {
      // No spare places, so that the frame ends just under its last card and leaves a tag no room inside.
      const model = buildModel(nodes, edges, undefined, false);
      const layout = layoutGraph(model, 'flow', 0, undefined, {
        direction,
        groups,
        aspect: 1.7,
        spareSlots: 0,
      });
      const { runs } = boundaryRuns(layout, [boundary('team', ['checkout'], 'Team Checkout')], {
        model,
        direction,
      });
      for (const { tag } of runs) {
        for (const { box } of layout.groups!) {
          expect(overlaps(tag, { ...box, y0: box.y1 }), 'tag on the lower border').toBe(false);
        }
      }
    });

    it('keeps a tag off a line where its border has room beside it', () => {
      const { layout, model } = draw(nodes, direction, edges, groups, 1.7);
      const { runs } = boundaryRuns(layout, [boundary('team', ['payments'], 'Team Checkout')], {
        model,
        direction,
      });
      const lines = layout.edges.flatMap(({ route }) =>
        route.path.kind === 'curve'
          ? []
          : route.path.points.slice(1).map((to, index) => {
              const from = route.path.kind === 'curve' ? to : route.path.points[index]!;
              return {
                x0: Math.min(from.x, to.x),
                y0: Math.min(from.y, to.y),
                x1: Math.max(from.x, to.x),
                y1: Math.max(from.y, to.y),
              };
            }),
      );
      for (const { tag } of runs) {
        expect(lines.filter((line) => overlaps(tag, line))).toEqual([]);
      }
    });
  },
);
