import { once } from 'node:events';
import { fileURLToPath } from 'node:url';
import { Worker, parentPort, workerData } from 'node:worker_threads';
import { graphScenarios } from './exampleGraphs';
import { layoutGraph } from './layout';
import { buildModel } from './model';
import type { GraphFlowDirection } from './types';

// pnpm bench packages/kit/src/components/GraphCanvas/flow.bench.ts --run
// FLOW_SAMPLES=N: N independent first calls, then N warmups and 3N samples in one more isolate.
// Both runs time only today's layout and edge geometry, not worker startup, fixture generation, model construction or messaging.
type Run = {
  readonly benchmark: 'flow';
  readonly scenario: keyof typeof graphScenarios;
  readonly direction: GraphFlowDirection;
};
const run = workerData as Run | null;

if (parentPort && run?.benchmark === 'flow') {
  const port = parentPort;
  const { nodes, edges, groups } = graphScenarios[run.scenario]();
  const model = buildModel(nodes, edges, undefined, false);
  const options = { direction: run.direction, groups };
  port.on('message', () => {
    const start = performance.now();
    const layout = layoutGraph(model, 'flow', 2, undefined, options);
    const elapsed = performance.now() - start;
    if (layout.nodes.length !== nodes.length || layout.edges.length !== edges.length) {
      throw new Error('Flow layout did not include all fixture nodes and edges');
    }

    port.postMessage(elapsed);
  });
} else {
  // Bundle this file and the layout once in memory. Load the runner and bundler only on this side of the isolation boundary:
  // a worker starts from a data URL with no package resolution, Vitest context, module getters or previous JIT work.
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
  const iterations = Number(process.env.FLOW_SAMPLES ?? 20);
  if (!Number.isSafeInteger(iterations) || iterations < 1) {
    throw new Error('FLOW_SAMPLES must be a positive integer');
  }

  const measure = async (worker: Worker) => {
    worker.postMessage(null);
    const [overriddenDuration] = (await once(worker, 'message')) as [number];
    return { overriddenDuration };
  };

  // Tinybench retains sorted latency samples but does not report p95. Use the nearest rank, in milliseconds.
  const p95 = (samples: readonly number[]) =>
    samples.at(Math.ceil(0.95 * samples.length) - 1)!.toFixed(3);
  const sampling = { time: 0, retainSamples: true };
  for (const scenario of Object.keys(graphScenarios) as Array<keyof typeof graphScenarios>) {
    for (const direction of ['right', 'down'] as const) {
      const name = `${scenario} ${direction}`;
      test(name, { timeout: 60_000 }, async ({ bench }) => {
        const start = () =>
          new Worker(entry, {
            execArgv: [],
            workerData: { benchmark: 'flow', scenario, direction } satisfies Run,
          });
        const first = await bench('first layout', { async: true }, async () => {
          const worker = start();
          try {
            return await measure(worker);
          } finally {
            await worker.terminate();
          }
        }).run({ ...sampling, warmup: false, iterations });

        const worker = start();
        try {
          const warm = await bench('warm layout', { async: true }, async () => measure(worker)).run(
            {
              ...sampling,
              warmupTime: 0,
              warmupIterations: iterations,
              iterations: 3 * iterations,
            },
          );
          console.log(
            `${name} p95 (ms): first ${p95(first.latency.samples!)} (n=${first.latency.samplesCount}), warm ${p95(warm.latency.samples!)} (n=${warm.latency.samplesCount})`,
          );
        } finally {
          await worker.terminate();
        }
      });
    }
  }
}
