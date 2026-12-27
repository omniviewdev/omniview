import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdir, mkdtemp, readdir, readFile, realpath, rm, symlink, writeFile } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import test, { after, before, describe } from 'node:test';
import { fileURLToPath } from 'node:url';
import react from '@vitejs/plugin-react';
import { build as viteBuild, normalizePath } from 'vite';

import { checkStylesheet, declaredLayerOrder, HOST_FONT_URL } from '../packages/kit/scripts/stylesheet.ts';
import { oldUiModules } from '../packages/omniviewdev-runtime/scripts/ui-v2-graph.ts';
import { consentConfig } from '../vite.consent.ts';

// OMNIVIEW_UI chooses the frontend a build ships (see vite.config.ts). The default is `next` (ui-next/); only a build
// that asks for `current` gets the old shell, whose output must hold nothing from ui-next/.
const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
// A string only ui-next's own scripts hold. Both shells' pages are titled "Omniview".
const marker = 'Omniview ui-next';
const title = '<title>Omniview</title>';
// The default output is the one `pnpm build` wrote unless OMNIVIEW_DEFAULT_DIST names another; the others are built here.
const shipped = path.resolve(root, process.env.OMNIVIEW_DEFAULT_DIST || 'dist');

async function list(directory) {
  const entries = await readdir(directory, { recursive: true, withFileTypes: true });
  return entries
    .filter(entry => entry.isFile())
    .map(entry => path.relative(directory, path.join(entry.parentPath, entry.name)).split(path.sep).join('/'))
    .sort();
}

function build(ui, outputDirectory, ...args) {
  return spawnSync(process.execPath, [path.join(root, 'node_modules/vite/bin/vite.js'), 'build', ...args], {
    cwd: root,
    encoding: 'utf8',
    env: { ...process.env, OMNIVIEW_UI: ui, OMNIVIEW_BUILD_OUTPUT_DIRECTORY: outputDirectory },
  });
}

// Each graph gets a fresh Vite process and output. Only identical React compiler
// inputs share work, and only within this invocation of the flavour tests.
let compilerCache;
after(async () => {
  if (compilerCache) await rm(compilerCache, { recursive: true, force: true });
});

async function bundleOf(...args) {
  compilerCache ??= await mkdtemp(path.join(os.tmpdir(), 'omniview-ui-compiler-'));
  const run = spawnSync(process.execPath, [path.join(root, 'scripts/ui-next-bundle.mjs'), '--guard-cache', compilerCache, ...args], { cwd: root, encoding: 'utf8', maxBuffer: 256 * 1024 * 1024 });
  assert.equal(run.status, 0, run.stdout + run.stderr);
  const bundle = JSON.parse(run.stdout);
  return { ...bundle, chunks: bundle.chunks.map(chunk => ({ ...chunk, modules: chunk.modules.map(id => id.split('\\').join('/')) })) };
}

const EDITOR_MODULE = /\/packages\/kit\/dist\/editor\/|\/node_modules\/(?:monaco-editor|monaco-yaml)\//;
const EDITOR_STYLES_ASSET = /(?:^|\/)editorStyles-[^/]+\.css$/;
const EDITOR_WORKER_ASSET = /\/(?:editor|json|yaml)\.worker-[^/]+\.js$/;
const CONSENT_ASSETS = 'assets/consent/';
const CONSENT_FONT_URL = /^\/assets\/consent\/[^/]+\.woff2$/;

function htmlAssets(html) {
  return [...html.matchAll(/<(?:script|link)\b[^>]*\b(?:src|href)="([^"]+)"/g)].map(match => match[1]);
}

