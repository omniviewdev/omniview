import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  realpathSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, before, test } from 'node:test';
import { build } from 'vite';
import { omniviewBundleV1 } from '../src/index';
import { compile, modulesOf, packOwnerContract, peerProject } from './fixtures/extension-pair';

const base = realpathSync(mkdtempSync(path.join(tmpdir(), 'omniview facts ')));
const packed = realpathSync(mkdtempSync(path.join(tmpdir(), 'omniview facts packed ')));
after(() => {
  rmSync(base, { recursive: true, force: true });
  rmSync(packed, { recursive: true, force: true });
});
before(() => packOwnerContract(packed, '1.0.0', 'original'));

const write = (file: string, text: string) => {
  mkdirSync(path.dirname(file), { recursive: true });
  writeFileSync(file, text);
};
const read = (file: string) => readFileSync(file, 'utf8');
const installed = (name: string, version: string, files: Record<string, string>) => {
  write(
    path.join(base, 'node_modules', name, 'package.json'),
    JSON.stringify({ name, version, type: 'module', exports: { '.': './index.js', './*': './*' } }),
  );
  for (const [file, text] of Object.entries(files))
    write(path.join(base, 'node_modules', name, file), text);
};

/** A host index as the runtime package carries it: a row and a snapshot for each surface, with `since` values the tests read back. */
const surfaces: ReadonlyArray<
  readonly [
    id: string,
    native: string,
    kind: readonly string[],
    items: ReadonlyArray<readonly [string, number]>,
  ]
> = [
  [
    'host/kit@0',
    '@omniviewdev/kit',
    ['ts', 'shared-module'],
    [
      ['export:Text', 0],
      ['export:Newer', 3],
      ['export:Older', 1],
    ],
  ],
  [
    'host/react@19',
    'react',
    ['shared-module'],
    [
      ['export:useState', 0],
      ['export:default', 0],
    ],
  ],
  ['host/react-jsx-runtime@19', 'react/jsx-runtime', ['shared-module'], [['export:jsx', 0]]],
  [
    'host/ui-runtime@2',
    '@omniviewdev/runtime/ui/v2',
    ['ts', 'shared-module'],
    [['export:useResource', 7]],
  ],
  [
    'host/ui-contribution@1',
    '@omniviewdev/runtime/ui/pages/v1',
    ['ts'],
    [
      ['export:ContributionV1', 0],
      ['member:ContributionV1.plugin', 0],
      ['member:ContributionV1.plugin.name', 0],
      ['member:ContributionV1.plugin.accent', 2],
      ['member:ContributionV1.home', 0],
      ['member:ContributionV1.landing', 4],
      ['member:ContributionV1.pages', 0],
      ['member:ContributionV1.pages[kind=custom].kind', 0],
      ['member:ContributionV1.pages[kind=custom].title', 1],
      ['member:ContributionV1.pages[kind=custom].icon', 3],
      ['member:ContributionV1.pages[kind=custom].Body', 0],
      ['member:ContributionV1.pages[kind=detail].kind', 0],
      ['member:ContributionV1.pages[kind=detail].usePage', 0],
      ['member:ContributionV1.pages[kind=detail].load', 0],
      ['member:ContributionV1.pages[kind=detail].usePrefetch', 9],
      ['member:DetailPage.sections', 0],
      ['member:DetailPage.note', 5],
      ['member:Section.id', 0],
      ['member:Section.action', 6],
      ['member:Section.count', 8],
      ['member:ContributionV1.extra', 30],
    ],
  ],
  [
    'host/ui-extensions@2',
    '@omniviewdev/runtime/ui/extensions/v2',
    ['ts', 'protocol'],
    [
      ['export:definePlugin', 2],
      ['export:OfferInput', 5],
    ],
  ],
  [
    'host/extension-manifest@2',
    'extensions.v2.json',
    ['schema'],
    [
      ['key:id', 0],
      ['key:offers', 0],
      ['key:offers[].id', 4],
      ['key:offers[].label', 1],
    ],
  ],
  [
    'host/extension-roles@1',
    'extension role modules',
    ['ts'],
    [
      ['import:views:react/jsx-runtime', 0],
      ['import:views:react', 0],
      ['import:views:@omniviewdev/kit', 0],
    ],
  ],
  [
    'host/css-tokens@1',
    '--ov-* custom properties',
    ['css'],
    [
      ['token:--ov-accent', 0],
      ['token:--ov-text', 6],
      ['layer:ov.plugin', 2],
    ],
  ],
];
const contract: Record<string, string> = {
  'contract/index.json': JSON.stringify({
    format: 'omniview.contract-index/v1',
    surfaces: surfaces.map(([id, native, kind]) => ({ id, native, kind })),
  }),
};
for (const [id, , , items] of surfaces) {
  contract[`contract/snapshots/${id.replace('/', '__')}.json`] = JSON.stringify({
    id,
    items: items.map(([key, since]) => ({ key, since })),
  });
}

