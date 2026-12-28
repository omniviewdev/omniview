// Builds the fixture contributor from the three npm packages alone: `@omniviewdev/runtime`, `@omniviewdev/kit` and `@omniviewdev/vite-plugin`, and nothing else of this repository.
//
//   node fixtures/ui-contributor/check.mjs --version <semver>                  installs the three packages from the npm registry
//   node fixtures/ui-contributor/check.mjs --packs <directory>                 installs the `pnpm pack` tarballs of the three in <directory> instead (before a publish)
//   node fixtures/ui-contributor/check.mjs ... --keep                          leaves the scratch directory in place and prints it
//
// A scratch copy under the system's temporary directory is built, so no workspace, link or path of this checkout can reach it. The steps, each of which stops the run when it fails:
//   1. the owner's contract package (`points/`) is built and packed, as its owner publishes it; the contributor pins its exact version, and a pnpm override installs the tarball in place of a registry package;
//   2. `pnpm install` of the contributor (`ui/`), then `tsc --noEmit`, `oxlint` and `oxfmt --check` with the configs of `@omniviewdev/vite-plugin`;
//   3. `vite build` with the packager of `@omniviewdev/vite-plugin`;
//   4. what it wrote is `assets/extensions.v2.json`, `extensions.js` and `views.js` and nothing else, the manifest decodes with the runtime's own decoder, and the files import only names the host shares.
//
// Run by hand before a release that changes a package, and after the first publish of the three. It is not part of any CI job.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { cpSync, mkdtempSync, readdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import path from 'node:path';
import process from 'node:process';
import { fileURLToPath } from 'node:url';
import { parseArgs } from 'node:util';

const { values } = parseArgs({ options: { version: { type: 'string' }, packs: { type: 'string' }, keep: { type: 'boolean', default: false } } });
const here = path.dirname(fileURLToPath(import.meta.url));
const NAMES = { '@omniviewdev/runtime': 'runtime', '@omniviewdev/kit': 'kit', '@omniviewdev/vite-plugin': 'vite-plugin' };
const packs = values.packs === undefined ? undefined : path.resolve(values.packs);
const tarballOf = (name) => {
  assert.ok(packs !== undefined);
  const found = readdirSync(packs).filter((file) => file.startsWith(`omniviewdev-${NAMES[name]}-`) && file.endsWith('.tgz'));
  assert.equal(found.length, 1, `expected exactly one omniviewdev-${NAMES[name]}-<version>.tgz in ${packs}`);
  return path.join(packs, found[0]);
};
const tarVersion = (file) => JSON.parse(run('tar', ['-xzOf', file, 'package/package.json'])).version;
const version = values.version ?? (packs === undefined ? undefined : tarVersion(tarballOf('@omniviewdev/runtime')));
if (version === undefined) {
  console.error('usage: node fixtures/ui-contributor/check.mjs --version <semver> | --packs <directory> [--keep]');
  process.exit(2);
}

function run(command, args, cwd) {
  const result = spawnSync(command, args, { cwd, encoding: 'utf8', maxBuffer: 64 * 1024 * 1024 });
  assert.equal(result.status, 0, `${command} ${args.join(' ')}\n${result.stdout}\n${result.stderr}`);
  return result.stdout;
}
const readJson = (file) => JSON.parse(readFileSync(file, 'utf8'));
const writeJson = (file, value) => writeFileSync(file, `${JSON.stringify(value, null, 2)}\n`);

