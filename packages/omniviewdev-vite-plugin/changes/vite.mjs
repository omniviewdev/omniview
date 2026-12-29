// The releases as a module of the window: `import { releases } from 'virtual:releases'`. They are compiled from .changes/ in the build, so the tree holds no generated copy.
// The dev server also answers for the pictures that are in the tree, under the address the host answers for in the app.
import { createHash } from 'node:crypto';
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { join } from 'node:path';

import { documents } from './document.mjs';

const ID = 'virtual:releases';
const RESOLVED = `\0${ID}`;

function* pictures(root) {
  const notes = join(root, '.github/release-notes');
  if (!existsSync(notes)) return;
  for (const entry of readdirSync(notes, { withFileTypes: true }))
    if (entry.isDirectory())
      for (const file of readdirSync(join(notes, entry.name))) yield join(notes, entry.name, file);
}

/** @returns {import('vite').Plugin} */
export function releases(root) {
  const dir = join(root, '.changes');
  return {
    name: 'omniview-releases',
    resolveId: (id) => (id === ID ? RESOLVED : undefined),
    load(id) {
      if (id !== RESOLVED) return undefined;
      for (const entry of readdirSync(dir, { recursive: true, withFileTypes: true }))
        if (entry.isFile()) this.addWatchFile(join(entry.parentPath, entry.name));
      const read = documents(dir, {
        leftOut: ({ where, text }) => this.warn(`${where}: ${text}. It is left out of this build.`),
      });
      return `export const releases = ${JSON.stringify(read)};`;
    },
    configureServer(server) {
      let found;
      server.middlewares.use('/release-media/', (request, response, next) => {
        found ??= new Map(
          [...pictures(root)].map((file) => {
            const bytes = readFileSync(file);
            return [createHash('sha256').update(bytes).digest('hex'), bytes];
          }),
        );
        const bytes = found.get(/^\/([0-9a-f]{64})\.webp$/.exec(request.url ?? '')?.[1]);
        if (bytes === undefined) return next();
        response.setHeader('Content-Type', 'image/webp');
        response.end(bytes);
      });
    },
  };
}
