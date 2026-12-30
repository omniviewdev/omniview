import { hash } from 'node:crypto';
import { readdirSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { normalizePath, type EnvironmentModuleNode, type Plugin } from 'vite';
import { attachManagedViteFeedback } from '../packages/omniviewdev-vite-plugin/src/feedback.ts';

// Compare the actual staged outputs, not source extensions. CSS modules can
// change JS class names, and a changed asset may still have the same URL.
function assets(dist: string) {
  const files = new Map<string, string>();
  function visit(directory: string) {
    for (const entry of readdirSync(directory, { withFileTypes: true })) {
      const file = path.join(directory, entry.name);
      if (entry.isDirectory()) {
        if (directory !== dist || entry.name !== 'types') visit(file);
      } else if (entry.isFile()) {
        files.set(normalizePath(file), hash('sha256', readFileSync(file)));
      } else {
        throw new Error('Unexpected kit asset');
      }
    }
  }
  visit(dist);
  return files;
}

/** The supervisor owns atomic directory swaps. Raw unlink/add notifications
 * are not a publication boundary, and must not race the authenticated release. */
export function managedKitFeedback(dist: string): Plugin {
  const root = normalizePath(dist);
  const stylesheet = `${root}/styles.css`;
  return {
    name: 'omniview-managed-kit-feedback',
    apply: 'serve',
    enforce: 'pre',
    config() {
      return {
        server: {
          watch: {
            ignored: (file: string) => {
              const name = normalizePath(file);
              return name === root || name.startsWith(`${root}/`);
            },
          },
        },
      };
    },
    configureServer(server) {
      const graph = server.environments.client.moduleGraph;
      let current = assets(dist);
      let isHeld = () => false;
      let pending: EnvironmentModuleNode | undefined;
      let interrupted = false;
      attachManagedViteFeedback(server, process.env.OMNIVIEW_VITE_FEEDBACK, {
        onReady(read) {
          isHeld = read;
        },
        onHold() {
          pending = undefined;
          interrupted = false;
        },
        onNavigation() {
          interrupted = true;
        },
        onRelease() {
          // Mixed JS/CSS needs one coherent document: the kit barrel exports
          // contexts, registries and functions, not just React components.
          const css = pending;
          pending = undefined;
          if (!css || interrupted || !css.isSelfAccepting) return false;
          server.ws.send({
            type: 'update',
            updates: [
              {
                type: 'js-update',
                path: css.url,
                acceptedPath: css.url,
                timestamp: css.lastHMRTimestamp,
              },
            ],
          });
          return true;
        },
      });
      server.middlewares.use((request, response, next) => {
        if (request.url !== '/__omniview_kit_prepare') return next();
        response.setHeader('Cache-Control', 'no-store');
        if (request.method !== 'GET' || !isHeld()) return response.writeHead(409).end();
        try {
          const published = assets(dist);
          if (!published.has(`${root}/index.js`) || !published.has(stylesheet))
            return response.writeHead(409).end();
          const changed = new Set<string>();
          for (const [file, digest] of published)
            if (current.get(file) !== digest) changed.add(file);
          for (const file of current.keys()) if (!published.has(file)) changed.add(file);
          const invalidated = new Set<EnvironmentModuleNode>();
          const timestamp = Date.now();
          pending = undefined;
          for (const file of changed) {
            const modules = graph.getModulesByFile(file);
            if (!modules) continue;
            for (const mod of modules) {
              graph.invalidateModule(mod, invalidated, timestamp, true);
              if (
                changed.size === 1 &&
                file === stylesheet &&
                modules.size === 1 &&
                mod.type === 'js'
              )
                pending = mod;
            }
          }
          current = published;
          if (!isHeld()) return response.writeHead(409).end();
          response.setHeader('X-Omniview-Kit-Prepared', '1');
          response.writeHead(204).end();
        } catch {
          pending = undefined;
          response.writeHead(409).end();
        }
      });
    },
  };
}
