import { writeFile } from 'node:fs/promises';
import path from 'node:path';

import react from '@vitejs/plugin-react';
import { build, type Plugin } from 'vite';

const mime: Readonly<Record<string, string>> = {
  '.css': 'text/css',
  '.html': 'text/html',
  '.js': 'text/javascript',
  '.woff2': 'font/woff2',
  '.ttf': 'font/ttf',
  '.svg': 'image/svg+xml',
  '.wasm': 'application/wasm',
};

/** Build an independent entry. The private native protocol serves this directory, not Wails. */
export function privateEditor(uiRoot: string, appOutDir: string): Plugin {
  const root = path.join(uiRoot, 'private-editor');
  const outDir = path.join(appOutDir, 'private-editor');
  return {
    name: 'omniview-private-editor',
    apply: 'build',
    async closeBundle() {
      await build({
        configFile: false,
        root,
        publicDir: false,
        base: './',
        build: { outDir, emptyOutDir: true, sourcemap: false },
        plugins: [react(), {
          name: 'omniview-private-editor-manifest',
          async writeBundle(_options, bundle) {
            const files: Record<string, string> = {};
            for (const name of Object.keys(bundle).sort()) {
              const type = mime[path.extname(name)];
              if (type === undefined || !/^(?:index\.html|assets\/[\w.-]+)$/.test(name)) {
                this.error(`Invalid private editor asset: ${name}`);
              }
              files[name] = type;
              const output = bundle[name];
              if (output.type === 'chunk') {
                const foreign = Object.keys(output.modules).find(id => id.includes('@wailsio/runtime') ||
                  (id.startsWith(`${uiRoot}${path.sep}`) && !id.startsWith(`${root}${path.sep}`)));
                if (foreign !== undefined) this.error(`Private editor includes a shared renderer module: ${foreign}`);
              }
            }
            if (files['index.html'] !== mime['.html']) this.error('Private editor has no generated entry');
            await writeFile(path.join(outDir, 'manifest.json'), `${JSON.stringify({ entry: 'index.html', files })}\n`);
          },
        }],
      });
    },
  };
}
