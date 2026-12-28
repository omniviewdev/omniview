import { defineConfig } from 'vitest/config';

import { vitestCaches } from './vitest.cache';

const testCaches = vitestCaches(import.meta.dirname);

export default defineConfig({
  cacheDir: testCaches.cacheDir,
  resolve: {
    // Kit and root have distinct Vitest peer sets. Benchmarks share the root runner.
    dedupe: ['vitest'],
  },
  test: {
    fsModuleCachePath: testCaches.fsModuleCachePath,
    reporters: ['default', 'json'],
    outputFile: { json: './benchmarks/results.json' },
    benchmark: {
      include: ['**/*.bench.ts'],
    },
  },
});
