import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, realpathSync, rmSync, symlinkSync, writeFileSync } from 'node:fs';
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
  write(path.join(base, 'node_modules', name, 'package.json'), JSON.stringify({ name, version, type: 'module', exports: { '.': './index.js', './*': './*' } }));
  for (const [file, text] of Object.entries(files)) write(path.join(base, 'node_modules', name, file), text);
};

/** A host index as the runtime package carries it: a row and a snapshot for each surface, with `since` values the tests read back. */
const surfaces: ReadonlyArray<readonly [id: string, native: string, kind: readonly string[], items: ReadonlyArray<readonly [string, number]>]> = [
  ['host/kit@0', '@omniviewdev/kit', ['ts', 'shared-module'], [['export:Text', 0], ['export:Newer', 3], ['export:Older', 1]]],
  ['host/react@19', 'react', ['shared-module'], [['export:useState', 0], ['export:default', 0]]],
  ['host/react-jsx-runtime@19', 'react/jsx-runtime', ['shared-module'], [['export:jsx', 0]]],
  ['host/ui-runtime@2', '@omniviewdev/runtime/ui/v2', ['ts', 'shared-module'], [['export:useResource', 7]]],
  ['host/ui-contribution@1', '@omniviewdev/runtime/ui/pages/v1', ['ts'], [['export:ContributionV1', 0]]],
  ['host/ui-extensions@2', '@omniviewdev/runtime/ui/extensions/v2', ['ts', 'protocol'], [['export:definePlugin', 2], ['export:OfferInput', 5]]],
  ['host/extension-manifest@2', 'extensions.v2.json', ['schema'], [['key:id', 0], ['key:offers', 0], ['key:offers[].id', 4], ['key:offers[].label', 1]]],
  ['host/extension-roles@1', 'extension role modules', ['ts'], [['import:views:react/jsx-runtime', 0], ['import:views:react', 0], ['import:views:@omniviewdev/kit', 0]]],
  ['host/css-tokens@1', '--ov-* custom properties', ['css'], [['token:--ov-accent', 0], ['token:--ov-text', 6], ['layer:ov.plugin', 2]]],
];
const contract: Record<string, string> = {
  'contract/index.json': JSON.stringify({ format: 'omniview.contract-index/v1', surfaces: surfaces.map(([id, native, kind]) => ({ id, native, kind })) }),
};
for (const [id, , , items] of surfaces) {
  contract[`contract/snapshots/${id.replace('/', '__')}.json`] = JSON.stringify({ id, items: items.map(([key, since]) => ({ key, since })) });
}

installed('@omniviewdev/runtime', '1.2.3', {
  ...contract,
  'index.js': '',
  'dist/ui/extensions/v2.js': 'export const definePlugin = (value) => value;',
  'ui/v2.js': 'export const useResource = 1;',
});
write(path.join(base, 'node_modules/@omniviewdev/runtime/package.json'), JSON.stringify({ name: '@omniviewdev/runtime', version: '1.2.3', type: 'module', exports: { '.': './index.js', './ui/extensions/v2': './dist/ui/extensions/v2.js', './*': './*' } }));
installed('@omniviewdev/kit', '1.2.4', { 'index.js': 'export const Text = 1; export const Newer = 2; export const Older = 3; export const Unlisted = 4;' });
installed('react', '19.0.0', { 'index.js': 'export const useState = 1; export default { useState };' });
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
  await build({ root, configFile: false, publicDir: false, logLevel: 'silent', plugins: [omniviewBundleV1(options)], build: { minify: false, reportCompressedSize: false } });
}

type Facts = { format: string; pluginId: string; built: Record<string, string>; files: Array<{ path: string; sha256: string }>; uses: Array<{ surface: string; required: number; items: string[] }> };
const factsFile = (root: string) => path.join(root, 'dist/ui-facts.json');
const facts = (root: string): Facts => JSON.parse(read(factsFile(root))) as Facts;
const use = (root: string, surface: string) => facts(root).uses.find((entry) => entry.surface === surface);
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
  assert.deepEqual(written.files, [{ path: 'assets/entry.js', sha256: sha(path.join(root, 'dist/assets/entry.js')) }]);
  assert.ok(!existsSync(path.join(root, 'dist/assets/ui-facts.json')), 'the file is beside assets, which the host serves');
  assert.ok(read(factsFile(root)).endsWith('}\n'));
});

test('a file of the public folder that lands under assets is listed, and a file beside assets is not', async () => {
  const root = project(contribution, { 'public/assets/brand.svg': '<svg/>', 'public/robots.txt': 'x' });
  await build({ root, configFile: false, logLevel: 'silent', plugins: [omniviewBundleV1()] });
  assert.deepEqual(facts(root).files.map((file) => file.path), ['assets/brand.svg', 'assets/entry.js']);
});

test('the names imported from a shared module are its items, and the revision is the highest since', async () => {
  const root = await built(`import { Newer, Older } from '@omniviewdev/kit';\nimport React, { useState } from 'react';\n${contribution}export const used = [Newer, Older, useState, React];`);
  assert.deepEqual(use(root, 'host/kit@0'), { surface: 'host/kit@0', required: 3, items: ['export:Newer', 'export:Older'] });
  assert.deepEqual(use(root, 'host/react@19'), { surface: 'host/react@19', required: 0, items: ['export:default', 'export:useState'] });
});

