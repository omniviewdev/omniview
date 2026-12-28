// Only for local native development. Keep the package's own build and dist checks authoritative.
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { buildKey } from './ci/probe-builds.mjs';

export function prepareKit(root, env, build) {
  if (env.CI || env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY || env.OMNIVIEW_VITE_CACHE_DIRECTORY)
    return build();

  const kit = path.join(root, 'packages/kit');
  const dist = path.join(kit, 'dist');
  const paint = path.join(root, 'internal/themepack/paint_vocabulary.json');
  const receipt = path.join(root, '.task/native-kit.sha256');
  // buildKey excludes the given root's dist. Hash that tree separately so a missing
  // lazy chunk, edited declaration or interrupted package build invalidates reuse.
  const inputs = () => {
    const hash = createHash('sha256').update(buildKey({ root: kit, env }));
    for (const file of [
      'pnpm-lock.yaml',
      'pnpm-workspace.yaml',
      'package.json',
      'vitest.cache.ts',
    ]) {
      hash.update(
        createHash('sha256')
          .update(readFileSync(path.join(root, file)))
          .digest(),
      );
    }
    return hash.digest('hex');
  };
  const outputs = () =>
    existsSync(dist) && existsSync(paint)
      ? createHash('sha256')
          .update(buildKey({ root: dist, env }))
          .update(readFileSync(paint))
          .digest('hex')
      : undefined;

  const before = inputs();
  if (existsSync(receipt)) {
    const [source, result] = readFileSync(receipt, 'utf8').split(':');
    if (source === before && result && result === outputs()) {
      console.log('Kit inputs and outputs unchanged; reusing local build.');
      return;
    }
    rmSync(receipt, { force: true });
  }
  build();
  // A source edit during the build (including regenerated sources) needs a clean pass.
  if (before !== inputs()) return;
  const result = outputs();
  if (!result) return;
  mkdirSync(path.dirname(receipt), { recursive: true });
  writeFileSync(receipt, `${before}:${result}`);
}

if (import.meta.main) {
  prepareKit(process.cwd(), process.env, () => {
    execFileSync('pnpm', ['--filter', '@omniviewdev/kit', 'run', 'build'], { stdio: 'inherit' });
  });
}
