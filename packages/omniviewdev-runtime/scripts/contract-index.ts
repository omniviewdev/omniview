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
const kitCellsReport = 'packages/kit/api/kit-cells.api.md';

/** The host's own entries that a report may import from. */
const entries: Readonly<Record<string, string>> = {
  '@omniviewdev/kit': kitReport,
  '@omniviewdev/kit/cells': kitCellsReport,
  '@omniviewdev/runtime/ui/v2': runtimeReport('ui-v2'),
  '@omniviewdev/runtime/ui/extensions/v2': runtimeReport('ui-extensions-v2'),
};

const report =
  (file: string, branches = false) =>
  (from: Repository): SurfaceItems => {
    const imports = Object.entries(entries).filter(([, other]) => other !== file);
    return typescriptItems(source(from, file), file, {
      branches,
      imports: Object.fromEntries(
        imports.map(([specifier, other]) => [specifier, source(from, other)]),
      ),
    });
  };

/** The production build of a React module of the installed package, whatever `NODE_ENV` says. */
const react = (file: string) => (): SurfaceItems => {
  const require = createRequire(import.meta.url);
  const manifest = require.resolve('react/package.json');
  const { version } = require(manifest) as { version: string };
  assert.ok(version.startsWith('19.'), `React ${version} is another major: add its surfaces`);
  return moduleItems(
    require(path.join(path.dirname(manifest), 'cjs', `${file}.production.js`)) as object,
  );
};

/** The words of a data-file format, which a Go test writes from the reader of the format: its items, and those that every file has to write. */
const words =
  (file: string) =>
  (from: Repository): SurfaceItems => {
    const { items, required } = JSON.parse(source(from, file)) as {
      items: readonly string[];
      required: readonly string[];
    };
    return { keys: new Set(items), required: new Set(required) };
  };

/** The role modules of a contributor that may import a name: in every build, in a development build only, or never. */
type RoleImport = boolean | 'development';
interface SharedModule {
  readonly specifier: string;
  /** The surface that says what the module serves. */
  readonly surface: string;
  readonly views: RoleImport;
  readonly features: RoleImport;
}

/**
 * The modules the host shares with a plugin's new-UI bundle, in the order of `SHARED_SPECIFIERS_V1`. This is the one
 * place they are written: the window's list, the build's list and the surfaces' rows are made from it.
 * A new path for `views` or `features` is not a new revision: it needs `extensions.v3.json` (docs/contract/extensions.md).
 */
const sharedModules: readonly SharedModule[] = [
  { specifier: 'react', surface: 'host/react@19', views: true, features: false },
  {
    specifier: 'react/jsx-runtime',
    surface: 'host/react-jsx-runtime@19',
    views: true,
    features: false,
  },
  // The React Compiler's runtime: every first-party plugin build compiles with it, so its output imports this.
  {
    specifier: 'react/compiler-runtime',
    surface: 'host/react-compiler-runtime@19',
    views: true,
    features: false,
  },
  // Imported by a development server's modules: Vite's React transform emits the development JSX runtime in `serve`.
  {
    specifier: 'react/jsx-dev-runtime',
    surface: 'host/react-jsx-dev-runtime@19',
    views: 'development',
    features: false,
  },
  { specifier: '@omniviewdev/kit', surface: 'host/kit@0', views: true, features: false },
  // The table's cells on a shared axis, loaded when a bundle imports them. For pages only: a role module that imported it would need a new
  // extensions document (below).
  {
    specifier: '@omniviewdev/kit/cells',
    surface: 'host/kit-cells@0',
    views: false,
    features: false,
  },
  // The runtime's data layer for a plugin: the hooks that read connections and resources, and the helpers to read what they return.
  {
    specifier: '@omniviewdev/runtime/ui/v2',
    surface: 'host/ui-runtime@2',
    views: true,
    features: true,
  },
];

const roles = ['views', 'features'] as const;

const importedBy = (role: (typeof roles)[number], when: RoleImport): string[] =>
  sharedModules.filter((module) => module[role] === when).map(({ specifier }) => specifier);

/** The `native` and `kind` of the surface of a shared module. */
function servedAs(surface: string, ...kind: string[]): Pick<SurfaceIdentity, 'native' | 'kind'> {
  const found = sharedModules.find((module) => module.surface === surface);
  assert.ok(found, `${surface} is not the surface of a shared module`);
  return { native: found.specifier, kind: [...kind, 'shared-module'] };
}

function reactSurface(name: string, file: string): Surface {
  const id = `host/${name}@19`;
  return { id, ...servedAs(id), direction: 'provided', items: react(file) };
}

/**
 * Marks a surface of which this build leaves out what it does not know: the check takes a plugin that needs a later
 * revision of it, or an item it lacks, with a warning (docs/contract/extensions.md, "The gates of the contract").
 */