installed('@omniviewdev/runtime', '1.2.3', {
  ...contract,
  'index.js': '',
  'pages-v1/index.d.ts': `export type Section = { readonly id: string; readonly action?: string; readonly count?: number };
export type DetailPage = { readonly sections: readonly Section[]; readonly note?: string };
export type PageV1 =
  | { readonly kind: 'custom'; readonly title: string; readonly icon?: string; readonly Body: () => unknown }
  | { readonly kind: 'detail'; readonly usePage: () => DetailPage; readonly usePrefetch?: () => void; readonly load?: () => Promise<DetailPage> };
export type ContributionV1 = {
  readonly plugin: { readonly name: string; readonly accent?: string };
  readonly home: string;
  readonly landing?: string;
  readonly pages: Readonly<Record<string, PageV1>>;
};
`,
  'dist/ui/extensions/v2.js': 'export const definePlugin = (value) => value;',
  'ui/v2.js': 'export const useResource = 1;',
});
write(
  path.join(base, 'node_modules/@omniviewdev/runtime/package.json'),
  JSON.stringify({
    name: '@omniviewdev/runtime',
    version: '1.2.3',
    type: 'module',
    exports: {
      '.': './index.js',
      './ui/extensions/v2': './dist/ui/extensions/v2.js',
      './ui/pages/v1': { types: './pages-v1/index.d.ts' },
      './*': './*',
    },
  }),
);
installed('@omniviewdev/kit', '1.2.4', {
  'index.js':
    'export const Text = 1; export const Newer = 2; export const Older = 3; export const Unlisted = 4;',
});
installed('react', '19.0.0', {
  'index.js': 'export const useState = 1; export default { useState };',
});
installed('widgets', '1.0.0', { 'index.js': "export * from 'react';" });

const contribution = 'export const contributionV1 = {};\n';

/** A plugin's `ui/` project, of the plugin `acme`. */
function project(entry: string, files: Record<string, string> = {}): string {
  const root = path.join(mkdtempSync(path.join(base, 'plugin-')), 'ui');
  write(path.join(root, '../plugin.yaml'), 'id: acme\nname: Acme\n');
  write(path.join(root, 'src/entry.ts'), entry);
  for (const [file, text] of Object.entries(files)) write(path.join(root, file), text);
  return root;
}

async function bundle(root: string, options: Parameters<typeof omniviewBundleV1>[0] = {}) {
  await build({
    root,
    configFile: false,
    publicDir: false,
    logLevel: 'silent',
    plugins: [omniviewBundleV1(options)],
    build: { minify: false, reportCompressedSize: false },
  });
}

type Facts = {
  format: string;
  pluginId: string;
  built: Record<string, string>;
  files: Array<{ path: string; sha256: string }>;
  uses: Array<{ surface: string; required: number; items: string[] }>;
};
const factsFile = (root: string) => path.join(root, 'dist/ui-facts.json');
const facts = (root: string): Facts => JSON.parse(read(factsFile(root))) as Facts;
const use = (root: string, surface: string) =>
  facts(root).uses.find((entry) => entry.surface === surface);
const sha = (file: string) => createHash('sha256').update(readFileSync(file)).digest('hex');

async function built(entry: string, files: Record<string, string> = {}) {
  const root = project(entry, files);
  await bundle(root);
  return root;
}