const scratch = mkdtempSync(path.join(tmpdir(), 'ui-contributor-'));
try {
  cpSync(path.join(here, 'points'), path.join(scratch, 'points'), { recursive: true });
  cpSync(path.join(here, 'ui'), path.join(scratch, 'ui'), { recursive: true });
  cpSync(path.join(here, 'plugin.yaml'), path.join(scratch, 'plugin.yaml'));
  const points = path.join(scratch, 'points');
  const ui = path.join(scratch, 'ui');

  // The three packages are one version: the pins of the fixture follow the version under test.
  for (const dir of [points, ui]) {
    const file = path.join(dir, 'package.json');
    const manifest = readJson(file);
    for (const field of ['dependencies', 'devDependencies', 'peerDependencies']) {
      for (const name of Object.keys(NAMES)) if (manifest[field]?.[name] !== undefined) manifest[field][name] = version;
    }
    writeJson(file, manifest);
  }

  const overrides = (extra) => {
    const lines = Object.entries(extra).map(([selector, file]) => `  '${selector}': file:${file}`);
    return lines.length === 0 ? '' : `overrides:\n${lines.join('\n')}\n`;
  };
  const packageOverrides = packs === undefined ? {} : Object.fromEntries(Object.keys(NAMES).map((name) => [name, tarballOf(name)]));
  const settings = readFileSync(path.join(ui, 'pnpm-workspace.yaml'), 'utf8');
  writeFileSync(path.join(points, 'pnpm-workspace.yaml'), settings + overrides(packageOverrides));

  console.log(`1/4 owner contract: pnpm install, build, pack (${packs === undefined ? 'registry' : 'tarballs'}, ${version})`);
  run('pnpm', ['install', '--no-frozen-lockfile'], points);
  run('pnpm', ['run', 'build'], points);
  run('pnpm', ['pack', '--pack-destination', scratch], points);
  const owner = path.join(scratch, 'fixture-npm-owner-points-1.0.0.tgz');

  writeFileSync(path.join(ui, 'pnpm-workspace.yaml'), settings + overrides({ ...packageOverrides, '@fixture/npm-owner-points@1.0.0': owner }));
  console.log('2/4 contributor: pnpm install, tsc --noEmit, oxlint and oxfmt with the published configs');
  run('pnpm', ['install', '--no-frozen-lockfile'], ui);
  run('pnpm', ['run', 'typecheck'], ui);
  run('pnpm', ['run', 'lint'], ui);
  run('pnpm', ['run', 'format:check'], ui);

  console.log('3/4 contributor: vite build');
  const output = path.join(scratch, 'out');
  const build = spawnSync('pnpm', ['exec', 'vite', 'build'], { cwd: ui, encoding: 'utf8', env: { ...process.env, OMNIVIEW_BUILD_OUTPUT_DIRECTORY: output } });
  assert.equal(build.status, 0, `${build.stdout}\n${build.stderr}`);

  console.log('4/4 output');
  const assets = path.join(output, 'assets');
  assert.deepEqual(readdirSync(assets).sort(), ['extensions.js', 'extensions.v2.json', 'views.js']);
  const require = createRequire(path.join(ui, 'package.json'));
  // The names the host serves to a contributor's views, as the installed vite-plugin states them.
  const shared = new Set(require('@omniviewdev/vite-plugin').EXTENSION_ROLE_IMPORTS_V1.views);
  const { readDependencies } = require('@omniviewdev/runtime/internal/bundle-v1');
  const { decodeExtensionManifest } = require('@omniviewdev/runtime/internal/extensions-v2');
  const manifest = decodeExtensionManifest('fixture-npm-contributor', readFileSync(path.join(assets, 'extensions.v2.json'), 'utf8'));
  assert.deepEqual(manifest.offers.map((offer) => offer.id).sort(), ['describe', 'facts']);
  for (const file of ['extensions.js', 'views.js']) {
    const imports = readDependencies(readFileSync(path.join(assets, file), 'utf8'));
    assert.ok(imports !== undefined, `${file} is not a System.register bundle`);
    const stray = imports.filter((name) => !shared.has(name));
    assert.deepEqual(stray, [], `${file} imports names the host does not share`);
  }
  console.log(`ok: the fixture contributor builds from @omniviewdev/{runtime,kit,vite-plugin}@${version} alone`);
} finally {
  if (values.keep) console.log(`kept ${scratch}`);
  else rmSync(scratch, { recursive: true, force: true });
}
