import { describe, expect, it } from 'vitest';
import { frameLabels } from './frameLabels';
import { BOLD_CHAR_WIDTH, lengthOf, overlaps } from './geometry';
import { laneBands } from './laneBands';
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

describe('lane bands', () => {
  it.each(['right', 'down'] as const)(
    'uses occupied ranks in %s flow, not tier ordinals or impossible pins',
    (direction) => {
      const lanes = [
        { tier: 4, label: 'End' },
        { tier: 0, label: 'Unused' },
        { tier: 3, label: 'Middle' },
        { tier: 2, label: 'Start' },
      ];
      const groups = [{ id: 'g', label: 'Group', arrange: 'aligned' }] as const;
      const nodes = [
        node('a', { groupId: 'g', tier: 2 }),
        node('b', { groupId: 'g', tier: 2 }),
        node('c', { groupId: 'g' }),
      ];
      const { original, layout, shaped } = draw(
        { nodes, groups, edges: [line('a', 'b'), line('b', 'c')] },
        lanes,
        direction,
      );
      const inputs = {
        groups,
        nodes,
        lanes,
        placed: layout.groups,
        bands: layout.flow!.bands,
        content: layout.content,
        holder: shaped.holder,
      };
      const before = structuredClone(inputs);
      const bands = laneBands(layout, lanes, direction);
      expect(bands.map(({ tier, label }) => [tier, label])).toEqual([
        [2, 'Start'],
        [3, 'Middle'],
        [4, 'End'],
      ]);
      for (const { tier, box, heading, labelAt } of bands) {
        const { start, end } = layout.flow!.bands.find(({ rank }) => rank === tier)!;
        // The heading is all that is drawn at the start of a band: round the label's centre, inside the band and over no card.
        expect([(heading.x0 + heading.x1) / 2, (heading.y0 + heading.y1) / 2]).toEqual([
          labelAt.x,
          labelAt.y,
        ]);
        expect(
          heading.x0 >= box.x0 &&
            heading.y0 >= box.y0 &&
            heading.x1 <= box.x1 &&
            heading.y1 <= box.y1,
        ).toBe(true);
        expect(overlaps(heading, layout.content)).toBe(false);
        if (direction === 'right') {
          expect([box.x0, labelAt.x, box.x1]).toEqual([start, (start + end) / 2, end]);
          expect(labelAt.y).toBeLessThan(layout.content.y0);
          expect(labelAt.y).toBeGreaterThan(box.y0);
          expect(box.y1).toBeGreaterThanOrEqual(layout.content.y1);
        } else {
          expect([box.y0, labelAt.y, box.y1]).toEqual([start, (start + end) / 2, end]);
          expect(labelAt.x).toBeLessThan(layout.content.x0);
          expect(labelAt.x).toBeGreaterThan(box.x0);
          expect(box.x1).toBeGreaterThanOrEqual(layout.content.x1);
        }

        // The headers sit in the bounds that a fit shows, never in the content it is measured from.
        expect(
          layout.bounds.x0 <= box.x0 &&
            layout.bounds.y0 <= box.y0 &&
            layout.bounds.x1 >= box.x1 &&
            layout.bounds.y1 >= box.y1,
        ).toBe(true);
      }

      const rows = frameLabels(layout, original, groups, lanes, shaped).byId;
      expect(rows.get('b')?.lane).toBe('Start');
      expect(rows.get('c')?.lane).toBe('End');
      expect(inputs).toEqual(before);
    },
  );

  it.each(['right', 'down'] as const)(
    'never moves a card, a frame or the bounds when a lane is renamed, flowing %s',
    (direction) => {
      const groups = [{ id: 'g', label: 'Group' }];
      const nodes = [node('a', { groupId: 'g', tier: 0 }), node('b', { tier: 1 })];
      const edges = [line('a', 'b', 'flow')];
      const named = draw(
        { nodes, groups, edges },
        [
          { tier: 0, label: 'Entry' },
          { tier: 1, label: 'A name far longer than any header could hold' },
        ],
        direction,
      );
      const short = draw(
        { nodes, groups, edges },
        [
          { tier: 0, label: 'In' },
          { tier: 1, label: 'Out' },
        ],
        direction,
      );
      expect(short.layout.nodes.map(({ id, x, y, box }) => [id, x, y, box])).toEqual(
        named.layout.nodes.map(({ id, x, y, box }) => [id, x, y, box]),
      );
      expect(short.layout.groups).toEqual(named.layout.groups);
      expect(short.layout.bounds).toEqual(named.layout.bounds);
      const long = laneBands(
        named.layout,
        [{ tier: 1, label: 'A name far longer than any header could hold' }],
        direction,
      ).at(0)!;
      expect(long.label).toContain('…');
      // The name is drawn as long as it is, in the semibold face: the budget is the room of the heading at that face's width.
      expect(lengthOf(long.label) * BOLD_CHAR_WIDTH).toBeLessThanOrEqual(
        long.heading.x1 - long.heading.x0 - 16,
      );
    },
  );

  it('never draws a band for a ring or a flow without named tiers', () => {
    const { original, layout } = draw({ nodes: [node('a')], edges: [] });
    expect(laneBands(layout, [], 'right')).toEqual([]);
    expect(
      laneBands(layoutGraph(original, 'rings', 1), [{ tier: 0, label: 'First' }], 'down'),
    ).toEqual([]);
    expect(layout.bounds).toEqual(layout.content);
  });
});