test('the facts name the plugin, what built it and every file under assets with its digest', async () => {
  const root = await built(contribution);
  const written = facts(root);
  assert.equal(written.format, 'omniview.ui-facts/v1');
  assert.equal(written.pluginId, 'acme');
  assert.deepEqual([written.built.runtime, written.built.kit], ['1.2.3', '1.2.4']);
  assert.match(written.built.vitePreset ?? '', /^\d+\.\d+\.\d+/);
  assert.deepEqual(written.files, [
    { path: 'assets/entry.js', sha256: sha(path.join(root, 'dist/assets/entry.js')) },
  ]);
  assert.ok(
    !existsSync(path.join(root, 'dist/assets/ui-facts.json')),
    'the file is beside assets, which the host serves',
  );
  assert.ok(read(factsFile(root)).endsWith('}\n'));
});

test('a file of the public folder that lands under assets is listed, and a file beside assets is not', async () => {
  const root = project(contribution, {
    'public/assets/brand.svg': '<svg/>',
    'public/robots.txt': 'x',
  });
  await build({ root, configFile: false, logLevel: 'silent', plugins: [omniviewBundleV1()] });
  assert.deepEqual(
    facts(root).files.map((file) => file.path),
    ['assets/brand.svg', 'assets/entry.js'],
  );
});

test('the names imported from a shared module are its items, and the revision is the highest since', async () => {
  const root = await built(
    `import { Newer, Older } from '@omniviewdev/kit';\nimport React, { useState } from 'react';\n${contribution}export const used = [Newer, Older, useState, React];`,
  );
  assert.deepEqual(use(root, 'host/kit@0'), {
    surface: 'host/kit@0',
    required: 3,
    items: ['export:Newer', 'export:Older'],
  });
  assert.deepEqual(use(root, 'host/react@19'), {
    surface: 'host/react@19',
    required: 0,
    items: ['export:default', 'export:useState'],
  });
});

test('a namespace import and a dynamic import list the surface and add no item', async () => {
  const root = await built(
    `import * as kit from '@omniviewdev/kit';\n${contribution}export const all = Object.keys(kit);\nexport const load = () => import('react');`,
  );
  assert.deepEqual(use(root, 'host/kit@0'), { surface: 'host/kit@0', required: 0, items: [] });
  assert.deepEqual(use(root, 'host/react@19'), {
    surface: 'host/react@19',
    required: 0,
    items: [],
  });
});

test('a name that the shipped index has not fails the build', async () => {
  const root = project(
    `import { Unlisted } from '@omniviewdev/kit';\n${contribution}export const used = Unlisted;`,
  );
  await assert.rejects(bundle(root), /Unlisted.*@omniviewdev\/kit/s);
  assert.ok(!existsSync(factsFile(root)));
});

for (const [what, entry] of [
  ['in the page', `export * from '@omniviewdev/kit';\n${contribution}`],
  ['through a library compiled in', `export * from 'widgets';\n${contribution}`],
] as const) {
  test(`export * from a shared module ${what} fails the build`, async () => {
    const root = project(entry);
    await assert.rejects(bundle(root, { bundle: ['widgets'] }), /export \* from/);
    assert.ok(!existsSync(factsFile(root)));
  });
}

test('the contribution export names its contract', async () => {
  const root = await built(contribution);
  assert.deepEqual(use(root, 'host/ui-contribution@1'), {
    surface: 'host/ui-contribution@1',
    required: 0,
    items: [],
  });
});

test("values that the plugin's own source imports from the extension SDK are items; types are not", async () => {
  const root = await built(
    `import { definePlugin, type OfferInput } from '@omniviewdev/runtime/ui/extensions/v2';\n${contribution}export const plugin = definePlugin({} as OfferInput);`,
  );
  assert.deepEqual(use(root, 'host/ui-extensions@2'), {
    surface: 'host/ui-extensions@2',
    required: 2,
    items: ['export:definePlugin'],
  });
});

