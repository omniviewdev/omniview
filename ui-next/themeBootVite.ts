import { createHash } from 'node:crypto';
import { resolve } from 'node:path';
import { build } from 'esbuild';
import type { Plugin } from 'vite';

// A classic head script can paint independently of Vite's deferred React graph.
// Keep it same-origin and immutable in release builds; no executable inline data.
export function themeBootAsset(entry: string): Plugin {
  // The host reserves /_/ for plugin assets before requests reach the Vite proxy.
  const devURL = '/assets/theme-boot.js';
  let url = devURL;
  let isAppBuild = false;
  const compile = async () => {
    const result = await build({
      entryPoints: [entry],
      bundle: true,
      write: false,
      format: 'iife',
      platform: 'browser',
      target: ['safari16.4', 'chrome111'],
      minify: true,
    });
    return result.outputFiles[0].contents;
  };

  return {
    name: 'omniview-theme-boot',
    configResolved(config) {
      const input = config.build.rollupOptions.input;
      const paths = typeof input === 'string' ? [input] : Object.values(input ?? {});
      isAppBuild =
        config.command === 'build' &&
        (paths.length === 0 ||
          paths.some((path) => resolve(config.root, path) === resolve(config.root, 'index.html')));
    },
    async buildStart() {
      if (!isAppBuild) {
        return;
      }

      const source = await compile();
      const hash = createHash('sha256').update(source).digest('hex').slice(0, 16);
      const fileName = `assets/theme-boot-${hash}.js`;
      this.emitFile({ type: 'asset', fileName, source });
      url = `/${fileName}`;
    },
    configureServer(server) {
      server.middlewares.use(devURL, (_request, response, next) => {
        void compile().then((source) => {
          response.setHeader('Content-Type', 'text/javascript; charset=utf-8');
          response.setHeader('Cache-Control', 'no-store');
          response.end(source);
        }, next);
      });
    },
    transformIndexHtml: {
      order: 'post',
      handler(html) {
        if (!html.includes('data-ov-boot-pending')) {
          return [];
        }

        return [
          { tag: 'script', attrs: { src: url, blocking: 'render' }, injectTo: 'head-prepend' },
        ];
      },
    },
  };
}
