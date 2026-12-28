// A release from the change files: the document, the notes and the folders.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import {
  existsSync,
  mkdirSync,
  mkdtempSync,
  readdirSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, test } from 'node:test';
import { fileURLToPath } from 'node:url';

import { documents } from './document.mjs';
import { markdown } from './markdown.mjs';
import { compareVersions } from './notes.mjs';
import { before, notes, ready } from './release.mjs';

const script = fileURLToPath(new URL('../changes.mjs', import.meta.url));
const made = [];
after(() => made.forEach((dir) => rmSync(dir, { recursive: true, force: true })));

const change = (front, text = 'It says what changed.') =>
  `---\n${Object.entries({ kind: 'improved', area: 'terminal', title: 'Search', ...front })
    .map(([key, value]) => `${key}: ${value}`)
    .join('\n')}\n---\n\n${text}\n`;

/** A repository with 0.37.0 released and tagged. */
function repository() {
  const root = mkdtempSync(path.join(tmpdir(), 'release-'));
  made.push(root);
  const at = (file) => path.join(root, file);
  const write = (file, content) => {
    mkdirSync(path.dirname(at(file)), { recursive: true });
    writeFileSync(at(file), content);
  };
  const git = (...args) => {
    const who = ['-c', 'user.name=t', '-c', 'user.email=t@t', '-c', 'commit.gpgsign=false'];
    const result = spawnSync('git', ['-C', root, ...who, ...args], { encoding: 'utf8' });
    assert.equal(result.status, 0, result.stderr);
    return result.stdout;
  };
  const commit = (subject) => {
    git('add', '-A');
    git('commit', '-qm', subject);
  };
  const run = (...args) => {
    const result = spawnSync(process.execPath, [script, ...args, '--root', root], {
      encoding: 'utf8',
    });
    return { status: result.status, said: result.stdout + result.stderr };
  };
  git('init', '-q', '-b', 'main');
  write('.changes/areas.json', '{"terminal":{"label":"Terminal","icon":"terminal"}}');
  write('.changes/0.37.0/release.json', '{"base":"0.36.0"}');
  write('.changes/0.37.0/tabs.md', change({ kind: 'new', title: 'Tabs' }));
  write('go.mod', 'module x\n\nrequire (\n\texample.org/a v1.0.0\n\texample.org/b v2.0.0\n)\n');
  commit('start');
  git('tag', 'v0.37.0');
  return { root, at, write, git, commit, run, dir: at('.changes') };
}

test('versions are compared by number, and a pre-release comes before its release', () => {
  const sorted = ['0.37.0', '0.9.0', '0.38.0-rc.1', '0.38.0', '0.37.10', '0.37.2'].sort(
    compareVersions,
  );
  assert.deepEqual(sorted, ['0.9.0', '0.37.0', '0.37.2', '0.37.10', '0.38.0-rc.1', '0.38.0']);
});

test('a document takes apart what a file writes on one line', () => {
  const { write, dir } = repository();
  write(
    '.changes/next/search.md',
    change({
      highlight: 1,
      media: `search.webp 1500x900 1000 sha256:${'a'.repeat(64)}`,
      alt: 'Results',
      callouts: '10 20 Here | 30 40 There',
      metric: 'Search 10,000 lines | 900 | 40 | ms',
      keys: '⌘F / Ctrl F',
    }),
  );
  const next = documents(dir).at(-1);
  assert.equal(next.version, 'next');
  assert.deepEqual(next.areas, { terminal: { label: 'Terminal', icon: 'terminal' } });
  const [search] = next.changes;
  assert.deepEqual(search.callouts[1], { x: 30, y: 40, text: 'There' });
  assert.deepEqual(search.metric, {
    label: 'Search 10,000 lines',
    before: 900,
    after: 40,
    unit: 'ms',
  });
  assert.deepEqual(search.keys, { mac: '⌘F', other: 'Ctrl F' });
  assert.equal(search.media.sha256, 'a'.repeat(64));
});

