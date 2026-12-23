import assert from 'node:assert/strict';
import { existsSync, mkdirSync, mkdtempSync, readdirSync, readFileSync, realpathSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, test } from 'node:test';
import { build, createLogger, createServer, type Plugin } from 'vite';
import { omniviewBundleV1, type OmniviewBundleV1Options } from '../src/index';

const base = realpathSync(mkdtempSync(path.join(tmpdir(), 'omniview bundle ')));
after(() => rmSync(base, { recursive: true, force: true }));
const write = (file: string, text: string) => {
  mkdirSync(path.dirname(file), { recursive: true });
  writeFileSync(file, text);
};
const installed = (name: string, files: Record<string, string>) => {
  write(path.join(base, 'node_modules', name, 'package.json'), JSON.stringify({ name, version: '1.0.0', type: 'module', exports: { '.': './index.js', './*': './*' } }));
  for (const [file, text] of Object.entries(files)) write(path.join(base, 'node_modules', name, file), text);
};

installed('@wailsio/runtime', { 'index.js': 'export const Call = 1;' });
installed('@omniviewdev/runtime', { 'index.js': '', 'dist/api.js': 'export const PluginManager = 1;', 'dist/bindings/service.js': 'export const bound = 2;' });
installed('widgets', { 'index.js': "export const widget = 'widget';" });
installed('leaky', { 'index.js': "export { Call } from '../@wailsio/runtime/index.js';" });

const page = 'export const contributionV1 = {};\n';

/** A plugin's `ui/` project, of the plugin `acme`. */
function project(entry: string | undefined, files: Record<string, string> = {}): string {
  const root = path.join(mkdtempSync(path.join(base, 'plugin-')), 'ui');
  write(path.join(root, '../plugin.yaml'), 'id: acme\nname: Acme\n');
  if (entry !== undefined) write(path.join(root, 'src/entry.ts'), entry);
  for (const [file, text] of Object.entries(files)) write(path.join(root, file), text);
  return root;
}

async function bundle(root: string, options?: OmniviewBundleV1Options, before: Plugin[] = [], lines: string[] = []) {
  const logger = createLogger('silent');
  logger.info = (message) => void lines.push(message);
  await build({ root, configFile: false, publicDir: false, customLogger: logger, plugins: [...before, omniviewBundleV1(options)], build: { minify: false, reportCompressedSize: false } });
  return path.join(root, 'dist/assets');
}

