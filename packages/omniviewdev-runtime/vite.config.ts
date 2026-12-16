/// <reference types="vitest/config" />
import { defineConfig } from "vite";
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

// The entries written as a module only. Each imports the kit (the test entry for its names, the host's `api` and the curated `ui/v2` for the helpers that draw the history's graph), which has an ES module and no CommonJS file: a `.cjs` of the entry would `require` a package that cannot be required, so none is written (its `exports` has no `require`).
const moduleOnly: Record<string, true> = { api: true, "ui/v2": true, "ui/testing": true };

// https://vitejs.dev/config/
export default defineConfig({
  cacheDir: process.env.OMNIVIEW_VITE_CACHE_DIRECTORY ?? testCaches.cacheDir,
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
        "ui/extensions/v1": resolve(__dirname, "src/ui/extensions/v1.ts"),
        "ui/testing": resolve(__dirname, "src/ui/testing.ts"),
        "internal/extensions-v1": resolve(__dirname, "src/ui/extensions/wire.ts"),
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
    react({ babel: { plugins: [["babel-plugin-react-compiler", { target: "19" }]] } }),
    dts({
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
    environment: 'jsdom',
    // The contract's checks read the kit's own registry of glyphs and statuses. Its source is what a test here reads, as the kit's own tests read it, so that no build of the kit has to come first.
    alias: { '@omniviewdev/kit': resolve(__dirname, '../kit/src/index.ts') },
  },
});
