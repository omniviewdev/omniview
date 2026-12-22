/** The host's contract index: the table of its surfaces and the files that `contract:update` writes from it. */
import assert from 'node:assert/strict';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import {
  approvedRemovals,
  contractSurface,
  moduleItems,
  schemaItems,
  typescriptItems,
  type OwnerApprovedRemoval,
  type Snapshot,
  type SurfaceIdentity,
  type SurfaceItems,
} from './surface.ts';

const root = path.resolve(import.meta.dirname, '../../..');
export const indexFolder = 'backend/internal/contractindex';

/** What the generator reads of the repository, by paths from its root. */
export interface Repository {
  read(file: string): string | undefined;
  list(folder: string): readonly string[];
}

export const repository: Repository = {
  read(file) {
    const full = path.join(root, file);
    return existsSync(full) ? readFileSync(full, 'utf8') : undefined;
  },
  list(folder) {
    const full = path.join(root, folder);
    return existsSync(full) ? readdirSync(full) : [];
  },
};

type Surface = SurfaceIdentity & { readonly items: (source: Repository) => SurfaceItems };

function source(from: Repository, file: string): string {
  const text = from.read(file);
  assert.ok(text !== undefined, `Missing ${file}`);
  return text;
}

const report = (file: string) => (from: Repository): SurfaceItems => typescriptItems(source(from, file), file);

/** The production build of a React module of the installed package, whatever `NODE_ENV` says. */
const react = (file: string) => (): SurfaceItems => {
  const require = createRequire(import.meta.url);
  const manifest = require.resolve('react/package.json');
  const { version } = require(manifest) as { version: string };
  assert.ok(version.startsWith('19.'), `React ${version} is another major: add its surfaces`);
  return moduleItems(require(path.join(path.dirname(manifest), 'cjs', `${file}.production.js`)) as object);
};

function reactSurface(name: string, specifier: string, file: string): Surface {
  return { id: `host/${name}@19`, native: specifier, kind: ['shared-module'], direction: 'provided', items: react(file) };
}

export const surfaces: readonly Surface[] = [
  {
    id: 'host/ui-runtime@2', native: '@omniviewdev/runtime/ui/v2', kind: ['ts', 'shared-module'], direction: 'provided',
    items: report('packages/omniviewdev-runtime/api/ui-v2.api.md'),
  },
  {
    id: 'host/ui-contribution@1', native: '@omniviewdev/runtime/ui/pages/v1', kind: ['ts'], direction: 'produced',
    items: report('packages/omniviewdev-runtime/api/pages-v1.api.md'),
  },
  {
    id: 'host/ui-extensions@1', native: '@omniviewdev/runtime/ui/extensions/v1', kind: ['ts', 'protocol'], direction: 'provided',
    items: report('packages/omniviewdev-runtime/api/ui-extensions-v1.api.md'),
  },
  {
    id: 'host/kit@0', native: '@omniviewdev/kit', kind: ['ts', 'shared-module'], direction: 'provided',
    items: report('packages/kit/api/kit.api.md'),
  },
  reactSurface('react', 'react', 'react'),
  reactSurface('react-jsx-runtime', 'react/jsx-runtime', 'react-jsx-runtime'),
  reactSurface('react-jsx-dev-runtime', 'react/jsx-dev-runtime', 'react-jsx-dev-runtime'),
  reactSurface('react-compiler-runtime', 'react/compiler-runtime', 'react-compiler-runtime'),
  {
    id: 'host/extension-manifest@1', native: 'extensions.v1.json', kind: ['schema'], direction: 'produced',
    items: (from) => schemaItems(source(from, 'packages/omniviewdev-runtime/src/ui/extensions/extensions.v1.schema.json')),
  },
];

// The reader limits of the SDK (`MaxIndexBytes`, `MaxSnapshotBytes`, `MaxFolderBytes`).
const maxIndexBytes = 256 << 10;
const maxSnapshotBytes = 1 << 20;
const maxFolderBytes = 4 << 20;

const snapshotFile = (id: string): string => `${id.replace('/', '__')}.json`;
const document = (value: unknown): string => `${JSON.stringify(value, null, 2)}\n`;

/** Every generated file, by its path from the repository root. Items of a `member:` are left to the snapshots. */
export function generate(from: Repository, removals: readonly OwnerApprovedRemoval[] = approvedRemovals): Map<string, string> {
  for (const { surface } of removals) {
    assert.ok(surfaces.some(({ id }) => id === surface), `An approved removal names ${surface}, which is not a surface`);
  }
  for (const file of from.list(`${indexFolder}/snapshots`)) {
    assert.ok(surfaces.some(({ id }) => snapshotFile(id) === file), `${file} is the snapshot of a surface that left the table`);
  }

  const files = new Map<string, string>();
  const rows: Snapshot[] = [];
  let total = 0;
  for (const surface of surfaces) {
    const file = `${indexFolder}/snapshots/${snapshotFile(surface.id)}`;
    const committed = from.read(file);
    const snapshot = contractSurface(surface, surface.items(from),
      committed === undefined ? undefined : JSON.parse(committed) as Snapshot, removals);
    const text = document(snapshot);
    total += Buffer.byteLength(text);
    assert.ok(Buffer.byteLength(text) <= maxSnapshotBytes, `The snapshot of ${surface.id} is over ${String(maxSnapshotBytes)} bytes`);
    files.set(file, text);
    rows.push({ ...snapshot, items: snapshot.items.filter(({ key }) => !key.startsWith('member:')) });
  }
  const index = document({ format: 'omniview.contract-index/v1', build: { owner: 'host', version: 'dev' }, surfaces: rows });
  assert.ok(total <= maxFolderBytes, `The snapshots are over ${String(maxFolderBytes)} bytes`);
  assert.ok(Buffer.byteLength(index) <= maxIndexBytes, `The index is over ${String(maxIndexBytes)} bytes`);
  files.set(`${indexFolder}/index.json`, index);
  return files;
}
