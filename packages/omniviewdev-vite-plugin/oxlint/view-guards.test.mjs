import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { mkdirSync, mkdtempSync, rmSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { it } from 'node:test';
import { fileURLToPath } from 'node:url';

// The published config, extended as a plugin extends it and run by the real oxlint.
const require = createRequire(import.meta.url);
const oxlint = path.join(path.dirname(require.resolve('oxlint/package.json')), 'bin/oxlint');
const shared = fileURLToPath(new URL('../oxlint.json', import.meta.url));

const code = `import { useQuery } from '@tanstack/react-query';
  export function View({ id }: { id: string }) {
    const query = useQuery({ queryKey: [id] });
    if (query.isFetching) return null;
    return <select />;
  }`;
const good = `import { useQuery } from '@tanstack/react-query';
  export function View({ id }: { id: string }) {
    const query = useQuery({ queryKey: [id] });
    if (!query.data) return null;
    return <Select busy={query.isFetching} />;
  }`;

function lint(t, files) {
  const dir = mkdtempSync(path.join(tmpdir(), 'view-guards-'));
  t.after(() => rmSync(dir, { recursive: true, force: true }));
  writeFileSync(
    path.join(dir, '.oxlintrc.json'),
    JSON.stringify({
      extends: [shared],
      categories: { correctness: 'off' },
      options: { typeAware: false },
    }),
  );
  for (const [file, text] of Object.entries(files)) {
    mkdirSync(path.dirname(path.join(dir, file)), { recursive: true });
    writeFileSync(path.join(dir, file), text);
  }
  const result = spawnSync(process.execPath, [oxlint, '--format=json', '.'], {
    cwd: dir,
    encoding: 'utf8',
  });
  return JSON.parse(result.stdout)
    .diagnostics.filter((found) => found.code.startsWith('plugin-view'))
    .map((found) => `${found.filename}: ${found.code}`)
    .sort();
}

it('reports both regressions in a view, without type information', (t) => {
  assert.deepEqual(lint(t, { 'views/example.tsx': code, 'views/fine.tsx': good }), [
    'views/example.tsx: plugin-view(no-background-fetch-content-reset)',
    'views/example.tsx: plugin-view(no-native-select-in-plugin-views)',
  ]);
});

it('leaves tests and stories out', (t) => {
  assert.deepEqual(
    lint(t, { 'views/a.test.tsx': code, 'views/a.stories.tsx': code, '__tests__/a.tsx': code }),
    [],
  );
});