test('prepare moves what waits, counts what nobody notices, and says what a person has to write', () => {
  const { at, write, commit, run, dir } = repository();
  write('.changes/next/search.md', change({}));
  write('go.mod', readFileSync(at('go.mod'), 'utf8').replace('v1.0.0', 'v1.1.0'));
  commit('chore(deps): a');
  const { status, said } = run('prepare', '0.38.0');
  assert.equal(status, 1);
  assert.match(said, /Prepared 0\.38\.0: 1 changes since 0\.37\.0/);
  assert.match(said, /write "headline"/);
  assert.match(said, /choose the highlights/);
  assert.deepEqual(readdirSync(at('.changes/next')), ['.gitkeep']);
  assert.equal(before(dir, '0.38.0'), '0.37.0');
  const file = at('.changes/0.38.0/release.json');
  const release = JSON.parse(readFileSync(file, 'utf8'));
  assert.deepEqual(release.maintenance, {
    changes: 1,
    dependencies: [{ name: 'example.org/a', from: '1.0.0', to: '1.1.0' }],
  });
  writeFileSync(
    file,
    JSON.stringify({ ...release, headline: 'Search', summary: 'You can search.' }),
  );
  write('.changes/0.38.0/search.md', change({ highlight: 1, keys: '⌘F / Ctrl F' }));
  assert.equal(run('notes', '0.38.0').status, 0);
  const text = readFileSync(at('.github/release-notes/v0.38.0.md'), 'utf8');
  assert.match(text, /compare\/v0\.37\.0\.\.\.v0\.38\.0/);
  assert.match(text, /### Search\n\nPress <kbd>⌘<\/kbd><kbd>F<\/kbd> on macOS/);
});

test('a patch breaks nothing, and a release that nobody notices says what it is for', () => {
  const { write, run } = repository();
  write('.changes/next/gone.md', change({ breaking: true, action: 'Do this.' }));
  assert.match(run('prepare', '0.37.1').said, /A patch breaks nothing: gone/);
  rmSync(path.join(made.at(-1), '.changes/next'), { recursive: true });
  assert.match(run('prepare', '0.37.1').said, /write "why"/);
});

test('settle brings a release back, and what it told waits no more', () => {
  const { at, write, git, commit, run } = repository();
  write('.changes/next/search.md', change({}));
  commit('feat: search');
  git('checkout', '-qb', 'release/0.38');
  run('prepare', '0.38.0');
  commit('chore: 0.38.0');
  git('checkout', '-q', 'main');
  write('.changes/next/links.md', change({ title: 'Links' }));
  commit('feat: links');
  assert.match(
    run('settle', '0.38.0', '--from', 'release/0.38').said,
    /No longer waiting: search\./,
  );
  assert.equal(existsSync(at('.changes/next/search.md')), false);
  assert.equal(existsSync(at('.changes/next/links.md')), true);
  assert.equal(existsSync(at('.changes/0.38.0/search.md')), true);
});

/** 0.38.0 made and tagged on its branch, with `search`. Main is checked out. */
function released(repo) {
  const { write, git, commit, run } = repo;
  write('.changes/next/.gitkeep', '');
  write('.changes/next/search.md', change({}));
  commit('feat: search');
  git('checkout', '-qb', 'release/0.38');
  run('prepare', '0.38.0');
  commit('chore: 0.38.0');
  git('tag', 'v0.38.0');
  git('checkout', '-q', 'main');
}

test('a hotfix that is cherry-picked is told by the patch, not put into the release that is out', () => {
  const repo = repository();
  const { at, write, git, commit, run } = repo;
  released(repo);
  write('.changes/next/hot.md', change({ kind: 'fixed', since: '0.38.0', title: 'Hot' }));
  commit('fix: hot');
  git('checkout', '-q', 'release/0.38');
  git('cherry-pick', 'main');
  assert.equal(existsSync(at('.changes/next/hot.md')), true);
  assert.match(run('prepare', '0.38.1').said, /Prepared 0\.38\.1: 1 changes since 0\.38\.0/);
  assert.equal(existsSync(at('.changes/0.38.1/hot.md')), true);
});

test('prepare refuses when a change went into the release before it', () => {
  const repo = repository();
  const { write, git, commit, run } = repo;
  released(repo);
  git('checkout', '-q', 'release/0.38');
  write('.changes/0.38.0/late.md', change({ title: 'Late' }));
  commit('fix: late');
  assert.match(run('prepare', '0.38.1').said, /0\.38\.0\/late\.md: 0\.38\.0 is out/);
});

test('an edit on main to what the release had told already is not lost', () => {
  const repo = repository();
  const { at, write, commit, run } = repo;
  released(repo);
  write('.changes/next/search.md', change({}, 'It says what changed. And one thing more.'));
  commit('feat: more');
  const { status, said } = run('settle', '0.38.0', '--from', 'release/0.38');
  assert.equal(status, 1);
  assert.match(said, /edited here since:\n {2}\.changes\/next\/search\.md/);
  assert.match(readFileSync(at('.changes/next/search.md'), 'utf8'), /one thing more/);
  assert.equal(existsSync(at('.changes/0.38.0')), false);
});

test('a fix that came out on an older line waits on for the people on the newer one', () => {
  const repo = repository();
  const { at, write, git, commit, run } = repo;
  released(repo);
  assert.equal(run('settle', '0.38.0', '--from', 'v0.38.0').status, 0);
  commit('chore: 0.38.0 is out');
  write('.changes/next/leak.md', change({ kind: 'fixed', since: '0.36.0', title: 'Leak' }));
  commit('fix: leak');
  git('checkout', '-qb', 'release/0.37', 'v0.37.0');
  write('.changes/next/.gitkeep', '');
  commit('chore: keep');
  git('cherry-pick', 'main');
  run('prepare', '0.37.1');
  commit('chore: 0.37.1');
  git('tag', 'v0.37.1');
  git('checkout', '-q', 'main');
  assert.match(
    run('settle', '0.37.1', '--from', 'release/0.37').said,
    /No longer waiting: nothing\.\nStill waiting, .*: leak\./,
  );
  assert.equal(run('check').status, 0, run('check').said);
  assert.match(run('prepare', '0.39.0').said, /1 changes since 0\.38\.0/);
  assert.equal(existsSync(at('.changes/0.39.0/leak.md')), true);
  assert.equal(run('check').status, 0, run('check').said);
});

test('a release that was not brought back is not told again', () => {
  const repo = repository();
  released(repo);
  const { status, said } = repo.run('prepare', '0.39.0');
  assert.equal(status, 1);
  assert.match(said, /0\.38\.0 came out and is not here.*\n.*settle 0\.38\.0 --from v0\.38\.0/);
  assert.match(repo.run('prepare', '0.38.0').said, /is out already/);
});

test('a run that was stopped is finished by the next one', () => {
  const { at, write, run } = repository();
  write('.changes/next/search.md', change({}));
  write('.changes/.0.38.0.draft/half.md', 'x');
  run('prepare', '0.38.0');
  assert.deepEqual(readdirSync(at('.changes/0.38.0')).sort(), ['release.json', 'search.md']);
  assert.equal(existsSync(at('.changes/.0.38.0.draft')), false);
  write('.changes/next/search.md', change({}));
  assert.match(run('prepare', '0.38.0').said, /prepared already.*1 of its files/);
  assert.equal(existsSync(at('.changes/next/search.md')), false);
});

test('settle can be run again, and says so when the folder is another one', () => {
  const repo = repository();
  const { at, write, run } = repo;
  released(repo);
  const settle = () => run('settle', '0.38.0', '--from', 'release/0.38');
  const waiting = readFileSync(at('.changes/next/search.md'), 'utf8');
  assert.equal(settle().status, 0);
  write('.changes/next/search.md', waiting);
  assert.match(settle().said, /No longer waiting: search/);
  write('.changes/0.38.0/release.json', '{}');
  assert.match(settle().said, /is here already, and is not what/);
  assert.match(run('settle', '0.38.0').said, /Name the release and its branch/);
  assert.match(run('settle', '0.38.0', '--from', 'main').said, /main has no/);
});

test('a pre-release tells what waits and moves nothing', () => {
  const { at, write, run } = repository();
  write('.changes/next/gone.md', change({ breaking: true, action: 'Do this.' }));
  assert.equal(run('prepare', '0.38.0-rc.1').status, 0, run('prepare', '0.38.0-rc.1').said);
  const text = readFileSync(at('.github/release-notes/v0.38.0-rc.1.md'), 'utf8');
  assert.match(text, /Do this\./);
  assert.match(text, /compare\/v0\.37\.0\.\.\.v0\.38\.0-rc\.1/);
  assert.equal(existsSync(at('.changes/0.38.0-rc.1')), false);
  assert.match(run('prepare', '0.38.0').said, /1 changes since 0\.37\.0/);
});

test('versions that are none, or that have nothing before them, make no release', () => {
  const { at, run } = repository();
  for (const version of ['0.36.0', '00.39.0', '1.0', 'v0.38.0', '../x', '', 'next'])
    assert.equal(run('prepare', version).status, 1, version);
  assert.equal(run('notes', 'next').status, 1);
  assert.deepEqual(readdirSync(at('.changes')).sort(), ['0.37.0', 'areas.json']);
});

test('a patch that adds something is made, and says so', () => {
  const { write, run } = repository();
  write('.changes/next/search.md', change({ kind: 'new' }));
  assert.match(run('prepare', '0.37.1').said, /does more than repair: search/);
});

test('a tag goes out when a person has written what is theirs and the notes are those of the files', () => {
  const { root, at, write, run } = repository();
  assert.match(run('ready', '0.38.0').said, /::warning .*There is no \.changes\/0\.38\.0/);
  assert.equal(run('ready', '0.38.0').status, 0);
  write('.changes/next/search.md', change({}));
  run('prepare', '0.38.0');
  assert.match(run('ready', '0.38.0').said, /write "headline"/);
  const file = at('.changes/0.38.0/release.json');
  const release = JSON.parse(readFileSync(file, 'utf8'));
  writeFileSync(file, JSON.stringify({ ...release, headline: 'Search', summary: 'Find it.' }));
  write('.changes/0.38.0/search.md', change({ highlight: 1, keys: '⌘F' }));
  assert.match(ready(root, '0.38.0').join(), /is not what the change files say/);
  run('notes', '0.38.0');
  assert.equal(run('ready', '0.38.0').status, 0, run('ready', '0.38.0').said);
});

/** The notes of 0.38.0 with these changes. */
const told = (changes, more = {}) =>
  markdown(
    {
      version: '0.38.0',
      areas: { a: { label: 'Area' } },
      changes: changes.map((one, i) => ({
        id: `c${i}`,
        area: 'a',
        title: 'T',
        text: 'X.',
        ...one,
      })),
      ...more,
    },
    { previous: '0.37.0' },
  );

test('the notes keep what a file says', () => {
  const gone = { kind: 'removed', breaking: true, action: 'Do this.', instead: 'the **Palette**' };
  assert.match(told([gone]), /- \*\*T\.\*\* X\. Alternative: the \*\*Palette\*\*\. Do this\./);
  assert.match(
    told([{ ...gone, audience: 'plugin-author' }]),
    /Breaking:\*\* T\. X\. Alternative: .* Do this\./,
  );
  assert.match(told([{ kind: 'removed', instead: 'a|b' }]), /\| \*\*T\.\*\* X\. \| a\\\|b \|/);
  assert.match(
    told([{ kind: 'deprecated', instead: 'New one' }]),
    /T\. X\. Alternative: New one\./,
  );
  assert.match(told([{ kind: 'security', severity: 'high' }]), /T \(high severity\)\. X\./);
  const linux = { platforms: ['linux'] };
  assert.match(told([{ ...gone, ...linux }]), /\*\*T \(Linux\)\.\*\*/);
  assert.match(told([{ kind: 'known', ...linux }]), /- T \(Linux\)\. X\./);
  assert.match(told([{ kind: 'removed', instead: 'None', ...linux }]), /T \(Linux\)/);
  assert.match(
    told([], { why: 'It keeps Omniview current.' }),
    /\n\nIt keeps Omniview current\.\n\n/,
  );
  const maintenance = { changes: 2, dependencies: [{ name: 'lib', from: '1', to: '2' }] };
  assert.match(told([], { maintenance }), /## Updated libraries\n\n- lib: 1 → 2/);
});

test('a step stands before or after the update, with what it is for', () => {
  const text = told([
    { kind: 'improved', title: 'Store', action: 'Back up.', when: 'before' },
    { kind: 'improved', title: 'Login', action: 'Sign in.' },
  ]);
  assert.match(text, /### Before you update\n\n- \*\*Store:\*\* Back up\./);
  assert.match(text, /### After you update\n\n- \*\*Login:\*\* Sign in\./);
});

test('what no release had is no news on GitHub either', () => {
  const text = told([
    { kind: 'new', title: 'Tabs' },
    { kind: 'fixed', title: 'A tab closes', fixes: 'c0' },
    { kind: 'fixed', title: 'A late fault', since: '0.38.0' },
    { kind: 'fixed', title: 'An old fault', since: '0.37.0' },
    { kind: 'new', title: 'Came and went' },
    { kind: 'removed', title: 'Taken out', removes: 'c4', instead: 'None' },
    { kind: 'security', title: 'A hole', fixes: 'c0' },
  ]);
  for (const title of ['Tabs', 'An old fault', 'A hole']) assert.match(text, new RegExp(title));
  for (const title of ['A tab closes', 'A late fault', 'Came and went', 'Taken out'])
    assert.doesNotMatch(text, new RegExp(title));
});

test('a key is one key', () => {
  const keys = (mac, other) => {
    const text = told([{ kind: 'new', highlight: 1, keys: { mac, other } }]);
    return /Press (.*) on macOS or (.*) on Windows/
      .exec(text)
      .slice(1)
      .map((part) => [...part.matchAll(/<kbd>(.*?)<\/kbd>/g)].map(([, key]) => key));
  };
  assert.deepEqual(keys('⌘⇧F', 'Ctrl+Shift+F5'), [
    ['⌘', '⇧', 'F'],
    ['Ctrl', 'Shift', 'F5'],
  ]);
  assert.deepEqual(keys('⌘ +', 'Ctrl Enter'), [
    ['⌘', '+'],
    ['Ctrl', 'Enter'],
  ]);
});

test('the notes of 0.37.0 name its pictures, and leave out one whose bytes are not those of the file', () => {
  const root = fileURLToPath(new URL('../..', import.meta.url));
  const text = notes(root, '0.37.0');
  assert.match(text, /!\[.+\]\(https:\/\/raw\.githubusercontent\.com\/.+\/v0\.37\.0\/time\.webp\)/);
  assert.match(text, /## Upgrading from 0\.36\.0/);
  assert.doesNotMatch(text, /undefined/);
  const { write, dir } = repository();
  write(
    '.changes/0.37.0/tabs.md',
    change({ highlight: 1, media: `tabs.webp 9x9 1 sha256:${'b'.repeat(64)}`, alt: 'Tabs' }),
  );
  write('.github/release-notes/v0.37.0/tabs.webp', 'other bytes');
  assert.doesNotMatch(notes(path.dirname(dir), '0.37.0'), /tabs\.webp/);
});
