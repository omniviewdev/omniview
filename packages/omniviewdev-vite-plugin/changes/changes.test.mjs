// The command itself, in a throwaway repository, and the change files of this one.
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

import { areasOf } from './cli.mjs';
import { ancestry, answer, lint, load, parse } from './notes.mjs';

const script = fileURLToPath(new URL('cli.mjs', import.meta.url));
const made = [];
after(() => made.forEach((dir) => rmSync(dir, { recursive: true, force: true })));

function repository() {
  const root = mkdtempSync(path.join(tmpdir(), 'changes-'));
  made.push(root);
  const write = (file, content) => {
    mkdirSync(path.dirname(path.join(root, file)), { recursive: true });
    writeFileSync(path.join(root, file), content);
  };
  const git = (...args) => {
    const result = spawnSync('git', ['-C', root, ...args], { encoding: 'utf8' });
    assert.equal(result.status, 0, result.stderr);
  };
  const tag = (name) => git('tag', name);
  const commit = () => {
    git('add', '-A');
    git('-c', 'user.name=t', '-c', 'user.email=t@t', 'commit', '-qm', 'x', '--no-gpg-sign');
  };
  const run = (args, pull, input) => {
    const env = { ...process.env, GITHUB_EVENT_PATH: '' };
    if (pull) {
      env.GITHUB_EVENT_PATH = path.join(root, '.git/event.json');
      // Nothing listens there: the event's own copy is read.
      const pull_request = { url: 'http://127.0.0.1:9/', ...pull };
      writeFileSync(env.GITHUB_EVENT_PATH, JSON.stringify({ pull_request }));
    }
    const result = spawnSync(process.execPath, [script, ...args, '--root', root], {
      encoding: 'utf8',
      env,
      input,
    });
    return { status: result.status, said: result.stdout + result.stderr };
  };
  git('init', '-q');
  write(
    '.changes/areas.json',
    JSON.stringify({
      terminal: { label: 'Terminal', paths: ['ui/terminal/'] },
      shell: { label: 'Shell' },
    }),
  );
  write('.changes/large-files.json', '{}');
  write('.changes/0.37.0/release.json', '{}');
  write('ui/terminal/a.ts', '1');
  commit();
  return { root, write, commit, tag, git, run };
}

const ADD = ['--kind', 'fixed', '--area', 'terminal', '--title', 'The prompt stays'];

test('add writes a file that check accepts, says what is wrong otherwise, and never writes twice', () => {
  const { root, run } = repository();
  const refused = run(['add', 'prompt', ...ADD, '--body', 'It was covered.']);
  assert.equal(refused.status, 1);
  assert.match(refused.said, /Not written:\n {2}- fixed needs since/);
  const args = ['add', 'prompt', ...ADD, '--since', '0.37.0', '--body', 'It was covered.'];
  assert.equal(run(args).status, 0);
  assert.match(readFileSync(path.join(root, '.changes/next/prompt.md'), 'utf8'), /since: 0\.37\.0/);
  assert.match(run(args).said, /there already/);
  assert.equal(run(['check']).status, 0);
});

test('add takes the name of the file as it takes the name', () => {
  const { root, run } = repository();
  const args = ['--kind', 'new', '--area', 'terminal', '--title', 'The prompt', '--body', 'x.'];
  assert.equal(run(['add', 'prompt.md', ...args]).status, 0);
  assert.ok(existsSync(path.join(root, '.changes/next/prompt.md')));
});

test('a fault that began in a release that is not out is refused, because nobody would be told', () => {
  const { write, tag, run } = repository();
  const args = ['add', 'prompt', ...ADD, '--body', 'It was covered.', '--since'];
  assert.match(run([...args, '0.38.0']).said, /0\.38\.0 is not out: the newest is 0\.37\.0/);
  write('.changes/next/b.md', FILE.replace('new', 'fixed\nsince: 9.9.9'));
  assert.match(run(['check']).said, /next\/b\.md: since .* 9\.9\.9 is not out/);
  // Out, and its notes are not here yet.
  tag('v9.9.9');
  assert.equal(run(['check']).status, 0);
});

