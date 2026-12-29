// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { generate, repository, surfaces, type Repository } from './contract-index.ts';
import type { Snapshot } from './surface.ts';

const folder = 'backend/internal/contractindex';
const snapshotPath = (id: string): string => `${folder}/snapshots/${id.replace('/', '__')}.json`;

/** The repository with some of its files as `change` rewrites them. */
function withFile(path: string, change: (text: string) => string): Repository {
  return {
    ...repository,
    read(name) {
      const text = repository.read(name);
      return name === path && text !== undefined ? change(text) : text;
    },
  };
}

function committed(id: string): Snapshot {
  const text = repository.read(snapshotPath(id));
  expect(text, `no snapshot of ${id}`).toBeDefined();
  return JSON.parse(text ?? '{}') as Snapshot;
}

/** `text` without the one line that matches, which must be there. */
function without(line: RegExp): (text: string) => string {
  return (text) => {
    expect(text).toMatch(line);
    return text.replace(line, '');
  };
}

// A generation type-checks every report: seconds on a loaded machine. The limit only stops a hang.
describe('the host contract index', { timeout: 120_000 }, () => {
  it('holds exactly what the generator writes from the committed sources', () => {
    const files = generate(repository);
    expect([...files.keys()].sort()).toStrictEqual(
      [
        `${folder}/index.json`,
        ...surfaces.map(({ id }) => snapshotPath(id)),
        'packages/omniviewdev-vite-plugin/src/sharedSpecifiers.gen.ts',
        'ui-next/plugins/loader/specifiers.ts',
      ].sort(),
    );
    for (const [path, content] of files) {
      // Compared as a boolean: a failure names the file, not a megabyte of JSON.
      expect(repository.read(path) === content, `${path} differs: run contract:update`).toBe(true);
    }
    // Spread: a list that Node made is another realm's array to a test in a VM context.
    expect([...repository.list(`${folder}/snapshots`)].sort()).toStrictEqual(
      surfaces.map(({ id }) => `${id.replace('/', '__')}.json`).sort(),
    );
  });

  it("generates the shared list without an import, as the plugins read the host's file with Node", () => {
    expect(generate(repository).get('ui-next/plugins/loader/specifiers.ts')).not.toMatch(
      /^\s*import\b|\brequire\(|\bfrom '/m,
    );
  });

  it('lists what each role may import, and no development allowance', () => {
    expect(committed('host/extension-roles@1').items.map(({ key }) => key)).toStrictEqual([
      'import:features:@omniviewdev/runtime/ui/v2',
      'import:views:@omniviewdev/kit',
      'import:views:@omniviewdev/runtime/ui/v2',
      'import:views:react',
      'import:views:react/compiler-runtime',
      'import:views:react/jsx-runtime',
    ]);
  });

  it('writes the same bytes on every run', () => {
    const fresh: Repository = {
      ...repository,
      read: (name) => (name.startsWith(folder) ? undefined : repository.read(name)),
      list: () => [],
    };
    expect([...generate(fresh)]).toStrictEqual([...generate(fresh)]);
  });

  it.each([
    ['packages/kit/api/kit.api.md', /^export function DataTable[<(].*$/m, 'export:DataTable'],
    // A member of an object written inside a member.
    [
      'packages/omniviewdev-runtime/api/pages-v1.api.md',
      /; readonly accent\?: ShellAccent \| undefined(?= \};\r?\n {4}readonly rail)/,
      'member:ContributionV1.plugin.accent',
    ],
    // A member of a type that no entry exports. A union that names the type is the first to miss it.
    [
      'packages/omniviewdev-runtime/api/ui-extensions-v2.api.md',
      /(?<=\{\r?\n {4}readonly kind: 'view';\r?\n {4}.*\r?\n) {4}readonly optional\?: readonly string\[\];\r?\n/,
      '.optional from host/ui-extensions@2',
    ],
  ])('refuses a removal from %s: %s', (path, line, name) => {
    expect(() => generate(withFile(path, without(line)))).toThrow(name);
  });

  it('refuses a new required member on a type a plugin produces', () => {
    const add = (member: string) =>
      withFile('packages/omniviewdev-runtime/api/pages-v1.api.md', (text) => {
        const next = text.replace(/^export type ContributionV1 = \{\r?\n/m, `$&    ${member};\n`);
        expect(next).not.toBe(text);
        return next;
      });
    expect(() => generate(add('readonly added: string'))).toThrow('member:ContributionV1.added');
    expect(() => generate(add('readonly added?: string'))).not.toThrow();
  });

  const kit = 'packages/kit/api/kit.api.md';
  const runtime = 'packages/omniviewdev-runtime/api/ui-v2.api.md';
  const pages = 'packages/omniviewdev-runtime/api/pages-v1.api.md';

  /** A piece of a report as it may be wrapped: a report keeps the line breaks of the source it was made from. */
  const wrapped = (piece: string): RegExp =>
    new RegExp(
      (piece.match(/\w+|[^\w\s]/g) ?? []).map((token) => token.replace(/\W/, '\\$&')).join('\\s*'),
    );

  /** `file` with `text`, which must be there, replaced. */
  const replaced = (file: string, text: string | RegExp, by: string): Repository =>
    withFile(file, (source) => {
      const next = source.replace(typeof text === 'string' ? wrapped(text) : text, by);
      expect(next, `${String(text)} is not in ${file}`).not.toBe(source);
      return next;
    });

  it.each([
    [
      kit,
      "'errors' | 'warnings' | 'info', readonly ThemeContrastDiagnostic",
      "'errors' | 'warnings', readonly ThemeContrastDiagnostic",
      'member:ThemeAdmissionIssue.report.info',
    ],
    [
      runtime,
      "graphVisuals?: Pick<VisualReader, 'get'>",
      'graphVisuals?: Pick<VisualReader, never>',
      '.graphVisuals.get from host/ui-runtime@2',
    ],
  ])(
    'refuses the removal of a member that only a mapped type names, inside another shape: %s',
    (file, text, by, key) => {
      expect(() => generate(replaced(file, text, by))).toThrow(key);
    },
  );

  it.each([
    [
      "a member picked from the kit's type",
      "'disabledReason' | 'busy'> & {",
      "'disabledReason' | 'busy' | 'menu'> & {",
    ],
    [
      'a member of a Partial',
      'readonly plugin: { readonly name: string;',
      'readonly plugin: Partial<{ readonly added: string }> & { readonly name: string;',
    ],
  ])('reads optionality from the resolved property: %s', (_, text, by) => {
    expect(() => generate(replaced(pages, text, by))).not.toThrow();
  });

  it('lists of a projection only what it keeps', () => {
    const keys = committed('host/ui-contribution@1')
      .items.map(({ key }) => key)
      .filter((key) => key.startsWith('member:PaletteResourceAddressV1.'));
    expect(keys).toStrictEqual(
      ['id', 'provider', 'scope', 'scope.dimension', 'scope.value', 'type'].map(
        (name) => `member:PaletteResourceAddressV1.${name}`,
      ),
    );
    expect(() =>
      generate(replaced(pages, "'provider' | 'type' | 'id'> & {", "'provider' | 'type'> & {")),
    ).toThrow('member:PaletteResourceAddressV1.id');
    const partial =
      "readonly plugin: Partial<Record<'branding', string>> & { readonly name: string;";
    expect(() =>
      generate(replaced(pages, 'readonly plugin: { readonly name: string;', partial)),
    ).not.toThrow();
  });

  it.each([
    'PaletteResourceAddressV1',
    'LogOpenOptionsV1',
    'LogSourceQueryV1',
    'LogSourceFilterV1',
  ])('lets %s, which only the host builds, gain a required member', (name) => {
    const opening = new RegExp(`^export type ${name} =[^{;]*\\{`, 'm');
    expect(() =>
      generate(replaced(pages, opening, '$&    readonly added: string;\n')),
    ).not.toThrow();
  });

  it.each(['LogSourceSelectionV1', 'LogSourceRuleV1'])(
    'refuses a new required member of %s, which a plugin builds too',
    (name) => {
      const opening = new RegExp(`^export type ${name} =[^{;]*\\{`, 'm');
      expect(() => generate(replaced(pages, opening, '$&    readonly added: string;\n'))).toThrow(
        `member:${name}.added`,
      );
    },
  );

  it('lets a scope selection, which only the host builds, gain a required member in a branch', () => {
    expect(() =>
      generate(
        replaced(
          pages,
          "readonly match: 'any' }",
          "readonly match: 'any'; readonly added: string }",
        ),
      ),
    ).not.toThrow();
  });

  it('refuses a member that one branch of a union newly requires, though another branch had the name', () => {
    const ready = /\{ readonly kind: 'ready' \}(?=\r?\n\/\*\*\r?\n\* A read failed)/;
    expect(() =>
      generate(replaced(pages, ready, "{ readonly kind: 'ready'; readonly message: string }")),
    ).toThrow('member:ListSourceState[kind=ready].message');
    expect(() =>
      generate(replaced(pages, ready, "{ readonly kind: 'ready'; readonly message?: string }")),
    ).not.toThrow();
  });

  it('lets a union gain a branch with a required member of its own, and refuses the same member on a branch it had', () => {
    const ready = /\{ readonly kind: 'ready' \}(?=\r?\n\/\*\*\r?\n\* A read failed)/;
    const added = "{ readonly kind: 'added'; readonly addedMs: number }";
    expect(() => generate(replaced(pages, ready, `$& | ${added}`))).not.toThrow();
    expect(() =>
      generate(replaced(pages, /^export type DetailSection =\s*(?:\|\s*)?/m, `$&${added} | `)),
    ).not.toThrow();
    // The new branch excuses its own member, and not the one an older branch takes on with it.
    expect(() =>
      generate(
        replaced(pages, ready, `{ readonly kind: 'ready'; readonly addedMs: number } | ${added}`),
      ),
    ).toThrow(/New required member member:ListSourceState\S*\.addedMs/);
    // A type that had no branches was one shape, which its plugins still build.
    expect(() =>
      generate(
        replaced(
          pages,
          /^export type DetailIdentity = \{[^}]*\}/m,
          "export type DetailIdentity = { readonly kind: 'a'; readonly name: string; readonly facets?: readonly string[] } | { readonly kind: 'b'; readonly name: string }",
        ),
      ),
    ).toThrow('member:DetailIdentity.kind');
  });

  it('lets the host supply more, and refuses only what a plugin must now supply', () => {
    const inHost = /^export type ColumnLayoutsHostV1 = \{\r?\n/m;
    expect(() =>
      generate(replaced(pages, inHost, '$&    readonly added: () => void;\n')),
    ).not.toThrow();
    // The same host object: what a plugin passes to one of its functions is the plugin's to supply.
    expect(() =>
      generate(
        replaced(
          pages,
          'readonly clearAll?: boolean | undefined',
          'readonly clearAll?: boolean | undefined; readonly added: string',
        ),
      ),
    ).toThrow('member:ConnectionSettingsV1.write.(1).added');
  });

  it('refuses items of a revision that main has with other content', () => {
    const path = snapshotPath('host/kit@0');
    const main = (change: (snapshot: Snapshot) => Snapshot): Repository => ({
      ...repository,
      main: (name) => (name === path ? JSON.stringify(change(committed('host/kit@0'))) : undefined),
    });
    expect(() => generate(main((snapshot) => snapshot))).not.toThrow();
    // Main is ahead: this branch adds nothing to it.
    expect(() =>
      generate(
        main((snapshot) => ({
          ...snapshot,
          revision: snapshot.revision + 1,
          digest: 'sha256:other',
        })),
      ),
    ).not.toThrow();
    // Main took the same revision for other items.
    expect(() =>
      generate(
        main((snapshot) => ({
          ...snapshot,
          items: snapshot.items.slice(1),
          digest: 'sha256:other',
        })),
      ),
    ).toThrow(
      `main already has revision ${String(committed('host/kit@0').revision)} of host/kit@0 with other content. Rebase onto main, take its backend/internal/contractindex/snapshots/host__kit@0.json unchanged, run api:update, then contract:update; the result has the next revision.`,
    );
  });

  it('refuses a new required member of the manifest schema', () => {
    const add = (required: boolean) =>
      withFile(
        'packages/omniviewdev-runtime/src/ui/extensions/extensions.v2.schema.json',
        (text) => {
          const schema = JSON.parse(text) as {
            $defs: { Point: { required: string[]; properties: Record<string, unknown> } };
          };
          schema.$defs.Point.properties.added = { type: 'string' };
          if (required) {
            schema.$defs.Point.required.push('added');
          }
          return JSON.stringify(schema);
        },
      );
    expect(() => generate(add(true))).toThrow('key:points[].added');
    expect(() => generate(add(false))).not.toThrow();
  });

  it('refuses a snapshot of a surface that left the table, and a removal recorded for one', () => {
    const extra: Repository = {
      ...repository,
      list: (dir) => [...repository.list(dir), 'host__gone@1.json'],
    };
    expect(() => generate(extra)).toThrow('host__gone@1.json');
    const entry = { surface: 'host/gone@1', exports: ['x'], pr: 1, reason: 'Gone.', revision: 1 };
    expect(() => generate(repository, [entry])).toThrow('host/gone@1');
  });

  it('lists the exports of each React module the host serves, and its default', () => {
    expect(committed('host/react-compiler-runtime@19').items.map(({ key }) => key)).toStrictEqual([
      'export:c',
      'export:default',
    ]);
    expect(committed('host/react-jsx-runtime@19').items.map(({ key }) => key)).toStrictEqual([
      'export:Fragment',
      'export:default',
      'export:jsx',
      'export:jsxs',
    ]);
    expect(committed('host/react@19').items.map(({ key }) => key)).toEqual(
      expect.arrayContaining(['export:useState', 'export:default']),
    );
  });
});
