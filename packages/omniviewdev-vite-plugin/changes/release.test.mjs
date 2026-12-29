// A release from the change files: the document, the notes and the folders.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { createHash } from 'node:crypto';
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

const script = fileURLToPath(new URL('cli.mjs', import.meta.url));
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

test('a patch that breaks something is made, and says so', () => {
  const { at, write, run } = repository();
  write('.changes/next/gone.md', change({ breaking: true, action: 'Do this.' }));
  assert.match(run('prepare', '0.37.1').said, /A patch that breaks something: gone\./);
  assert.ok(existsSync(at('.changes/0.37.1/gone.md')));
  const minor = repository();
  minor.write('.changes/next/gone.md', change({ breaking: true, action: 'Do this.' }));
  assert.doesNotMatch(minor.run('prepare', '0.38.0').said, /breaks something/);
});

test('a release that nobody notices says what it is for', () => {
  const { run } = repository();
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

test('settle reads a checkout with the line ends of Windows as what it is', () => {
  const { root, write, git, commit, run, at } = repository();
  write('.changes/next/search.md', change({}));
  write('.changes/next/other.md', change({ title: 'Other' }));
  commit('feat: search');
  git('checkout', '-qb', 'release/0.38');
  run('prepare', '0.38.0');
  commit('chore: 0.38.0');
  git('checkout', '-q', 'main');
  for (const name of ['search', 'other'])
    write(
      `.changes/next/${name}.md`,
      readFileSync(at(`.changes/next/${name}.md`), 'utf8').replaceAll('\n', '\r\n'),
    );
  const settle = () => run('settle', '0.38.0', '--from', 'release/0.38');
  assert.match(settle().said, /No longer waiting: other, search/);
  const file = '.changes/0.38.0/search.md';
  write(file, readFileSync(at(file), 'utf8').replaceAll('\n', '\r\n'));
  assert.equal(settle().status, 0, settle().said);
  assert.deepEqual(readdirSync(path.join(root, '.changes/next')), ['.gitkeep']);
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
  assert.match(run('settle', '0.38').said, /Name the release/);
  assert.match(run('settle', '0.39.0').said, /has no tag yet.*--from origin\/release\/0\.39/);
  assert.match(run('settle', '0.38.0', '--from', 'main').said, /The tag does: .* settle 0\.38\.0/);
  assert.match(run('settle', '0.38.0', '--from', 'gone').said, /gone is not here\. The release is/);
});

const fix = (title, more = {}) => change({ kind: 'fixed', title, since: '0.37.0', ...more });

/** 0.38.0 made on a branch of its own, tagged, and main where it stood. */
function branched() {
  const it = repository();
  it.write('.changes/next/search.md', change({ kind: 'new' }));
  it.commit('feat: search');
  it.git('checkout', '-qb', 'release/0.38');
  it.release = (version) => {
    it.run('prepare', version);
    it.commit(`chore(release): ${version}`);
    it.git('tag', `v${version}`);
  };
  it.release('0.38.0');
  it.git('checkout', '-q', 'main');
  it.pick = (name, branch, title = name) => {
    it.write(`.changes/next/${name}.md`, fix(title));
    it.commit(`fix: ${name}`);
    it.git('checkout', '-q', branch);
    it.git('cherry-pick', 'main');
  };
  it.waits = () => readdirSync(it.at('.changes/next')).filter((name) => name.endsWith('.md'));
  return it;
}

test('what came out is read from its tag, not from a branch that is behind it', () => {
  const { git, write, commit, run, waits } = branched();
  git('checkout', '-q', 'release/0.38');
  git('branch', 'behind');
  git('tag', '-d', 'v0.38.0');
  write('.changes/next/late.md', fix('Late'));
  run('prepare', '0.38.0');
  commit('chore(release): 0.38.0 again');
  git('tag', 'v0.38.0');
  git('checkout', '-q', 'main');
  write('.changes/next/late.md', fix('Late'));
  commit('fix: late');
  assert.match(run('settle', '0.38.0', '--from', 'behind').said, /behind does not have 0\.38\.0/);
  assert.equal(run('settle', '0.38.0').status, 0);
  assert.deepEqual(waits(), []);
});

test('a patch that was settled on the branch of the next release is asked for on main too', () => {
  const { git, commit, run, pick, release } = branched();
  git('branch', 'release/0.37', 'v0.37.0');
  pick('leak', 'release/0.37');
  release('0.37.1');
  git('checkout', '-q', 'main');
  run('settle', '0.38.0');
  commit('settle');
  git('checkout', '-q', 'release/0.38');
  run('settle', '0.37.1');
  commit('settle');
  git('cherry-pick', 'main~1');
  release('0.38.1');
  git('checkout', '-q', 'main');
  assert.match(run('settle', '0.38.1').said, /also has:\n.* settle 0\.37\.1 --from v0\.37\.1/);
  commit('settle');
  const refused = run('prepare', '0.39.0').said;
  assert.match(refused, /v0\.38\.1 has what is not here.*\n.* settle 0\.37\.1 --from v0\.37\.1/);
  assert.equal(run('settle', '0.37.1').status, 0);
  commit('settle');
  assert.doesNotMatch(run('prepare', '0.39.0').said, /has what is not here|is out/);
});

test('a correction that went out with a patch comes back to main', () => {
  const { at, git, write, commit, run, release } = branched();
  run('settle', '0.38.0');
  commit('settle');
  git('checkout', '-q', 'release/0.38');
  const file = '.changes/0.38.0/release.json';
  write(file, JSON.stringify({ ...JSON.parse(readFileSync(at(file), 'utf8')), revision: 2 }));
  write('.changes/0.38.0/search.md', change({ kind: 'new', title: 'The right title' }));
  write('.changes/next/leak.md', fix('Leak'));
  commit('fix: leak');
  release('0.38.1');
  git('checkout', '-q', 'main');
  assert.match(run('settle', '0.38.1').said, /also has:\n.* settle 0\.38\.0 --from v0\.38\.1/);
  commit('settle');
  assert.match(run('prepare', '0.39.0').said, /settle 0\.38\.0 --from v0\.38\.1/);
  assert.equal(run('settle', '0.38.0', '--from', 'v0.38.1').status, 0);
  assert.match(readFileSync(at('.changes/0.38.0/search.md'), 'utf8'), /The right title/);
  commit('settle');
  assert.doesNotMatch(run('prepare', '0.39.0').said, /has what is not here|is out/);
});

test('a change file that was committed with the line ends of Windows is no edit', () => {
  const { at, git, write, commit, run } = repository();
  write('.changes/next/search.md', change({}).replaceAll('\n', '\r\n'));
  commit('feat: search');
  git('checkout', '-qb', 'release/0.38');
  run('prepare', '0.38.0');
  commit('chore: 0.38.0');
  git('tag', 'v0.38.0');
  git('checkout', '-q', 'main');
  for (let i = 0; i < 2; i += 1)
    assert.equal(run('settle', '0.38.0').status, 0, run('settle', '0.38.0').said);
  assert.equal(existsSync(at('.changes/next/search.md')), false);
});

test('a release that told nothing in change files stops no other one', () => {
  const { write, commit, git, run } = repository();
  git('checkout', '-qb', 'release/0.37');
  write('hot.txt', '1');
  commit('fix: hot');
  git('tag', 'v0.37.1');
  git('checkout', '-q', 'main');
  write('.changes/next/search.md', change({}));
  commit('feat: search');
  assert.match(run('prepare', '0.38.0').said, /Prepared 0\.38\.0: 1 changes since 0\.37\.0/);
});

test('a fix that comes after the preparation is told by the release that holds it', () => {
  const { at, write, commit, run } = repository();
  write('.changes/next/search.md', change({}));
  commit('feat: search');
  run('prepare', '0.37.1');
  write(
    '.changes/0.37.1/release.json',
    readFileSync(at('.changes/0.37.1/release.json'), 'utf8').replace(
      '"headline": ""',
      '"headline": "Kept"',
    ),
  );
  write('.changes/next/late.md', fix('Late'));
  commit('fix: late');
  const early = run('ready', '0.37.1');
  assert.equal(early.status, 1);
  assert.match(early.said, /tell none of it: late\.md.*prepare 0\.37\.1/);
  assert.match(run('prepare', '0.37.1').said, /Added to 0\.37\.1: late\./);
  assert.ok(existsSync(at('.changes/0.37.1/late.md')));
  assert.match(readFileSync(at('.changes/0.37.1/release.json'), 'utf8'), /"Kept"/);
  assert.match(readFileSync(at('.github/release-notes/v0.37.1.md'), 'utf8'), /Late/);
  assert.match(run('prepare', '0.37.1').said, /prepared already/);
  write('.changes/next/late.md', fix('Late, in other words'));
  assert.match(run('prepare', '0.37.1').said, /tells late\.md already/);
});

test('a patch is not made of what came after a newer release', () => {
  const { run, git, write, commit } = branched();
  run('settle', '0.38.0', '--from', 'v0.38.0');
  write('.changes/next/more.md', change({}));
  commit('feat: more');
  for (const version of ['0.37.1', '0.37.1-rc.1'])
    assert.match(run('prepare', version).said, /0\.38\.0 is here, .* on the branch of 0\.37/);
  git('status');
});

test('words that were changed on the branch of the release are no edit on main', () => {
  const { at, write, commit, git, run, pick, waits } = branched();
  run('settle', '0.38.0', '--from', 'v0.38.0');
  commit('chore: settle');
  pick('leak', 'release/0.38');
  run('prepare', '0.38.1');
  write('.changes/0.38.1/leak.md', fix('A better title'));
  commit('chore(release): 0.38.1');
  git('tag', 'v0.38.1');
  git('checkout', '-q', 'main');
  assert.match(run('settle', '0.38.1', '--from', 'v0.38.1').said, /No longer waiting: leak/);
  assert.deepEqual(waits(), []);
  assert.match(readFileSync(at('.changes/0.38.1/leak.md'), 'utf8'), /A better title/);
});

test('a shortcut that was changed on main after the cut is not lost', () => {
  const { write, commit, git, run } = repository();
  write('.changes/next/search.md', change({ keys: '⌘F / Ctrl F' }));
  commit('feat: search');
  git('checkout', '-qb', 'release/0.38');
  run('prepare', '0.38.0');
  commit('release');
  git('checkout', '-q', 'main');
  write('.changes/next/search.md', change({ keys: '⌘G / Ctrl G' }));
  commit('feat: another shortcut');
  assert.match(
    run('settle', '0.38.0', '--from', 'release/0.38').said,
    /edited here since:\n.*search/,
  );
});

test('a change file that got another name on main after the cut is told once', () => {
  const { git, commit, run, waits } = branched();
  git('mv', '.changes/next/search.md', '.changes/next/find.md');
  commit('docs: a better name');
  assert.match(run('settle', '0.38.0', '--from', 'v0.38.0').said, /No longer waiting: find/);
  assert.deepEqual(waits(), []);
});

test('in whichever order two lines are settled, the newer one misses no fix', () => {
  for (const order of [
    ['0.38.1', '0.39.0'],
    ['0.39.0', '0.38.1'],
  ]) {
    const { write, commit, git, run, pick, release, waits } = branched();
    run('settle', '0.38.0', '--from', 'v0.38.0');
    write('.changes/next/big.md', change({ kind: 'new', title: 'Big' }));
    commit('feat: big');
    git('checkout', '-qb', 'release/0.39');
    release('0.39.0');
    git('checkout', '-q', 'main');
    pick('leak', 'release/0.38');
    // Made on the branch alone: main never had it, so nobody there waits for it.
    write('.changes/next/only-there.md', fix('Only there'));
    commit('fix: only there');
    release('0.38.1');
    git('checkout', '-q', 'main');
    for (const version of order) {
      assert.equal(run('settle', version, '--from', `v${version}`).status, 0);
      commit(`chore: settle ${version}`);
    }
    assert.deepEqual(waits(), ['leak.md'], order.join());
    assert.equal(run('check').status, 0);
  }
});

test('a candidate is made of its release once that is prepared, and not twice', () => {
  const { at, write, commit, git, run } = repository();
  write('.changes/next/search.md', change({}));
  commit('feat: search');
  run('prepare', '0.38.0');
  commit('chore: prepare');
  assert.equal(run('prepare', '0.38.0-rc.2').status, 0);
  assert.match(readFileSync(at('.github/release-notes/v0.38.0-rc.2.md'), 'utf8'), /Search/);
  git('tag', 'v0.38.0-rc.2');
  assert.match(run('prepare', '0.38.0-rc.2').said, /is out already/);
  git('tag', 'v0.38.0');
  assert.match(run('prepare', '0.38.0-rc.3').said, /0\.38\.0 is here/);
});

test('a release that is not in this clone, or not prepared, is not passed over', () => {
  const { write, commit, git, run } = repository();
  write('.changes/next/search.md', change({}));
  commit('feat: search');
  assert.equal(run('ready', '0.38.0').status, 1);
  const { root: origin, git: there } = repository();
  there('tag', 'v0.37.1');
  git('remote', 'add', 'origin', origin);
  assert.match(run('prepare', '0.38.0').said, /does not have the tag v0\.37\.1: git fetch/);
});

test('a flag that a command does not know does nothing', () => {
  const { at, write, commit, run } = repository();
  write('.changes/next/search.md', change({}));
  commit('feat: search');
  const { status, said } = run('prepare', '0.38.0', '--dry');
  assert.deepEqual([status, said], [1, 'prepare does not know --dry. Nothing was done.\n']);
  assert.ok(!existsSync(at('.changes/0.38.0')));
});

test('a highlight keeps every fact of its file', () => {
  const { write, run, at } = repository();
  const shown = (front) => change({ highlight: 1, metric: 'Start | 4100 | 1.3 | s', ...front });
  write('.changes/0.38.0/release.json', '{"headline":"x","summary":"x"}');
  write('.changes/0.38.0/a.md', shown({ title: 'A', platforms: 'linux', keys: '⌘F / Ctrl F' }));
  write('.changes/0.38.0/b.md', shown({ title: 'B', kind: 'security', severity: 'critical' }));
  write('.changes/0.38.0/c.md', shown({ title: 'C', kind: 'deprecated', instead: 'The new view' }));
  write(
    '.changes/0.38.0/d.md',
    change({ title: 'D', audience: 'plugin-author', severity: 'high', platforms: 'macos' }),
  );
  run('notes', '0.38.0');
  const text = readFileSync(at('.github/release-notes/v0.38.0.md'), 'utf8');
  for (const part of [
    '### A (Linux)\n\nPress <kbd>Ctrl</kbd><kbd>F</kbd> on Linux.',
    'Start: 4,100 s before, **1.3 s** now.',
    '### B (critical severity)',
    'Alternative: The new view.',
    '- D (high severity) (macOS). ',
  ])
    assert.ok(text.includes(part), part);
});

test('a picture that is not there stops the tag', () => {
  const { write, run, commit } = repository();
  write('.changes/0.38.0/release.json', '{"headline":"x","summary":"x"}');
  const media = `search.webp 1500x900 1000 sha256:${'a'.repeat(64)}`;
  write('.changes/0.38.0/search.md', change({ highlight: 1, media, alt: 'Results' }));
  run('notes', '0.38.0');
  commit('chore: 0.38.0');
  assert.match(run('ready', '0.38.0').said, /search: search\.webp is not in/);
});

test('release.json holds texts and a maintenance that can be drawn', () => {
  const { write, run } = repository();
  write('.changes/0.38.0/search.md', change({}));
  for (const [release, problem] of [
    ['{"summary":{}}', /summary is a text/],
    ['{"maintenance":3}', /maintenance is \{/],
    ['{"maintenance":{"changes":1,"dependencies":[{"name":"x"}]}}', /maintenance is \{/],
  ]) {
    write('.changes/0.38.0/release.json', release);
    assert.match(run('check').said, problem, release);
  }
  write('.changes/0.38.0/release.json', '{"maintenance":{"changes":1}}');
  assert.equal(run('check').status, 0);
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

test('a candidate shows the pictures of its release, and its tag can go out', () => {
  const { root, write, commit, run } = repository();
  const bytes = 'a picture';
  const hash = createHash('sha256').update(bytes).digest('hex');
  write('.github/release-notes/v0.38.0/search.webp', bytes);
  const media = `search.webp 1500x900 ${bytes.length} sha256:${hash}`;
  write('.changes/next/search.md', change({ highlight: 1, media, alt: 'Results' }));
  assert.equal(run('prepare', '0.38.0-rc.1').status, 0, run('prepare', '0.38.0-rc.1').said);
  commit('chore: 0.38.0-rc.1');
  assert.deepEqual(ready(root, '0.38.0-rc.1'), []);
  assert.match(
    notes(root, '0.38.0-rc.1'),
    /\/v0\.38\.0-rc\.1\/\.github\/release-notes\/v0\.38\.0\/search\.webp/,
  );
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
  const { root, at, write, run, commit } = repository();
  assert.match(run('ready', '0.38.0').said, /::warning .*There is no \.changes\/0\.38\.0/);
  assert.equal(run('ready', '0.38.0').status, 0);
  write('.changes/next/search.md', change({}));
  run('prepare', '0.38.0');
  assert.match(ready(root, '0.38.0').join(), /write "headline"/);
  const file = at('.changes/0.38.0/release.json');
  const release = JSON.parse(readFileSync(file, 'utf8'));
  writeFileSync(file, JSON.stringify({ ...release, headline: 'Search', summary: 'Find it.' }));
  write('.changes/0.38.0/search.md', change({ highlight: 1, keys: '⌘F' }));
  assert.match(ready(root, '0.38.0').join(), /is not what the change files say/);
  run('notes', '0.38.0');
  assert.match(
    run('ready', '0.38.0').said,
    /Not committed.*\n {2}\.changes\/0\.38\.0\/release\.json/,
  );
  commit('chore: 0.38.0');
  assert.equal(run('ready', '0.38.0').status, 0, run('ready', '0.38.0').said);
  assert.match(run('ready', 'v0.38.0').said, /Name the version/);
  // A checkout on Windows.
  const notesFile = '.github/release-notes/v0.38.0.md';
  write(notesFile, readFileSync(at(notesFile), 'utf8').replaceAll('\n', '\r\n'));
  assert.deepEqual(ready(root, '0.38.0'), []);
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
    { previous: '0.37.0', repository: 'https://github.com/omniviewdev/omniview', downloads: true },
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
  assert.match(told([], { maintenance }), /## Updated libraries\n\n- `lib`: 1 → 2/);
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
    { kind: 'fixed', title: 'A fault of a patch', since: '0.37.1' },
    { kind: 'new', title: 'Came and went' },
    { kind: 'removed', title: 'Taken out', removes: 'c5', instead: 'None' },
    { kind: 'security', title: 'A hole', fixes: 'c0' },
  ]);
  for (const title of ['Tabs', 'An old fault', 'A fault of a patch', 'A hole'])
    assert.match(text, new RegExp(title));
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
  const root = fileURLToPath(new URL('../../..', import.meta.url));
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

test('a tag whose notes are written by hand holds nothing that they do not tell', () => {
  const { at, write, commit, run } = repository();
  const about = { base: '0.37.0', handwritten: true, headline: 'A', summary: 'B.' };
  write('.changes/0.37.1/release.json', JSON.stringify(about));
  write('.changes/0.37.1/leak.md', change({ kind: 'fixed', since: '0.37.0' }));
  commit('0.37.1');
  assert.match(run('ready', '0.37.1').said, /v0\.37\.1\.md is missing/);
  write('.github/release-notes/v0.37.1.md', 'By hand.');
  commit('notes');
  assert.equal(run('ready', '0.37.1').status, 0);

  write('.changes/next/late.md', change({ title: 'Late' }));
  commit('late');
  const refused = run('ready', '0.37.1');
  assert.equal(refused.status, 1);
  assert.match(refused.said, /tell none of it: late\.md\. Run .*prepare 0\.37\.1/);
  const { status, said } = run('prepare', '0.37.1');
  assert.equal(status, 0, said);
  assert.match(
    said,
    /Added to 0\.37\.1: late\.[^]*into \.github\/release-notes\/v0\.37\.1\.md too/,
  );
  assert.equal(readFileSync(at('.github/release-notes/v0.37.1.md'), 'utf8'), 'By hand.');
  commit('0.37.1 again');
  assert.equal(run('ready', '0.37.1').status, 0);
});

test('a hotfix that comes out after the next release was prepared does not stop it', () => {
  const { write, git, commit, run } = repository();
  write('.changes/next/search.md', change({}));
  commit('search');
  run('prepare', '0.38.0');
  commit('0.38.0');
  git('checkout', '-q', '-b', 'hotfix', 'v0.37.0');
  write('.changes/next/leak.md', change({ kind: 'fixed', since: '0.37.0' }));
  commit('leak');
  run('prepare', '0.37.1');
  commit('0.37.1');
  git('tag', 'v0.37.1');
  git('checkout', '-q', 'main');
  write('.changes/next/late.md', change({ title: 'Late' }));
  commit('late');
  assert.match(run('prepare', '0.38.0').said, /0\.37\.1 came out and is not here/);
  assert.equal(run('settle', '0.37.1').status, 0);
  commit('settle');
  assert.match(run('prepare', '0.38.0').said, /Added to 0\.38\.0: late/);
});

test('what came out counts over what was brought back before it did', () => {
  const { at, write, git, commit, run } = repository();
  write('.changes/next/search.md', change({}));
  commit('search');
  git('checkout', '-q', '-b', 'release/0.38');
  run('prepare', '0.38.0');
  commit('0.38.0');
  git('checkout', '-q', 'main');
  run('settle', '0.38.0', '--from', 'release/0.38');
  commit('settle early');
  git('checkout', '-q', 'release/0.38');
  write('.changes/next/late.md', change({ title: 'Late' }));
  run('prepare', '0.38.0');
  commit('0.38.0 with a late fix');
  git('tag', 'v0.38.0');
  git('checkout', '-q', 'main');
  write('.changes/next/links.md', change({ title: 'Links' }));
  commit('links');
  assert.match(run('prepare', '0.39.0').said, /take what came out: .* settle 0\.38\.0/);
  assert.equal(run('settle', '0.38.0').status, 0);
  assert.ok(existsSync(at('.changes/0.38.0/late.md')));
  commit('settle');
  assert.match(run('prepare', '0.39.0').said, /Prepared 0\.39\.0: 1 changes/);
});

test('settle loses no words that are nowhere else', () => {
  const { at, write, git, commit, run } = repository();
  write('.changes/next/search.md', change({}));
  write('.changes/next/risky.md', change({ title: 'Risky' }));
  write('.changes/next/links.md', change({ title: 'Links' }));
  commit('three');
  git('checkout', '-q', '-b', 'release/0.38');
  run('prepare', '0.38.0');
  commit('0.38.0');
  git('checkout', '-q', 'main');
  run('settle', '0.38.0', '--from', 'release/0.38');
  commit('settle early');
  git('checkout', '-q', 'release/0.38');
  rmSync(at('.changes/0.38.0/risky.md'));
  rmSync(at('.changes/0.38.0/links.md'));
  write('.changes/0.38.0/anchors.md', change({ title: 'Links' }));
  write('.changes/0.38.0/search.md', change({}, 'Better words.'));
  commit('without the risky one');
  git('tag', 'v0.38.0');
  git('checkout', '-q', 'main');
  write('.changes/0.38.0/note.md', change({ title: 'Not committed' }));
  assert.match(run('settle', '0.38.0').said, /Not committed.*\n {2}\.changes\/0\.38\.0\/note\.md/);
  rmSync(at('.changes/0.38.0/note.md'));
  const { status, said } = run('settle', '0.38.0');
  assert.equal(status, 0, said);
  assert.match(said, /Now as v0\.38\.0 has them.*: search\.md\./);
  assert.match(said, /Waiting again.*: risky\./);
  assert.ok(existsSync(at('.changes/next/risky.md')));
  assert.equal(run('check').status, 0, run('check').said);
  commit('settle');
  assert.match(run('prepare', '0.39.0').said, /Prepared 0\.39\.0: 1 changes/);
});

test('settle sees a release that differs only by a change it left out, also one that an older line told', () => {
  const { at, write, git, commit, run } = repository();
  write('.changes/next/risky.md', change({ title: 'Risky' }));
  write('.changes/next/search.md', change({}));
  commit('two');
  git('checkout', '-q', '-b', 'release/0.38');
  run('prepare', '0.38.0');
  commit('0.38.0');
  git('checkout', '-q', 'main');
  run('settle', '0.38.0', '--from', 'release/0.38');
  commit('settle early');
  git('checkout', '-q', '-b', 'release/0.37', 'v0.37.0');
  write('.changes/next/risky.md', change({ title: 'Risky' }));
  commit('risky');
  run('prepare', '0.37.1');
  commit('0.37.1');
  git('tag', 'v0.37.1');
  git('checkout', '-q', 'release/0.38');
  rmSync(at('.changes/0.38.0/risky.md'));
  commit('without the risky one');
  git('tag', 'v0.38.0');
  git('checkout', '-q', 'main');
  assert.equal(run('settle', '0.37.1').status, 0);
  commit('settle 0.37.1');
  assert.match(run('settle', '0.38.0').said, /Waiting again.*: risky\./);
  assert.equal(existsSync(at('.changes/0.38.0/risky.md')), false);
  assert.ok(existsSync(at('.changes/next/risky.md')));
});

test('a release that came out without change files, and one without a tag, are named', () => {
  const { write, git, commit, run } = repository();
  git('checkout', '-q', '-b', 'hotfix');
  write('fix', '1');
  commit('fix: by hand');
  git('tag', 'v0.37.1');
  write('fix', '2');
  commit('fix: by hand too');
  git('tag', 'v0.37.2');
  git('checkout', '-q', 'main');
  write('.changes/next/search.md', change({}));
  commit('search');
  const { said } = run('prepare', '0.38.0');
  assert.match(said, /0\.37\.1 came out without change files.*"base": "0\.37\.0", "handwritten"/);
  assert.match(said, /0\.37\.2 came out without change files.*"base": "0\.37\.1", "handwritten"/);
  assert.match(said, /Prepared 0\.38\.0/);
  commit('0.38.0');
  write('.changes/next/links.md', change({ title: 'Links' }));
  assert.match(run('prepare', '0.39.0').said, /0\.38\.0 has no tag here.*git fetch origin --tags/);
});

test('the notes lead to what an older release still says, and to what a file only names', () => {
  const step = { audience: 'plugin-author', action: 'MIGRATING.md has the steps.' };
  const text = told([step]);
  assert.match(
    text.split('\n')[0],
    /\[Omniview 0\.37\.0 release notes\]\(\S+\/releases\/tag\/v0\.37\.0\) · \[Full changelog\]/,
  );
  assert.match(
    text,
    /\[MIGRATING\.md\]\(\S+\/blob\/v0\.38\.0\/docs\/contract\/MIGRATING\.md\) has the steps\./,
  );
  assert.match(text, /omniview-plugin-kubernetes\/releases\)\.\n$/);
  assert.doesNotMatch(text, /Known issues/);

  const { dir, at, write, run, root } = repository();
  write('.changes/0.37.0/drafts.md', change({ kind: 'known', title: 'Drafts' }));
  write('.changes/next/search.md', change({}));
  run('prepare', '0.38.0');
  assert.ok(existsSync(at('.changes/0.38.0/search.md')), dir);
  assert.match(
    notes(root, '0.38.0'),
    /## Known issues\n\n- The \[known issues of 0\.37\.0\]\(\S+\/releases\/tag\/v0\.37\.0\) still apply\./,
  );
});
