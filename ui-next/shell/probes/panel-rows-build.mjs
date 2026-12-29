// Builds the fixture of the panel's rows (panel-rows-fixture.html, its only entry) with the repository's own Vite configuration:
//   node ui-next/shell/probes/panel-rows-build.mjs <outDir>
// panel-rows-probe.mjs runs it through packages/kit/probes/build-cache.mjs.
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { build, loadConfigFromFile, mergeConfig } from 'vite';

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '../../..');
const outDir = path.resolve(process.argv[2] ?? '');

const loaded = await loadConfigFromFile(
  { command: 'build', mode: 'production' },
  path.join(repo, 'vite.config.ts'),
);
if (loaded === null) throw new Error('vite.config.ts not found');
await build(
  mergeConfig(loaded.config, {
    configFile: false,
    logLevel: 'warn',
    mode: 'production',
    build: {
      outDir,
      emptyOutDir: true,
      rollupOptions: { input: [path.join(here, 'panel-rows-fixture.html')] },
    },
  }),
);
console.log(`panel-rows fixture built in ${outDir}`);
