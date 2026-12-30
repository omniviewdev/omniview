import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { defineConfig } from 'vite';
import {
  EDITOR_CORE_FILE,
  EDITOR_CORE_MODULE,
  EDITOR_CSS_NAME,
  EDITOR_CSS_URL,
  EDITOR_DIRECTORY,
  EDITOR_RUNTIME_FILE,
  editorAssets,
  localEditorSchemas,
} from './scripts/editorAssets.ts';
import { outputDirectory } from './scripts/outputDirectory.ts';

const root = path.dirname(fileURLToPath(import.meta.url));
const cacheDir = process.env['OMNIVIEW_VITE_CACHE_DIRECTORY'];

export default defineConfig({
  // The host rebundles the relative worker and stylesheet URLs into its own assets directory.
  base: './',
  ...(cacheDir === undefined ? {} : { cacheDir }),
  define: { [EDITOR_CSS_URL]: JSON.stringify(EDITOR_CSS_URL) },
  plugins: [editorAssets()],
  worker: { plugins: () => [localEditorSchemas()] },
  build: {
    outDir: path.join(outputDirectory(root), EDITOR_DIRECTORY),
    emptyOutDir: true,
    reportCompressedSize: false,
    lib: {
      entry: {
        [EDITOR_CORE_FILE]: fileURLToPath(import.meta.resolve(EDITOR_CORE_MODULE)),
        [EDITOR_RUNTIME_FILE]: path.join(root, 'src/components/CodeEditor/runtime.ts'),
      },
      formats: ['es'],
      fileName: (_format, entry) => entry,
      cssFileName: EDITOR_CSS_NAME,
    },
    license: { fileName: 'editor-LICENSE.md' },
    minify: true,
    sourcemap: false,
  },
});
