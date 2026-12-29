import { build } from 'vite';
import { expect, it } from 'vitest';
import { localEditorSchemas } from './editorAssets.ts';

// Run the native filter as well as the hook. A missed worker leaves the language
// service free to select a schema from the document instead of the host.
it.each(['/', '\\'])('checks both worker entry points with %s separators', async (separator) => {
  for (const worker of [
    'monaco-yaml/yaml.worker.js',
    'monaco-editor/esm/vs/language/json/json.worker.js',
  ]) {
    const id = `C:/project/node_modules/${worker}?worker_file&type=module`.replaceAll(
      '/',
      separator,
    );
    await expect(
      build({
        configFile: false,
        logLevel: 'silent',
        plugins: [
          {
            name: 'changed-worker',
            enforce: 'pre',
            resolveId: (source) => (source === 'worker-entry' ? id : null),
            load: (source) => (source === id ? 'export const changed = true;' : null),
          },
          localEditorSchemas(),
        ],
        build: { write: false, rolldownOptions: { input: 'worker-entry' } },
      }),
    ).rejects.toThrow('The editor schema hint code changed');
  }
});
