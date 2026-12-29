// The commands in the repository of a plugin, which has its own name, notes and pictures.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  symlinkSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, test } from 'node:test';
import { fileURLToPath } from 'node:url';

import { PLUGIN, readProfile } from './profile.mjs';

const script = fileURLToPath(new URL('cli.mjs', import.meta.url));
const made = [];
after(() => made.forEach((dir) => rmSync(dir, { recursive: true, force: true })));

function repository(remote) {
  const root = mkdtempSync(path.join(tmpdir(), 'plugin-'));
  made.push(root);
  const git = (...args) => {
    const who = ['-c', 'user.name=t', '-c', 'user.email=t@t', '-c', 'commit.gpgsign=false'];
    const result = spawnSync('git', ['-C', root, ...who, ...args], { encoding: 'utf8' });
    assert.equal(result.status, 0, result.stderr);
  };
  const write = (file, content) => {
    mkdirSync(path.dirname(path.join(root, file)), { recursive: true });
    writeFileSync(path.join(root, file), content);
  };
  const commit = (subject) => {
    git('add', '-A');
    git('commit', '-qm', subject);
  };
  const run = (...args) => {
    const [cwd, env] = Array.isArray(args[0]) ? args.shift() : ['.', {}];
    const result = spawnSync(process.execPath, [script, ...args], {
      cwd: path.join(root, cwd),
      encoding: 'utf8',
      env: { ...process.env, GITHUB_EVENT_PATH: '', ...env },
    });
    return { status: result.status, said: result.stdout + result.stderr };
  };
  git('init', '-q', '-b', 'main');
  git('remote', 'add', 'origin', remote);
  write('.gitignore', 'node_modules\n');
  write('ui/package.json', '{"dependencies":{"a":"1.0.0"}}');
  // Where a package manager puts it: a link to a store.
  mkdirSync(path.join(root, 'ui/node_modules/@omniviewdev'), { recursive: true });
  symlinkSync(
    fileURLToPath(new URL('..', import.meta.url)),
    path.join(root, 'ui/node_modules/@omniviewdev/vite-plugin'),
  );
  commit('start');
  const read = (file) => readFileSync(path.join(root, file), 'utf8');
  const name = () =>
    write(
      '.changes/config.json',
      JSON.stringify({ ...JSON.parse(read('.changes/config.json')), name: 'My plugin' }),
    );
  const add = (id, kind, ...more) => {
    const said = run(
      'add',
      id,
      '--kind',
      kind,
      '--area',
      'general',
      '--title',
      'Lists',
      '--body',
      'It has lists.',
      ...more,
    );
    assert.equal(said.status, 0, said.said);
  };
  return { root, git, write, commit, run, read, name, add };
}

const COMMAND = 'node ui/node_modules/@omniviewdev/vite-plugin/changes/cli.mjs';

test('a plugin starts with one command, and its releases are its own', () => {
  const { root, git, write, commit, run, read, name, add } = repository(
    'git@github.com:me/my-plugin.git',
  );
  git('tag', 'v0.1.0');
  assert.match(
    run('init').said,
    /comes after 0\.1\.0\. Left(?:.*\n)*.*write "name".*\n.*areas\.json/,
  );
  assert.match(run('init').said, /here already/);
  assert.match(run('check').said, /write "name", as people call it/);
  const config = JSON.parse(read('.changes/config.json'));
  assert.equal(config.repository, 'https://github.com/me/my-plugin');
  // Never a name that a package manager could look up somewhere else.
  assert.equal(config.command, COMMAND);
  name();
  commit('chore: changes');

  add('lists', 'new');
  write('ui/package.json', '{"dependencies":{"a":"1.1.0"}}');
  assert.match(run('check', '--base', 'v0.1.0').said, /changes: ok/);
  commit('feat: lists');
  assert.match(run('size', '--base', 'v0.1.0').said, /size: ok/);
  // A candidate, which has no folder.
  assert.equal(run('prepare', '0.2.0-rc.1').status, 0);
  assert.equal(JSON.parse(run('document', '0.2.0-rc.1').said).version, '0.2.0-rc.1');
  rmSync(path.join(root, 'docs'), { recursive: true });
  const { said } = run('prepare', '0.2.0');
  assert.match(said, /Wrote docs\/releases\/0\.2\.0\.md/);
  assert.ok(said.includes(`\`${COMMAND} notes 0.2.0\``), said);
  assert.doesNotMatch(said, /highlight/);
  const notes = read('docs/releases/0.2.0.md');
  assert.match(
    notes,
    /^\[Full changelog\]\(https:\/\/github\.com\/me\/my-plugin\/compare\/v0\.1\.0\.\.\.v0\.2\.0\)/,
  );
  assert.match(notes, /- \*\*General:\*\* Lists\. It has lists\./);
  assert.match(notes, /- `a`: 1\.0\.0 → 1\.1\.0/);
  assert.doesNotMatch(notes, /Download|Homebrew|omniviewdev/);
  assert.equal(existsSync(path.join(root, '.github')), false);

  const document = JSON.parse(run('document', '0.2.0').said);
  assert.equal(document.schema, 'omniview.release/v1');
  assert.deepEqual([document.version, document.base], ['0.2.0', '0.1.0']);
  assert.equal(document.changes[0].title, 'Lists');
  assert.match(run('document', '0.3.0').said, /\.changes\/0\.3\.0 is not there/);
  for (const none of [[], ['next']]) assert.match(run('document', ...none).said, /name a release/);
});

