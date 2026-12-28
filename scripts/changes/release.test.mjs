// A release from the change files: the document, the notes and the folders.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, test } from 'node:test';
import { fileURLToPath } from 'node:url';

import { compareVersions, documents } from './document.mjs';
import { before, notes } from './release.mjs';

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
  assert.equal(existsSync(at('.changes/next')), false);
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