test('a pull request is not failed for what was wrong before it', () => {
  const { write, commit, run } = repository();
  write('.changes/next/b.md', FILE.replace('kind: new', 'kind: new\nfixes: gone'));
  commit();
  write('ui/terminal/a.ts', '2');
  commit();
  const { status, said } = run(['check', '--base', 'HEAD^1']);
  assert.equal(status, 0, said);
  assert.match(said, /::warning title=Change files::Not from this change.*fixes names "gone"/);
  assert.equal(run(['check']).status, 1);
  write('.changes/next/c.md', FILE.replace('kind: new', 'kind: new\nfixes: lost'));
  commit();
  const own = run(['check', '--base', 'HEAD^1']);
  assert.equal(own.status, 1);
  assert.doesNotMatch(own.said, /"gone"/);
});

test('a pull request that says nothing is told the three ways, with its area, and is not failed yet', () => {
  const { write, commit, run } = repository();
  write('ui/terminal/a.ts', '2');
  commit();
  const pull = { title: 'fix(terminal): the prompt', body: null };
  const { status, said } = run(['check', '--base', 'HEAD^1'], pull);
  assert.equal(status, 0);
  assert.match(
    said,
    /--area terminal .*\n.*--since '<the first release that had it, such as 0\.37\.0>'/,
  );
  assert.match(said, /::warning title=Release notes::/);
  const told = run(['check', '--base', 'HEAD^1'], {
    ...pull,
    body: 'Change: none, no release had it',
  });
  assert.match(told.said, /tells nothing: no release had it/);
  assert.doesNotMatch(told.said, /::warning/);
});