const leftOut =
  (items: Surface['items']): Surface['items'] =>
  (from) => {
    const { keys, required } = items(from);
    return { keys: new Set([...keys, 'negotiated:additions']), required };
  };

export const surfaces: readonly Surface[] = [
  {
    id: 'host/ui-runtime@2',
    ...servedAs('host/ui-runtime@2', 'ts'),
    direction: 'provided',
    items: report(runtimeReport('ui-v2')),
  },
  {
    id: 'host/ui-contribution@1',
    native: '@omniviewdev/runtime/ui/pages/v1',
    kind: ['ts'],
    direction: 'produced',
    items: report(runtimeReport('pages-v1'), true),
    // The values the host makes and hands to a plugin. A type that plugins also make is not one of them.
    hostSupplied: [
      'ColumnLayoutSnapshotV1',
      'ColumnLayoutsHostV1',
      'ConnectionSettingV1',
      'ConnectionSettingsResetV1',
      'LogOpenOptionsV1',
      'LogSourceFilterV1',
      'LogSourceQueryV1',
      'PaletteResourceAddressV1',
      'ScopeSelectionV1',
      'ConnectionSettingsResultV1',
      'ConnectionSettingsV1',
      'ConnectionOpenResultV1',
      'ConnectionV1',
      'ConnectionVerbResultV1',
      'ConnectionsHostV1',
      'ConnectionsViewV1',
      'ContextV1',
      'CustomPageContextV1',
      'LogSessionV1',
      'PaletteChipV1',
      'PaletteCommandContextV1',
      'PaletteScopeV1',
      'PanelBodyPropsV1',
      'PanelHostV1',
      'PanelSessionV1',
      'PortForwardErrorV1',
      'PortForwardSessionV1',
      'SidebarContextV1',
      'TerminalMenuOriginV1',
    ],
  },
  {
    id: 'host/ui-extensions@2',
    native: '@omniviewdev/runtime/ui/extensions/v2',
    kind: ['ts', 'protocol'],
    direction: 'provided',
    items: leftOut(report(runtimeReport('ui-extensions-v2'))),
  },
  {
    id: 'host/kit@0',
    ...servedAs('host/kit@0', 'ts'),
    direction: 'provided',
    items: report(kitReport),
  },
  {
    id: 'host/kit-cells@0',
    ...servedAs('host/kit-cells@0', 'ts'),
    direction: 'provided',
    items: report(kitCellsReport),
  },
  reactSurface('react', 'react'),
  reactSurface('react-jsx-runtime', 'react-jsx-runtime'),
  reactSurface('react-jsx-dev-runtime', 'react-jsx-dev-runtime'),
  reactSurface('react-compiler-runtime', 'react-compiler-runtime'),
  {
    id: 'host/extension-manifest@2',
    native: 'extensions.v2.json',
    kind: ['schema'],
    direction: 'produced',
    items: leftOut((from) =>
      schemaItems(
        source(from, 'packages/omniviewdev-runtime/src/ui/extensions/extensions.v2.schema.json'),
      ),
    ),
  },
  {
    id: 'host/view-document@1',
    native: 'omniview.view/v1',
    kind: ['schema'],
    direction: 'produced',
    items: words('backend/pkg/views/document.json'),
  },
  {
    id: 'host/css-tokens@1',
    native: '--ov-* custom properties',
    kind: ['css'],
    direction: 'provided',
    items: (from) =>
      cssItems(
        source(from, 'packages/kit/src/generated/tokens.css'),
        source(from, 'packages/kit/src/styles/layers.css'),
      ),
  },
  {
    id: 'host/extension-roles@1',
    native: 'extension role modules',
    kind: ['ts'],
    direction: 'provided',
    // What the window links in every build; a development allowance is the build's alone.
    items: () => ({
      keys: new Set(
        roles.flatMap((role) =>
          importedBy(role, true).map((specifier) => `import:${role}:${specifier}`),
        ),
      ),
      required: new Set<string>(),
    }),
  },
];

const tsList = (names: readonly string[]): string =>
  `[${names.map((name) => `'${name}'`).join(', ')}]`;
const roleTable = (name: string, when: RoleImport): string =>
  `export const ${name} = {\n${roles.map((role) => `  ${role}: ${tsList(importedBy(role, when))},`).join('\n')}\n} as const;\n`;
const sharedList = (): string =>
  `export const SHARED_SPECIFIERS_V1 = [\n${sharedModules.map(({ specifier }) => `  '${specifier}',`).join('\n')}\n] as const;\n`;

const generatedBy = `// Generated from the table in packages/omniviewdev-runtime/scripts/contract-index.ts by
// \`pnpm --filter @omniviewdev/runtime run contract:update\`. Do not edit.`;