test('a token with no fallback and the plugin layer are items; a token with a fallback or of the plugin is not', async () => {
  const root = await built(
    `import './style.css';\n${contribution}export const style = { color: 'var(--ov-text)' };`,
    {
      'src/style.css':
        '.acme { color: var( --ov-accent ); border-color: var(--ov-missing); margin: var(--ov-gap, 4px); padding: var(--acme-x); }',
    },
  );
  assert.deepEqual(use(root, 'host/css-tokens@1'), {
    surface: 'host/css-tokens@1',
    required: 6,
    items: ['layer:ov.plugin', 'token:--ov-accent', 'token:--ov-text'],
  });
});

test('a build with no evidence of a surface does not list it', async () => {
  assert.deepEqual(
    facts(await built(contribution)).uses.map((entry) => entry.surface),
    ['host/ui-contribution@1'],
  );
});

test('two builds of one source write the same bytes, in another directory too', async () => {
  const entry = `import './style.css';\nimport { Older, Newer, Text } from '@omniviewdev/kit';\nimport { useState } from 'react';\n${contribution}export const used = [Text, Newer, Older, useState];`;
  const files = { 'src/style.css': '.acme { color: var(--ov-accent); }' };
  const [one, two] = [await built(entry, files), await built(entry, files)];
  assert.equal(read(factsFile(one)), read(factsFile(two)));
  await bundle(one);
  assert.equal(read(factsFile(one)), read(factsFile(two)));
});

test('a build that fails leaves no facts of an earlier one', async () => {
  const root = await built(contribution);
  write(path.join(root, 'src/entry.ts'), "import 'nowhere';\n");
  await assert.rejects(bundle(root));
  assert.ok(!existsSync(factsFile(root)));
});

test('a plugin id that the facts cannot hold fails the build', async () => {
  const root = project(contribution);
  write(path.join(root, '../plugin.yaml'), `id: ${'a'.repeat(64)}\n`);
  await assert.rejects(bundle(root), /plugin id/);
});

test('a runtime that carries no index fails the build, and says so', async () => {
  const root = project(contribution);
  write(
    path.join(root, 'node_modules/@omniviewdev/runtime/package.json'),
    JSON.stringify({ name: '@omniviewdev/runtime', version: '0.0.1', exports: { './*': './*' } }),
  );
  await assert.rejects(bundle(root), /host index/);
});

const taken = `import { definePlugin } from '@omniviewdev/runtime/ui/extensions/v2';\n${contribution}export const plugin = definePlugin({});`;

test('a project reached through a link lists what its modules take of the extension SDK', async () => {
  const root = project(taken);
  const linked = path.join(
    path.dirname(path.dirname(root)),
    `linked ${path.basename(path.dirname(root))}`,
  );
  symlinkSync(path.dirname(root), linked);
  await bundle(path.join(linked, 'ui'));
  assert.deepEqual(use(root, 'host/ui-extensions@2')?.items, ['export:definePlugin']);
});

test('a page whose entry is outside src lists what it takes of the extension SDK', async () => {
  const root = project(contribution, { 'page/entry.ts': taken });
  await bundle(root, { entry: 'page/entry.ts' });
  assert.deepEqual(use(root, 'host/ui-extensions@2')?.items, ['export:definePlugin']);
});

test('a module that no chunk holds code of takes nothing', async () => {
  const root = await built(`import './unused';\n${contribution}`, {
    'src/unused.ts':
      "import { definePlugin } from '@omniviewdev/runtime/ui/extensions/v2';\nexport const never = () => definePlugin({});\n",
  });
  assert.equal(use(root, 'host/ui-extensions@2'), undefined);
});

test('a slash and a star in a string hide none of the code that follows', async () => {
  const root = await built(
    `${contribution}export const accept = ['image/*'];\nexport const style = { color: 'var(--ov-accent)' };\nexport const any = '*/*';\nexport const bordered = (width: string) => \`\${width} solid var(--ov-text)\`;`,
  );
  assert.deepEqual(use(root, 'host/css-tokens@1')?.items, ['token:--ov-accent', 'token:--ov-text']);
});

