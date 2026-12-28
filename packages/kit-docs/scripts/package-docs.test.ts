import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import {
  cpSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  readdirSync,
  realpathSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import { homedir, tmpdir } from 'node:os';
import path from 'node:path';
import { after, before, test } from 'node:test';
import { fileURLToPath } from 'node:url';

/*
 * The text for agents that the kit package ships. It is generated in a copy of the two packages, committed there, with the version stamped as the publish stamps it, so nothing of this checkout is written.
 */

const repository = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../..');
const scratch = mkdtempSync(path.join(tmpdir(), 'omniview kit text '));
const root = realpathSync(scratch);
const kit = path.join(root, 'packages/kit');
const run = (command: string, args: readonly string[], cwd: string) =>
  execFileSync(command, args, { cwd, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });

after(() => rmSync(root, { recursive: true, force: true }));
before(() => {
  for (const name of ['packages/kit', 'packages/kit-docs']) {
    cpSync(path.join(repository, name), path.join(root, name), {
      recursive: true,
      filter: (source) =>
        !/(^|\/)(node_modules|dist|public|llms|llms\.txt|\.tool-cache)$/u.test(source),
    });
    symlinkSync(path.join(repository, name, 'node_modules'), path.join(root, name, 'node_modules'));
  }
  symlinkSync(path.join(repository, 'node_modules'), path.join(root, 'node_modules'));
  const beside = readdirSync(repository).filter((name) =>
    /^tsconfig.*\.json$|^\.gitignore$/u.test(name),
  );
  for (const file of beside) {
    cpSync(path.join(repository, file), path.join(root, file));
  }
  run('git', ['init', '-q'], root);
  run('git', ['add', 'packages', ...beside], root);
  run(
    'git',
    ['-c', 'user.name=test', '-c', 'user.email=test@example.invalid', 'commit', '-qm', 'kit'],
    root,
  );

  const manifest = path.join(kit, 'package.json');
  writeFileSync(
    manifest,
    JSON.stringify({ ...JSON.parse(readFileSync(manifest, 'utf8')), version: '9.9.9' }, null, 2),
  );
  // What an earlier run left and this one does not write is not packed.
  mkdirSync(path.join(kit, 'llms/components'), { recursive: true });
  writeFileSync(path.join(kit, 'llms/components/gone.md'), 'stale');

  const { scripts }: { scripts: Record<string, string> } = JSON.parse(
    readFileSync(manifest, 'utf8'),
  );
  assert.ok(scripts.prepack, 'the kit has a prepack step');
  run('sh', ['-c', scripts.prepack], kit);
});

/** The files of the tarball of the kit, packed as it is after its `prepack`. */
const packed = (): string[] =>
  (
    JSON.parse(run('npm', ['pack', '--dry-run', '--json', '--ignore-scripts'], kit)) as Array<{
      files: Array<{ path: string }>;
    }>
  )[0]!.files.map((file) => file.path);
const under = (directory: string): string[] =>
  readdirSync(directory, { recursive: true, withFileTypes: true })
    .filter((entry) => entry.isFile())
    .map((entry) => path.relative(directory, path.join(entry.parentPath, entry.name)));
const texts = (): string[] => [
  'llms.txt',
  ...under(path.join(kit, 'llms')).map((file) => `llms/${file}`),
];

test('prepack writes the text of a kit whose version the publish stamped, and the tarball holds exactly it', () => {
  const files = packed();
  assert.ok(files.includes('llms.txt'));
  assert.ok(files.includes('llms/api.md'));
  assert.deepEqual(
    files.filter((file) => file === 'llms.txt' || file.startsWith('llms/')).sort(),
    texts().sort(),
  );
  assert.ok(
    !existsSync(path.join(kit, 'llms/components/gone.md')),
    'a file of an earlier run is removed',
  );
  assert.ok(!existsSync(path.join(kit, 'llms/llms.txt')), 'one index');
  assert.ok(!existsSync(path.join(root, 'packages/kit-docs/public')), 'the site is not generated');
  assert.equal(
    run('git', ['status', '--porcelain'], root).trim(),
    'M packages/kit/package.json',
    'what is written is ignored',
  );
});

test('every relative link of every file resolves to a file of the package', () => {
  const files = new Set(packed());
  const broken: string[] = [];
  const check = (from: string, target: string) => {
    const resolved = path.posix.normalize(
      path.posix.join(path.posix.dirname(from), target.split('#')[0]!),
    );
    if (!files.has(resolved)) broken.push(`${from} -> ${target}`);
  };
  let links = 0;
  for (const file of texts().filter((name) => name.endsWith('.md') || name === 'llms.txt')) {
    const prose = readFileSync(path.join(kit, file), 'utf8')
      .replace(/^(`{3,}).*?^\1$/gmsu, '')
      .replace(/`[^`\n]*`/gu, '');
    for (const [, target] of prose.matchAll(/\]\(([^)\s]+)\)/gu)) {
      if (/^(https?:|#|mailto:)/u.test(target!)) continue;
      links += 1;
      check(file, target!);
    }
  }
  const catalog = JSON.parse(readFileSync(path.join(kit, 'llms/catalog.json'), 'utf8')) as {
    parts: Record<string, { examples: Array<{ source: string }> }>;
  };
  for (const { examples } of Object.values(catalog.parts)) {
    for (const { source } of examples) check('llms/catalog.json', source);
  }
  assert.ok(links > 100, `${links} links were read`);
  assert.deepEqual(broken, []);
});

test('no file of the text holds a path of the machine that wrote it', () => {
  for (const file of texts()) {
    const text = readFileSync(path.join(kit, file), 'utf8');
    // The folders of this run, each by its full name: an example may well show a path such as `/tmp`.
    for (const local of [repository, homedir(), scratch, root]) {
      assert.ok(!text.includes(local), `${file} holds ${local}`);
    }
  }
});
