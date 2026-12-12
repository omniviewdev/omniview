// Build both entry points before running: node theme-cli-parity.mjs OMNIVIEW_DEV OV_THEME.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdtemp, readFile, readdir, rename, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

const binaries = process.argv.slice(2).map(path => resolve(path));
assert.equal(binaries.length, 2, 'expected paths to omniview-dev and ov-theme');
const cwd = await mkdtemp(join(tmpdir(), 'ov-theme-parity-'));
const family = 'tideglass';
function run(index, args, expectedCode) {
  const command = index === 0 ? ['theme', ...args] : args;
  const result = spawnSync(binaries[index], command, { cwd, encoding: 'utf8', env: { ...process.env, NO_COLOR: '1' }, timeout: 30_000, maxBuffer: 8 << 20 });
  if (result.error) throw result.error;
  assert.equal(result.status, expectedCode, `${command.join(' ')}: ${result.stderr}\n${result.stdout}`);
  return { stdout: result.stdout, stderr: result.stderr };
}
function compare(args, code = 0) {
  const first = run(0, args, code);
  assert.deepEqual(run(1, args, code), first, `Different output for ${args.join(' ')}`);
  return first;
}
async function compareFiles(left, right) {
  const entries = await readdir(left, { withFileTypes: true });
  assert.deepEqual((await readdir(right)).sort(), entries.map(entry => entry.name).sort());
  for (const entry of entries) {
    const { name } = entry;
    if (entry.isDirectory()) await compareFiles(join(left, name), join(right, name));
    else assert.deepEqual(await readFile(join(left, name)), await readFile(join(right, name)), name);
  }
}
async function compareScaffold(id, ...options) {
  const args = ['new', id, ...options];
  const first = run(0, args, 0);
  const reference = join(cwd, `first-${id}`);
  await rename(join(cwd, id), reference);
  assert.deepEqual(run(1, args, 0), first);
  await compareFiles(reference, join(cwd, id));
}
try {
  await compareScaffold(family, '--variants', 'dark,light,hc-dark,hc-light');
  const familyFile = join(family, 'themes', `${family}.theme.json`);
  await compareScaffold('seeded', '--from', familyFile);
  const findings = JSON.parse(compare(['lint', family, '--json']).stdout).findings;
  assert.ok(Array.isArray(findings) && !findings.some(f => f.severity === 'error'));
  compare(['lint', family]);
  compare(['report', family]);
  compare(['lint', family, '--unknown-flag', '--json'], 2);
  const archive = join(cwd, 'theme.tar.gz');
  const pack = ['pack', family, '--out', archive];
  const packed = run(0, pack, 0);
  const contents = await readFile(archive);
  await rm(archive);
  assert.deepEqual(run(1, pack, 0), packed);
  assert.deepEqual(await readFile(archive), contents);
  const { stdout: tokens } = compare(['export', 'void']);
  const tokensPath = join(cwd, 'void.tokens.json');
  await writeFile(tokensPath, tokens);
  compare(['import', tokensPath, '--format', 'dtcg']);
  const vscode = join(cwd, 'editor.json');
  await writeFile(vscode, `{
    // Only the removed-text background passes strict lint.
    "type": "dark",
    "colors": {
      "foreground": "#000",
      "diffEditor.removedTextBackground": "#2018",
    },
  }`);
  const editor = compare(['import', vscode, '--format', 'vscode']);
  assert.match(editor.stderr, /"\/colors\/foreground": rejected: fg = #000000/);
  assert.deepEqual(JSON.parse(editor.stdout).variants[0].colors, { 'diff-removed-bg': '#22001188' });
  const converted = join(cwd, 'editor.theme.json');
  await writeFile(converted, editor.stdout);
  compare(['lint', converted]);

  const invalid = join(cwd, 'broken.theme.json');
  await writeFile(invalid, JSON.stringify({ schema: 'omniview.theme/v1', contract: 3, id: 'broken', name: 'Broken', variants: [{ id: 'dark', name: 'Dark', scheme: 'dark', extends: 'builtin:void', colors: { 'fg': '#FFFFFF', 'bg-window': '#FFFFFF' } }] }));
  const diagnostics = JSON.parse(compare(['lint', invalid, '--json'], 1).stdout);
  assert.ok(diagnostics.findings.some(item => item.severity === 'error' && item.role === 'fg'));
  compare(['lint', invalid], 1);
  const manifest = join(cwd, family, 'plugin.yaml');
  for (const [name, capabilities] of [['Tideglass', '[themes, typoz]'], ['[invalid]', '[themes]']]) {
    await writeFile(manifest, `id: tideglass\nname: ${name}\nversion: 0.1.0\ncapabilities: ${capabilities}\nthemes:\n  families: [themes/tideglass.theme.json]\n`);
    const result = JSON.parse(compare(['lint', family, '--json'], 1).stdout);
    assert.ok(result.findings.some(f => f.severity === 'error' && f.rule === 'schema'));
  }
  await writeFile(manifest, `id: tideglass\nname: Tideglass\nversion: 0.1.0\ncapabilities: [themes, visuals]\nvisuals: {packs: [visuals/brand.json]}\nthemes: {families: [themes/tideglass.theme.json]}\n`);
  const rejected = join(cwd, 'mixed.tar.gz');
  const lint = compare(['lint', family], 1);
  const packing = compare(['pack', family, '--out', rejected], 1);
  assert.match(lint.stdout, /must declare only the themes capability/);
  assert.equal(packing.stderr, lint.stdout);
  await assert.rejects(readFile(rejected), { code: 'ENOENT' });
  compare(['lint', familyFile]);
  console.log('Both binaries matched: scaffolds, lint, report, deterministic pack, DTCG and VS Code interchange, and validation failures.');
} finally {
  await rm(cwd, { recursive: true, force: true });
}