test('a token in a comment of a stylesheet or of the code is not read', async () => {
  const root = await built(
    `import './style.css';\n${contribution}// var(--ov-text)\n/* var(--ov-text) */`,
    {
      'src/style.css':
        '/* color: var(--ov-text); */\n.acme::after { content: "/*"; color: var(--ov-accent); }\n.other::after { content: "*/"; }',
    },
  );
  assert.deepEqual(use(root, 'host/css-tokens@1')?.items, ['layer:ov.plugin', 'token:--ov-accent']);
});

test('a build with a descriptor lists the extension files, its manifest keys and what its role modules import', async () => {
  const root = peerProject(packed);
  await compile(root, () => omniviewBundleV1());
  const assets = path.join(root, 'package-output/assets');
  const written = JSON.parse(read(path.join(root, 'package-output/ui-facts.json'))) as Facts;
  assert.deepEqual(
    written.files,
    readdirSync(assets)
      .sort()
      .map((name) => ({ path: `assets/${name}`, sha256: sha(path.join(assets, name)) })),
  );
  assert.deepEqual(
    written.files.map((file) => file.path),
    ['assets/extensions.js', 'assets/extensions.v2.json', 'assets/views.js'],
  );
  const surface = (id: string) => written.uses.find((entry) => entry.surface === id);
  assert.ok(
    surface('host/extension-manifest@2')?.items.includes('key:offers[].action.confirm.title'),
  );
  assert.ok(surface('host/extension-roles@1')?.items.includes('import:views:react/jsx-runtime'));
  assert.ok(surface('host/ui-extensions@2')?.items.includes('export:definePlugin'));
  assert.ok(
    surface('host/react-jsx-runtime@19')?.items.includes('export:jsx'),
    'what a role module imports is used of that module too',
  );
  assert.equal(modulesOf(packed).length > 0, true);
});

const members = (root: string) => use(root, 'host/ui-contribution@1')?.items;
const pagesV1 = "import type { ContributionV1 } from '@omniviewdev/runtime/ui/pages/v1';\n";

test('a member that the plugin writes is an item with its since; one it does not write is not', async () => {
  const written = `{ plugin: { name: 'a', accent: 'blue' }, home: 'h', landing: 'h', pages: {} }`;
  for (const entry of [
    `export const contributionV1 = ${written};`,
    `${pagesV1}export const contributionV1: ContributionV1 = ${written};`,
    `${pagesV1}export const contributionV1 = ${written} satisfies ContributionV1;`,
    `const contribution = ${written};\nexport { contribution as contributionV1 };`,
  ]) {
    const root = await built(entry);
    assert.deepEqual(
      use(root, 'host/ui-contribution@1'),
      {
        surface: 'host/ui-contribution@1',
        required: 4,
        items: [
          'member:ContributionV1.home',
          'member:ContributionV1.landing',
          'member:ContributionV1.pages',
          'member:ContributionV1.plugin',
          'member:ContributionV1.plugin.accent',
          'member:ContributionV1.plugin.name',
        ],
      },
      entry,
    );
  }
});

test('the pages, what their functions return and a file of the contribution are walked, each branch under its tag', async () => {
  const root = await built("export { contributionV1 } from './contribution';", {
    'src/contribution.ts': `const sections = [{ id: 'a', action: 'x' }, { id: 'b' }];
export const contributionV1 = {
  plugin: { name: 'a' },
  home: 'h',
  pages: {
    h: { kind: 'custom' as const, title: 't', Body: () => null },
    d: { kind: 'detail' as const, usePage: () => ({ sections, note: 'n' }) },
  },
};`,
  });
  const items = members(root) ?? [];
  for (const item of [
    'member:ContributionV1.pages[kind=custom].title',
    'member:ContributionV1.pages[kind=detail].usePage',
    'member:DetailPage.note',
    'member:DetailPage.sections',
    'member:Section.action',
  ]) {
    assert.ok(items.includes(item), `${item} is missing from ${items.join(' ')}`);
  }
  for (const item of [
    'member:ContributionV1.pages[kind=custom].icon',
    'member:ContributionV1.pages[kind=detail].usePrefetch',
    'member:Section.count',
  ]) {
    assert.ok(!items.includes(item), `${item} was not written`);
  }
  assert.equal(use(root, 'host/ui-contribution@1')?.required, 6);
});

