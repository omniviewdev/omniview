// The rules of a change file, and the three answers of a pull request.
import assert from 'node:assert/strict';
import { test } from 'node:test';

import { answer, isQuietPath, lint, parse } from './notes.mjs';

const AREAS = { connections: {}, sdk: {} };
const PAGES = { Plugins: 'plugins' };
const file = (front, body = 'It started again.') =>
  `---\n${Object.entries({
    kind: 'improved',
    area: 'connections',
    title: 'A slow login says so',
    ...front,
  })
    .filter(([, value]) => value !== undefined)
    .map(([key, value]) => `${key}: ${value}`)
    .join('\n')}\n---\n\n${body}\n`;
const wrong = (text, name = 'slow-login') => {
  const { entry, problems } = parse(text, name);
  return entry ? [...problems, ...lint(entry, AREAS, PAGES)] : problems;
};

test('a right file has no problem, and its text has no length', () => {
  assert.deepEqual(wrong(file({}, 'word '.repeat(400))), []);
  assert.deepEqual(wrong(file({}).replaceAll('\n', '\r\n')), []);
});

test('each mistake is one line that says what to write', () => {
  for (const [text, said, name] of [
    ['kind: new', /front matter/],
    [file({ kind: 'feature' }), /not one of new, improved/],
    [file({ area: 'login' }), /areas\.json\. Known: connections, sdk/],
    [file({ open: 'Problems' }), /pages\.json\. Known: Plugins/],
    [file({ colour: 'red' }), /unknown field "colour"/],
    [file({ constructor: 'x' }), /unknown field "constructor"/],
    [file({ title: undefined }), /title is missing/],
    [file({ title: 'fix(pages): one sign for a login' }), /commit subject/],
    [file({ title: 'x'.repeat(61) }), /61 characters/],
    [file({}, ''), /text is missing/],
    [file({}, 'Fixed in #2533.'), /pull request numbers/],
    [file({}, 'It waits \u2014 then asks.'), /em dash/],
    [file({ breaking: 'true' }), /breaking needs action/],
    [file({ kind: 'removed' }), /removed needs instead/],
    [file({ kind: 'fixed' }), /fixed needs since/],
    [file({ media: 'shot.png' }), /leave media/],
    [file({ highlight: '1' }), /leave it out/],
    [file({}), /lowercase words/, 'Slow_Login'],
  ]) {
    const problems = wrong(text, name);
    assert.equal(problems.length, 1, `${said}: ${problems.join(' | ')}`);
    assert.match(problems[0], said);
  }
});

test('a title with a colon and quotes around a value are fine', () => {
  const { entry } = parse(file({ title: '"Settings: one window"' }), 'x');
  assert.equal(entry.title, 'Settings: one window');
});

test('a pull request answers with a file, a change that waits, or none with a reason', () => {
  const known = ['slow-login', 'fix-all'];
  const paths = ['ui-next/App.tsx'];
  const ok = (pull) => answer({ title: 'fix: x', known, paths, ...pull }).ok;
  assert.equal(ok({}), false);
  assert.equal(ok({ added: ['slow-login'] }), true);
  assert.equal(ok({ body: 'What it does.\r\n\r\nChange: slow-login\r\n' }), true);
  assert.equal(ok({ body: 'change: slow-login, fix-all' }), true);
  assert.equal(ok({ body: 'Change: unheard-of' }), false);
  assert.equal(ok({ body: 'Change: none, no release had this fault' }), true);
  assert.equal(ok({ body: 'Change: none' }), false);
  assert.equal(ok({ body: '<!-- Change: none, because -->' }), false, 'a template says nothing');
});

test('a type or paths that nobody notices need no answer; a break always does', () => {
  const paths = ['backend/pkg/plugin/manager.go'];
  assert.equal(answer({ title: 'refactor(plugin): split the manager', paths }).ok, true);
  assert.equal(answer({ title: 'refactor(terminal)!: remove calls by id', paths }).ok, false);
  assert.equal(answer({ title: '0.37: the last faults', paths }).ok, false);
  assert.equal(
    answer({ title: 'fix: flakes', paths: ['backend/a_test.go', 'docs/x.md'] }).ok,
    true,
  );
  assert.equal(answer({ title: 'fix: x', paths: [] }).ok, false);
  for (const path of ['scripts/ci/changes.mjs', 'ui-next/a.test.tsx', '.github/workflows/pr.yml'])
    assert.equal(isQuietPath(path), true, path);
  for (const path of ['main.go', 'ui-next/shell/Rail.tsx', 'packages/kit/src/index.ts', 'go.mod'])
    assert.equal(isQuietPath(path), false, path);
});

test('what a reader would refuse is refused here', () => {
  const file = (field) => `---\nkind: new\narea: sdk\ntitle: Lists\n${field}\n---\n\nWords.\n`;
  for (const field of ['platforms: ,', 'platforms: [ , ]', 'affects: ,', 'action: []', 'keys: [ ]'])
    assert.match(parse(file(field), 'a').problems.join(), /is empty/, field);
  const { entry } = parse(file('metric: Start | 1 | 2000000000000 | s'), 'a');
  assert.match(lint(entry, AREAS).join(), /metric has a number/);
  // An editor's mark at the start of the file.
  assert.deepEqual(parse(`\uFEFF${file('needs: a')}`, 'a').problems, []);
});
