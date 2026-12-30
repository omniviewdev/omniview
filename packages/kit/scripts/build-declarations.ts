/**
 * Writes the declarations beside the scripts and the stylesheet the Vite build wrote, in the directory `outputDirectory` names.
 *
 * `tsc` takes its output directory as an argument, and a script line of package.json cannot read the variable of a managed workspace on every platform, so
 * the build runs this instead. It runs the package's own compiler (`@typescript/native`, TypeScript 7: the `typescript` package here is the JavaScript API
 * of 6, and its binary is `tsc6`) with the node that runs this script, as `scripts/build-tsup.mjs` does for the packages that build with tsup.
 *
 *   node scripts/build-declarations.ts
 *   node scripts/build-declarations.ts --check     check the whole kit without emitting declarations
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

const compiler = path.resolve(path.dirname(manifestPath), entry);

export function compilerArgs(check: boolean, extra: string[] = []) {
  const args = check
    ? [compiler, '-p', 'tsconfig.json', '--noEmit', ...extra]
    : [
        compiler,
        '-p',
        'tsconfig.build.json',
        '--outDir',
        path.join(outputDirectory(root), 'types'),
      ];
  // The typecheck has no outputs to restore. Declaration emit must always fill
  // a fresh stage, even if the compiler has seen exactly these inputs before.
  const cache = process.env.OMNIVIEW_VITE_CACHE_DIRECTORY;
  if (check && cache && process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY) {
    args.push('--incremental', '--tsBuildInfoFile', path.resolve(cache, 'kit-check.tsbuildinfo'));
  }

  return args;
}

if (import.meta.main) {
  const result = spawnSync(
    process.execPath,
    compilerArgs(process.argv[2] === '--check', process.argv.slice(3)),
    { cwd: root, stdio: 'inherit' },
  );
  if (result.error !== undefined) {
    throw result.error;
  }

  process.exitCode = result.status ?? 1;
}