test("an extra property of the author's, a same name on another object and an any value add nothing", async () => {
  const extra = await built(
    `export const contributionV1 = { home: 'h', extra: 1 };\nexport const other = { landing: 'x', plugin: { accent: 'y' } };`,
  );
  assert.deepEqual(members(extra), ['member:ContributionV1.home']);
  const untyped = await built(`export const contributionV1 = JSON.parse('{"landing":"x"}');`);
  assert.deepEqual(members(untyped), []);
});

test('a type error does not fail the build', async () => {
  const root = await built(
    `${pagesV1}export const contributionV1: ContributionV1 = { home: 5, landing: 'x' };`,
  );
  assert.deepEqual(members(root), ['member:ContributionV1.home', 'member:ContributionV1.landing']);
});

test("the members of a value that the author did not write, such as what a call gives, are not the plugin's", async () => {
  const root =
    await built(`${pagesV1}import type { DetailPage } from '@omniviewdev/runtime/ui/pages/v1';
declare const host: { page(): DetailPage };
export const contributionV1 = { pages: { d: { kind: 'detail' as const, usePage: () => host.page() } } } satisfies Partial<ContributionV1>;`);
  assert.deepEqual(members(root), [
    'member:ContributionV1.pages',
    'member:ContributionV1.pages[kind=detail].kind',
    'member:ContributionV1.pages[kind=detail].usePage',
  ]);
});

test('a contribution spread from another is what both write', async () => {
  const root = await built("export { contributionV1 } from './more';", {
    'src/base.ts': "export const base = { plugin: { name: 'a' }, home: 'h' };",
    'src/more.ts':
      "import { base } from './base';\nexport const contributionV1 = { ...base, landing: 'h' };",
  });
  assert.deepEqual(members(root), [
    'member:ContributionV1.home',
    'member:ContributionV1.landing',
    'member:ContributionV1.plugin',
    'member:ContributionV1.plugin.name',
  ]);
});

test('a contribution that takes from a file of JSX is read with no tsconfig that says how', async () => {
  const root = await built("export { contributionV1 } from './more';", {
    'src/base.tsx': "export const base = { home: 'h' };",
    'src/more.ts':
      "import { base } from './base';\nexport const contributionV1 = { ...base, landing: 'h' };",
  });
  assert.deepEqual(members(root), ['member:ContributionV1.home', 'member:ContributionV1.landing']);
});

const typed =
  "import type { ContributionV1, DetailPage, PageV1, Section } from '@omniviewdev/runtime/ui/pages/v1';\n";
const detail = (item: string) => `member:ContributionV1.pages[kind=detail].${item}`;

test('a value is followed through a const that has an annotation or satisfies a type', async () => {
  for (const entry of [
    `${typed}const whole: ContributionV1 = { plugin: { name: 'a' }, home: 'h', landing: 'h', pages: {} };\nexport const contributionV1 = whole;`,
    `${typed}const landing = { landing: 'h' } satisfies Partial<ContributionV1>;\nconst whole: Partial<ContributionV1> = landing;\nexport const contributionV1 = whole;`,
  ]) {
    const root = await built(entry);
    assert.equal(use(root, 'host/ui-contribution@1')?.required, 4, entry);
  }
});

test("a value is followed through what a function of the plugin's own modules returns, with what it was given", async () => {
  const root = await built("export { contributionV1 } from './more';", {
    'src/pages.ts': `${typed}export function page(usePrefetch: () => void): PageV1 { return { kind: 'detail', usePage: () => ({ sections: [] }), usePrefetch }; }
export const wrapped = <T extends PageV1>(inner: T): PageV1 => { return { ...inner }; };`,
    'src/more.ts':
      "import { page, wrapped } from './pages';\nexport const contributionV1 = { pages: { d: wrapped(page(() => {})) } };",
  });
  assert.ok(members(root)?.includes(detail('usePrefetch')), members(root)?.join(' ') ?? '');
  assert.equal(use(root, 'host/ui-contribution@1')?.required, 9);
});

