import path from 'node:path';
import { createServer, type Plugin, type ServerOptions, type ViteDevServer } from 'vite';
import { omniviewExtensionsV1 } from '../../src/index';

/** The dev server of a project as the host's workspace runs it: the preset, a page build that emits a `System.register` entry, a loopback port. `extra` are the project's other plugins and `options` its `server` options. */
export async function startDevServer(root: string, extra: Plugin[] = [], options: ServerOptions = {}): Promise<{ server: ViteDevServer; url: string }> {
  const server = await createServer({
    root, configFile: false, publicDir: false, logLevel: 'silent', appType: 'custom',
    plugins: [omniviewExtensionsV1(), ...extra],
    server: { host: '127.0.0.1', port: 0, ...options },
    build: { rollupOptions: { input: path.join(root, 'src/entry.ts'), output: { format: 'system', entryFileNames: 'assets/entry.js', chunkFileNames: 'assets/[name]-[hash].js' }, preserveEntrySignatures: 'exports-only' } },
  });
  await server.listen();
  const address = server.httpServer?.address();
  if (address === null || address === undefined || typeof address !== 'object') {
    throw new Error('the dev server does not listen on a port');
  }

  return { server, url: `http://127.0.0.1:${address.port}` };
}