test('add takes text as it is, and loses no word', () => {
  const { root, run } = repository();
  const read = (name) => readFileSync(path.join(root, `.changes/next/${name}.md`), 'utf8');
  const args = ['add', 'prompt', '--kind', 'new', '--area', 'terminal', '--title'];
  assert.match(
    run([...args, 'The', 'prompt', '--body', 'x.']).said,
    /"prompt" belongs to no field/,
  );
  const twice = run([...args, 'x', '--platforms', 'macos', '--platforms', 'linux', '--body', 'x.']);
  assert.match(twice.said, /--platforms is there twice/);
  assert.equal(
    run([...args, 'The prompt', '--body', '-'], undefined, "It's here.\n\nAnd `there`.\n").status,
    0,
  );
  assert.match(read('prompt'), /\n\nIt's here\.\n\nAnd `there`\.\n$/);
  assert.match(run([...args, 'x', '--body', 'x.', '--fixes', 'nothing']).said, /is there already/);
  args[1] = 'other';
  assert.match(run([...args, 'x', '--body', 'x.', '--fixes', 'nothing']).said, /not a change here/);
});

test('a pull request that takes a change file back has answered', () => {
  const { root, write, git, commit, run } = repository();
  write('.changes/next/a.md', FILE);
  commit();
  write('ui/terminal/a.ts', '2');
  rmSync(path.join(root, '.changes/next/a.md'));
  commit();
  const { said } = run(['check', '--base', 'HEAD^1'], { title: 'Revert "feat: a"', body: '' });
  assert.match(said, /takes back a/);
  git('status');
});

test('nothing is put into a release that is out, and what it told is corrected with a new revision', () => {
  const { write, commit, tag, run } = repository();
  write('.changes/0.37.0/told.md', FILE);
  commit();
  const check = () => run(['check', '--base', 'HEAD^1']);
  write('.changes/0.37.0/late.md', FILE);
  commit();
  assert.equal(check().status, 0, 'it is not out yet');
  tag('v0.37.0');
  assert.equal(check().status, 1);
  assert.match(
    check().said,
    /0\.37\.0\/late\.md: 0\.37\.0 is out.*git mv .*\.changes\/next\/late\.md/,
  );
  write('.changes/0.37.0/told.md', FILE.replace('Text.', 'Other text.'));
  commit();
  assert.match(check().said, /told\.md: 0\.37\.0 is out.*raise "revision"/);
  write('.changes/0.37.0/told.md', FILE.replace('Text.', 'The right text.'));
  write('.changes/0.37.0/release.json', '{"revision":2}');
  commit();
  assert.equal(check().status, 0);
  // The words of the release itself are told too.
  write('.changes/0.37.0/release.json', '{"revision":2,"headline":"Other"}');
  commit();
  assert.match(check().said, /release\.json: 0\.37\.0 is out.*raise "revision"/);
  write('.changes/0.37.0/release.json', '{"revision":3,"headline":"Other"}');
  commit();
  assert.equal(check().status, 0);
  // The folder of a release that was made on its own branch comes as a whole.
  write('.changes/0.38.0/release.json', '{}');
  write('.changes/0.38.0/b.md', FILE);
  commit();
  tag('v0.38.0');
  assert.equal(check().status, 0, check().said);
});

test('the log takes no command from a pull request', () => {
  const { write, commit, run } = repository();
  write('ui/terminal/a.ts', '2');
  commit();
  const body = 'Change: none, ##[error]a ::warning::b';
  const { said } = run(['check', '--base', 'HEAD^1'], { title: 'fix: x', body });
  assert.doesNotMatch(said, /##\[|::/);
});

test('a link to the command runs it', () => {
  const { root } = repository();
  const link = path.join(root, 'link.mjs');
  symlinkSync(script, link);
  const result = spawnSync(process.execPath, [link, 'check', '--root', root], { encoding: 'utf8' });
  assert.match(result.stdout, /changes: ok/);
});

const told = (front, body = 'Text.') => {
  const { entry, problems } = parse(`---\n${front}\n---\n\n${body}\n`, 'a');
  return entry ? [...problems, ...lint(entry)] : problems;
};
const FRONT = 'kind: new\narea: terminal\ntitle: A thing';

test('an empty field, a field that is there twice and a merge conflict are refused', () => {
  assert.deepEqual(told(FRONT), []);
  for (const line of ['platforms:', 'platforms: []', 'action:', 'metric: ""'])
    assert.match(
      told(`${FRONT}\n${line}`).join(),
      /is empty: write it, or leave the line out/,
      line,
    );
  assert.match(told(`${FRONT}\nkind: fixed`).join(), /kind is there twice/);
  assert.match(told(FRONT, 'a\n<<<<<<< HEAD\nb\n=======\nc\n>>>>>>> x').join(), /merge conflict/);
});

test('quotes around a value go, and quotes in it stay', () => {
  const title = (raw) => parse(`---\ntitle: ${raw}\n---\nx`, 'a').entry.title;
  assert.equal(title('"Save"'), 'Save');
  assert.equal(title("'It''s here'"), "It's here");
  assert.equal(title('"Save" is now "Save all"'), '"Save" is now "Save all"');
  assert.equal(title('"The \\"new\\" one"'), 'The "new" one');
});

test('text has only what the window and GitHub both draw', () => {
  for (const [body, problem] of [
    ['- a\n- b', /a list/],
    ['# a', /a heading/],
    ['```\na\n```', /a code block/],
    ['| a |', /a table/],
    ['See [this](https://a.b).', /a link/],
    ['**Note: a', /\*\* that is not closed/],
    ['Set `a', /` that is not closed/],
    ['Pods in <namespace> are shown.', /"<"/],
    ['An *important* thing', /one star/],
    ['An _important_ thing', /underscores/],
    ['An __important__ thing', /underscores/],
    ['A ~~struck~~ thing', /struck/],
    ['a &lt; b', /HTML entity/],
    ['Above\n---', /a line of marks/],
    ['Above\n===', /a line of marks/],
    ['Above\n\n    moved in', /moved in/],
    ['See https://a.b.', /a link/],
    ['See [this][1].', /a link/],
    ['Thanks to @somebody.', /"@"/],
    ['Press **`Save`**.', /in \*\*bold\*\*/],
    ['A ~struck~ thing', /struck/],
    ['See HTTPS://a.b.', /a link/],
    ['Above.\n\n[docs]: www.a.b', /a link/],
    ['See www.a.b.', /an address/],
    ['Write to a@b.c.', /an address/],
    ['Delete %USERPROFILE%\\.omniview.', /GitHub takes away/],
  ])
    assert.match(told(FRONT, body).join(), problem, body);
  assert.deepEqual(
    told(FRONT, 'Files such as `**/*.yaml` and `<name>` in **Settings**, 3 < 4.\n\nMore.'),
    [],
  );
  for (const right of [
    '**Save** and `a` and **Open** and `b`',
    'Set `a_b_c` or snake_case_name, 2 * 3 * 4, `a@b.c` and `@scope/x`, ~5 of ~10, `C:\\.a` and C:\\Users; R&D; x *y',
    'The pods of `kube-*` and `app-*`.',
  ])
    assert.deepEqual(told(FRONT, right), [], right);
  for (const [field, problem] of [
    ['action: Read [this](x)', /action has a link/],
    ['alt: <img src=x>', /alt has "<"/],
    ['metric: [a](https://b) | 4 | 1 | s', /metric has a link/],
    ['keys: ⌘F](https://a.b), Ctrl+F', /keys are keys/],
    ['keys: ⌘F @someone', /keys are keys/],
  ])
    assert.match(told(`${FRONT}\nbreaking: true\n${field}`).join(), problem, field);
  assert.doesNotMatch(told(`${FRONT}\nkeys: ⌘[, Ctrl+\``).join(), /keys/);
});

test('a picture has a size that every window can fetch', () => {
  const media = (bytes) =>
    told(
      `${FRONT}\nalt: x\nhighlight: 1\nmedia: a.webp 1500x900 ${bytes} sha256:${'a'.repeat(64)}`,
    );
  assert.deepEqual(media(300 * 1024), []);
  assert.match(media(300 * 1024 + 1).join(), /the picture has 301 KB: 300 at most/);
});

test('since is a version, and a change does not name itself', () => {
  const fixed = FRONT.replace('new', 'fixed');
  assert.deepEqual(told(`${fixed}\nsince: 0.37.0`), []);
  for (const since of ['v0.37.0', 'main', '0.37'])
    assert.match(told(`${fixed}\nsince: ${since}`).join(), /since is a version/);
  assert.match(told(`${fixed}\nfixes: a`).join(), /fixes names the change itself/);
});

const FILE = `---\n${FRONT}\n---\n\nText.\n`;

test('what an editor or the system leaves is not read, and a file one folder too high is not lost', () => {
  const { write, run } = repository();
  write('.changes/next/.gitkeep', '');
  write('.changes/next/.DS_Store', 'x');
  write('.changes/.DS_Store', 'x');
  assert.equal(run(['check']).status, 0, run(['check']).said);
  write('.changes/next/.a.md', FILE);
  assert.match(run(['check']).said, /next\/\.a\.md: the name is lowercase words/);
  write('.changes/0.38.0/b.md', FILE);
  assert.match(run(['check']).said, /\.changes\/0\.38\.0: was not made by a release/);
  write('.changes/a.md', FILE);
  assert.match(
    run(['check']).said,
    /\.changes\/a\.md: is read by nobody here: move it to next\/a\.md/,
  );
});

test('one line of releases tells a change once, and two lines can both tell it', () => {
  const { write, run } = repository();
  write('.changes/0.37.1/release.json', '{"base":"0.37.0"}');
  write('.changes/0.37.1/leak.md', FILE);
  write('.changes/0.38.0/release.json', '{"base":"0.37.0"}');
  write('.changes/0.38.0/other.md', FILE);
  write('.changes/next/leak.md', FILE);
  assert.equal(run(['check']).status, 0, run(['check']).said);
  write('.changes/next/other.md', FILE);
  assert.match(
    run(['check']).said,
    /next\/other\.md: "other" was told in 0\.38\.0\. If this is the same change, delete/,
  );
});

test('a base is an older release, and a broken release.json is named', () => {
  const { write, run } = repository();
  for (const base of ['0.38.0', '0.39.0', '1', 'v0.37.0']) {
    write('.changes/0.38.0/release.json', JSON.stringify({ base }));
    assert.match(run(['check']).said, /0\.38\.0\/release\.json: base is the release/, base);
  }
  write('.changes/0.38.0/release.json', '{,}');
  assert.match(run(['check']).said, /0\.38\.0\/release\.json: cannot be read/);
  // Whatever is written there, the line ends.
  const releases = ['0.37.0', '0.38.0', '0.39.0'].map((version) => ({ version, base: '0.39.0' }));
  assert.deepEqual(ancestry(releases, 'next'), ['0.39.0', '0.38.0', '0.37.0']);
});

test('the line of a description is found as people write it', () => {
  const known = ['prompt'];
  for (const [body, said] of [
    ['**Change:** none, internal only', 'tells nothing: internal only'],
    ['- Change: none, internal only', 'tells nothing: internal only'],
    ['Change: `prompt`', 'is part of prompt'],
    ['change: prompt.', 'is part of prompt'],
  ])
    assert.deepEqual(answer({ title: 'fix: x', body, known }), { ok: true, said }, body);
  for (const body of ['Change: none', '<!-- Change: none, x of it -->', 'Change: other', ''])
    assert.equal(answer({ title: 'fix: x', body, known }).ok, false, body);
});

test('a malformed file, a picture among the files and an unknown folder fail', () => {
  const { write, run } = repository();
  write('.changes/next/bad.md', '---\nkind: new\n---\nx');
  write('.changes/next/a.png', 'x');
  write('.changes/soon/a.md', 'x');
  const { status, said } = run(['check']);
  assert.equal(status, 1);
  assert.match(said, /bad\.md: area is missing/);
  assert.match(said, /a\.png: does not belong here/);
  assert.match(said, /soon: is no release/);
});

test('a file that is moved or put back adds nothing, and one that takes the place of a link does', () => {
  const { root, write, git, commit, run } = repository();
  write('a.png', Buffer.alloc(150 * 1024, 7));
  symlinkSync('a.png', path.join(root, 'b.png'));
  commit();
  git('mv', 'a.png', 'moved.png');
  commit();
  assert.equal(run(['size', '--base', 'HEAD^1']).status, 0);
  rmSync(path.join(root, 'b.png'));
  write('b.png', Buffer.alloc(200 * 1024, 8));
  commit();
  assert.match(run(['size', '--base', 'HEAD^1']).said, /b\.png \(200 KB\)/);
});

test('size reads what the change adds, and its message helps a pull request that is older than the check', () => {
  const { write, commit, run } = repository();
  write('proof.png', Buffer.alloc(150 * 1024, 7));
  commit();
  const { status, said } = run(['size', '--base', 'HEAD^1']);
  assert.equal(status, 1);
  assert.match(said, /150 KB of pictures/);
  assert.match(said, /newer than some open pull requests/);
  write('.changes/large-files.json', '{"proof.png":"a fixture that is compared byte for byte"}');
  assert.equal(run(['size', '--base', 'HEAD^1']).status, 0);
});

test('the change files of this repository are right', () => {
  const dir = fileURLToPath(new URL('../../../.changes', import.meta.url));
  const { areas, problems } = load(dir);
  assert.deepEqual(problems, []);
  assert.deepEqual(areasOf(areas, ['ui-next/shell/palette/Palette.tsx']), ['palette']);
  assert.deepEqual(areasOf(areas, ['ui-next/shell/Rail.test.tsx']), []);
});
