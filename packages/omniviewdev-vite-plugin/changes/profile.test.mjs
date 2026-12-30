// The commands in the repository of a plugin, which has its own name, notes and pictures.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  realpathSync,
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

function repository(remote, ui = 'ui') {
  // The temporary folder of a Mac is a link, and Git names where it leads.
  const root = realpathSync(mkdtempSync(path.join(tmpdir(), 'plugin-')));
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
  // By its own path, or by the one that a plugin's author types.
  let as = script;
  const installed = () => {
    as = path.join(root, ui, 'node_modules/@omniviewdev/vite-plugin/changes/cli.mjs');
  };
  const run = (...args) => {
    const [cwd, env] = Array.isArray(args[0]) ? args.shift() : ['.', {}];
    const result = spawnSync(process.execPath, [as, ...args], {
      cwd: path.join(root, cwd),
      encoding: 'utf8',
      env: { ...process.env, GITHUB_EVENT_PATH: '', ...env },
    });
    return { status: result.status, said: result.stdout + result.stderr };
  };
  git('init', '-q', '-b', 'main');
  git('remote', 'add', 'origin', remote);
  write('.gitignore', 'node_modules\n');
  write(`${ui}/package.json`, '{"dependencies":{"a":"1.0.0"}}');
  // Where a package manager puts it: a link to a store.
  mkdirSync(path.join(root, ui, 'node_modules/@omniviewdev'), { recursive: true });
  symlinkSync(
    fileURLToPath(new URL('..', import.meta.url)),
    path.join(root, ui, 'node_modules/@omniviewdev/vite-plugin'),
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
  return { root, git, write, commit, run, read, name, add, installed };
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

test('it says how it was run, wherever the interface is, and what to do first', () => {
  const { write, commit, run, read, name, add, installed, git } = repository(
    'https://github.com/me/my-plugin',
    'web app',
  );
  installed();
  const command = "node 'web app/node_modules/@omniviewdev/vite-plugin/changes/cli.mjs'";
  for (const first of ['check', 'add', 'prepare', 'document'])
    assert.equal(run(first).said, `There is no .changes here yet: ${command} init\n`, first);
  assert.ok(run('--help').said.startsWith(`usage: ${command} init`));
  run('init');
  assert.equal(JSON.parse(read('.changes/config.json')).command, command);
  name();
  add('lists', 'new');
  commit('feat: lists');
  run('prepare', '0.1.0');
  commit('chore: 0.1.0');
  git('tag', 'v0.1.0');
  write('web app/package.json', '{"dependencies":{"a":"2.0.0"}}');
  commit('chore: a library');
  run('prepare', '0.1.1');
  assert.deepEqual(JSON.parse(read('.changes/0.1.1/release.json')).maintenance.dependencies, [
    { name: 'a', from: '1.0.0', to: '2.0.0' },
  ]);
  // A second plugin in a folder of the first has no releases of its own.
  write('other/.changes/next/x.md', '');
  assert.match(run(['other', {}], 'check').said, /^other\/\.changes is not in the root/);
});

test('what is ready can be published', () => {
  const { root, write, commit, run, read, name, git, add } = repository(
    'https://github.com/me/my-plugin',
  );
  git('tag', 'v0.1.0');
  run('init');
  name();
  commit('chore: changes');
  assert.match(
    run('ready', '0.2.0').said,
    /There is no \.changes\/0\.2\.0: node ui.* prepare 0\.2\.0/,
  );
  assert.equal(run('ready', '0.2.0').status, 1);
  // Written by hand: no data, which is not a release without changes.
  const byHand = run('document', '0.1.0');
  assert.deepEqual(byHand, {
    status: 0,
    said: 'The notes of 0.1.0 were written by hand, so there is no data to publish.\n',
  });

  add('first', 'new');
  const one = read('.changes/next/first.md');
  const words = (count, length) => {
    rmSync(path.join(root, '.changes/next'), { recursive: true });
    for (let i = 0; i < count; i += 1)
      write(
        `.changes/next/n${i}.md`,
        one.replace('It has lists.', 'It has lists. '.repeat(length)),
      );
    commit('feat: many');
  };
  for (const [count, length, problem] of [
    [70, 70, /As data 0\.2\.0-rc\.1 has \d+ KB, and the marketplace takes 64/],
    [301, 1, /has 301 changes, and Omniview draws 300/],
  ]) {
    words(count, length);
    run('prepare', '0.2.0-rc.1');
    commit('docs: notes');
    assert.match(run('ready', '0.2.0-rc.1').said, problem);
    assert.match(run('document', '0.2.0-rc.1').said, problem);
    assert.equal(run('document', '0.2.0-rc.1').status, 1);
  }
  words(300, 1);
  run('prepare', '0.2.0-rc.1');
  commit('docs: notes');
  assert.match(run('ready', '0.2.0-rc.1').said, /is ready/);

  // Notes that somebody has begun by hand.
  write('docs/releases/0.2.0.md', 'Mine.');
  assert.match(run('prepare', '0.2.0').said, /docs\/releases\/0\.2\.0\.md is not committed/);
  assert.equal(read('docs/releases/0.2.0.md'), 'Mine.');
  write('docs/releases/0.2.0-rc.2.md', 'Mine.');
  assert.match(run('prepare', '0.2.0-rc.2').said, /rc\.2\.md is not committed/);
  // Its own, of a run that was taken back.
  rmSync(path.join(root, 'docs/releases/0.2.0.md'));
  assert.match(run('prepare', '0.2.0').said, /Prepared 0\.2\.0/);
  git('checkout', '-q', '--', '.changes');
  rmSync(path.join(root, '.changes/0.2.0'), { recursive: true });
  assert.match(run('prepare', '0.2.0').said, /Prepared 0\.2\.0/);
});

test('the notes of a plugin have nothing that only GitHub draws', () => {
  const { commit, run, read, name, add } = repository('https://github.com/me/my-plugin');
  run('init');
  name();
  add('lists', 'changed', '--breaking', 'true', '--action', 'Save them again.');
  commit('feat: lists');
  run('prepare', '0.1.0');
  const notes = read('docs/releases/0.1.0.md');
  assert.doesNotMatch(notes, /\[!|<a |user-content/);
  assert.match(notes, /> \*\*This release has breaking changes\.\*\* Read "Upgrading"/);
});

test('a wrong areas.json is named, before anything is moved', () => {
  const { root, write, commit, run, name, add } = repository('https://github.com/me/my-plugin');
  run('init');
  name();
  add('lists', 'new');
  for (const [areas, problem] of [
    ['{"general":{"icon":"puzzle"}}', /areas\.json has "general" without what an area needs/],
    ['{"general":{"label":"G","paths":"pkg/"}}', /has "general" without/],
    ['{"general":{"label":"G"},}', /areas\.json cannot be read/],
    ['[]', /areas\.json is an object/],
  ]) {
    write('.changes/areas.json', areas);
    commit('chore: areas');
    assert.match(run('check').said, problem);
    assert.match(run('prepare', '0.1.0').said, problem);
    assert.equal(existsSync(path.join(root, '.changes/0.1.0')), false);
  }
  rmSync(path.join(root, '.changes/areas.json'));
  assert.match(run('check').said, /areas\.json is missing/);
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
