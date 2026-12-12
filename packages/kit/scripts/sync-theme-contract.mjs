import { mkdir, readFile, writeFile } from 'node:fs/promises';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const [sdk, marketplace, registryCLI, flag, ...extra] = process.argv.slice(2);
if (!sdk || !marketplace || !registryCLI || (flag !== undefined && flag !== '--check') || extra.length) {
  throw new Error('Usage: node packages/kit/scripts/sync-theme-contract.mjs SDK_CHECKOUT MARKETPLACE_CHECKOUT REGISTRY_CLI_CHECKOUT [--check]');
}

const host = fileURLToPath(new URL('../../../', import.meta.url));
const sdkTheme = resolve(sdk, 'pkg/theme');
const hostTheme = join(host, 'internal/themecontract');
const workers = [resolve(marketplace, 'worker/internal/themecontract'), resolve(registryCLI, 'internal/themecontract')];
const outputs = [
  [join(host, 'packages/kit/schema/theme/v1.json'), [resolve(sdk, 'schema/theme/v1.json')]],
  [join(hostTheme, 'vocabulary.json'), [sdkTheme, ...workers].map((dir) => join(dir, 'vocabulary.json'))],
  ...['family.go', 'manifest.go'].map((file) => [join(sdkTheme, file), [hostTheme, ...workers].map((dir) => join(dir, file))]),
];

const stale = [];
for (const [source, destinations] of outputs) {
  const expected = await readFile(source);
  for (const dest of destinations) {
    const actual = await readFile(dest).catch((error) => {
      if (error.code !== 'ENOENT') throw error;
      return undefined;
    });
    if (actual?.equals(expected)) continue;
    if (flag === '--check') {
      stale.push(dest);
    } else {
      await mkdir(dirname(dest), { recursive: true });
      await writeFile(dest, expected);
    }
  }
}
if (stale.length) {
  console.error(`Stale theme contract files:\n${stale.join('\n')}\nRun the same command without --check.`);
  process.exitCode = 1;
}
