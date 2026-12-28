// Which shell the archive smoke tries a plugin package in: the one the package was built for, never the one its version or
// the caller's ref suggests. This file imports nothing but Node: the workflow runs it before it installs the host it names.
import { existsSync, readFileSync } from 'node:fs';
import path from 'node:path';
import { pathToFileURL } from 'node:url';

/**
 * `next` for a package of the new UI, `current` for one of the old. `ov plugin pack` writes contract.json, and its `host/`
 * surfaces come from the new UI's build alone (`omniviewBundleV1()`), so an old-UI package has no such file or no such use.
 */
export function archiveUI(directory, ref) {
  const file = path.join(directory, 'contract.json');
  let ui = 'current';
  if (existsSync(file)) {
    const { format, uses } = JSON.parse(readFileSync(file, 'utf8'));
    if (format !== 'omniview.plugin-facts/v1')
      throw new Error(`Cannot read the plugin facts of format ${format} in ${file}`);
    // Every packed plugin uses something: a file that names no use says nothing about its UI.
    if (!uses?.length) throw new Error(`The plugin facts in ${file} names no use`);
    if (uses.some((use) => use.surface.startsWith('host/'))) ui = 'next';
  }
  // The new UI's channel reaches the new UI only: an old-UI package must not pass there.
  if (ref === 'refs/heads/feature/ui-next' && ui !== 'next')
    throw new Error('A package from feature/ui-next is not built for the new UI');
  return ui;
}

if (process.argv[1] !== undefined && import.meta.url === pathToFileURL(process.argv[1]).href) {
  process.stdout.write(`ui=${archiveUI(process.argv[2], process.env.GITHUB_REF)}\n`);
}
