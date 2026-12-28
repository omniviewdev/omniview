/// <reference types="vitest/config" />
import { defineConfig } from "vite";
import { configDefaults } from "vitest/config";
import { resolve, sep } from "path";
import dts from "vite-plugin-dts";
import react from "@vitejs/plugin-react";

import { fileURLToPath } from 'url';
import { dirname } from 'path';
import { vitestCaches } from '../../vitest.cache';

// if in ESM context
const __filename = fileURLToPath(import.meta.url);
const __dirname = dirname(__filename);
const outputDirectory = process.env.OMNIVIEW_BUILD_OUTPUT_DIRECTORY || 'dist';
const testCaches = vitestCaches(__dirname);
const kitRoot = resolve(__dirname, "../kit").replaceAll("\\", "/") + "/";

// TSX tests render components. These plain TS files also use renderHook or browser APIs.
const domTests = [
  '**/*.{test,spec}.tsx',
  'src/connection/connectionReadiness.linger.test.ts',
  'src/connection/connectionReadiness.silent.test.ts',
  'src/diagnosticRuntimeIdentity.test.ts',
  'src/documentObservation.test.ts',
  'src/errors/parseAppError.test.ts',
  'src/hooks/**/use*.test.ts',
  'src/logSession.test.ts',
  // The runtime barrel loads browser-only dependencies through ConnectionBoundary.
  'src/ui/{callAction,contract/prose,v2}.test.ts',
  'src/viewdata/{graph,store}.test.ts',
];

// Native structuredClone must produce same-realm objects for equality and query key checks.
const forksOnly = [
  'src/hooks/resource/useEditorSchema.test.ts',
  'src/resource/v2/extensionRoot.test.ts',
];

const externals = [
  // REACT
  "react",
  "react/jsx-runtime",
  "react/compiler-runtime",
  "react-router",
  "react-router/dom",
  "react-dom",
  "react-icons",
  "@tanstack/react-query",

  // OMNIVIEW
  "@omniviewdev/base-ui",
  // The contract's own checks read a few names of the kit (a glyph's name, a status role or refinement, a chip tone, the unit registry); the kit is the plugin's and the host's, not a copy of this package's.
  "@omniviewdev/kit",
]

// The entries written as a module only. The test entry imports the kit, which has an ES module and no CommonJS file: a `.cjs` of the entry would `require` a package that cannot be required, so none is written (its `exports` has no `require`).
const moduleOnly: Record<string, true> = { "ui/testing": true };

// https://vitejs.dev/config/
export default defineConfig({
  cacheDir: testCaches.cacheDir ?? process.env.OMNIVIEW_VITE_CACHE_DIRECTORY,
  build: {
    outDir: outputDirectory,
    lib: {
      // The object form names each output after its key: `ui/v2` writes `dist/ui/v2.js` (and `.cjs`), the path the package's `exports` map names.
      entry: {
        index: resolve(__dirname, "src/index.ts"),
        api: resolve(__dirname, "src/api.ts"),
        models: resolve(__dirname, "src/models.ts"),
        runtime: resolve(__dirname, "src/runtime.ts"),
        "ui/v2": resolve(__dirname, "src/ui/v2.ts"),
        "ui/extensions/v2": resolve(__dirname, "src/ui/extensions/v2.ts"),
        "ui/testing": resolve(__dirname, "src/ui/testing.ts"),
        "internal/bundle-v1": resolve(__dirname, "src/ui/bundle/imports.ts"),
        "internal/extensions-v2": resolve(__dirname, "src/ui/extensions/wire.ts"),
      },
      name: "@omniview/runtime",
    },
    rollupOptions: {
      external: externals,
      output: {
        globals: {
          'react': 'react',
          'react-dom': 'ReactDOM',
          'react-router': 'ReactRouter',
          'react-router/dom': 'ReactRouterDOM',
          'react/jsx-runtime': 'react/jsx-runtime',
        },
      },
    }
  },
  plugins: [
    {
      // The workspace can reuse this build when only the kit's JS or CSS changes
      // (omniviewExternalKit). Reject even a transitive or relative kit import.
      name: "external-kit",
      apply: "build",
      buildEnd() {
        for (const id of this.getModuleIds()) {
          const file = id.replaceAll("\\", "/");
          if (file.startsWith(kitRoot) || file.includes("/node_modules/@omniviewdev/kit/")) {
            this.error(`Runtime must keep @omniviewdev/kit external, but resolved ${id}`);
          }
        }
      },
    },
    {
      name: "module-only-entries",
      generateBundle(options, bundle) {
        if (options.format !== "cjs") {
          return;
        }

        for (const [file, output] of Object.entries(bundle)) {
          if (output.type === "chunk" && output.isEntry && moduleOnly[output.name] === true) {
            delete bundle[file];
          }
        }
      },
    },
    react({
      // Kit is external in production. The test alias reads its registry from source;
      // don't run the runtime's compiler over Kit's entire component library.
      exclude: [/\/node_modules\//, /\.(?:test|spec)\.[jt]sx?$/, /\/packages\/kit\/src\//, /\/src\/bindings\//],
      babel: { plugins: [["babel-plugin-react-compiler", { target: "19" }]] },
    }),
    !process.env.VITEST && dts({
      tsconfigPath: './tsconfig.app.json',
      outDirs: outputDirectory,
      // The curated entry's declarations come from their own program (tsconfig.ui-v2.json, `dist/ui-v2/`): this program holds the main barrel, and an
      // inferred type in a declaration emitted from it would name the barrel (`import('../..')`) and so reach the previous UI library.
      beforeWriteFile: (filePath) => (filePath.split(sep).join("/").startsWith(`${resolve(__dirname, outputDirectory, "ui").split(sep).join("/")}/`) ? false : undefined),
    }),
  ],
  test: {
    fsModuleCachePath: testCaches.fsModuleCachePath,
    globals: true,
    pool: 'vmForks',
    projects: [
      {
        test: {
          name: 'node',
          environment: 'node',
          exclude: [...configDefaults.exclude, ...domTests, ...forksOnly],
        },
      },
      {
        test: {
          name: 'dom',
          environment: 'jsdom',
          include: domTests,
          exclude: [...configDefaults.exclude, ...forksOnly],
        },
      },
      {
        test: {
          name: 'forks',
          environment: 'jsdom',
          pool: 'forks',
          include: forksOnly,
        },
      },
    ],
    // The contract's checks read the kit's own registry of glyphs and statuses. Its source is what a test here reads, as the kit's own tests read it, so that no build of the kit has to come first.
    alias: { '@omniviewdev/kit': resolve(__dirname, '../kit/src/index.ts') },
  },
});