test('spreads, elements, computed keys and generated records are followed', async () => {
  const root = await built(`${typed}const ICON = 'icon';
const extra: { readonly icon?: string } = { [ICON]: 'x' };
const custom = { kind: 'custom', title: 't', Body: () => null, ...extra };
const list: PageV1[] = [custom as PageV1];
const names = ['a', 'b'];
export const contributionV1 = { pages: { ...Object.fromEntries(names.map((name) => [name, list[0]])) } };`);
  assert.equal(use(root, 'host/ui-contribution@1')?.required, 3, members(root)?.join(' ') ?? '');
});

test('both branches of a condition count; of a literal or a define of the build only the one that stays', async () => {
  const both = await built(
    `declare const wide: boolean;\nexport const contributionV1 = { home: 'h', ...(wide ? { landing: 'h' } : { plugin: { accent: 'b' } }) };`,
  );
  assert.deepEqual(members(both), [
    'member:ContributionV1.home',
    'member:ContributionV1.landing',
    'member:ContributionV1.plugin',
    'member:ContributionV1.plugin.accent',
  ]);
  const literal = await built(
    `export const contributionV1 = { home: 'h', ...(false ? { landing: 'h' } : {}), ...(true ? {} : { landing: 'x' }), ...(false && { plugin: {} }) };`,
  );
  assert.deepEqual(members(literal), ['member:ContributionV1.home']);
  const root = project(
    `declare const __WIDE__: boolean;\nexport const contributionV1 = { home: 'h', ...(__WIDE__ ? { landing: 'h' } : {}) };`,
  );
  await build({
    root,
    configFile: false,
    publicDir: false,
    logLevel: 'silent',
    define: { __WIDE__: 'false' },
    plugins: [omniviewBundleV1()],
    build: { minify: false },
  });
  assert.deepEqual(members(root), ['member:ContributionV1.home']);
});

test('the kind of a page is the one that is written, with no annotation', async () => {
  const root = await built(
    "const page = { kind: 'custom', title: 't', Body: () => null };\nexport const contributionV1 = { pages: { p: page } };",
  );
  const items = members(root) ?? [];
  assert.ok(items.includes('member:ContributionV1.pages[kind=custom].title'), items.join(' '));
  assert.deepEqual(
    items.filter((item) => item.includes('kind=detail')),
    [],
  );
});

test('what cannot be followed adds nothing, and the build says so once with the place', async () => {
  const root = project(
    `import { made } from 'widgets-pages';\nexport const contributionV1 = { home: 'h', pages: { a: made(), b: made() } };`,
  );
  installed('widgets-pages', '1.0.0', { 'index.js': 'export const made = () => ({});' });
  const warnings: string[] = [];
  await build({
    root,
    configFile: false,
    publicDir: false,
    logLevel: 'warn',
    plugins: [omniviewBundleV1({ bundle: ['widgets-pages'] })],
    build: {
      minify: false,
      rollupOptions: {
        onwarn: (warning) => {
          warnings.push(warning.message);
        },
      },
    },
  });
  assert.deepEqual(members(root), ['member:ContributionV1.home', 'member:ContributionV1.pages']);
  const said = warnings.filter((warning) => warning.includes('could not be followed'));
  assert.equal(said.length, 1, warnings.join('\n'));
  assert.match(said[0]!, /^\s*pages\.\*: src\/entry\.ts:2$/m);
});

test('a value that holds itself ends', async () => {
  const root = await built(
    "function nodes(): { plugin: unknown } { return { plugin: nodes() }; }\nconst loop: { home: string; self?: unknown } = { home: 'h' };\nloop.self = loop;\nexport const contributionV1 = { ...loop, ...nodes(), pages: { p: nodes() } };",
  );
  assert.ok(members(root)?.includes('member:ContributionV1.home'));
});

