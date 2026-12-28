/**
 * Build of the table bench page (bench/table/README.md). Selected through the environment:
 *   OV_BENCH_DIST   output directory (default bench/table/.dist)
 *   OV_BENCH_REACT  `normal` (production React, the timing runs) or `profiling` (react-dom/profiling and a Profiler around the page, the
 *                   count runs: its instrumentation costs time, so it never produces a frame time)
 *   OV_BENCH_TRACE  `1` (with `profiling`): the diagnostic page, built without minifying, that also records who asked for each commit (page/trace.ts). Never a timing page.
 *   OV_BENCH_KIT_DIR  a built kit (a copy of a `packages/kit/dist`) to build the page against instead of `packages/kit/dist`: the kit of an earlier commit, to be measured beside the present one in the same run
 *                   (`columns.mjs --pages`). That kit has no layout and no `resolveColumns`, so the page is campaign 1's: its `kc` is `variants/KitColumnsBefore.tsx` (the table given a caller's `columns` array)
 *                   and the planner's own page (`fit`) is left out, as it uses the planner of the present kit.
 *
 * The page is compiled as the product's sources are: the React Compiler through plugin-react, target 19 (the root vite.config.ts).
 * The kit comes from its BUILT package (`@omniviewdev/kit`, dist), the artefact ui-next ships; `pnpm --filter @omniviewdev/kit run build` first.
 */
import react from '@vitejs/plugin-react';
import path from 'node:path';
import { defineConfig, type Plugin } from 'vite';

const here = import.meta.dirname;
const reactBuild = process.env.OV_BENCH_REACT ?? 'normal';
if (reactBuild !== 'normal' && reactBuild !== 'profiling') {
  throw new Error(`OV_BENCH_REACT must be normal or profiling, not ${reactBuild}`);
}

const kitDir =
  process.env.OV_BENCH_KIT_DIR === undefined
    ? undefined
    : path.resolve(process.env.OV_BENCH_KIT_DIR);

const traceBuild = process.env.OV_BENCH_TRACE === '1';
if (traceBuild && reactBuild !== 'profiling') {
  throw new Error(
    "OV_BENCH_TRACE=1 needs OV_BENCH_REACT=profiling: the trace is read beside the Profiler's commits",
  );
}

// The trace page's changes to React: calls at the few functions where updates and lanes pass, so that the page is told of every update (whoever asks: a setter, a store, a retry) with its fiber and lane, and of
// how the root takes them up and finishes them. Each is one call at the top of the function (`globalThis.__scheduled`, `globalThis.__seam`), which the trace module (page/trace.ts) answers.
const SEAMS: ReadonlyArray<readonly [RegExp, string]> = [
  [
    /function scheduleUpdateOnFiber\(root, fiber, lane\) \{/,
    'globalThis.__scheduled?.(fiber, lane, root.pendingLanes);',
  ],
  [
    /function markRootFinished\(\s*root,\s*finishedLanes,\s*remainingLanes,\s*spawnedLane,\s*updatedLanes,\s*suspendedRetryLanes\s*\) \{/,
    "globalThis.__seam?.('markRootFinished', { pending: root.pendingLanes, finished: finishedLanes, remaining: remainingLanes, spawned: spawnedLane, updated: updatedLanes });",
  ],
  [
    /function performWorkOnRoot\(root\$jscomp\$0, lanes, forceSync\) \{/,
    "globalThis.__seam?.('performWorkOnRoot', { lanes, forceSync, pending: root$jscomp$0.pendingLanes });",
  ],
  [
    /function scheduleTaskForRootDuringMicrotask\(root, currentTime\) \{/,
    "globalThis.__seam?.('scheduleTaskForRoot', { pending: root.pendingLanes, callbackPriority: root.callbackPriority });",
  ],
];
const scheduleSeam: Plugin = {
  name: 'bench-trace-seams',
  enforce: 'pre',
  transform(code, id) {
    if (!id.endsWith('react-dom-profiling.profiling.js')) {
      return null;
    }

    let seamed = code;
    for (const [signature, call] of SEAMS) {
      if (!signature.test(seamed)) {
        throw new Error(
          `the trace page cannot follow React's updates: ${String(signature)} is not in ${id}`,
        );
      }

      seamed = seamed.replace(signature, (head) => `${head}\n  ${call}`);
    }

    return seamed;
  },
};

export default defineConfig({
  root: path.join(here, 'page'),
  base: './',
  plugins: [
    ...(traceBuild ? [scheduleSeam] : []),
    react({ babel: { plugins: [['babel-plugin-react-compiler', { target: '19' }]] } }),
  ],
  resolve: {
    alias: [
      ...(reactBuild === 'profiling'
        ? [{ find: /^react-dom\/client$/, replacement: 'react-dom/profiling' }]
        : []),
      ...(kitDir === undefined
        ? []
        : [
            {
              find: /^@omniviewdev\/kit\/styles\.css$/,
              replacement: path.join(kitDir, 'styles.css'),
            },
            { find: /^@omniviewdev\/kit$/, replacement: path.join(kitDir, 'index.js') },
            {
              find: './variants/KitColumns',
              replacement: path.join(here, 'page/variants/KitColumnsBefore.tsx'),
            },
          ]),
    ],
    dedupe: ['react', 'react-dom'],
  },
  define: {
    'import.meta.env.BENCH_REACT_BUILD': JSON.stringify(reactBuild),
    'import.meta.env.BENCH_TRACE': JSON.stringify(traceBuild ? '1' : '0'),
  },
  build: {
    outDir: process.env.OV_BENCH_DIST
      ? path.resolve(process.env.OV_BENCH_DIST)
      : path.join(here, '.dist'),
    emptyOutDir: true,
    minify: traceBuild ? false : 'esbuild',
    sourcemap: false,
    // One CSS file per lazily loaded variant: the page of one variant never carries another's stylesheet.
    cssCodeSplit: true,
    // Two pages: the table (index) and the fit planner's own bench (fit).
    rollupOptions: {
      input: {
        index: path.join(here, 'page/index.html'),
        ...(kitDir === undefined ? { fit: path.join(here, 'page/fit.html') } : {}),
      },
    },
  },
});
