/**
 * Build of the desktop frontend for the plugin archive smoke (bench/app/archive-smoke.mjs): the
 * app's own vite.config.ts, plus a fake backend in the page, with no Go backend. `vite preview`
 * also serves the Kubernetes plugin's built UI bundle at /_/plugins/kubernetes/assets/, where
 * the app's SystemJS loader looks for it.
 */
import { defineConfig, type UserConfig } from 'vite';
import path from 'node:path';

import { instrumentEntry, servePluginAssets } from './harness-plugins.mjs';
import {
  pluginAssetDirectory,
  pluginMetadataFile,
  pluginMetadataModule,
} from './plugin-bundle.mjs';
import { wailsBindingIndex } from '../vite/wails-binding-index';

const here = import.meta.dirname;
const root = path.resolve(here, '../..');
const bindingsRoot = path.join(
  root,
  'packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview',
);

export default defineConfig(async () => {
  // Imported here: evaluating the app's config reads the environment of the run.
  const app = (await import('../../vite.config')).default as UserConfig;
  const pluginMetadata = pluginMetadataFile(root);
  return {
    ...app,
    // The app's Vitest settings mean nothing here.
    test: undefined,
    plugins: [
      {
        name: 'ov-bench-plugin-metadata',
        resolveId: (id: string) =>
          id === 'virtual:bench-kubernetes-plugin' ? '\0bench-kubernetes-plugin' : null,
        load: (id: string) =>
          id === '\0bench-kubernetes-plugin' ? pluginMetadataModule(pluginMetadata) : null,
      },
      instrumentEntry({ root, here }),
      wailsBindingIndex(bindingsRoot),
      servePluginAssets({ kubernetes: pluginAssetDirectory(root) }),
      ...(app.plugins ?? []),
    ],
    define: {
      ...app.define,
      'import.meta.env.BENCH_VERBOSE': JSON.stringify(process.env.BENCH_VERBOSE ?? ''),
    },
    preview: { port: 0, strictPort: true },
  } as UserConfig;
});
