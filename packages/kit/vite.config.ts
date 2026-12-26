import { hash } from 'node:crypto';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import babel from '@rolldown/plugin-babel';
import react, { reactCompilerPreset } from '@vitejs/plugin-react';
import type { Plugin } from 'vite';
import { configDefaults, defineConfig } from 'vitest/config';
import { vitestCaches } from '../../vitest.cache.ts';
import { FONT_URL_PLACEHOLDER, kitFonts } from './scripts/kitFonts.ts';
import { outputDirectory } from './scripts/outputDirectory.ts';
import { editorRuntimeBoundary } from './scripts/editorAssets.ts';
import { buildCache } from './scripts/buildCache.ts';

const root = path.dirname(fileURLToPath(import.meta.url));
const testCaches = vitestCaches(root);
const cacheDir = process.env['OMNIVIEW_VITE_CACHE_DIRECTORY'] ?? testCaches.cacheDir;

// Babel's pinned plugin disables babelrc/configFile and transforms each module
// independently. Keep its native filters and lifecycle, including worker cleanup.
async function compiler() {
  const cache = buildCache<string>(root, 'react', [
    'vite.config.ts',
    'node_modules/@babel/core/package.json',
    'node_modules/@rolldown/plugin-babel/package.json',
    'node_modules/@vitejs/plugin-react/package.json',
    'node_modules/babel-plugin-react-compiler/package.json',
  ]);
  const preset = reactCompilerPreset({ target: '19' });
  const plugin = await babel({
    presets: [preset],
    exclude: [/[\\/]node_modules[\\/]/, /\.test\.[jt]sx?$/],
    parallel: true,
    sourceMap: !cache,
  });
  const hook = plugin.transform;
  if (!cache || !hook || typeof hook === 'function') return plugin;

  const transform = hook.handler;
  hook.handler = async function (code, id, options) {
    const key = JSON.stringify([preset.preset, id, options?.moduleType, hash('sha256', code)]);
    const hit = cache.get(key);
    if (hit !== undefined) return { code: hit, map: null };
    const result = await transform.call(this, code, id, options);
    if (result && typeof result === 'object' && typeof result.code === 'string' && !result.map) {
      cache.set(key, result.code);
    }
    return result;
  };
  const save: Plugin = { name: 'kit-save-compiler-cache', writeBundle: () => cache.save() };
  return [plugin, save];
}

// TSX tests render components. Keep plain TS tests that use DOM APIs or renderHook here too,
// so only these files start jsdom and load React Testing Library's cleanup hook.
const domTests = [
  'src/**/*.test.tsx',
  'src/components/CodeEditor/{languages,runtime.*,suggestGlyphs}.test.ts',
  'src/components/HoverCard/controller.test.ts',
  'src/components/Sheet/focus.test.ts',
  'src/table/adaptiveSortedRowModel*.test.ts',
  'scripts/rootWrites.test.ts',
];

// structuredClone crosses VM realms. Stylelint's config loader and Rolldown's native bindings need the Node realm.
const forksOnly = [
  'src/components/GraphCanvas/laneBands.test.ts',
  'src/components/GraphCanvas/layoutClient.test.ts',
  'scripts/stylelint.test.ts',
  'scripts/editorAssets.test.ts',
];

