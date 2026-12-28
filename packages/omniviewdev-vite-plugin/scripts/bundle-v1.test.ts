import assert from 'node:assert/strict';
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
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
  write(
    path.join(base, 'node_modules', name, 'package.json'),
    JSON.stringify({
      name,
      version: '1.0.0',
      type: 'module',
      exports: { '.': './index.js', './*': './*' },
    }),
  );
  for (const [file, text] of Object.entries(files))
    write(path.join(base, 'node_modules', name, file), text);
};

installed('@wailsio/runtime', { 'index.js': 'export const Call = 1;' });
installed('@omniviewdev/runtime', {
  // The host index that the runtime carries: the modules these projects import, and the names they take.
  'contract/index.json': JSON.stringify({
    surfaces: [
      { id: 'host/react@19', native: 'react', kind: ['shared-module'] },
      { id: 'host/kit@0', native: '@omniviewdev/kit', kind: ['shared-module'] },
    ],
  }),
  'contract/snapshots/host__react@19.json': JSON.stringify({
    items: [{ key: 'export:useState', since: 0 }],
  }),
  'contract/snapshots/host__kit@0.json': JSON.stringify({
    items: [{ key: 'export:Text', since: 0 }],
  }),
  'index.js': '',
  'dist/api.js': 'export const PluginManager = 1;',
  'dist/bindings/service.js': 'export const bound = 2;',
  'dist/ui/extensions/v2.js': "export { points } from '../../placements-abc.js';",
  'dist/placements-abc.js': "export const points = ['a-point'];",
});
write(
  path.join(base, 'node_modules/@omniviewdev/runtime/package.json'),
  JSON.stringify({
    name: '@omniviewdev/runtime',
    version: '1.0.0',
    type: 'module',
    exports: {
      '.': './index.js',
      './ui/extensions/v2': './dist/ui/extensions/v2.js',
      './*': './*',
    },
  }),
);
installed('react', { 'index.js': 'export const useState = 1;' });
installed('@omniviewdev/kit', { 'index.js': 'export const Text = 1;' });
/** A package that reaches its own files, or another package, by its `imports` field. */
const withImports = (
  name: string,
  imports: Record<string, string>,
  files: Record<string, string>,
) => {
  installed(name, files);
  write(
    path.join(base, 'node_modules', name, 'package.json'),
    JSON.stringify({
      name,
      version: '1.0.0',
      type: 'module',
      exports: { '.': './index.js' },
      imports,
    }),
  );
};
withImports(
  'hashed',
  { '#inner': './inner.js' },
  { 'index.js': "export { inner } from '#inner';", 'inner.js': "export const inner = 'inner';" },
);
withImports('hashreact', { '#r': 'react' }, { 'index.js': "export { useState } from '#r';" });
installed('wailing', { 'index.js': "export { Call } from '@wailsio/runtime';" });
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

async function bundle(
  root: string,
  options?: OmniviewBundleV1Options,
  before: Plugin[] = [],
  lines: string[] = [],
  after: Plugin[] = [],
) {
  const logger = createLogger('silent');
  logger.info = (message) => void lines.push(message);
  await build({
    root,
    configFile: false,
    publicDir: false,
    customLogger: logger,
    plugins: [...before, omniviewBundleV1(options), ...after],
    build: { minify: false, reportCompressedSize: false },
  });
  return path.join(root, 'dist/assets');
}

