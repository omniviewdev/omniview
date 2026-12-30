#!/usr/bin/env node
// What people are told about a change, and what may enter the repository. The commands are in packages/omniviewdev-vite-plugin/changes, where plugins have them from; this runs them with nothing installed but Node and Git.
import { realpathSync } from 'node:fs';
import { fileURLToPath, pathToFileURL } from 'node:url';

import { main } from '../packages/omniviewdev-vite-plugin/changes/cli.mjs';

if (
  process.argv[1] !== undefined &&
  import.meta.url === pathToFileURL(realpathSync(process.argv[1])).href
)
  process.exitCode = await main(process.argv.slice(2), {
    root: fileURLToPath(new URL('..', import.meta.url)),
  });
