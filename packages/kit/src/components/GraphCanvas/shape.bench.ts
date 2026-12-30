import { once } from 'node:events';
import { fileURLToPath } from 'node:url';
import { Worker, parentPort, workerData } from 'node:worker_threads';
import { graphScenarios } from './exampleGraphs';
import { layoutGraph } from './layout';
import { buildModel } from './model';
import { shapeGraph } from './shape';
import type { GraphFlowDirection } from './types';

// pnpm bench packages/kit/src/components/GraphCanvas/shape.bench.ts --run
// SHAPE_SAMPLES=N: N independent first calls, then N warmups and 3N samples in another isolate.
// The smaller fixture has 250 nodes and 500 edges BEFORE shaping, not the 250-drawn layout workload.
const scenarios = ['cluster250', 'release4096'] as const;
type Run = {
  readonly benchmark: 'shape';
  readonly scenario: (typeof scenarios)[number];
  readonly direction: GraphFlowDirection;
};
type Sample = { readonly elapsed: number; readonly counts: string };
const run = workerData as Run | null;

if (parentPort && run?.benchmark === 'shape') {
  const port = parentPort;
  const input = graphScenarios[run.scenario]();
  const { nodes, edges } = input;
  if (
    run.scenario === 'cluster250'
      ? nodes.length !== 250 || edges.length !== 500
      : nodes.length !== 4096
  ) {
    throw new Error(
      `Unexpected ${run.scenario} input size: ${nodes.length} nodes, ${edges.length} edges`,
    );
  }

  port.on('message', () => {
    const start = performance.now();
    const shaped = shapeGraph(input);
    const model = buildModel(shaped.nodes, shaped.edges, undefined, false);
    const layout = layoutGraph(model, 'flow', 2, undefined, {
      direction: run.direction,
      groups: shaped.groups,
      bundles: shaped.bundles,
    });
    const elapsed = performance.now() - start;

    const { docked, stacked, collapsed, overBudget, merged } = shaped.reductions;
    const drawn = layout.nodes.length;
    const routed = layout.edges.length;
    if (
      drawn > 250 ||
      drawn !== shaped.nodes.length ||
      routed !== shaped.edges.length ||
      overBudget !== 0 ||
      shaped.overflow.length !== 0 ||
      drawn + docked + stacked + collapsed !== nodes.length
    ) {
      throw new Error(
        'Expected a complete folded layout within 250 nodes with every reduction accounted for',
      );
    }

    for (const node of nodes) {
      if (!layout.byId.has(node.id)) {
        const holder = shaped.holder.get(node.id);
        if (
          node.activity === 'error' ||
          node.activity === 'attention' ||
          holder === undefined ||
          !layout.byId.has(holder)
        ) {
          throw new Error(`Missing or incorrectly hidden node: ${node.id}`);
        }
      }
    }

    let bundled = 0;
    for (const { id, route } of layout.edges) {
      const ids = shaped.bundles.get(id);
      const { path } = route;
      if (
        !ids?.length ||
        (path.count ?? 1) !== ids.length ||
        path.points.length < 2 ||
        !path.points.every(({ x, y }) => Number.isFinite(x) && Number.isFinite(y))
      ) {
        throw new Error(`Missing bundle or invalid route: ${id}`);
      }

      bundled += ids.length - 1;
    }

    if (bundled !== merged) {
      throw new Error('Merged edge count does not match the routed bundles');
    }

    const counts = `input ${nodes.length} nodes/${edges.length} edges, drawn ${drawn} nodes/${routed} edges`;
    port.postMessage({ elapsed, counts } satisfies Sample);
  });
} else {
  // Static imports would load the runner and bundler in the isolated data-URL worker, where packages cannot resolve.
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
  const iterations = Number(process.env.SHAPE_SAMPLES ?? 20);
  if (!Number.isSafeInteger(iterations) || iterations < 1) {
    throw new Error('SHAPE_SAMPLES must be a positive integer');
  }

  // Tinybench retains sorted latencies. Report the nearest-rank p95 in milliseconds.
  const p95 = (samples: readonly number[]) =>
    samples.at(Math.ceil(0.95 * samples.length) - 1)!.toFixed(3);
  const sampling = { time: 0, retainSamples: true };
  for (const scenario of scenarios) {
    for (const direction of ['right', 'down'] as const) {
      const name = `${scenario} ${direction}`;
      test(name, { timeout: 60_000 }, async ({ bench }) => {
        const options = {
          execArgv: [],
          workerData: { benchmark: 'shape', scenario, direction } satisfies Run,
        };
        let counts: string | undefined;
        const measure = async (worker: Worker) => {
          worker.postMessage(null);
          const [sample] = (await once(worker, 'message')) as [Sample];
          counts ??= sample.counts;
          if (counts !== sample.counts) {
            throw new Error(`Inconsistent ${name} sizes: ${counts} vs ${sample.counts}`);
          }

          return { overriddenDuration: sample.elapsed };
        };

        const first = await bench('first shape + layout + routes', { async: true }, async () => {
          const worker = new Worker(entry, options);
          try {
            return await measure(worker);
          } finally {
            await worker.terminate();
          }
        }).run({ ...sampling, warmup: false, iterations });

        const worker = new Worker(entry, options);
        try {
          const warm = await bench('warm shape + layout + routes', { async: true }, async () =>
            measure(worker),
          ).run({
            ...sampling,
            warmupTime: 0,
            warmupIterations: iterations,
            iterations: 3 * iterations,
          });
          console.log(
            `${name} (${counts}) p95 (ms): first ${p95(first.latency.samples!)} (n=${first.latency.samplesCount}), warm ${p95(warm.latency.samples!)} (n=${warm.latency.samplesCount})`,
          );
        } finally {
          await worker.terminate();
        }
      });
    }
  }
}