test('a build writes one System.register entry with the CSS folded into the plugin layer', async () => {
  const root = project(
    `import { useState } from 'react';\nimport './style.css';\nimport { widget } from 'widgets';\n${page}export const used = [useState, widget];`,
    { 'src/style.css': '.acme { color: red; }' },
  );
  const assets = await bundle(root, { bundle: ['widgets'] });
  assert.deepEqual(readdirSync(assets), ['entry.js']);
  const entry = readFileSync(path.join(assets, 'entry.js'), 'utf8');
  assert.match(entry, /^System\.register\(\["react"\]/);
  assert.match(entry, /data-omniview-plugin-css/);
  assert.match(entry, /@layer ov\.plugin \{\\n\.acme/);
  assert.match(entry, /var id="acme"/);
});

test('entry names another file than src/entry.ts', async () => {
  const assets = await bundle(project(undefined, { 'src/page.ts': page }), {
    entry: 'src/page.ts',
  });
  assert.deepEqual(readdirSync(assets), ['entry.js']);
});

for (const [what, entry, files, options, refusal] of [
  [
    'an import the host does not share',
    `import 'widgets';\n${page}`,
    {},
    {},
    /"widgets".*src\/entry\.ts.*`bundle`/s,
  ],
  [
    'a dynamic import the host does not share',
    `export const load = () => import('widgets');\n${page}`,
    {},
    {},
    /"widgets"/,
  ],
  ['a Wails import', `import '@wailsio/runtime';\n${page}`, {}, {}, /"@wailsio\/runtime"/],
  [
    'Wails reached by a relative path',
    `import '../../../node_modules/@wailsio/runtime/index.js';\n${page}`,
    {},
    {},
    /@wailsio\/runtime.*host's own/s,
  ],
  [
    'Wails reached through a bundled package',
    `import { Call } from 'leaky';\n${page}export const used = Call;`,
    {},
    { bundle: ['leaky'] },
    /@wailsio\/runtime.*host's own/s,
  ],
  [
    "the runtime's api by a relative path",
    `import { PluginManager } from '../../../node_modules/@omniviewdev/runtime/dist/api.js';\n${page}export const used = PluginManager;`,
    {},
    {},
    /@omniviewdev\/runtime\/dist\/api\.js.*host's own/s,
  ],
  [
    "the runtime's bindings by a relative path",
    `import { bound } from '../../../node_modules/@omniviewdev/runtime/dist/bindings/service.js';\n${page}export const used = bound;`,
    {},
    {},
    /dist\/bindings\/service\.js.*host's own/s,
  ],
  [
    'a relative import that leaves the project',
    `import '../../outside';\n${page}`,
    { '../outside.ts': 'export {};' },
    {},
    /"\.\.\/\.\.\/outside".*leaves the project/s,
  ],
  ['an entry with no contributionV1', 'export const other = 1;', {}, {}, /contributionV1/],
] as const) {
  test(`a build refuses ${what}`, async () => {
    await assert.rejects(bundle(project(entry, files), options), refusal);
  });
}

const ownImports = (imports: Record<string, string>) => ({
  'package.json': JSON.stringify({ name: 'acme-ui', type: 'module', imports }),
});

test("a `#` import is judged by where it lands: the project's own files and a bundled package's own files compile", async () => {
  const root = project(
    `import { a } from '#lib/a';\nimport { inner } from 'hashed';\n${page}export const used = [a, inner];`,
    { ...ownImports({ '#lib/*': './src/lib/*.ts' }), 'src/lib/a.ts': "export const a = 'mine';" },
  );
  const entry = readFileSync(
    path.join(await bundle(root, { bundle: ['hashed'] }), 'entry.js'),
    'utf8',
  );
  assert.match(entry, /mine/);
  assert.match(entry, /inner/);
});

for (const [what, entry, files, options, refusal] of [
  [
    "a bundled package's `#` import of React",
    `import { useState } from 'hashreact';\n${page}export const used = useState;`,
    {},
    { bundle: ['hashreact'] },
    /react.*host's own.*Import "react"/s,
  ],
  [
    "an author's `#` import of Wails",
    `import { Call } from '#w';\n${page}export const used = Call;`,
    ownImports({ '#w': '@wailsio/runtime' }),
    {},
    /@wailsio\/runtime.*host's own/s,
  ],
  [
    "an author's `#` import of a package it does not name",
    `import { widget } from '#w';\n${page}export const used = widget;`,
    ownImports({ '#w': 'widgets' }),
    {},
    /"#w".*"widgets".*`bundle`/s,
  ],
  [
    'React reached by a relative path',
    `import { useState } from '../../../node_modules/react/index.js';\n${page}export const used = useState;`,
    {},
    {},
    /react\/index\.js.*host's own.*Import "react"/s,
  ],
  [
    'the kit reached by a relative path',
    `import { Text } from '../../../node_modules/@omniviewdev/kit/index.js';\n${page}export const used = Text;`,
    {},
    {},
    /@omniviewdev\/kit\/index\.js.*host's own/s,
  ],
] as const) {
  test(`a build refuses ${what}`, async () => {
    await assert.rejects(bundle(project(entry, files), options), refusal);
  });
}

// What `bundle` may not name is not told to be named there.
for (const [name, use] of [
  ['react-dom', /shares no name.*remove the import/s],
  ['@omniviewdev/kit/tree', /Import "@omniviewdev\/kit" instead/],
  ['@wailsio/runtime', /Import "@omniviewdev\/runtime\/ui\/v2" instead/],
  ['@omniviewdev/runtime/api', /Import "@omniviewdev\/runtime\/ui\/v2" instead/],
] as const) {
  test(`the refusal of ${name}, imported by a bundled package, says what to import`, async () => {
    const importer = `through-${name.replaceAll(/\W/g, '-')}`;
    installed(importer, { 'index.js': `import '${name}';` });
    await assert.rejects(
      bundle(project(`import '${importer}';\n${page}`), { bundle: [importer] }),
      (error: Error) =>
        use.test(error.message) &&
        error.message.includes('cannot be compiled') &&
        !error.message.includes('Name its package'),
    );
  });
}

test('the extension contract is compiled in, with the runtime files it needs', async () => {
  const assets = await bundle(
    project(
      `import { points } from '@omniviewdev/runtime/ui/extensions/v2';\n${page}export const used = points;`,
    ),
  );
  assert.match(readFileSync(path.join(assets, 'entry.js'), 'utf8'), /a-point/);
});

test('a `#` name that lands on the extension contract compiles it in, as the name itself does', async () => {
  const root = project(
    `import { points } from '#contract';\n${page}export const used = points;`,
    ownImports({ '#contract': '@omniviewdev/runtime/ui/extensions/v2' }),
  );
  assert.match(readFileSync(path.join(await bundle(root), 'entry.js'), 'utf8'), /a-point/);
});

test('the refusal of an emitted file fits any file, and says how to inline one', async () => {
  const emitted: Plugin = {
    name: 'notice',
    generateBundle() {
      this.emitFile({ type: 'asset', fileName: 'assets/NOTICE.txt', source: 'notice' });
    },
  };
  await assert.rejects(bundle(project(page), {}, [emitted]), (error: Error) =>
    ['assets/NOTICE.txt', '?inline', 'build.assetsInlineLimit', 'remove it'].every((part) =>
      error.message.includes(part),
    ),
  );
});

for (const [what, entry, files, left] of [
  [
    'an image too big to inline',
    `import url from './big.png';\n${page}export const used = url;`,
    { 'src/big.png': 'x'.repeat(5000) },
    /assets\/big\.png is left beside the bundle/,
  ],
  [
    'a worker',
    `export const start = () => new Worker(new URL('./work.ts', import.meta.url));\n${page}`,
    { 'src/work.ts': 'self.postMessage(1);' },
    /work-.*is left beside the bundle/,
  ],
] as const) {
  test(`a build refuses ${what}, which the host would not serve`, async () => {
    await assert.rejects(bundle(project(entry, files)), left);
  });
}

test('a build refuses a stylesheet that was not folded', async () => {
  const late: Plugin = {
    name: 'late-css',
    enforce: 'post',
    generateBundle() {
      this.emitFile({ type: 'asset', fileName: 'assets/late.css', source: '.late {}' });
    },
  };
  const plugins = omniviewBundleV1();
  plugins.splice(
    plugins.findIndex((plugin) => plugin.name === 'omniview-bundle-v1-checks'),
    0,
    late,
  );
  await assert.rejects(
    build({
      root: project(page),
      configFile: false,
      publicDir: false,
      logLevel: 'silent',
      plugins,
    }),
    /assets\/late\.css is left beside the bundle/,
  );
});

test('a source map is left beside the bundle', async () => {
  const root = project(page);
  await build({
    root,
    configFile: false,
    publicDir: false,
    logLevel: 'silent',
    plugins: [omniviewBundleV1()],
    build: { sourcemap: true },
  });
  assert.deepEqual(readdirSync(path.join(root, 'dist/assets')).sort(), [
    'entry.js',
    'entry.js.map',
  ]);
});

test('a build refuses an external that another plugin made and the host does not share', async () => {
  const external: Plugin = {
    name: 'externalize',
    enforce: 'pre',
    resolveId: (source) => (source === 'left' ? { id: 'left', external: true } : null),
  };
  await assert.rejects(
    bundle(project(`import 'left';\n${page}`), {}, [external]),
    /entry\.js imports "left"/,
  );
});

for (const name of [
  'react',
  'react-dom',
  'react/jsx-runtime',
  '@omniviewdev/kit',
  '@omniviewdev/kit/tree',
  '@omniviewdev/runtime',
  '@omniviewdev/runtime/api',
  '@wailsio/runtime',
  '@omniviewdev/base-ui',
  '@omniviewdev/ai-ui',
  '@omniviewdev/editors',
]) {
  test(`bundle may not name ${name}`, () => {
    assert.throws(
      () => omniviewBundleV1({ bundle: [name] }),
      (error: Error) => error.message.includes(`"${name}"`) && error.message.includes('bundle'),
    );
  });
}

test('another plugin id builds the page and no extensions.v2.json, and says so once', async () => {
  // A descriptor that does not compile: the build succeeds only when it is skipped.
  const files = { 'src/extension.ts': 'this is not a descriptor' };
  await assert.rejects(
    bundle(project(page, files), { pluginId: 'acme' }),
    "the plugin's own id compiles the descriptor",
  );
  const lines: string[] = [];
  const assets = await bundle(project(page, files), { pluginId: 'other' }, [], lines);
  assert.deepEqual(readdirSync(assets), ['entry.js']);
  assert.equal(existsSync(path.join(assets, 'extensions.v2.json')), false);
  assert.deepEqual(
    lines.filter((line) => line.includes('other')),
    [
      '[omniview] no extensions.v2.json: the descriptor declares plugin "acme" and this build is for "other"',
    ],
  );
});

/** Runs `run` with the output directory that the host's managed build owns. */
async function ownedOutput(output: string, run: () => Promise<void>) {
  const before = process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY;
  process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY = output;
  try {
    await run();
  } finally {
    if (before === undefined) delete process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY;
    else process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY = before;
  }
}

test('a project with a page only builds into the output directory the host owns', async () => {
  const root = project(page);
  const output = path.join(root, '../owned output');
  await ownedOutput(output, async () => {
    await bundle(root);
  });
  assert.deepEqual(readdirSync(path.join(output, 'assets')), ['entry.js']);
  assert.ok(existsSync(path.join(output, 'ui-facts.json')), 'the facts follow the build');
  assert.ok(!existsSync(path.join(root, 'dist')));
});

test('a project with a page only that names another output directory is refused under an owned one', async () => {
  const root = project(page);
  await ownedOutput(path.join(root, '../owned'), async () => {
    await assert.rejects(
      build({
        root,
        configFile: false,
        publicDir: false,
        logLevel: 'silent',
        plugins: [omniviewBundleV1()],
        build: { outDir: 'elsewhere' },
      }),
      /conflicts with controlled workspace output/,
    );
  });
});

/** A later plugin of the project's that names an output directory in its own `config`. */
const names = (outDir: string): Plugin => ({
  name: 'later',
  config: () => ({ build: { outDir } }),
});

test('a later plugin of the project does not take the build out of the owned directory', async () => {
  const root = project(page);
  const output = path.join(root, '../owned output');
  await ownedOutput(output, async () => {
    await bundle(root, undefined, [], [], [names('dist')]);
  });
  assert.deepEqual(readdirSync(path.join(output, 'assets')), ['entry.js']);
  assert.ok(!existsSync(path.join(root, 'dist')));
});

test('a later plugin that names another output directory is refused under an owned one', async () => {
  const root = project(page);
  await ownedOutput(path.join(root, '../owned'), async () => {
    await assert.rejects(
      bundle(root, undefined, [], [], [names('elsewhere')]),
      /conflicts with controlled workspace output/,
    );
  });
});

test('the page build of a dev server keeps its own directory', async () => {
  const root = project(page);
  const own = path.join(root, '../dev page');
  await ownedOutput(path.join(root, '../owned'), async () => {
    await build({
      root,
      configFile: false,
      publicDir: false,
      logLevel: 'silent',
      plugins: [omniviewBundleV1(), { name: 'omniview-dev-page-build' }],
      build: { outDir: own, minify: false },
    });
  });
  assert.deepEqual(readdirSync(path.join(own, 'assets')), ['entry.js']);
});

test('the dev server serves a page built by the helper', async () => {
  const root = project(
    `import { useState } from 'react';\nimport './style.css';\n${page}export const used = useState;`,
    { 'src/style.css': '.acme { color: red; }' },
  );
  const server = await createServer({
    root,
    configFile: false,
    publicDir: false,
    logLevel: 'silent',
    appType: 'custom',
    plugins: [omniviewBundleV1()],
    server: { host: '127.0.0.1', port: 0 },
  });
  try {
    await server.listen();
    const address = server.httpServer?.address();
    assert.ok(typeof address === 'object' && address !== null);
    const response = await fetch(
      `http://127.0.0.1:${address.port}/__omniview/page/v1/assets/entry.js`,
    );
    assert.equal(response.status, 200);
    const entry = await response.text();
    assert.match(entry, /^System\.register\(\["react"\]/);
    assert.match(entry, /@layer ov\.plugin/);
  } finally {
    await server.close();
  }
});
