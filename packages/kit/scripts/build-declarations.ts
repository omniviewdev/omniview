/**
 * Writes the declarations beside the scripts and the stylesheet the Vite build wrote, in the directory `outputDirectory` names.
 *
 * `tsc` takes its output directory as an argument, and a script line of package.json cannot read the variable of a managed workspace on every platform, so
 * the build runs this instead. It runs the package's own compiler (`@typescript/native`, TypeScript 7: the `typescript` package here is the JavaScript API
 * of 6, and its binary is `tsc6`) with the node that runs this script, as `scripts/build-tsup.mjs` does for the packages that build with tsup.
 *
 *   node scripts/build-declarations.ts
 */
import { spawnSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { outputDirectory } from './outputDirectory.ts';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const manifestPath = createRequire(import.meta.url).resolve('@typescript/native/package.json');
const manifest = JSON.parse(readFileSync(manifestPath, 'utf8')) as { bin?: Record<string, string> };
const entry = manifest.bin?.tsc;
if (entry === undefined) {
  throw new Error('The installed @typescript/native has no tsc entry point');
}

const result = spawnSync(process.execPath, [
  path.resolve(path.dirname(manifestPath), entry), '-p', 'tsconfig.build.json', '--outDir', path.join(outputDirectory(root), 'types'),
], {
  cwd: root,
  stdio: 'inherit',
});
if (result.error !== undefined) {
  throw result.error;
}

process.exit(result.status ?? 1);