async function assertConsentAssets(output, files) {
  const html = await readFile(path.join(output, 'consent.html'), 'utf8');
  const shell = await readFile(path.join(output, 'index.html'), 'utf8');
  const consentFiles = files.filter(file => file.startsWith(CONSENT_ASSETS));
  assert.match(html, /<title>Omniview Action Consent<\/title>/);
  assert.doesNotMatch(html, /<(?:style|iframe|frame|object|embed|base)\b|<script\b(?![^>]*\bsrc="\/assets\/consent\/)/i);
  assert.ok(htmlAssets(shell).every(url => !url.startsWith(`/${CONSENT_ASSETS}`)), 'the shell never loads consent assets');

  const links = htmlAssets(html);
  assert.equal(links.length, 2, 'the isolated page links only its script and stylesheet');
  const scripts = links.filter(url => url.endsWith('.js'));
  const styles = links.filter(url => url.endsWith('.css'));
  assert.equal(scripts.length, 1);
  assert.equal(styles.length, 1);
  const requireConsentAsset = (url) => {
    assert.ok(url.startsWith(`/${CONSENT_ASSETS}`), `consent references an outside asset: ${url}`);
    const file = url.slice(1);
    assert.ok(consentFiles.includes(file), `missing consent asset: ${file}`);
    return file;
  };
  const script = await readFile(path.join(output, requireConsentAsset(scripts[0])), 'utf8');
  assert.match(script, /\/__omniview_consent\/request/);
  assert.match(script, /\/__omniview_consent\/answer/);
  assert.doesNotMatch(script, /\blocalStorage\b|\bsessionStorage\b|\bindexedDB\b|System\.register|__OMNIVIEW_INSTANCE__|\/wails\/runtime/);
  const css = await readFile(path.join(output, requireConsentAsset(styles[0])), 'utf8');
  const fonts = [...css.matchAll(/url\(\s*["']?([^)"']+)["']?\s*\)/g)].map(match => match[1].trim());
  for (const font of fonts) assert.match(font, CONSENT_FONT_URL);
  assert.deepEqual([...new Set([...links, ...fonts].map(requireConsentAsset))].sort(), consentFiles);
}

async function scriptsHoldMarker(output, files) {
  for (const file of files.filter(name => name.endsWith('.js'))) {
    if ((await readFile(path.join(output, file), 'utf8')).includes(marker)) return true;
  }
  return false;
}

function initialEditorFiles({ chunks, initialAssets }) {
  const byFile = new Map(chunks.map(chunk => [chunk.file, chunk]));
  const pending = [...chunks.filter(chunk => chunk.entry).map(chunk => chunk.file), ...initialAssets];
  const seen = new Set();
  const editor = new Set();
  while (pending.length) {
    const file = pending.pop();
    if (seen.has(file)) continue;
    seen.add(file);
    if (EDITOR_STYLES_ASSET.test(file) || EDITOR_WORKER_ASSET.test(file)) editor.add(file);
    const chunk = byFile.get(file);
    if (!chunk) continue;
    for (const id of chunk.modules) {
      if (EDITOR_MODULE.test(id)) editor.add(id);
    }
    pending.push(...chunk.imports, ...chunk.assets);
  }
  return [...editor];
}

test('the default build is ui-next', async () => {
  const files = await list(shipped).catch(() => []);
  assert.ok(files.includes('index.html'), `no default frontend build at ${shipped}; run pnpm build first`);
  assert.ok((await readFile(path.join(shipped, 'index.html'), 'utf8')).includes(title), `${shipped}/index.html is not titled Omniview`);
  assert.ok(await scriptsHoldMarker(shipped, files), `${shipped} is not ui-next: no script holds ${marker}`);
  assert.deepEqual(files.filter(file => !file.startsWith('assets/')), ['consent.html', 'index.html']);
  await assertConsentAssets(shipped, files);
});

test('OMNIVIEW_UI=current still builds the old UI, and its output holds nothing from ui-next', async () => {
  const output = await mkdtemp(path.join(os.tmpdir(), 'omniview-ui-current-'));
  try {
    const built = build('current', output);
    assert.equal(built.status, 0, built.stdout + built.stderr);
    const files = await list(output);
    await assertConsentAssets(output, files);
    assert.deepEqual(files.filter(file => file.toLowerCase().includes('ui-next')), []);
    for (const file of files.filter(name => /\.(?:html|js|css)$/.test(name))) {
      const content = await readFile(path.join(output, file), 'utf8');
      assert.ok(!content.includes(marker), `${file} contains ${marker}`);
      assert.ok(!content.includes('@layer ov.tokens'), `${file} contains the kit stylesheet`);
    }
  } finally {
    await rm(output, { recursive: true, force: true });
  }
});

// Inspect one production build on disk and in Rollup. The negative controls below
// change the module graph, so each still builds in a separate process and directory.
describe('UI Next production bundle', () => {
  let output, bundle, files;
  before(async () => {
    output = await mkdtemp(path.join(os.tmpdir(), 'omniview-ui-next-'));
    await writeFile(path.join(output, 'stale.js'), 'left behind by an earlier build');
    bundle = await bundleOf('--out', output, '--emptyOutDir');
    files = await list(output);
  });
  after(async () => {
    if (output) await rm(output, { recursive: true, force: true });
  });

  test('OMNIVIEW_UI=next builds ui-next alone as the entry and replaces the output', async () => {
    // Only the shell and the isolated native consent document may sit beside assets/.
    assert.deepEqual(files.filter(file => !file.startsWith('assets/')), ['consent.html', 'index.html']);
    await assertConsentAssets(output, files);
    assert.ok((await readFile(path.join(output, 'index.html'), 'utf8')).includes(title));
    assert.ok(await scriptsHoldMarker(output, files), `no script renders ${marker}`);
    // The kit's stylesheet comes first and declares the layer order once; the host entry's own rules sit inside those layers. The page links exactly one stylesheet: the entry's.
    const styles = files.filter(file => file.endsWith('.css'));
    const linked = [...(await readFile(path.join(output, 'index.html'), 'utf8')).matchAll(/<link[^>]*rel="stylesheet"[^>]*href="\/([^"]+)"/g)].map(match => match[1]);
    assert.equal(linked.length, 1, 'the entry loads one stylesheet');
    const editorStyles = styles.filter(file => EDITOR_STYLES_ASSET.test(file));
    assert.equal(editorStyles.length, 1, 'the host ships one separate Monaco stylesheet');
    assert.notEqual(linked[0], editorStyles[0], 'the editor stylesheet is not the entry stylesheet');
    // Monaco ships its own !important declarations and an inline codicon font. The host copies
    // that vendor asset verbatim; every host or kit stylesheet still follows the authored CSS policy.
    const kitEditorStyle = await readFile(path.join(root, 'packages/kit/dist/editor/editorStyles.css'), 'utf8');
    assert.ok(await readFile(path.join(output, editorStyles[0]), 'utf8') === kitEditorStyle, `${editorStyles[0]} must match the kit's Monaco asset`);
    const layers = await readFile(path.join(root, 'packages/kit/src/styles/layers.css'), 'utf8');
    const entryStyle = await readFile(path.join(output, linked[0]), 'utf8');
    // A lazy chunk (Settings' is the first with rules of its own) brings its stylesheet when it loads, after the entry's: the two together must hold what the entry's holds alone.
    // The host's bundler takes the kit's font files into assets/ under hashed names; the stylesheet's `url()` follows them there.
    const layerOrder = declaredLayerOrder(layers);
    for (const style of styles) {
      if (style === editorStyles[0]) continue;
      if (style.startsWith(CONSENT_ASSETS)) {
        const css = await readFile(path.join(output, style), 'utf8');
        assert.deepEqual(checkStylesheet(css, layerOrder, CONSENT_FONT_URL), [], style);
        continue;
      }
      const css = style === linked[0] ? entryStyle : `${entryStyle}\n${await readFile(path.join(output, style), 'utf8')}`;
      assert.deepEqual(checkStylesheet(css, layerOrder, HOST_FONT_URL), [], style);
    }
    assert.ok(files.filter(file => /^assets\/[^/]+\.woff2$/.test(file)).length >= 3, 'the three font files sit in assets/');
  });

  test('the next build holds no Pods code: the list comes from the plugin\'s own bundle', async () => {
    const assets = files.filter(name => /\.(?:html|js|css)$/.test(name));
    assert.ok(assets.length > 0, 'the build has files to read');
    for (const file of assets) {
      assert.deepEqual(podsMarkersIn(await readFile(path.join(output, file), 'utf8')), [], `${file} holds the Pods list's code`);
    }
  });

  // Sharing the runtime's whole barrel instead of the curated entry would pull in the old UI.
  // The window says who reads (`ExtensionView`), `lent.ts` puts its selection there, and `useBinding` asks both, through `lentReader.ts`: with a second copy of it every lent read is refused.
  test('the build holds one copy of the runtime\'s view data, so the window and a lent binding share who reads', () => {
    const modules = bundle.chunks.flatMap(chunk => chunk.modules);
    for (const name of ['lentReader', 'lent', 'useBinding']) {
      const copies = modules.filter(id => new RegExp(`runtime/(src|dist)/viewdata/${name}\\.`).test(id));
      assert.deepEqual(copies.map(id => id.slice(id.indexOf('/packages/'))), [`/packages/omniviewdev-runtime/src/viewdata/${name}.ts`], name);
    }
    assert.deepEqual(modules.filter(id => /(omniviewdev-runtime|@omniviewdev\/runtime)\/dist\//.test(id)), [], 'no built copy of the runtime, which would hold a second one of each');
  });

  test('the next build holds no module of the previous UI libraries, with the runtime shared through its curated entry', () => {
    const modules = bundle.chunks.flatMap(chunk => chunk.modules);
    assert.ok(modules.some(id => id.endsWith('/packages/omniviewdev-runtime/src/ui/v2.ts')), 'the curated runtime entry is in the build (the shared list serves it)');
    assert.ok(modules.some(id => id.endsWith('/packages/omniviewdev-runtime/src/viewdata/useBinding.ts')), 'and the data hook a plugin reads through it');
    assert.deepEqual(oldUiModules(modules), []);
    assert.ok(modules.some(id => id.endsWith('/packages/kit/dist/editor/editorRuntime.js')), 'the lazy kit editor is in the build');
    assert.deepEqual(initialEditorFiles(bundle), [], 'initial HTML, scripts and assets stay Monaco-free');
  });
});

test('builds refuse a source root or ancestor as their output even with explicit cleanup', async () => {
  const fixture = await mkdtemp(path.join(os.tmpdir(), 'omniview-output-safety-'));
  const source = path.join(fixture, 'source');
  const html = '<!doctype html><title>Synthetic source</title>';
  try {
    await mkdir(source);
    const entry = path.join(source, 'index.html');
    const alias = path.join(fixture, 'output-link');
    await writeFile(entry, html);
    await symlink(source, alias, 'junction');

    for (const output of [
      { outDir: source },
      { outDir: fixture },
      { outDir: alias },
      { outDir: path.join(fixture, 'out'), rollupOptions: { output: { dir: fixture } } },
    ]) {
      await assert.rejects(viteBuild({
        root: source,
        configFile: path.join(root, 'vite.config.ts'),
        logLevel: 'silent',
        build: { ...output, emptyOutDir: true },
      }), /Build output directory must not contain a source root/);
      assert.equal(await readFile(entry, 'utf8'), html);
    }
  } finally {
    await rm(fixture, { recursive: true, force: true });
  }
});

test('a fixture build preserves unowned external output and never publishes consent', async () => {
  // Rollup canonicalizes the HTML input; give Vite a root in the same namespace.
  const fixture = await mkdtemp(path.join(await realpath(os.tmpdir()), 'omniview-fixture-output-'));
  const source = path.join(fixture, 'source');
  const outDir = path.join(fixture, 'unowned');
  try {
    await mkdir(source);
    await mkdir(outDir);
    const input = path.join(source, 'probe.html');
    const sentinel = path.join(outDir, 'keep.txt');
    await writeFile(input, '<!doctype html><title>Synthetic probe</title>');
    await writeFile(sentinel, 'not owned by this build');
    await viteBuild({
      root: source,
      configFile: path.join(root, 'vite.config.ts'),
      logLevel: 'silent',
      build: { outDir, rollupOptions: { input } },
    });
    assert.match(await readFile(path.join(outDir, 'probe.html'), 'utf8'), /Synthetic probe/);
    assert.equal(await readFile(sentinel, 'utf8'), 'not owned by this build');
    const files = await list(outDir);
    assert.ok(!files.some(file => file === 'consent.html' || file.startsWith(CONSENT_ASSETS)));
  } finally {
    await rm(fixture, { recursive: true, force: true });
  }
});

test('the consent graph rejects a main-shell source module', async () => {
  const config = consentConfig(root, 'current', shipped, react());
  const hostModule = path.join(root, 'ui', 'consent-guard-host-fixture.ts');
  const plantHostModule = {
    name: 'consent-host-module-control',
    buildStart() {
      this.emitFile({ type: 'chunk', id: hostModule, preserveSignature: 'strict' });
    },
    resolveId: (id) => id === hostModule ? id : null,
    load: (id) => id === hostModule ? 'export const shellContext = "host shell";' : null,
  };
  await assert.rejects(
    viteBuild({ ...config, plugins: [config.plugins, plantHostModule], build: { ...config.build, write: false } }),
    /Module outside the consent graph: .*consent-guard-host-fixture\.ts/,
  );
});

test('the consent graph rejects a live worker instead of dropping its script', async () => {
  const config = consentConfig(root, 'current', shipped, react());
  const source = normalizePath(path.join(root, 'ui', 'consent'));
  const workerName = 'consent-guard-live.worker.ts';
  const workerId = `${source}/${workerName}`;
  const plantWorker = {
    name: 'consent-worker-control',
    enforce: 'pre',
    transform(code, id) {
      if (id === `${source}/main.tsx`) {
        return `${code}\nnew Worker(new URL('./${workerName}', import.meta.url), { type: 'module' });`;
      }
    },
  };
  const workerSource = {
    name: 'consent-worker-source',
    resolveId: id => id === workerId ? id : null,
    load: id => id === workerId ? 'self.postMessage("consent worker control");' : null,
  };
  await assert.rejects(
    viteBuild({
      ...config,
      plugins: [config.plugins, plantWorker],
      worker: { plugins: () => [workerSource] },
      build: { ...config.build, write: false },
    }),
    /Unexpected referenced consent asset: assets\/consent\/consent-guard-live\.worker-[^/]+\.js/,
  );
});

// The host holds no plugin's code (decision A13): what the Pods list of the Kubernetes plugin is made of is in the plugin's own bundle and in no file of the host's.
// The markers are words a minifier keeps: its STATUS words, the test id of its cells, its resource type and its oracle's name. What the host says itself ("No connections") is none.
// N19c's proof read them in the `dist/` of a host built with the scaffolding taken out; they stay a guard now that it is gone.
const PODS_MARKERS = ['CrashLoopBackOff', 'ImagePullBackOff', 'pod-name', 'k8s:/pods', 'kubectl'];
const podsMarkersIn = content => PODS_MARKERS.filter(word => content.includes(word));

test('the guard for the Pods code can fail: it names every marker it finds', () => {
  assert.deepEqual(podsMarkersIn('const s = { CrashLoopBackOff: 1 }; find("pod-name"); // run kubectl'), ['CrashLoopBackOff', 'pod-name', 'kubectl']);
  assert.deepEqual(podsMarkersIn('a host with nothing of a plugin in it'), []);
});

test('the first-screen Monaco guard finds eager core even when the editor runtime stays lazy', async () => {
  const eager = initialEditorFiles(await bundleOf('--probe', 'editor-core'));
  assert.ok(eager.some(id => /\/packages\/kit\/dist\/editor\/editor\.api-/.test(id)), 'the eager editor core trips the guard');
  assert.ok(eager.every(id => !id.endsWith('/editorRuntime.js')), 'the control does not eagerly import the editor runtime');
});

test('the guard goes red when the runtime is shared as its whole barrel', async () => {
  const { chunks } = await bundleOf('--probe', 'barrel');
  const old = chunks.map(chunk => ({ file: chunk.file, bytes: chunk.bytes, old: oldUiModules(chunk.modules) })).filter(chunk => chunk.old.length > 0);
  const modules = old.flatMap(chunk => chunk.old);
  assert.ok(modules.some(id => id.includes('/node_modules/@omniviewdev/base-ui/')), 'the barrel brings the previous UI library');
  assert.ok(modules.some(id => id.includes('/node_modules/react-router/')), 'and the router');
  // The chunk that holds them is the 1.88 MB one the design measured (docs/ui-next/slices/n19-plugin-seam.md, 1.2).
  assert.ok(old.some(chunk => chunk.bytes > 1_000_000), `their chunk is over 1 MB (${JSON.stringify(old.map(chunk => [chunk.file, chunk.bytes]))})`);
});

test('an unknown OMNIVIEW_UI fails the build instead of picking a frontend', async () => {
  const output = await mkdtemp(path.join(os.tmpdir(), 'omniview-ui-unknown-'));
  try {
    const built = build('bogus', output);
    assert.notEqual(built.status, 0);
    assert.match(built.stdout + built.stderr, /OMNIVIEW_UI must be "current" or "next", got "bogus"/);
    assert.deepEqual(await list(output), []);
  } finally {
    await rm(output, { recursive: true, force: true });
  }
});
