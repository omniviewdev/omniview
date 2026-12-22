/** The host's contract index: the table of its surfaces and the files that `contract:update` writes from it. */
import assert from 'node:assert/strict';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import path from 'node:path';
import { cssItems } from './css-tokens.ts';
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
  /** A file as `origin/main` has it, where the generator is to hold a snapshot against it. */
  main?(file: string): string | undefined;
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

const runtimeReport = (name: string): string => `packages/omniviewdev-runtime/api/${name}.api.md`;
const kitReport = 'packages/kit/api/kit.api.md';

/** The host's own entries that a report may import from. */
const entries: Readonly<Record<string, string>> = {
  '@omniviewdev/kit': kitReport,
  '@omniviewdev/runtime/ui/v2': runtimeReport('ui-v2'),
  '@omniviewdev/runtime/ui/extensions/v1': runtimeReport('ui-extensions-v1'),
};

const report = (file: string, branches = false) => (from: Repository): SurfaceItems => {
  const imports = Object.entries(entries).filter(([, other]) => other !== file);
  return typescriptItems(source(from, file), file, {
    branches,
    imports: Object.fromEntries(imports.map(([specifier, other]) => [specifier, source(from, other)])),
  });
};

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
    items: report(runtimeReport('ui-v2')),
  },
  {
    id: 'host/ui-contribution@1', native: '@omniviewdev/runtime/ui/pages/v1', kind: ['ts'], direction: 'produced',
    items: report(runtimeReport('pages-v1'), true),
    // The values the host makes and hands to a plugin. A type that plugins also make is not one of them.
    hostSupplied: [
      'ColumnLayoutSnapshotV1', 'ColumnLayoutsHostV1', 'ConnectionSettingV1', 'ConnectionSettingsResetV1',
      'LogOpenOptionsV1', 'LogSourceFilterV1', 'LogSourceQueryV1',
      'PaletteResourceAddressV1', 'ScopeSelectionV1',
      'ConnectionSettingsResultV1', 'ConnectionSettingsV1', 'ConnectionOpenResultV1', 'ConnectionV1', 'ConnectionVerbResultV1',
      'ConnectionsHostV1', 'ConnectionsViewV1', 'ContextV1', 'CustomPageContextV1', 'LogSessionV1', 'PaletteChipV1',
      'PaletteCommandContextV1', 'PaletteScopeV1', 'PanelBodyPropsV1', 'PanelHostV1', 'PanelSessionV1', 'PortForwardErrorV1',
      'PortForwardSessionV1', 'SidebarContextV1', 'TerminalMenuOriginV1',
    ],
  },
  {
    id: 'host/ui-extensions@1', native: '@omniviewdev/runtime/ui/extensions/v1', kind: ['ts', 'protocol'], direction: 'provided',
    items: report(runtimeReport('ui-extensions-v1')),
  },
  {
    id: 'host/kit@0', native: '@omniviewdev/kit', kind: ['ts', 'shared-module'], direction: 'provided',
    items: report(kitReport),
  },
  reactSurface('react', 'react', 'react'),
  reactSurface('react-jsx-runtime', 'react/jsx-runtime', 'react-jsx-runtime'),
  reactSurface('react-jsx-dev-runtime', 'react/jsx-dev-runtime', 'react-jsx-dev-runtime'),
  reactSurface('react-compiler-runtime', 'react/compiler-runtime', 'react-compiler-runtime'),
  {
    id: 'host/extension-manifest@1', native: 'extensions.v1.json', kind: ['schema'], direction: 'produced',
    items: (from) => schemaItems(source(from, 'packages/omniviewdev-runtime/src/ui/extensions/extensions.v1.schema.json')),
  },
  {
    id: 'host/css-tokens@1', native: '--ov-* custom properties', kind: ['css'], direction: 'provided',
    items: (from) => cssItems(source(from, 'packages/kit/src/generated/tokens.css'), source(from, 'packages/kit/src/styles/layers.css')),
  },
];

// The reader limits of the SDK (`MaxIndexBytes`, `MaxSnapshotBytes`, `MaxFolderBytes`).
const maxIndexBytes = 256 << 10;
const maxSnapshotBytes = 1 << 20;
const maxFolderBytes = 4 << 20;

const snapshotFile = (id: string): string => `${id.replace('/', '__')}.json`;

/** Two changes must not both claim a revision: whatever main has at a revision is what that revision holds. */
function assertNextRevision(next: Snapshot, main: Snapshot, file: string): void {
  const there = new Map(main.items.map(({ key, since }) => [key, since]));
  const clashes = next.items.some(({ key, since }) => since <= main.revision && there.get(key) !== since)
    || (next.revision === main.revision && next.digest !== main.digest);
  assert.ok(!clashes, `main already has revision ${String(main.revision)} of ${next.id} with other content. `
    + `Rebase onto main, take its ${file} unchanged, run api:update, then contract:update; the result has the next revision.`);
}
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
    const main = from.main?.(file);
    if (main !== undefined) {
      assertNextRevision(snapshot, JSON.parse(main) as Snapshot, file);
    }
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
