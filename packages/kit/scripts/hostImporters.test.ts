// @vitest-environment node
import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { afterAll, describe, expect, it } from 'vitest';

// The shell and the page do not import the plugin host (docs/codebase/violations.md, S6); their tests and probe harnesses may. The rule and the files exempt from it are one
// override of .oxlintrc.json; this runs the real oxlint on them.
type Override = { files: string[]; excludeFiles?: string[]; rules?: Record<string, unknown> };

const RULE = 'no-restricted-imports';
const root = path.resolve(import.meta.dirname, '../../..');
const shipped = JSON.parse(readFileSync(path.join(root, '.oxlintrc.json'), 'utf8')) as {
  overrides: Override[];
};
const overrides = shipped.overrides.filter((override) => override.rules?.[RULE] !== undefined);
const guard = overrides.find((override) =>
  JSON.stringify(override.rules?.[RULE]).includes('**/plugins/host'),
);
const exempt = (guard?.excludeFiles ?? []).filter(
  (glob) => glob !== '**/*.test.*' && glob !== '**/*.spec.*' && glob !== '**/probes/**',
);

const scratch = mkdtempSync(path.join(tmpdir(), 'host-importers-'));
afterAll(() => {
  rmSync(scratch, { recursive: true, force: true });
});

function write(file: string, content: string): void {
  mkdirSync(path.dirname(path.join(scratch, file)), { recursive: true });
  writeFileSync(path.join(scratch, file), content);
}

// The files on which the rule fires, each with the messages of the rule (oxlint puts them in `help`).
function lint(
  config: Record<string, unknown>,
  targets: string[],
): Map<string, Array<string | undefined>> {
  write(
    '.oxlintrc.json',
    JSON.stringify({ plugins: [], categories: { correctness: 'off' }, ...config }),
  );
  const result = spawnSync(
    path.join(root, 'node_modules/.bin/oxlint'),
    ['-c', '.oxlintrc.json', '--format=json', ...targets],
    { cwd: scratch, encoding: 'utf8' },
  );
  const { diagnostics } = JSON.parse(result.stdout) as {
    diagnostics: Array<{ filename: string; help?: string; code: string }>;
  };
  const found = new Map<string, Array<string | undefined>>();
  for (const { filename, help, code } of diagnostics) {
    expect(code).toBe(`eslint(${RULE})`);
    const file = path.resolve(scratch, filename);
    found.set(file, [...(found.get(file) ?? []), help]);
  }

  return found;
}

describe('the shell and the page are below the plugin host', () => {
  it('refuses the host and the index of the plugin folder, and keeps the other bans', () => {
    const refused = {
      'ui-next/shell/host.ts': "import type { A } from '../plugins/host/a'; export type B = A;",
      'ui-next/shell/deep/er/reexport.ts': "export { a } from '../../../plugins/host';",
      'ui-next/page/host.tsx': "import '../plugins/host';",
      'ui-next/page/index.ts': "export { a } from '../plugins';",
      'ui-next/shell/harness.ts': "export { a } from './probes/host';",
      'ui-next/shell/banned.ts': "import 'punycode';",
    };
    const allowed = {
      'ui-next/shell/loader.ts': "export { a } from '../plugins/loader/a';",
      'ui-next/shell/core/tabs/own.ts': "export { a } from './plugins';",
      'ui-next/shell/probes/host.ts': "export { a } from '../../plugins/host';",
      'ui-next/shell/host.test.ts': "export { a } from '../plugins/host';",
      'ui-next/graph/host.ts': "export { a } from '../plugins/host';",
    };
    for (const [file, content] of Object.entries({ ...refused, ...allowed })) {
      write(file, content);
    }

    // The shipped overrides of this rule, in their order: a later one replaces the options of an earlier one.
    const found = lint(
      {
        overrides: overrides.map(({ files, excludeFiles, rules }) => ({
          files,
          excludeFiles,
          rules: { [RULE]: rules?.[RULE] },
        })),
      },
      ['ui-next'],
    );
    expect([...found.keys()].sort()).toEqual(
      Object.keys(refused)
        .map((file) => path.join(scratch, file))
        .sort(),
    );
  });

  it('exempts no file that has stopped importing it, and exactly as many as recorded', () => {
    // Lower it with every removed line of excludeFiles; never add one.
    expect(exempt.length, 'after a removal, lower this number; never add a line').toBe(37);
    const present = exempt.map((file) => path.join(root, file)).filter((file) => existsSync(file));
    const found = lint({ rules: { [RULE]: guard?.rules?.[RULE] } }, present);
    const needless = exempt.filter(
      (file) =>
        !found.get(path.join(root, file))?.some((help) => help?.includes('below the plugin host')),
    );
    expect(needless, 'delete these lines from excludeFiles in .oxlintrc.json').toEqual([]);
  });
});
