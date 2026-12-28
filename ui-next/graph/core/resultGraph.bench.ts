// @vitest-environment jsdom
import { readEnvelope } from '@omniviewdev/runtime/api';
import { test } from 'vitest';
import { answerRows, edge, neighbourhood, wireEdge, wireNode } from '../testing';
import { mergeResult, resultGraph } from './resultGraph';

// Run by hand: pnpm bench ui-next/graph/core/resultGraph.bench.ts --run
// A one-hop answer fills both canvas bounds. Measure the scene update, not fixture parsing or a test renderer.
const nodes = Array.from({ length: 280 }, (_, i) => wireNode('widgets', String(i)));
const edges = Array.from({ length: 560 }, (_, i) =>
  wireEdge(i % 280, (i + (i < 280 ? 1 : 2)) % 280),
);
const answer = answerRows([], [], { graph: { nodes, edges } });
const graph = resultGraph(readEnvelope(answer.envelope)!);
const added = Array.from({ length: 20 }, (_, i) => ({
  resource: wireNode('gadgets', String(i)).resource,
  unresolved: false,
  state: 'live' as const,
  depth: 1,
}));
const change = neighbourhood(
  [{ resource: nodes[0].resource, state: 'live', depth: 0, unresolved: false }, ...added],
  added.flatMap((_, i) => [edge(0, i + 1), edge(i + 1, 0, 'uses')]),
);

test('one frame: 20 arrivals on a statement graph of 280 resources and 560 relationships', async ({
  bench,
}) => {
  await bench('merge and project 300 resources and 600 relationships', () => {
    mergeResult(graph, change);
  }).run();
});
