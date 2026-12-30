/**
 * Vite plugins of the archive smoke's build (vite.config.ts).
 */
import fs from 'node:fs';
import path from 'node:path';

/**
 * Imports the in-page fake backend before the shell starts, and gives the smoke the loader's
 * page registry.
 *
 * @param {{ root: string, here: string }} options
 */
export function instrumentEntry({ root, here }) {
  const entry = path.join(root, 'ui-next/main.tsx');
  const loader = path.join(root, 'ui-next/plugins/loader/importBundle.ts');
  return {
    name: 'bench-app-instrument-entry',
    enforce: 'pre',
    transform(code, id) {
      // Next scopes SystemJS and the owner-bound runtime to a page load. Check exports against
      // that live registry, never the empty global System or a second copy of the shared modules.
      if (id === loader) {
        return `${code}\nwindow.__ovBench.importShared = (plugin, name) => pageLoads.get(plugin).registry.import(sharedId(name));`;
      }
      if (id !== entry) return undefined;
      return `import ${JSON.stringify(path.join(here, 'page/fake-backend.ts'))};\n${code}`;
    },
  };
}

const TYPES = { '.js': 'application/javascript', '.css': 'text/css', '.map': 'application/json' };

/**
 * `vite preview` also serves each plugin's built UI bundle at /_/plugins/<id>/assets/, where
 * the app's SystemJS loader looks for it, exactly as the native app serves ~/.omniview/plugins.
 *
 * @param {Record<string, string>} dirs plugin id -> assets directory
 */
export function servePluginAssets(dirs) {
  return {
    name: 'bench-app-plugin-assets',
    configurePreviewServer(server) {
      server.middlewares.use((req, res, next) => {
        const url = new URL(req.url ?? '/', 'http://x');
        // The fake transport needs no custom runtime, but Wails probes this
        // optional script. Serve an empty script rather than a browser error.
        if (url.pathname === '/wails/custom.js') {
          res.setHeader('Content-Type', 'application/javascript');
          res.end('');
          return;
        }
        const m = url.pathname.match(/^\/_\/plugins\/([^/]+)\/assets\/(.+)$/);
        if (m) {
          const dir = dirs[m[1]];
          const file = dir && path.join(dir, path.normalize(m[2]));
          if (!file || !file.startsWith(dir) || !fs.existsSync(file)) {
            res.statusCode = 404;
            res.end();
            return;
          }
          res.setHeader('Content-Type', TYPES[path.extname(file)] ?? 'application/octet-stream');
          fs.createReadStream(file).pipe(res);
          return;
        }
        // No Wails server: the runtime probes /wails/custom.js; everything else goes through the fake transport.
        if (url.pathname.startsWith('/wails/')) {
          res.statusCode = 404;
          res.end();
          return;
        }
        next();
      });
    },
  };
}