/** Builds a page whose own modules take `made` from a package, and gives the members and what the build warned of. */
async function told(entry: string, files: Record<string, string> = {}) {
  installed('widgets-pages', '1.0.0', {
    'index.js': 'export const made = () => ({});\nexport const useMemo = (make) => make();',
  });
  const root = project(entry, files);
  const warnings: string[] = [];
  await build({
    root,
    configFile: false,
    publicDir: false,
    logLevel: 'warn',
    plugins: [omniviewBundleV1({ bundle: ['widgets-pages'] })],
    build: {
      minify: false,
      rollupOptions: {
        onwarn: (warning) => {
          warnings.push(warning.message);
        },
      },
    },
  });
  return {
    items: members(root) ?? [],
    said: warnings.filter((warning) => warning.includes('could not be followed')).join('\n'),
  };
}
const made = "import { made } from 'widgets-pages';\n";

test('an object whose kind is not known is no branch, and is told', async () => {
  const { items, said } = await told(
    `${made}export const contributionV1 = { pages: { p: { kind: made(), title: 't', usePrefetch: () => {} } } };`,
  );
  assert.deepEqual(
    items.filter((item) => item.includes('[kind=')),
    [],
  );
  assert.match(said, /^\s*pages\.\*: src\/entry\.ts:2$/m);
});

test('a return under a condition that the build decides is not written', async () => {
  const { items } =
    await told(`const whole = () => { if (import.meta.env.DEV) { return { landing: 'x' }; } if (false) { return { plugin: {} }; } return { home: 'h' }; };
export const contributionV1 = whole();`);
  assert.deepEqual(items, ['member:ContributionV1.home']);
});

test('a method is a function that is written, and no method breaks a build', async () => {
  const followed = await told(
    `export const contributionV1 = { pages: { d: { kind: 'detail', usePage() { return { sections: [{ id: 'a', action: 'x' }] }; } } } };`,
  );
  assert.ok(followed.items.includes('member:Section.action'), followed.items.join(' '));
  const misplaced = await told(
    `export const contributionV1 = { home: 'h', plugin() { return { name: 'a' }; } };`,
  );
  assert.ok(misplaced.items.includes('member:ContributionV1.home'));
  assert.match(misplaced.said, /^\s*plugin: src\/entry\.ts:1$/m);
});

test('what would be lost in silence is told: an unknown spread, function or change of a const', async () => {
  const spread = await told(`${made}export const contributionV1 = { home: 'h', ...made() };`);
  assert.match(spread.said, /src\/entry\.ts:2$/m);
  const handler = await told(
    `${made}export const contributionV1 = { pages: { d: { kind: 'detail', usePage: made } } };`,
  );
  assert.match(handler.said, /^\s*pages\.\*\.usePage: src\/entry\.ts:2$/m);
  const changed = await told(
    `const whole: Record<string, unknown> = { home: 'h' };\nwhole.landing = 'x';\nexport const contributionV1 = whole;`,
  );
  assert.deepEqual(changed.items, ['member:ContributionV1.home']);
  assert.match(changed.said, /src\/entry\.ts/);
});

test('a helper applied twice and a promised page are followed', async () => {
  const { items } = await told(`const same = <T,>(value: T) => ({ ...value });
export const contributionV1 = { ...same(same({ plugin: { name: 'a' } })), pages: { d: { kind: 'detail', load: async () => ({ sections: [], note: 'n' }) } } };`);
  assert.ok(
    items.includes('member:ContributionV1.plugin.name') && items.includes('member:DetailPage.note'),
    items.join(' '),
  );
});

test('useMemo, filter and the entries of an object are followed', async () => {
  const { items, said } = await told(`import { useMemo } from 'widgets-pages';
const sections = [{ id: 'a', action: 'x' }].filter((section) => section.id);
const kinds = { one: { id: 'b', count: 1 } };
const usePage = () => useMemo(() => ({ sections, note: 'n' }), []);
export const contributionV1 = { pages: {
  d: { kind: 'detail', usePage },
  ...Object.fromEntries(Object.entries(kinds).map(([name, section]) => [name, { kind: 'detail', usePage: () => ({ sections: [section] }) }])),
} };`);
  for (const item of ['member:DetailPage.note', 'member:Section.action', 'member:Section.count']) {
    assert.ok(items.includes(item), `${item}: ${items.join(' ')} ${said}`);
  }
  assert.equal(said, '');
});
