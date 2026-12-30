import { once } from 'node:events';
import { fileURLToPath } from 'node:url';
import { Worker, parentPort, workerData } from 'node:worker_threads';
import { graphScenarios, type FlowGraph } from './exampleGraphs';
import { layoutGraph, type GraphLayout } from './layout';
import { buildModel, type GraphModel } from './model';
import { shapeGraph } from './shape';
import { clusterBatches } from './steadyFixtures';
import type { CanvasEdge, CanvasNode, GraphFlowDirection, GraphGroup } from './types';

// pnpm bench packages/kit/src/components/GraphCanvas/steady.bench.ts --run
// STEADY_SAMPLES=N: N independent first deltas, then one warmup watch and N measured watches.
// Each watch starts with a full drawing. Only placement and partial routing of each delta are timed.
type Run = {
  readonly benchmark: 'steady';
  readonly size: 250 | 1000;
  readonly direction: GraphFlowDirection;
};
type Sample = { readonly elapsed: number; readonly step: number; readonly waiting: number };
const steps = 10;

// A new observation stream gets fresh identities. Four independent clusters keep the same
// node/edge ratio for the 1,000-drawn workload; neither workload goes through folding.
function initialGraph(size: Run['size'], stream: number): FlowGraph {
  const cluster = graphScenarios.cluster250();
  if (size === 250 && stream === 0) {
    return cluster;
  }

  const nodes: CanvasNode[] = [];
  const edges: CanvasEdge[] = [];
  const groups: GraphGroup[] = [];
  for (let copy = 0; copy < size / 250; copy += 1) {
    const prefix = `${stream}/${copy}/`;
    for (const node of cluster.nodes) {
      nodes.push({
        ...node,
        id: prefix + node.id,
        groupId: node.groupId === undefined ? undefined : prefix + node.groupId,
      });
    }

    for (const edge of cluster.edges) {
      edges.push({ ...edge, id: prefix + edge.id, from: prefix + edge.from, to: prefix + edge.to });
    }

    for (const group of cluster.groups) {
      groups.push({
        ...group,
        id: prefix + group.id,
        parentId: group.parentId === undefined ? undefined : prefix + group.parentId,
      });
    }
  }

  return { nodes, edges, groups };
}

function verify(model: GraphModel, previous: GraphLayout, current: GraphLayout): number {
  if (!current.steady || !current.flow) {
    throw new Error('Expected a seeded flow update');
  }

  const waiting = new Set<string>();
  for (const [parent, ids] of current.steady.waiting) {
    for (const id of ids) {
      if (
        !model.byId.has(id) ||
        current.byId.has(id) ||
        waiting.has(id) ||
        (current.flow.parent.get(id) ?? '') !== parent
      ) {
        throw new Error(`Invalid waiting entry: ${id} under ${parent}`);
      }

      waiting.add(id);
    }
  }

  for (const { id } of model.nodes) {
    const old = previous.byId.get(id);
    const placed = current.byId.get(id);
    if (old && (placed?.x !== old.x || placed.y !== old.y)) {
      throw new Error(`Survivor moved or disappeared: ${id}`);
    }

    if (!placed && !waiting.has(id)) {
      throw new Error(`Uncounted node: ${id}`);
    }
  }

  let routed = 0;
  for (const { id, from, to } of model.edges) {
    if (!current.byId.has(from) || !current.byId.has(to)) {
      continue;
    }

    if (current.edges.at(routed)?.id !== id) {
      throw new Error(`Missing route: ${id}`);
    }

    routed += 1;
  }

  if (
    routed !== current.edges.length ||
    current.nodes.length + waiting.size !== model.nodes.length
  ) {
    throw new Error('Drawing does not account for the live graph');
  }

  return waiting.size;
}

function* samples({ size, direction }: Run): Generator<Sample> {
  for (let stream = 0; ; stream += 1) {
    const initial = initialGraph(size, stream);
    const options = { direction, groups: initial.groups };
    let model = buildModel(initial.nodes, initial.edges, undefined, false);
    let layout = layoutGraph(model, 'flow', 2, undefined, options);
    if (layout.nodes.length !== size || layout.edges.length !== size * 2) {
      throw new Error('Unexpected initial drawing size');
    }

    let step = 0;
    for (const graph of clusterBatches(initial)) {
      const next = buildModel(graph.nodes, graph.edges, undefined, false);
      let added = 0;
      for (const { id } of next.nodes) {
        if (!model.byId.has(id)) {
          added += 1;
        }
      }

      step += 1;
      if (step > steps || next.nodes.length !== size || added !== 10) {
        throw new Error(`Expected ten additions and ten removals at step ${step}`);
      }

      const start = performance.now();
      const current = layoutGraph(next, 'flow', 2, layout, options);
      const elapsed = performance.now() - start;
      const waiting = verify(next, layout, current);
      model = next;
      layout = current;
      yield { elapsed, step, waiting };
    }

    if (step !== steps) {
      throw new Error(`Expected ${steps} batches, got ${step}`);
    }
  }
}

