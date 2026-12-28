import { describe, expect, it } from 'vitest';
import type { GraphPoint } from './engine';
import { graphScenarios } from './exampleGraphs';
import { layoutGraph, type GraphLayout } from './layout';
import { buildModel, type GraphModel } from './model';
import { ports } from './ports';
import { clusterBatches } from './steadyFixtures';
import type { GraphFlowDirection } from './types';

/** The ports of every drawn edge, and for each end the face it sits on: a card's leading or trailing side. */
function faces(model: GraphModel, layout: GraphLayout, direction: GraphFlowDirection) {
  const { byId } = layout.routing!;
  const edges = model.edges.filter(({ from, to }) => byId.has(from) && byId.has(to));
  const result = ports({ edges, byId, flow: layout.flow!, options: { direction, groups: [] } });
  const pins = new Map<string, Set<string>>();
  const faceOf = new Map<string, string>();
  for (const edge of edges) {
    for (const end of ['from', 'to'] as const) {
      const node = byId.get(edge[end])!;
      const at = result.get(edge.id)![end];
      const [main, low] = direction === 'down' ? [at.y, node.box.y0] : [at.x, node.box.x0];
      const face = `${node.id}:${Math.abs(main - low) < 1e-6 ? 'leading' : 'trailing'}`;
      faceOf.set(`${edge.id}:${end}`, face);
      const set = pins.get(face) ?? new Set<string>();
      set.add(`${edge.id}:${end}`);
      pins.set(face, set);
    }
  }

  return { result, pins, faceOf };
}

const same = (a: GraphPoint, b: GraphPoint) => a.x === b.x && a.y === b.y;

describe('ports of a live update', () => {
  it.each(['right', 'down'] as const)(
    'moves only the ports of faces that gained or lost a connection (%s)',
    (direction) => {
      const initial = graphScenarios.cluster250();
      const options = { direction, groups: initial.groups };
      const model = buildModel(initial.nodes, initial.edges, undefined, false);
      const layout = layoutGraph(model, 'flow', 2, undefined, options);
      const batch = clusterBatches(initial)[Symbol.iterator]().next().value!;
      const next = buildModel(batch.nodes, batch.edges, undefined, false);
      const current = layoutGraph(next, 'flow', 2, layout, options);

      for (const [id, node] of current.routing!.byId) {
        const old = layout.routing!.byId.get(id);
        if (old !== undefined) {
          expect(node.box).toEqual(old.box);
        }
      }

      const before = faces(model, layout, direction);
      const after = faces(next, current, direction);
      let moved = 0;
      for (const [edgeEnd, face] of after.faceOf) {
        const [id, end] = [
          edgeEnd.slice(0, edgeEnd.lastIndexOf(':')),
          edgeEnd.slice(edgeEnd.lastIndexOf(':') + 1) as 'from' | 'to',
        ];
        const old = before.result.get(id);
        if (old === undefined || same(old[end], after.result.get(id)![end])) {
          continue;
        }

        moved += 1;
        const was = before.pins.get(face);
        const now = after.pins.get(face)!;
        expect(
          was !== undefined && was.size === now.size && [...now].every((pin) => was.has(pin)),
          `${edgeEnd} moved on ${face}, whose connections did not change`,
        ).toBe(false);
      }

      expect(moved).toBeGreaterThan(0);
    },
  );
});
