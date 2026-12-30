// The frame fixture, built with the window's new frame and served, for the probes that look at it.
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

process.env.OMNIVIEW_NEW_FRAME = '1';
const { build, loadConfigFromFile, mergeConfig } = await import('vite');

const here = path.dirname(fileURLToPath(import.meta.url));
const repo = path.resolve(here, '../../..');

/** Builds the fixture into a folder of its own. `base` is the address of its page, and `stop` ends the server and takes the folder away. A page that is served by now, `BASE`, is taken as it is. */
export async function serveFrame() {
  if (process.env.BASE) return { base: process.env.BASE, stop: () => undefined };
  const dist = mkdtempSync(path.join(os.tmpdir(), 'frame-'));
  const loaded = await loadConfigFromFile(
    { command: 'build', mode: 'production' },
    path.join(repo, 'vite.config.ts'),
  );
  await build(
    mergeConfig(loaded.config, {
      configFile: false,
      logLevel: 'warn',
      mode: 'production',
      build: {
        outDir: dist,
        emptyOutDir: true,
        rollupOptions: { input: [path.join(here, 'frame-fixture.html')] },
      },
    }),
  );
  const TYPES = {
    '.html': 'text/html',
    '.js': 'text/javascript',
    '.css': 'text/css',
    '.woff2': 'font/woff2',
  };
  const server = http.createServer((request, response) => {
    try {
      const file = path.join(dist, path.normalize(new URL(request.url, 'http://x').pathname));
      const body = readFileSync(file);
      response.writeHead(200, {
        'content-type': TYPES[path.extname(file)] ?? 'application/octet-stream',
      });
      response.end(body);
    } catch {
      response.writeHead(404).end();
    }
  });
  await new Promise((resolve) => {
    server.listen(0, '127.0.0.1', resolve);
  });
  const base = `http://127.0.0.1:${server.address().port}/shell/probes/frame-fixture.html`;
  return {
    base,
    stop: () => {
      server.close();
      rmSync(dist, { recursive: true, force: true });
    },
  };
}
