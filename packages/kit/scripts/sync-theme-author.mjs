// Bridge the feature host's published SDK pin. The SDK owns this code; edit it there.
// See sync-theme-contract.mjs for the corresponding shared decoder and vocabulary.
import { execFileSync } from 'node:child_process';
import { mkdir, readFile, readdir, unlink, writeFile } from 'node:fs/promises';
import { dirname, join, relative, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const [checkout, mode, ...extra] = process.argv.slice(2);
if (!checkout || (mode !== undefined && mode !== '--check') || extra.length) {
  throw new Error('Usage: node packages/kit/scripts/sync-theme-author.mjs SDK_CHECKOUT [--check]');
}
const sdk = resolve(checkout);
const host = fileURLToPath(new URL('../../../', import.meta.url));
const out = join(host, 'internal/themeauthor');
const upstream = 'github.com/omniviewdev/plugin-sdk/pkg/theme';
const downstream = 'github.com/omniviewdev/omniview/internal';
// The compiler is the exception to the direction of the mirror: the kit generates it from the
// actual runtime admission rules. Never overwrite fresh kit output with an older SDK embed.
const compilerName = 'cli/compiler.js.txt';
const compiler = await readFile(join(out, compilerName));
const sdkCompiler = join(sdk, 'pkg/theme', compilerName);
const embedded = await readFile(sdkCompiler).catch(error => { if (error.code !== 'ENOENT') throw error; });
if (!embedded?.equals(compiler)) {
  if (mode) throw new Error('SDK compiler is stale. Generate the kit and rerun sync-theme-author without --check.');
  await writeFile(sdkCompiler, compiler);
}
// go list resolves //go:embed globs, including dependencies in private asset directories.
const format = '{{.ImportPath}}\t{{.Dir}}\t{{join .GoFiles "|"}}\t{{join .IgnoredGoFiles "|"}}\t{{join .EmbedFiles "|"}}';
const inventory = execFileSync('go', ['list', '-f', format, './pkg/theme/...'], {
  cwd: sdk, env: { ...process.env, GOWORK: 'off' }, encoding: 'utf8',
});
const expected = new Set();
const stale = [];
for (const line of inventory.trimEnd().split('\n')) {
  const [pkg, dir, go = '', ignored = '', embedded = ''] = line.split('\t');
  if (pkg === upstream) continue; // Already mirrored into internal/themecontract.
  if (!pkg.startsWith(`${upstream}/`)) throw new Error(`Unexpected package ${pkg}`);
  const subdir = pkg.slice(upstream.length + 1);
  for (const name of new Set([go, ignored, embedded].flatMap(group => group.split('|')).filter(name => name && !name.endsWith('_test.go')))) {
    const dest = join(out, subdir, name);
    let data = await readFile(join(dir, name));
    if (name.endsWith('.go')) {
      const original = data.toString();
      const code = original.replaceAll(`"${upstream}"`, `theme "${downstream}/themecontract"`)
        .replaceAll(`"${upstream}/`, `"${downstream}/themeauthor/`);
      // Rebased import paths can change their order within a Go import group.
      if (code !== original) data = execFileSync('gofmt', { input: code });
    }
    expected.add(dest);
    const old = await readFile(dest).catch(error => { if (error.code !== 'ENOENT') throw error; });
    if (old?.equals(data)) continue;
    stale.push(relative(host, dest));
    if (!mode) { await mkdir(dirname(dest), { recursive: true }); await writeFile(dest, data); }
  }
}
if (!expected.size) throw new Error('SDK contains no theme author packages');
async function removeObsolete(dir) {
  for (const file of await readdir(dir, { withFileTypes: true }).catch(error => { if (error.code !== 'ENOENT') throw error; return []; })) {
    const path = join(dir, file.name);
    if (file.isDirectory()) await removeObsolete(path);
    else if (!expected.has(path)) {
      stale.push(relative(host, path));
      if (!mode) await unlink(path);
    }
  }
}
await removeObsolete(out);
if (mode && stale.length) throw new Error(`Stale SDK snapshot:\n${stale.join('\n')}`);
console.log(`${expected.size} SDK author files ${mode ? 'checked' : 'synchronized'}`);
