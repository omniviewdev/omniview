import { spawn, type ChildProcess } from 'node:child_process';
import { once } from 'node:events';
import { mkdirSync, readdirSync, readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { availableParallelism } from 'node:os';
import path from 'node:path';
import { compilerArgs } from './build-declarations.ts';
import { outputDirectory } from './outputDirectory.ts';

const root = path.resolve(import.meta.dirname, '..');
const manifest = createRequire(import.meta.url).resolve('vite/package.json');
const { bin } = JSON.parse(readFileSync(manifest, 'utf8')) as { bin: { vite: string } };
const vite = path.resolve(path.dirname(manifest), bin.vite);
const out = outputDirectory(root);
mkdirSync(out, { recursive: true });

// A fresh workspace stage has nothing to clean. For an existing dist, let Vite
// finish its normal cleanup and build before anything writes below that root.
const fresh = readdirSync(out).length === 0;
// Two Vite processes and up to two native TypeScript processes share a fresh
// workspace stage. Avoid giving each a full-machine pool. Leave headroom for
// uneven phases (the incremental check can finish well before declaration emit).
const env = process.env;
if (fresh && env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY && env.OMNIVIEW_VITE_CACHE_DIRECTORY) {
  const threads = String(Math.ceil(availableParallelism() / 2));
  env.RAYON_NUM_THREADS ??= threads;
  env.GOMAXPROCS ??= threads;
}

const children = new Set<ChildProcess>();
let failure = 0;
function stop(status: number) {
  if (failure) {
    return;
  }

  failure = status;
  for (const child of children) {
    child.kill();
  }
}

process.on('SIGINT', () => {
  stop(130); 
});
process.on('SIGTERM', () => {
  stop(143); 
});

// Join even the cancelled siblings before the workspace can discard the stage.
async function run(...args: string[]) {
  if (failure) {
    return;
  }

  try {
    const child = spawn(process.execPath, args, { cwd: root, stdio: 'inherit' });
    children.add(child);
    const [status] = await once(child, 'close') as [number | null, NodeJS.Signals | null];
    children.delete(child);
    if (status !== 0) {
      stop(status ?? 1);
    }
  } catch (error) {
    console.error(error);
    stop(1);
  }
}

const main = run(vite, 'build', ...(fresh ? ['--no-emptyOutDir'] : []));
const jobs = [main];
if (process.argv[2] === '--check') {
  jobs.push(run(...compilerArgs(true)));
}

if (!fresh) {
  await main;
}

if (!failure) {
  jobs.push(run(vite, 'build', '--config', 'vite.editor.config.ts'), run(...compilerArgs(false)));
}

await Promise.all(jobs);
process.exitCode = failure;
