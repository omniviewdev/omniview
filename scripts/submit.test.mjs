// The submit command and the hook before an agent's push, in throwaway repositories. Run by Repo guard's `scripts/changes` step: it needs Node and Git only.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, test } from 'node:test';
import { fileURLToPath } from 'node:url';

import { checksFor, pushedFrom } from './submit.mjs';

const script = fileURLToPath(new URL('submit.mjs', import.meta.url));
const made = [];
after(() => made.forEach((dir) => rmSync(dir, { recursive: true, force: true })));

const WAITING =
  '---\nkind: new\narea: terminal\ntitle: Search in a terminal\n---\n\nFind text in the output.\n';

/** A clone with `origin/main`, on a branch with one commit that changes `file`. */
function branch(subject, file = 'ui/terminal/a.ts', name = 'fix/prompt') {
  const root = mkdtempSync(path.join(tmpdir(), 'submit-'));
  made.push(root);
  const write = (to, content) => {
    mkdirSync(path.dirname(path.join(root, to)), { recursive: true });
    writeFileSync(path.join(root, to), content);
  };
  const git = (...args) => {
    const result = spawnSync('git', ['-C', root, ...args], { encoding: 'utf8' });
    assert.equal(result.status, 0, result.stderr);
  };
  const commit = (message) => {
    git('add', '-A');
    git('-c', 'user.name=t', '-c', 'user.email=t@t', 'commit', '-qm', message, '--no-gpg-sign');
  };
  git('init', '-q', '-b', 'main');
  write('.gitignore', '*.local\nnode_modules\n');
  write('.changes/areas.json', '{"terminal":{"label":"Terminal","paths":["ui/terminal/"]}}');
  write('.changes/large-files.json', '{}');
  write('.changes/0.37.0/release.json', '{}');
  write('.changes/next/terminal-search.md', WAITING);
  // The hook asks only where this command exists.
  write('scripts/submit.mjs', '');
  // Stand-ins: what they do is checked where they live.
  write('node_modules/.bin/oxfmt', '');
  write('scripts/ci/format-check.mjs', '');
  commit('start');
  git('update-ref', 'refs/remotes/origin/main', 'HEAD');
  git('checkout', '-qb', name);
  write(file, 'changed');
  commit(subject);
  const run = (args, input) => {
    const result = spawnSync(process.execPath, [script, ...args], {
      cwd: root,
      encoding: 'utf8',
      input,
    });
    return { status: result.status, said: result.stdout + result.stderr };
  };
  const hook = (command = `git push -u origin ${name}`) =>
    run(['--hook'], JSON.stringify({ cwd: root, tool_input: { command } }));
  return { root, write, commit, hook, submit: () => run([]) };
}

const draft = (root) => path.join(root, 'pull-request.fix-prompt.local');
const fill = (root, change) => {
  const text = readFileSync(draft(root), 'utf8').replace(/^Change: TODO.*$/m, `Change: ${change}`);
  writeFileSync(draft(root), text.replaceAll('TODO', 'done:'));
};

test('it asks what people notice, starts the description, and is ready once both are there', () => {
  const { root, submit } = branch('fix(terminal): the prompt stays');
  const first = submit();
  assert.equal(first.status, 1);
  assert.match(first.said, /^2 to do/);
  assert.match(first.said, /--area terminal/);
  assert.match(first.said, /terminal-search: Search in a terminal/);
  fill(root, 'terminal-search');
  const second = submit();
  assert.equal(second.status, 0, second.said);
  assert.match(second.said, /Ready: this change is part of terminal-search/);
  assert.match(second.said, /gh pr create --base main .*pull-request\.fix-prompt\.local/);
});

test('a change file answers, and its name goes into a description that was started before it', () => {
  const { root, write, commit, submit } = branch('feat(terminal): links');
  submit();
  write('.changes/next/links.md', WAITING.replace('Search in a terminal', 'Links'));
  commit('the change file');
  submit();
  assert.match(readFileSync(draft(root), 'utf8'), /^Change: links$/m);
});

test('the title is of the commit that people notice, not of the test before it', () => {
  const { root, write, commit, submit } = branch(
    'test(terminal): the prompt stays',
    'ui/terminal/a.test.ts',
  );
  write('ui/terminal/a.ts', 'fixed');
  commit('fix(terminal): the prompt stays');
  submit();
  fill(root, 'none, no release had it');
  assert.match(submit().said, /--title "fix\(terminal\): the prompt stays"/);
});

test('a refactoring is not asked, and its description has no line for it', () => {
  const { root, submit } = branch('refactor(terminal): split the buffer');
  assert.doesNotMatch(submit().said, /what people notice/);
  assert.doesNotMatch(readFileSync(draft(root), 'utf8'), /Change:/);
});

test('what is not committed is named', () => {
  const { write, submit } = branch('chore: x');
  write('ui/terminal/b.ts', 'x');
  assert.match(submit().said, /Commit what is not committed .*\n.*ui\/terminal\/b\.ts/);
});

test('the hook stops a push once, and only one that says nothing', () => {
  const { hook } = branch('fix(terminal): the prompt stays');
  assert.equal(hook('git status').status, 0);
  assert.equal(hook('git push origin HEAD:wip/x').status, 0);
  const first = hook();
  assert.equal(first.status, 2);
  assert.match(first.said, /Run `node scripts\/submit\.mjs`/);
  assert.deepEqual(hook(), { status: 0, said: '' });
});

test('the hook is silent for a change that answers, a wip branch and input it does not know', () => {
  assert.deepEqual(branch('test(terminal): x').hook(), { status: 0, said: '' });
  assert.deepEqual(branch('fix: x', 'docs/a.md').hook(), { status: 0, said: '' });
  assert.deepEqual(branch('fix: x', 'ui/a.ts', 'wip/x').hook(), { status: 0, said: '' });
  const answered = branch('fix(terminal): x');
  answered.submit();
  fill(answered.root, 'none, no release had it');
  assert.deepEqual(answered.hook(), { status: 0, said: '' });
  const broken = spawnSync(process.execPath, [script, '--hook'], { input: 'x', encoding: 'utf8' });
  assert.equal(broken.status, 0);
});

test('which commands push a branch, and from where', () => {
  for (const [command, from] of [
    ['git push', '/w'],
    ['git add . && git push', '/w'],
    ['cd ../worktrees/x && git push -u origin a', '/worktrees/x'],
    ['git -C "/x" push', '/x'],
    ['git stash push', undefined],
    ['git push --tags', undefined],
    ['git push origin --delete a', undefined],
    ['git push origin HEAD:wip/a', undefined],
    ['echo', undefined],
  ])
    assert.equal(pushedFrom(command, '/w'), from, command);
});

test('the checks follow what changed', () => {
  assert.deepEqual(checksFor(['docs/a.md', 'ui-next/graph/README.md']), []);
  assert.deepEqual(checksFor(['backend/pkg/settings/a.go', 'backend/pkg/settings/a_test.go']), [
    'GOWORK=off GOTOOLCHAIN=local go test -short ./backend/pkg/settings',
  ]);
  assert.deepEqual(checksFor(['ui-next/shell/Rail.tsx']), [
    'pnpm --filter @omniviewdev/kit run verify',
    'pnpm test ui-next/shell',
    'task check:ui-typecheck',
  ]);
});
