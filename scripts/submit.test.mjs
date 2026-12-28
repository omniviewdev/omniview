// The submit command and the hook before an agent's push, in throwaway repositories. Run by Repo guard's `scripts/changes` step: it needs Node and Git only.
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import {
  chmodSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { after, test } from 'node:test';
import { fileURLToPath } from 'node:url';

import { checksFor, commandsOf, descriptionOf, pushedFrom, sh } from './submit.mjs';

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
    return result.stdout;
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
  // Stand-ins that write down which files they are given.
  for (const tool of ['oxfmt', 'oxlint']) {
    write(`node_modules/.bin/${tool}`, `#!/bin/sh\necho "$@" >> ${tool}.local\n`);
    chmodSync(path.join(root, `node_modules/.bin/${tool}`), 0o755);
  }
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
  const given = (tool) => {
    const file = path.join(root, `${tool}.local`);
    return existsSync(file) ? readFileSync(file, 'utf8') : '';
  };
  return { root, write, git, commit, hook, given, submit: (...args) => run(args) };
}

const draft = (root) => path.join(root, 'pull-request.fix+prompt.local');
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
  assert.match(second.said, /gh pr create --base main .*pull-request\.fix\+prompt\.local/);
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
  assert.match(submit().said, /--title 'fix\(terminal\): the prompt stays'/);
});

test('a refactoring is not asked, and its description has no line for it', () => {
  const { root, submit } = branch('refactor(terminal): split the buffer');
  assert.doesNotMatch(submit().said, /what people notice/);
  assert.doesNotMatch(readFileSync(draft(root), 'utf8'), /Change:/);
});

test('it works on the files of the change alone, and only names what else is open in the checkout', () => {
  const { write, submit, given } = branch('chore: x', 'ui-next/a.ts');
  write('ui-next/b.ts', 'mine too, or the work of somebody else');
  write('scripts/submit.mjs', 'open in another task');
  const { said } = submit();
  assert.doesNotMatch(said, /Commit what/);
  assert.match(said, /not part of this change:\nscripts\/submit\.mjs\nui-next\/b\.ts/);
  assert.match(given('oxfmt'), /-- ui-next\/a\.ts\n$/);
  assert.match(given('oxlint'), /-- ui-next\/a\.ts\n$/);
  write('ui-next/a.ts', 'half done');
  assert.match(submit().said, /Commit what is not committed .*\n +ui-next\/a\.ts/);
});

test('it only says how it is called when it does not know an option', () => {
  const { root, submit, given } = branch('chore: x');
  assert.equal(submit('--help').status, 0);
  assert.equal(submit('--bas', 'x').status, 1);
  assert.equal(given('oxfmt'), '');
  assert.equal(existsSync(draft(root)), false);
});

test('a tool that fails or does not start is something to do', () => {
  const { root, write, submit } = branch('chore: x', 'ui-next/a.ts');
  write('node_modules/.bin/oxlint', 'not a program');
  chmodSync(path.join(root, 'node_modules/.bin/oxlint'), 0o644);
  assert.match(submit().said, /Fix what the linter says:\n.*EACCES/);
  const go = branch('chore: x', 'a.go');
  go.write('a.go', 'package x\nfunc F( {\n');
  go.commit('chore: y');
  assert.match(go.submit().said, /Fix the Go files|Install Go/);
});