test('a build writes one System.register entry with the CSS folded into the plugin layer', async () => {
  const root = project(`import { useState } from 'react';\nimport './style.css';\nimport { widget } from 'widgets';\n${page}export const used = [useState, widget];`, { 'src/style.css': '.acme { color: red; }' });
  const assets = await bundle(root, { bundle: ['widgets'] });
  assert.deepEqual(readdirSync(assets), ['entry.js']);
  const entry = readFileSync(path.join(assets, 'entry.js'), 'utf8');
  assert.match(entry, /^System\.register\(\["react"\]/);
  assert.match(entry, /data-omniview-plugin-css/);
  assert.match(entry, /@layer ov\.plugin \{\\n\.acme/);
  assert.match(entry, /var id="acme"/);
});

test('entry names another file than src/entry.ts', async () => {
  const assets = await bundle(project(undefined, { 'src/page.ts': page }), { entry: 'src/page.ts' });
  assert.deepEqual(readdirSync(assets), ['entry.js']);
});

for (const [what, entry, files, options, refusal] of [
  ['an import the host does not share', `import 'widgets';\n${page}`, {}, {}, /"widgets".*src\/entry\.ts.*`bundle`/s],
  ['a dynamic import the host does not share', `export const load = () => import('widgets');\n${page}`, {}, {}, /"widgets"/],
  ['a Wails import', `import '@wailsio/runtime';\n${page}`, {}, {}, /"@wailsio\/runtime"/],
  ['Wails reached by a relative path', `import '../../../node_modules/@wailsio/runtime/index.js';\n${page}`, {}, {}, /@wailsio\/runtime.*host's own/s],
  ['Wails reached through a bundled package', `import { Call } from 'leaky';\n${page}export const used = Call;`, {}, { bundle: ['leaky'] }, /@wailsio\/runtime.*host's own/s],
  ['the runtime\'s api by a relative path', `import { PluginManager } from '../../../node_modules/@omniviewdev/runtime/dist/api.js';\n${page}export const used = PluginManager;`, {}, {}, /@omniviewdev\/runtime\/dist\/api\.js.*host's own/s],
  ['the runtime\'s bindings by a relative path', `import { bound } from '../../../node_modules/@omniviewdev/runtime/dist/bindings/service.js';\n${page}export const used = bound;`, {}, {}, /dist\/bindings\/service\.js.*host's own/s],
  ['a relative import that leaves the project', `import '../../outside';\n${page}`, { '../outside.ts': 'export {};' }, {}, /"\.\.\/\.\.\/outside".*leaves the project/s],
  ['an entry with no contributionV1', 'export const other = 1;', {}, {}, /contributionV1/],
] as const) {
  test(`a build refuses ${what}`, async () => {
    await assert.rejects(bundle(project(entry, files), options), refusal);
  });
}

test('a build refuses an external that another plugin made and the host does not share', async () => {
  const external: Plugin = { name: 'externalize', enforce: 'pre', resolveId: (source) => (source === 'left' ? { id: 'left', external: true } : null) };
  await assert.rejects(bundle(project(`import 'left';\n${page}`), {}, [external]), /entry\.js imports "left"/);
});

for (const name of ['react', 'react-dom', 'react/jsx-runtime', '@omniviewdev/kit', '@omniviewdev/kit/tree', '@omniviewdev/runtime', '@omniviewdev/runtime/api', '@wailsio/runtime', '@omniviewdev/base-ui', '@omniviewdev/ai-ui', '@omniviewdev/editors']) {
  test(`bundle may not name ${name}`, () => {
    assert.throws(() => omniviewBundleV1({ bundle: [name] }), (error: Error) => error.message.includes(`"${name}"`) && error.message.includes('bundle'));
  });
}

test('another plugin id builds the page and no extensions.v1.json, and says so once', async () => {
  // A descriptor that does not compile: the build succeeds only when it is skipped.
  const files = { 'src/extension.ts': 'this is not a descriptor' };
  await assert.rejects(bundle(project(page, files), { pluginId: 'acme' }), 'the plugin\'s own id compiles the descriptor');
  const lines: string[] = [];
  const assets = await bundle(project(page, files), { pluginId: 'other' }, [], lines);
  assert.deepEqual(readdirSync(assets), ['entry.js']);
  assert.equal(existsSync(path.join(assets, 'extensions.v1.json')), false);
  assert.deepEqual(lines.filter((line) => line.includes('other')), ['[omniview] no extensions.v1.json: the descriptor declares plugin "acme" and this build is for "other"']);
});

test('the dev server serves a page built by the helper', async () => {
  const root = project(`import { useState } from 'react';\nimport './style.css';\n${page}export const used = useState;`, { 'src/style.css': '.acme { color: red; }' });
  const server = await createServer({ root, configFile: false, publicDir: false, logLevel: 'silent', appType: 'custom', plugins: [omniviewBundleV1()], server: { host: '127.0.0.1', port: 0 } });
  try {
    await server.listen();
    const address = server.httpServer?.address();
    assert.ok(typeof address === 'object' && address !== null);
    const response = await fetch(`http://127.0.0.1:${address.port}/__omniview/page/v1/assets/entry.js`);
    assert.equal(response.status, 200);
    const entry = await response.text();
    assert.match(entry, /^System\.register\(\["react"\]/);
    assert.match(entry, /@layer ov\.plugin/);
  } finally {
    await server.close();
  }
});