// LIB-28: no Markdown parser on the first screen; follow every static import of the entry.
const lazyMarkdown: Plugin = {
  name: 'kit-lazy-markdown',
  apply: 'build',
  generateBundle(_options, bundle) {
    const staticFiles = new Set(['index.js']);
    for (const file of staticFiles) {
      const chunk = bundle[file];
      if (chunk?.type !== 'chunk') continue;
      if (chunk.moduleIds.some(id => /\/node_modules\/(?:react-markdown|remark-gfm)\//.test(id))) {
        this.error(`Markdown parser is eager via ${file}; load it on first use only`);
      }
      for (const dependency of chunk.imports) staticFiles.add(dependency);
    }
  },
};

// The new tree's toolchain: Vite 8, plugin-react 6 with the React Compiler wired through @rolldown/plugin-babel (plugin-react 6
// has no Babel option), the compiler pinned in package.json, and CSS Modules through Lightning CSS. The host's Vite 7 only
// bundles the finished package, so the two do not have to agree.
export default defineConfig({
  // Relative asset URLs, as in the editor build: a consumer's bundler copies the Smart Graph layout worker (`new URL('assets/…', import.meta.url)`) into its own assets.
  base: './',
  ...(cacheDir === undefined ? {} : { cacheDir }),
  plugins: [
    react(),
    compiler(),
    kitFonts(root),
    editorRuntimeBoundary(),
    lazyMarkdown,
  ],
  // TanStack Table's store reaches React's CommonJS with-selector shim, which a bundle cannot call in a browser (`require("react")`); React 19
  // has the hook, so the specifier points at an ES module of the kit's own (src/table/useSyncExternalStoreWithSelector.ts).
  resolve: { alias: { 'use-sync-external-store/shim/with-selector': path.join(root, 'src/table/useSyncExternalStoreWithSelector.ts') } },
  // The layout worker is fetched by URL, so a consumer's bundler copies it as it is and never minifies it: the kit does (`base` above).
  worker: { rolldownOptions: { output: { minify: true } } },
  css: {
    transformer: 'lightningcss',
    lightningcss: { cssModules: { pattern: '[name]_[local]_[hash]' } },
  },
  build: {
    outDir: outputDirectory(root),
    reportCompressedSize: false,
    emptyOutDir: true,
    license: { fileName: 'licenses.md' },
    lib: {
      // `index` is shared with plugins; `core` and `onDemand` are not exported and only keep its two halves in files of their own (scripts/registry.ts), `examples` is development-only, `theme` is the DOM-free authoring API, `tree` is the DOM-free tree model, `splitter` is the resize engine of a separator, free of React, and `cells` is the table's cells on a shared axis, loaded when a page asks for them.
      // Markdown implementation chunks are lazy; the separately built editor runtime has its own stylesheet.
      entry: {
        index: path.join(root, 'src/entry.ts'),
        core: path.join(root, 'src/core.ts'),
        onDemand: path.join(root, 'src/onDemand.ts'),
        examples: path.join(root, 'src/examples.ts'),
        theme: path.join(root, 'src/themeCompiler.ts'),
        tree: path.join(root, 'src/tree/index.ts'),
        splitter: path.join(root, 'src/splitter/index.ts'),
        cells: path.join(root, 'src/cells/index.ts'),
      },
      formats: ['es'],
      fileName: (_format, name) => `${name}.js`,
      cssFileName: 'styles',
    },
    rolldownOptions: {
      // React is the host's: a plugin and the host must render with one copy. The examples are written as a consumer writes
      // them, from "@omniviewdev/kit", and stay external so they render the same parts as the root entry. The font placeholder is
      // listed so that Vite does not warn about a URL it is meant to leave alone (scripts/kitFonts.ts).
      external: ['react', 'react-dom', 'react/jsx-runtime', 'react/compiler-runtime', '@omniviewdev/kit', '@omniviewdev/kit/cells', new RegExp(`^${FONT_URL_PLACEHOLDER}`)],
    },
    // The host minifies; the package stays readable and diffable. No source maps ship (strategy P2 D2.2).
    minify: false,
    cssMinify: false,
    sourcemap: false,
  },
  test: {
    // The examples import the kit by its public name; under test that name is the source entry.
    alias: { '@omniviewdev/kit/cells': path.join(root, 'src/cells/index.ts'), '@omniviewdev/kit': path.join(root, 'src/index.ts') },
    fsModuleCachePath: testCaches.fsModuleCachePath,
    // Each file gets a fresh VM. Use processes, not threads: age and log tests change the process time zone.
    pool: 'vmForks',
    projects: [
      {
        test: {
          name: 'node',
          environment: 'node',
          // The whole-tree contract tests (GraphCanvas layout rounds, eslint vocabulary ratchet) are CPU-bound and take about 5 s on shared CI runners.
          // The timeout is a hang guard, not a performance budget: no assertion depends on time.
          testTimeout: 20_000,
          include: ['src/**/*.test.ts', 'tokens/**/*.test.ts', 'eslint/**/*.test.mjs', 'scripts/**/*.test.ts'],
          exclude: [...configDefaults.exclude, ...domTests, ...forksOnly],
        },
      },
      {
        test: {
          name: 'forks',
          environment: 'node',
          pool: 'forks',
          include: forksOnly,
        },
      },
      {
        test: {
          name: 'dom',
          environment: 'jsdom',
          // The scale and a11y-matrix tests (400-row lists, large trees, 50k-line logs) are CPU-bound and run long on loaded 2-CPU CI runners.
          // The timeout is a hang guard, not a performance budget: no assertion depends on time.
          testTimeout: 20_000,
          setupFiles: ['./vitest.setup.ts'],
          include: domTests,
        },
      },
    ],
  },
});