test('a namespace import and a dynamic import list the surface and add no item', async () => {
  const root = await built(`import * as kit from '@omniviewdev/kit';\n${contribution}export const all = Object.keys(kit);\nexport const load = () => import('react');`);
  assert.deepEqual(use(root, 'host/kit@0'), { surface: 'host/kit@0', required: 0, items: [] });
  assert.deepEqual(use(root, 'host/react@19'), { surface: 'host/react@19', required: 0, items: [] });
});

test('a name that the shipped index has not fails the build', async () => {
  const root = project(`import { Unlisted } from '@omniviewdev/kit';\n${contribution}export const used = Unlisted;`);
  await assert.rejects(bundle(root), /Unlisted.*@omniviewdev\/kit/s);
  assert.ok(!existsSync(factsFile(root)));
});

for (const [what, entry] of [['in the page', `export * from '@omniviewdev/kit';\n${contribution}`], ['through a library compiled in', `export * from 'widgets';\n${contribution}`]] as const) {
  test(`export * from a shared module ${what} fails the build`, async () => {
    const root = project(entry);
    await assert.rejects(bundle(root, { bundle: ['widgets'] }), /export \* from/);
    assert.ok(!existsSync(factsFile(root)));
  });
}

test('the contribution export names its contract', async () => {
  const root = await built(contribution);
  assert.deepEqual(use(root, 'host/ui-contribution@1'), { surface: 'host/ui-contribution@1', required: 0, items: [] });
});

test("values that the plugin's own source imports from the extension SDK are items; types are not", async () => {
  const root = await built(`import { definePlugin, type OfferInput } from '@omniviewdev/runtime/ui/extensions/v2';\n${contribution}export const plugin = definePlugin({} as OfferInput);`);
  assert.deepEqual(use(root, 'host/ui-extensions@2'), { surface: 'host/ui-extensions@2', required: 2, items: ['export:definePlugin'] });
});

test('a token with no fallback and the plugin layer are items; a token with a fallback or of the plugin is not', async () => {
  const root = await built(`import './style.css';\n${contribution}export const style = { color: 'var(--ov-text)' };`, {
    'src/style.css': '.acme { color: var( --ov-accent ); border-color: var(--ov-missing); margin: var(--ov-gap, 4px); padding: var(--acme-x); }',
  });
  assert.deepEqual(use(root, 'host/css-tokens@1'), { surface: 'host/css-tokens@1', required: 6, items: ['layer:ov.plugin', 'token:--ov-accent', 'token:--ov-text'] });
});

test('a build with no evidence of a surface does not list it', async () => {
  assert.deepEqual(facts(await built(contribution)).uses.map((entry) => entry.surface), ['host/ui-contribution@1']);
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
  write(path.join(root, 'node_modules/@omniviewdev/runtime/package.json'), JSON.stringify({ name: '@omniviewdev/runtime', version: '0.0.1', exports: { './*': './*' } }));
  await assert.rejects(bundle(root), /host index/);
});

const taken = `import { definePlugin } from '@omniviewdev/runtime/ui/extensions/v2';\n${contribution}export const plugin = definePlugin({});`;

test('a project reached through a link lists what its modules take of the extension SDK', async () => {
  const root = project(taken);
  const linked = path.join(path.dirname(path.dirname(root)), `linked ${path.basename(path.dirname(root))}`);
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
  const root = await built(`import './unused';\n${contribution}`, { 'src/unused.ts': "import { definePlugin } from '@omniviewdev/runtime/ui/extensions/v2';\nexport const never = () => definePlugin({});\n" });
  assert.equal(use(root, 'host/ui-extensions@2'), undefined);
});

test('a slash and a star in a string hide none of the code that follows', async () => {
  const root = await built(`${contribution}export const accept = ['image/*'];\nexport const style = { color: 'var(--ov-accent)' };\nexport const any = '*/*';\nexport const bordered = (width: string) => \`\${width} solid var(--ov-text)\`;`);
  assert.deepEqual(use(root, 'host/css-tokens@1')?.items, ['token:--ov-accent', 'token:--ov-text']);
});

test('a token in a comment of a stylesheet or of the code is not read', async () => {
  const root = await built(`import './style.css';\n${contribution}// var(--ov-text)\n/* var(--ov-text) */`, {
    'src/style.css': '/* color: var(--ov-text); */\n.acme::after { content: "/*"; color: var(--ov-accent); }\n.other::after { content: "*/"; }',
  });
  assert.deepEqual(use(root, 'host/css-tokens@1')?.items, ['layer:ov.plugin', 'token:--ov-accent']);
});

test('a build with a descriptor lists the extension files, its manifest keys and what its role modules import', async () => {
  const root = peerProject(packed);
  await compile(root, () => omniviewBundleV1());
  const assets = path.join(root, 'package-output/assets');
  const written = JSON.parse(read(path.join(root, 'package-output/ui-facts.json'))) as Facts;
  assert.deepEqual(written.files, readdirSync(assets).sort().map((name) => ({ path: `assets/${name}`, sha256: sha(path.join(assets, name)) })));
  assert.deepEqual(written.files.map((file) => file.path), ['assets/extensions.js', 'assets/extensions.v2.json', 'assets/views.js']);
  const surface = (id: string) => written.uses.find((entry) => entry.surface === id);
  assert.ok(surface('host/extension-manifest@2')?.items.includes('key:offers[].action.confirm.title'));
  assert.ok(surface('host/extension-roles@1')?.items.includes('import:views:react/jsx-runtime'));
  assert.ok(surface('host/ui-extensions@2')?.items.includes('export:definePlugin'));
  assert.ok(surface('host/react-jsx-runtime@19')?.items.includes('export:jsx'), 'what a role module imports is used of that module too');
  assert.equal(modulesOf(packed).length > 0, true);
});