test('a document leaves out the pictures, which nobody could fetch', () => {
  const { write, run, name } = repository('https://github.com/me/my-plugin');
  run('init');
  name();
  write('.changes/0.1.0/release.json', '{"headline":"A","summary":"B."}');
  write(
    '.changes/0.1.0/lists.md',
    `---\nkind: new\narea: general\ntitle: Lists\nhighlight: 1\nmedia: a.webp 10x10 5 sha256:${'a'.repeat(64)}\nalt: Two lists\ncallouts: 10 10 Here\n---\n\nIt has lists.\n`,
  );
  const [change] = JSON.parse(run('document', '0.1.0').said).changes;
  assert.deepEqual(Object.keys(change).sort(), [
    'area',
    'highlight',
    'id',
    'kind',
    'text',
    'title',
  ]);
});

test('the first release has nothing before it', () => {
  const { git, commit, run, read, name, add } = repository('https://github.com/me/my-plugin');
  run('init');
  name();
  add('lists', 'new');
  commit('feat: lists');
  assert.match(run('prepare', '0.1.0').said, /Prepared 0\.1\.0: 1 changes, the first release/);
  assert.doesNotMatch(read('docs/releases/0.1.0.md'), /undefined|compare/);
  assert.equal(JSON.parse(run('document', '0.1.0').said).base, undefined);
  assert.match(run('ready', '0.1.0').said, /Not committed/);
  // Another release that came out, and that nobody wrote of.
  git('tag', 'v0.0.9');
  git('stash', '-qu');
  assert.match(run('prepare', '0.1.0').said, /0\.0\.9 is out and not here.*"handwritten": true/);
});

test('it works from any folder of the repository, and nowhere else', () => {
  const { root, run } = repository('https://github.com/me/my-plugin');
  const lost = run(['ui', { GIT_DIR: '/nowhere' }], 'init');
  assert.equal(lost.status, 1);
  assert.match(lost.said, /not a git repository/);
  assert.equal(existsSync(path.join(root, 'ui/.changes')), false);
  assert.equal(run(['ui', {}], 'init').status, 0);
  assert.equal(existsSync(path.join(root, '.changes/config.json')), true);
});

test('what a config says is checked, and says what to write', () => {
  const { root, write } = repository('https://github.com/me/my-plugin');
  const dir = path.join(root, '.changes');
  assert.equal(readProfile(dir).name, 'Omniview');
  const own = { name: 'Mine', repository: 'https://github.com/me/my-plugin' };
  write('.changes/config.json', JSON.stringify(own));
  assert.deepEqual(readProfile(dir), { ...PLUGIN, ...own });
  for (const [config, problem] of [
    ['{', /cannot be read/],
    ['null', /it is an object/],
    ['[]', /it is an object/],
    ['{"note":"x"}', /"note" means nothing here.*notes/],
    ['{"toString":"x"}', /means nothing here/],
    ['{"downloads":"no"}', /"downloads" is a boolean/],
    ['{"command":"a\\n::error::b"}', /one line/],
    ['{"repository":"https://github.com/me/my-plugin"}', /write "name"/],
    ['{"name":" "}', /write "name"/],
    ['{"name":"Mine"}', /an address such as/],
    ...['me/my-plugin', 'https://github.com/me/a.git', 'https://github.com/../..'].map(
      (repository) => [JSON.stringify({ ...own, repository }), /an address such as/],
    ),
    ...[
      'docs/notes.md',
      '../{version}',
      '/{version}',
      '.git/{version}',
      '.changes/{version}.md',
      'a/./{version}',
    ].map((notes) => [JSON.stringify({ ...own, notes }), /a path in this repository/]),
  ]) {
    write('.changes/config.json', config);
    assert.throws(() => readProfile(dir), problem, config);
  }
});
