/** After updating the API reports, run `pnpm --filter @omniviewdev/runtime run contract:update` from the repository root. */
import { execFileSync } from 'node:child_process';
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { generate, indexFolder, repository } from './contract-index.ts';
import type { Snapshot } from './surface.ts';

const root = path.resolve(import.meta.dirname, '../../..');
mkdirSync(path.join(root, indexFolder, 'snapshots'), { recursive: true });
/** `undefined` where main has no such file, or the checkout has no `origin/main`. */
function main(file: string): string | undefined {
  try {
    return execFileSync('git', ['show', `origin/main:${file}`], {
      cwd: root,
      encoding: 'utf8',
      stdio: ['ignore', 'pipe', 'ignore'],
      maxBuffer: 8 << 20,
    });
  } catch {
    return undefined;
  }
}
for (const [file, next] of generate({ ...repository, main })) {
  if (repository.read(file) !== next) {
    writeFileSync(path.join(root, file), next);
  }
  if (file.includes('/snapshots/')) {
    const { id, revision, items } = JSON.parse(next) as Snapshot;
    console.log(`${id}: revision ${String(revision)}, ${String(items.length)} items`);
  }
}