test('what it prints to paste runs nothing that a commit or a branch is called', () => {
  assert.equal(sh('feat/x'), 'feat/x');
  const { root, submit } = branch(
    "chore: `touch PWNED` $(touch PWNED) isn't",
    'docs/a.txt',
    'a$(x)',
  );
  submit();
  const text = readFileSync(path.join(root, descriptionOf('a$(x)')), 'utf8');
  writeFileSync(path.join(root, descriptionOf('a$(x)')), text.replaceAll('TODO', ''));
  const { said } = submit();
  const pasted = said.split('\n').find((line) => line.includes('gh pr create'));
  const shell = spawnSync('sh', ['-c', `gh() { printf '%s\\n' "$@"; }\n${pasted}`], {
    cwd: root,
    encoding: 'utf8',
  });
  assert.match(shell.stdout, /--title\nchore: `touch PWNED` \$\(touch PWNED\) isn't\n/);
  assert.equal(existsSync(path.join(root, 'PWNED')), false);
});

test('each branch has a description of its own', () => {
  const names = ['fix/a', 'fix-a', 'fix+a', 'fix/日本', 'fix/中文', 'a(b)'];
  assert.equal(new Set(names.map(descriptionOf)).size, names.length);
  for (const name of names) assert.match(descriptionOf(name), /^pull-request\.[\w%+.-]+\.local$/);
});

test('a description can speak of a TODO', () => {
  const { root, submit } = branch('chore: x');
  submit();
  writeFileSync(draft(root), '**Before:** a TODO text was shown\n');
  assert.equal(submit().status, 0);
});

test('main and a commit without a branch are taken to a branch first', () => {
  const { git, submit } = branch('chore: x');
  git('checkout', '-q', '--detach');
  assert.match(
    submit().said,
    /No branch is checked out. Take the commits to a branch: git switch -c/,
  );
  git('branch', '-qf', 'main');
  git('checkout', '-q', 'main');
  const { status, said } = submit();
  assert.equal(status, 1);
  assert.match(said, /This is main/);
  assert.doesNotMatch(said, /push/);
});

test('a merge of main is not what the change is called', () => {
  const { git, submit } = branch('refactor(terminal): split');
  git('checkout', '-q', 'main');
  git('-c', 'user.name=t', '-c', 'user.email=t@t', 'commit', '-q', '--allow-empty', '-m', 'y');
  git('update-ref', 'refs/remotes/origin/main', 'HEAD');
  git('checkout', '-q', 'fix/prompt');
  git('-c', 'user.name=t', '-c', 'user.email=t@t', 'merge', '-q', '--no-ff', 'origin/main');
  assert.doesNotMatch(submit().said, /what people notice/);
});

test('a branch that stands on another is not answered by it', () => {
  const { git, write, commit, submit, hook } = branch(
    'feat(terminal): links',
    'ui/terminal/a.ts',
    'low',
  );
  write('.changes/next/links.md', WAITING.replace('Search in a terminal', 'Links'));
  commit('feat(terminal): its change file');
  git('checkout', '-qb', 'high');
  write('ui/terminal/b.ts', 'x');
  commit('fix(terminal): nobody tells this');
  assert.equal(hook('git push').status, 2);
  assert.match(submit().said, /high stands on low.*--base low.*--base origin\/main/);
  for (const base of [['--base', 'low'], ['--base=low']]) {
    const { said } = submit(...base);
    assert.match(said, /submit\.mjs --base low` again/);
    assert.match(said, /Say what people notice/);
  }
  assert.doesNotMatch(submit('--base', 'origin/main').said, /Say what people notice/);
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

test('the hook reads what a command is about to commit', () => {
  const { write, hook } = branch('chore: x');
  write('ui/terminal/b.ts', 'x');
  const line = (title) => `git add -A && git commit -m "${title}" && git push`;
  assert.equal(hook(line('refactor(terminal): x')).status, 0);
  const { status, said } = hook(line('feat(terminal): x'));
  assert.equal(status, 2);
  assert.match(said, /Commit it, then run/);
});

test('the hook reads what a command is about to commit with its change file', () => {
  const { write, hook } = branch('chore: x');
  write('ui/terminal/b.ts', 'x');
  write('.changes/next/links.md', WAITING);
  assert.equal(hook('git add -A && git commit -m "feat: x" && git push').status, 0);
});

test('which commands push a branch, and from where', () => {
  const from = (command) => pushedFrom(command, '/w')?.from;
  for (const [command, at] of [
    ['git push', '/w'],
    ['git add . && git push', '/w'],
    ['cd ../worktrees/x && git push -u origin a', '/worktrees/x'],
    ['cd "$PWD" && git push', '/w'],
    ['cd "$HOME/x" && git push', '/w'],
    ['git -C "/x" push', '/x'],
    ['git --no-pager -c a.b=c push', '/w'],
    ['A=1 /usr/bin/git push --force-with-lease', '/w'],
    ['bash -lc "cd /y && git push"', '/y'],
    ['git status\ngit push', '/w'],
    ['gh pr create --fill', '/w'],
    ['git push origin HEAD:refs/heads/feat/x', '/w'],
  ])
    assert.equal(from(command), at, command);
  for (const command of [
    'git stash push',
    'git push --tags',
    'git push --dry-run',
    'git push origin v0.38.0',
    'git push origin :old',
    'git push origin --delete a',
    'git push origin HEAD:wip/a',
    'git commit -m "docs: when to run git push"',
    "git commit -m 'x; git push comes later'",
    'git log --grep "git push"',
    'cat > notes.md <<EOF\nRun\ngit push\nEOF',
    'gh pr view',
    'echo',
    '',
  ])
    assert.equal(from(command), undefined, command);
});

test('a push of another branch is not asked', () => {
  const { hook } = branch('fix(terminal): x');
  assert.equal(hook('git push origin other').status, 0);
  assert.equal(hook('git push origin fix/prompt').status, 2);
});

test('a line is taken apart as a shell does', () => {
  assert.deepEqual(commandsOf(`a "b \\"c" 'd;e'f && g\\ h | i;`), [
    ['a', 'b "c', 'd;ef'],
    ['g h'],
    ['i'],
  ]);
  const long = `cd x;${'\n'.repeat(60_000)}git push "${'a'.repeat(60_000)}`;
  const began = performance.now();
  assert.equal(pushedFrom(long, '/w').from, '/w/x');
  assert.ok(performance.now() - began < 2000);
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
  // Nothing to run in a folder that is gone or has no tests.
  assert.deepEqual(
    checksFor(['a/gone.go', 'ui-next/consent/a.tsx'], () => false),
    ['pnpm --filter @omniviewdev/kit run verify', 'task check:ui-typecheck'],
  );
});
