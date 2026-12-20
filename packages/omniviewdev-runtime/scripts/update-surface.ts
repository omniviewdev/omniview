/** After updating the API report, run `pnpm --filter @omniviewdev/runtime run contract:update` from the repository root. */
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { runtimeSurface, type RuntimeSurface } from './surface.ts';

const root = path.resolve(import.meta.dirname, '..');
const report = readFileSync(path.join(root, 'api/ui-v2.api.md'), 'utf8');
const snapshot = path.join(root, 'contract/snapshots/host-ui-runtime@2.json');
const current = existsSync(snapshot) ? readFileSync(snapshot, 'utf8') : undefined;
const previous = current === undefined ? undefined : JSON.parse(current) as RuntimeSurface;
const surface = runtimeSurface(report, previous);
const next = `${JSON.stringify(surface, null, 2)}\n`;
if (next !== current) {
  mkdirSync(path.dirname(snapshot), { recursive: true });
  writeFileSync(snapshot, next);
}
console.log(`${surface.id}: revision ${String(surface.revision)}, ${String(surface.items.length)} items`);
