// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { generate, repository, surfaces, type Repository } from './contract-index.ts';
import { itemsDigest, type Snapshot } from './surface.ts';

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

describe('the host contract index', () => {
  it('holds exactly what the generator writes from the committed sources', () => {
    const files = generate(repository);
    expect([...files.keys()].sort()).toStrictEqual([
      `${folder}/index.json`,
      ...surfaces.map(({ id }) => snapshotPath(id)),
    ].sort());
    for (const [path, content] of files) {
      // Compared as a boolean: a failure names the file, not a megabyte of JSON.
      expect(repository.read(path) === content, `${path} differs: run contract:update`).toBe(true);
    }
    // Spread: a list that Node made is another realm's array to a test in a VM context.
    expect([...repository.list(`${folder}/snapshots`)].sort()).toStrictEqual(
      surfaces.map(({ id }) => `${id.replace('/', '__')}.json`).sort(),
    );
  });

  it('writes the same bytes on every run', () => {
    const fresh: Repository = { ...repository, read: (name) => (name.startsWith(folder) ? undefined : repository.read(name)), list: () => [] };
    expect([...generate(fresh)]).toStrictEqual([...generate(fresh)]);
  });

  it('keeps every item of the runtime snapshot it replaces, with its revision', () => {
    // The 1573 items of host-ui-runtime@2.json at revision 18, as the digest of the file that moved here.
    const before = committed('host/ui-runtime@2').items.filter(({ since }) => since <= 18);
    expect(before).toHaveLength(1573);
    expect(itemsDigest(before)).toBe('sha256:c52b25cc14f4b78dffa7aa45103b992fd552a2e78911b1ceb3a104346a83e494');
  });

  it.each([
    ['packages/kit/api/kit.api.md', /^export function DataTable[<(].*$/m, 'export:DataTable'],
    // A member of an object written inside a member.
    ['packages/omniviewdev-runtime/api/pages-v1.api.md', /; readonly accent\?: ShellAccent \| undefined(?= \};\r?\n {4}readonly rail)/, 'member:ContributionV1.plugin.accent'],
    // A member of a type that no entry exports. A union that names the type is the first to miss it.
    ['packages/omniviewdev-runtime/api/ui-extensions-v1.api.md', /(?<=\{\r?\n {4}readonly kind: 'view';\r?\n(?: {4}.*\r?\n){2}) {4}readonly read\?: ReadRef;\r?\n/, 'Definition.read from host/ui-extensions@1'],
  ])('refuses a removal from %s: %s', (path, line, name) => {
    expect(() => generate(withFile(path, without(line)))).toThrow(name);
  });

  it('refuses a new required member on a type a plugin produces', () => {
    const add = (member: string) => withFile('packages/omniviewdev-runtime/api/pages-v1.api.md', (text) => {
      const next = text.replace(/^export type ContributionV1 = \{\r?\n/m, `$&    ${member};\n`);
      expect(next).not.toBe(text);
      return next;
    });
    expect(() => generate(add('readonly added: string'))).toThrow('member:ContributionV1.added');
    expect(() => generate(add('readonly added?: string'))).not.toThrow();
  });

  it('refuses a new required member of the manifest schema', () => {
    const add = (required: boolean) => withFile('packages/omniviewdev-runtime/src/ui/extensions/extensions.v1.schema.json', (text) => {
      const schema = JSON.parse(text) as { $defs: { Point: { required: string[]; properties: Record<string, unknown> } } };
      schema.$defs.Point.properties.added = { type: 'string' };
      if (required) {
        schema.$defs.Point.required.push('added');
      }
      return JSON.stringify(schema);
    });
    expect(() => generate(add(true))).toThrow('key:points[].added');
    expect(() => generate(add(false))).not.toThrow();
  });

  it('refuses a snapshot of a surface that left the table, and a removal recorded for one', () => {
    const extra: Repository = { ...repository, list: (dir) => [...repository.list(dir), 'host__gone@1.json'] };
    expect(() => generate(extra)).toThrow('host__gone@1.json');
    const entry = { surface: 'host/gone@1', exports: ['x'], pr: 1, reason: 'Gone.', revision: 1 };
    expect(() => generate(repository, [entry])).toThrow('host/gone@1');
  });

  it('lists the exports of each React module the host serves, and its default', () => {
    expect(committed('host/react-compiler-runtime@19').items.map(({ key }) => key)).toStrictEqual(['export:c', 'export:default']);
    expect(committed('host/react-jsx-runtime@19').items.map(({ key }) => key)).toStrictEqual(['export:Fragment', 'export:default', 'export:jsx', 'export:jsxs']);
    expect(committed('host/react@19').items.map(({ key }) => key)).toEqual(expect.arrayContaining(['export:useState', 'export:default']));
  });
});
