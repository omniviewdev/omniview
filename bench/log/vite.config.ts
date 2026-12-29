/**
 * Build of the log bench page (bench/log/README.md). Selected through the environment:
 *   OV_BENCH_DIST      output directory (default bench/log/.dist)
 *   OV_BENCH_REACT     `normal` (production React, the timing runs) or `profiling` (react-dom/profiling and a Profiler around the kit variant, the
 *                      cross-check of the commit counter: its instrumentation costs time, so it never produces a frame time)
 *   OV_BENCH_OVERSCAN  rows mounted beyond the viewport on each side in the KIT's list (default: what the built kit has, 10). The overscan is a
 *                      constant inside the kit's built package; a value other than the default is patched into the bundle of this page (the literal of
 *                      the window of a list of one row height, asserted to exist exactly once: patches.ts; a list that wraps keeps the kit's), so the part measured is still the artefact ui-next ships and no knob exists in the product.
 *   OV_BENCH_TAP       `1`: the page tells the harness of the model that the built kit makes (one call at the head of its `attach()`, asserted to exist exactly once), so that the order cells can read what the ordering
 *                      stage holds and what it releases, and when the sources the reader hides are applied (page/harness.ts `tap`). Nothing in the product changes: the call is in this page's copy of the package, which is
 *                      built apart from the others (`<dist>-tap`) because the model's own work, a call and a few array writes a line, is part of what its frames then measure.
 *
 * The page is compiled as the product's sources are: the React Compiler through plugin-react, target 19 (the root vite.config.ts). The kit comes
 * from its BUILT package (`@omniviewdev/kit`, dist); `pnpm --filter @omniviewdev/kit run build` first.
 */
import react from '@vitejs/plugin-react';
import path from 'node:path';
import { defineConfig, normalizePath, type Plugin } from 'vite';
import { patchOverscan, patchTap } from './patches.ts';

const here = import.meta.dirname;
const reactBuild = process.env.OV_BENCH_REACT ?? 'normal';
if (reactBuild !== 'normal' && reactBuild !== 'profiling') {
  throw new Error(`OV_BENCH_REACT must be normal or profiling, not ${reactBuild}`);
}

const overscan =
  process.env.OV_BENCH_OVERSCAN === undefined ? undefined : Number(process.env.OV_BENCH_OVERSCAN);
if (overscan !== undefined && (!Number.isInteger(overscan) || overscan < 0 || overscan > 200)) {
  throw new Error(
    `OV_BENCH_OVERSCAN must be a whole number of rows, not ${process.env.OV_BENCH_OVERSCAN}`,
  );
}

/** Where the built kit is, as Vite names a module (an id with `/` separators on every platform): the workspace file, or the package through node_modules. */
const KIT_DIST_FILES = ['/packages/kit/dist/index.js', '/@omniviewdev/kit/dist/index.js'];

/** The kit's built file, transformed by `patch` (patches.ts, which asserts that each of its sites is in the file exactly once); every other module is left alone. */
function kitPatch(name: string, patch: (code: string) => string): Plugin {
  return {
    name,
    enforce: 'pre',
    transform(code, id) {
      const file = normalizePath(id);
      if (!KIT_DIST_FILES.some((tail) => file.endsWith(tail))) {
        return null;
      }

      return { code: patch(code), map: null };
    },
  };
}

export default defineConfig({
  root: path.join(here, 'page'),
  base: './',
  plugins: [
    react({ babel: { plugins: [['babel-plugin-react-compiler', { target: '19' }]] } }),
    ...(overscan === undefined
      ? []
      : [kitPatch('bench-kit-overscan', (code) => patchOverscan(code, overscan))]),
    ...(process.env.OV_BENCH_TAP === '1' ? [kitPatch('bench-kit-tap', patchTap)] : []),
  ],
  resolve: {
    alias:
      reactBuild === 'profiling'
        ? [{ find: /^react-dom\/client$/, replacement: 'react-dom/profiling' }]
        : [],
    dedupe: ['react', 'react-dom'],
    // The kit is read as the built file it is: no symlink resolution to the package's source tree.
    preserveSymlinks: false,
  },
  define: { 'import.meta.env.BENCH_REACT_BUILD': JSON.stringify(reactBuild) },
  build: {
    outDir: process.env.OV_BENCH_DIST
      ? path.resolve(process.env.OV_BENCH_DIST)
      : path.join(here, '.dist'),
    emptyOutDir: true,
    minify: 'esbuild',
    sourcemap: false,
    cssCodeSplit: true,
  },
});
