// Builds the `next` frontend (OMNIVIEW_UI=next: ui-next/ alone) and prints what its bundle holds, as JSON on stdout: every chunk with its size and the module
// ids that went into it. `scripts/ui-flavour.test.mjs` reads it to prove the new build carries none of the previous UI libraries, and to measure what the
// modules the host shares with a plugin cost it.
//
//   node scripts/ui-next-bundle.mjs [--probe barrel|editor-core] [--out <directory>] [--emptyOutDir]
//
// `--probe barrel` is the control: it adds one more entry to the same build that imports the runtime's WHOLE barrel (`@omniviewdev/runtime`), which is what
// registering the barrel in the shared list (`ui-next/plugins/loader/shared.ts`) would do, instead of its curated entry. The guard must go red on that build.
// `--probe editor-core` brings Monaco core into a static entry while keeping the editor runtime lazy.
import { mkdtemp, readFile, readdir, rm } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { gzipSync } from 'node:zlib';
import { build } from 'vite';
import { EDITOR_DIRECTORY } from '../packages/kit/scripts/editorAssets.ts';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const args = process.argv.slice(2);
const option = (name) => (args.includes(name) ? args[args.indexOf(name) + 1] : undefined);
const probe = option('--probe');
if (probe !== undefined && probe !== 'barrel' && probe !== 'editor-core') {
  throw new Error(`unknown probe "${probe}"; expected "barrel" or "editor-core"`);
}

// The config reads both variables when it loads, so they are set before `build` loads it.
const given = option('--out');
const output = given === undefined ? await mkdtemp(path.join(os.tmpdir(), 'omniview-ui-next-bundle-')) : path.resolve(given);
process.env.OMNIVIEW_UI = 'next';
process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY = output;

const PROBE = `virtual:probe-${probe}`;
const chunks = [];
const plugins = [
  {
    name: 'record-bundle',
    generateBundle(_options, bundle) {
      for (const file of Object.values(bundle)) {
        if (file.type === 'chunk') {
          chunks.push({
            file: file.fileName,
            entry: file.isEntry,
            imports: file.imports,
            assets: [...file.viteMetadata?.importedCss ?? [], ...file.viteMetadata?.importedAssets ?? []],
            bytes: Buffer.byteLength(file.code),
            gzip: gzipSync(file.code).length,
            modules: Object.keys(file.modules),
          });
        }
      }
    },
  },
];
if (probe !== undefined) {
  let source = "export const load = () => import('@omniviewdev/runtime');";
  if (probe === 'editor-core') {
    const editor = path.join(root, 'packages/kit/dist', EDITOR_DIRECTORY);
    const core = (await readdir(editor)).find(name => /^editor\.api-.*\.js$/.test(name));
    if (!core) {
      throw new Error('Run the kit build before the eager editor core probe');
    }
    source = `export * from ${JSON.stringify(path.join(editor, core))};`;
  }
  plugins.push({
    name: `probe-${probe}`,
    buildStart() {
      // Keep this extra entry's exports so the app build cannot tree-shake the negative control.
      this.emitFile({ type: 'chunk', id: PROBE, preserveSignature: 'strict' });
    },
    resolveId: (id) => (id === PROBE ? PROBE : null),
    load: (id) => (id === PROBE ? source : null),
  });
}

try {
  await build({
    configFile: path.join(root, 'vite.config.ts'),
    logLevel: 'error',
    plugins,
    // External output is not ours to clear unless explicitly requested, just as in the Vite CLI.
    build: args.includes('--emptyOutDir') ? { emptyOutDir: true } : undefined,
  });
  const html = await readFile(path.join(output, 'index.html'), 'utf8');
  const initialAssets = [...html.matchAll(/<(?:script|link)\b[^>]*\b(?:src|href)="\/([^"]+)"/g)].map(match => match[1]);
  process.stdout.write(`${JSON.stringify({ probe: probe ?? null, chunks, initialAssets })}\n`);
} finally {
  if (given === undefined) {
    await rm(output, { recursive: true, force: true });
  }
}
