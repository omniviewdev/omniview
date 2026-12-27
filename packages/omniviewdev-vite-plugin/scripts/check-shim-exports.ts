import assert from 'node:assert/strict';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { runInNewContext } from 'node:vm';
import { transformSync } from 'esbuild';
import { safeFilename } from '../src/safeFilename';
import { SHARED_PACKAGES } from '../src/sharedPackages';
import { discoverExports, PLUGIN_STUBS } from './shared-exports';
import { generateShims } from './generate-shims';

const scriptDir = path.dirname(fileURLToPath(import.meta.url));
const shimsDir = process.env.OMNIVIEW_SHIMS_OUTPUT_DIRECTORY || path.resolve(scriptDir, '..', 'shims');

/** Evaluate the facade against the package's namespace and check every binding. */
export function validateShimExports(
  packageName: string,
  names: readonly string[],
  source: string,
  namespace: Record<string, unknown> = Object.fromEntries(names.map(name => [name, Object.freeze({ name })])),
): void {
  const module = { exports: {} as Record<string, unknown> };
  const code = transformSync(source, { format: 'cjs', loader: 'js' }).code;
  runInNewContext(code, {
    module,
    exports: module.exports,
    window: { __OMNIVIEW_SHARED__: { [packageName]: namespace } },
  });
  const actual = module.exports;
  assert.deepEqual(Object.keys(actual).sort(), [...names].sort(), `${packageName}: export names differ`);
  for (const name of names) {
    if (PLUGIN_STUBS[packageName]?.[name]) {
      assert.equal(typeof actual[name], 'function', `${packageName}: stub ${name} is not a function`);
      assert.notStrictEqual(actual[name], namespace[name], `${packageName}: ${name} must not pass the host's function to a plugin`);
      continue;
    }

    assert.strictEqual(actual[name], namespace[name], `${packageName}: incorrect singleton binding ${name}`);
  }
}

async function checkSharedShims(): Promise<void> {
  // Inspect each installed package once per build. Still read the files back
  // from disk and exercise their bindings against the actual namespaces.
  const generated = process.argv.includes('--generate') ? await generateShims() : undefined;
  const expectedFiles = SHARED_PACKAGES.map(name => `${safeFilename(name)}.mjs`).sort();
  assert.deepEqual(fs.readdirSync(shimsDir).filter(name => name.endsWith('.mjs')).sort(), expectedFiles,
    'Shared shim package names differ; regenerate shims after updating shared packages');
  for (const packageName of SHARED_PACKAGES) {
    const { names, namespace } = generated?.get(packageName) ?? await discoverExports(packageName);
    validateShimExports(packageName, names,
      fs.readFileSync(path.join(shimsDir, `${safeFilename(packageName)}.mjs`), 'utf8'), namespace);
  }
}

if (import.meta.main) {
  await checkSharedShims();
}