/** The TypeScript files made from the shared table, by their paths from the repository root. */
function sharedFiles(): [string, string][] {
  return [
    [
      'ui-next/plugins/loader/specifiers.ts',
      `${generatedBy}
//
// The modules the host shares with a plugin's new-UI bundle under contribution contract v1. A bundle's build marks exactly these
// external, so the plugin renders with the host's one React and one kit (a copy of either breaks hooks and context), and the host
// refuses a bundle that imports anything else before it runs a line of it (\`importBundle.ts\`).
//
// This file imports nothing, on purpose: the build of a plugin bundle (and the fixture's) reads the list from here with Node, and
// \`shared.ts\` holds the loaders that serve each name and is typed against this list, so the two cannot drift.
//
// \`react-dom\` is internal to the host and its kit, not a plugin import. Also excluded: the old shell's names, and the runtime's
// whole barrel and its raw \`/api\`, \`/runtime\` and \`/models\` entries (strategy R3, R4; docs/ui-next/slices/n19-plugin-seam.md, 1.2).
${sharedList()}
export type SharedSpecifierV1 = (typeof SHARED_SPECIFIERS_V1)[number];

/** What the module of each role of a contributor may import: a view draws with React and the kit and may read its own plugin's data; a feature has nothing to draw. */
${roleTable('EXTENSION_ROLE_IMPORTS_V1', true)}`,
    ],
    [
      'packages/omniviewdev-vite-plugin/src/sharedSpecifiers.gen.ts',
      `${generatedBy}
${sharedList()}
/** What the module of each role may import in every build. */
${roleTable('EXTENSION_ROLE_IMPORTS_V1', true)}
/** What it may also import in a development build. */
${roleTable('EXTENSION_DEVELOPMENT_IMPORTS_V1', 'development')}`,
    ],
  ];
}

// The reader limits of the SDK (`MaxIndexBytes`, `MaxSnapshotBytes`, `MaxFolderBytes`).
const maxIndexBytes = 256 << 10;
const maxSnapshotBytes = 1 << 20;
const maxFolderBytes = 4 << 20;

const snapshotFile = (id: string): string => `${id.replace('/', '__')}.json`;

/** Two changes must not both claim a revision: whatever main has at a revision is what that revision holds. */
function assertNextRevision(next: Snapshot, main: Snapshot, file: string): void {
  const there = new Map(main.items.map(({ key, since }) => [key, since]));
  const clashes =
    next.items.some(({ key, since }) => since <= main.revision && there.get(key) !== since) ||
    (next.revision === main.revision && next.digest !== main.digest);
  assert.ok(
    !clashes,
    `main already has revision ${String(main.revision)} of ${next.id} with other content. ` +
      `Rebase onto main, take its ${file} unchanged, run api:update, then contract:update; the result has the next revision.`,
  );
}
const document = (value: unknown): string => `${JSON.stringify(value, null, 2)}\n`;

/** Every generated file, by its path from the repository root. Items of a `member:` are left to the snapshots. */
export function generate(
  from: Repository,
  removals: readonly OwnerApprovedRemoval[] = approvedRemovals,
): Map<string, string> {
  for (const { surface } of removals) {
    assert.ok(
      surfaces.some(({ id }) => id === surface),
      `An approved removal names ${surface}, which is not a surface`,
    );
  }
  for (const file of from.list(`${indexFolder}/snapshots`)) {
    assert.ok(
      surfaces.some(({ id }) => snapshotFile(id) === file),
      `${file} is the snapshot of a surface that left the table`,
    );
  }

  const files = new Map<string, string>(sharedFiles());
  const rows: Snapshot[] = [];
  let total = 0;
  for (const surface of surfaces) {
    const file = `${indexFolder}/snapshots/${snapshotFile(surface.id)}`;
    const committed = from.read(file);
    const snapshot = contractSurface(
      surface,
      surface.items(from),
      committed === undefined ? undefined : (JSON.parse(committed) as Snapshot),
      removals,
    );
    const main = from.main?.(file);
    if (main !== undefined) {
      assertNextRevision(snapshot, JSON.parse(main) as Snapshot, file);
    }
    const text = document(snapshot);
    total += Buffer.byteLength(text);
    assert.ok(
      Buffer.byteLength(text) <= maxSnapshotBytes,
      `The snapshot of ${surface.id} is over ${String(maxSnapshotBytes)} bytes`,
    );
    files.set(file, text);
    rows.push({
      ...snapshot,
      items: snapshot.items.filter(({ key }) => !key.startsWith('member:')),
    });
  }
  const index = document({
    format: 'omniview.contract-index/v1',
    build: { owner: 'host', version: 'dev' },
    surfaces: rows,
  });
  assert.ok(total <= maxFolderBytes, `The snapshots are over ${String(maxFolderBytes)} bytes`);
  assert.ok(
    Buffer.byteLength(index) <= maxIndexBytes,
    `The index is over ${String(maxIndexBytes)} bytes`,
  );
  files.set(`${indexFolder}/index.json`, index);
  return files;
}
