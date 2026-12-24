/** Generate dev ESM facades over the host's shared singleton registry. */
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { SHARED_PACKAGES } from '../src/sharedPackages';
import { safeFilename } from '../src/safeFilename';
import { discoverExports, generateShim, type SharedExports } from './shared-exports';

const scriptDir = path.dirname(fileURLToPath(import.meta.url));
const shimsDir = process.env.OMNIVIEW_SHIMS_OUTPUT_DIRECTORY || path.resolve(scriptDir, '..', 'shims');

export async function generateShims(): Promise<ReadonlyMap<string, SharedExports>> {
  // Resolve every package before replacing any existing facade. Missing builds
  // must fail generation rather than silently publish default-only shims.
  const packages = new Map(await Promise.all(SHARED_PACKAGES.map(async packageName =>
    [packageName, await discoverExports(packageName)] as const)));
  fs.mkdirSync(shimsDir, { recursive: true });
  for (const filename of fs.readdirSync(shimsDir).filter(name => name.endsWith('.mjs'))) {
    fs.unlinkSync(path.join(shimsDir, filename));
  }
  for (const [packageName, { names }] of packages) {
    fs.writeFileSync(path.join(shimsDir, `${safeFilename(packageName)}.mjs`), generateShim(packageName, names));
  }
  console.log(`Generated ${packages.size} shim files in ${shimsDir}`);
  return packages;
}

if (import.meta.main) {
  await generateShims();
}