// Compare the same shaped drawing at each setting, including frames and the full routed bounds used by Fit.
function reportSpareSize(direction: GraphFlowDirection): void {
  for (const [name, make] of Object.entries(graphScenarios)) {
    const { nodes, edges, groups, bundles, groupForSummary } = shapeGraph(make());
    const model = buildModel(nodes, edges, undefined, false);
    const size = (spareSlots: 0 | 1) => {
      const layout = layoutGraph(model, 'flow', 2, undefined, {
        direction,
        groups,
        bundles,
        groupForSummary,
        spareSlots,
      });
      const { x0, x1, y0, y1 } = layout.bounds;
      const width = x1 - x0;
      const height = y1 - y0;
      if (
        layout.nodes.length !== nodes.length ||
        layout.edges.length !== edges.length ||
        !(width > 0 && height > 0)
      ) {
        throw new Error(`Incomplete ${name} drawing with ${spareSlots} spare slots`);
      }

      return { dimensions: `${width.toFixed(1)} x ${height.toFixed(1)}`, area: width * height };
    };

    const none = size(0);
    const one = size(1);
    console.log(
      `${name} ${direction} (${nodes.length} drawn): no spare ${none.dimensions}, one spare ${one.dimensions}, area change ${((one.area / none.area - 1) * 100).toFixed(2)}%`,
    );
  }
}

const run = workerData as Run | null;
if (parentPort && run?.benchmark === 'steady') {
  const port = parentPort;
  const watch = samples(run);
  port.on('message', () => {
    port.postMessage(watch.next().value);
  });
} else {
  // Static imports would try to resolve Vitest and esbuild inside the data-URL worker.
  const { test } = await import('vitest');
  const { build } = await import('esbuild');
  const { outputFiles } = await build({
    entryPoints: [fileURLToPath(import.meta.url)],
    platform: 'node',
    format: 'esm',
    bundle: true,
    packages: 'external',
    write: false,
  });
  const entry = new URL(
    `data:text/javascript;base64,${Buffer.from(outputFiles.at(0)!.contents).toString('base64')}`,
  );
  const iterations = Number(process.env.STEADY_SAMPLES ?? 20);
  if (!Number.isSafeInteger(iterations) || iterations < 1) {
    throw new Error('STEADY_SAMPLES must be a positive integer');
  }

  const p95 = (values: readonly number[]) =>
    values.at(Math.ceil(0.95 * values.length) - 1)!.toFixed(3);
  const sampling = { time: 0, retainSamples: true };
  for (const size of [250, 1000] as const) {
    for (const direction of ['right', 'down'] as const) {
      const name = `${size} drawn ${direction}, 20 changes`;
      test(name, { timeout: 60_000 }, async ({ bench }) => {
        const options = {
          execArgv: [],
          workerData: { benchmark: 'steady', size, direction } satisfies Run,
        };
        const waiting: number[] = [];
        const measure = async (worker: Worker) => {
          worker.postMessage(null);
          const [sample] = (await once(worker, 'message')) as [Sample];
          waiting[sample.step - 1] = sample.waiting;
          return { overriddenDuration: sample.elapsed };
        };

        const first = await bench('first placement + partial routes', { async: true }, async () => {
          const worker = new Worker(entry, options);
          try {
            return await measure(worker);
          } finally {
            await worker.terminate();
          }
        }).run({ ...sampling, warmup: false, iterations });

        const worker = new Worker(entry, options);
        try {
          const warm = await bench('warm placement + partial routes', { async: true }, async () =>
            measure(worker),
          ).run({
            ...sampling,
            warmupTime: 0,
            warmupIterations: steps,
            iterations: steps * iterations,
          });
          console.log(
            `${name} p95 (ms): first ${p95(first.latency.samples!)} (n=${first.latency.samplesCount}), warm ${p95(warm.latency.samples!)} (n=${warm.latency.samplesCount}); moved 0, waiting by step: ${waiting.join(', ')}`,
          );
        } finally {
          await worker.terminate();
        }

        if (size === 250) {
          reportSpareSize(direction);
        }
      });
    }
  }
}
