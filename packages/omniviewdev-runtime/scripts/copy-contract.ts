// Copies the host's contract index into the built package, as `dist/contract/{index.json,snapshots/}`: the revision that each thing a plugin's UI uses came in at, which the packager of
// `@omniviewdev/vite-plugin` reads of the runtime a project resolves. The index has one committed copy, in `backend/internal/contractindex/`.
import { cpSync, rmSync } from 'node:fs';
import path from 'node:path';

const from = path.resolve(import.meta.dirname, '../../../backend/internal/contractindex');
const to = path.resolve(import.meta.dirname, '..', process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY || 'dist', 'contract');

rmSync(to, { recursive: true, force: true });
for (const entry of ['index.json', 'snapshots']) {
  cpSync(path.join(from, entry), path.join(to, entry), { recursive: true });
}
