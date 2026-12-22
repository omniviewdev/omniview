/** After updating the API reports, run `pnpm --filter @omniviewdev/runtime run contract:update` from the repository root. */
import { mkdirSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { generate, indexFolder, repository } from './contract-index.ts';
import type { Snapshot } from './surface.ts';

const root = path.resolve(import.meta.dirname, '../../..');
mkdirSync(path.join(root, indexFolder, 'snapshots'), { recursive: true });
for (const [file, next] of generate(repository)) {
  if (repository.read(file) !== next) {
    writeFileSync(path.join(root, file), next);
  }
  if (file.includes('/snapshots/')) {
    const { id, revision, items } = JSON.parse(next) as Snapshot;
    console.log(`${id}: revision ${String(revision)}, ${String(items.length)} items`);
  }
}
