// @vitest-environment node
import { spawnSync } from 'node:child_process';
import {
  cpSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  realpathSync,
  rmSync,
  writeFileSync,
} from 'node:fs';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { afterAll, describe, expect, it } from 'vitest';

// The wiring of the guards in the repository's own .oxlintrc.json, run by the real oxlint on files of the two trees: which
// globs each rule covers, and what stays exempt. The config and its plugins are read from a copy of the repository's layout,
// so that a probe file has the path the config speaks of. Type-aware rules are off: no guard needs types.
const root = path.resolve(import.meta.dirname, '../../..');
const oxlint = path.join(root, 'node_modules/oxlint/bin/oxlint');
const sandbox = realpathSync(mkdtempSync(path.join(tmpdir(), 'lint-guards-')));
afterAll(() => rmSync(sandbox, { recursive: true, force: true }));

const config = JSON.parse(readFileSync(path.join(root, '.oxlintrc.json'), 'utf8'));
writeFileSync(
  path.join(sandbox, '.oxlintrc.json'),
  JSON.stringify({ ...config, options: { ...config.options, typeAware: false } }),
);
for (const shared of [
  'packages/kit/lint',
  'packages/omniviewdev-vite-plugin/oxlint',
  'scripts/ui-audit',
]) {
  cpSync(path.join(root, shared), path.join(sandbox, shared), { recursive: true });
}
for (const file of ['oxlint.json', 'oxlint-strict.json']) {
  cpSync(
    path.join(root, 'packages/omniviewdev-vite-plugin', file),
    path.join(sandbox, 'packages/omniviewdev-vite-plugin', file),
  );
}

const GUARD = /^(?:kit\/|no-restricted-imports$)/;

/** The guards that report `code`, linted as `file`. */
function rulesFired(code, file) {
  const absolute = path.join(sandbox, file);
  mkdirSync(path.dirname(absolute), { recursive: true });
  writeFileSync(absolute, code);
  const result = spawnSync(process.execPath, [oxlint, '--format=json', file], {
    cwd: sandbox,
    encoding: 'utf8',
  });
  rmSync(absolute);
  return JSON.parse(result.stdout)
    .diagnostics.map(({ code: id = 'parse' }) => {
      const [, plugin, rule] = /^(.+)\((.+)\)$/.exec(id) ?? [undefined, undefined, id];
      return plugin === undefined || plugin === 'eslint' ? rule : `${plugin}/${rule}`;
    })
    .filter((id) => id === 'parse' || GUARD.test(id));
}

const NEW_TREE_FILES = ['ui-next/Probe.tsx', 'packages/kit/src/Probe.tsx'];

describe('the previous UI libraries are never imported by the new trees', () => {
  for (const file of NEW_TREE_FILES) {
    for (const specifier of [
      '@omniviewdev/base-ui',
      '@omniviewdev/base-ui/metrics',
      '@omniviewdev/ai-ui',
      '@omniviewdev/editors',
      '@omniviewdev/editors/themes',
    ]) {
      it(`${specifier} from ${file}`, () => {
        expect(rulesFired(`import * as old from '${specifier}'; export { old };`, file)).toContain(
          'no-restricted-imports',
        );
      });
    }
  }

  it('and the kit is allowed', () => {
    expect(
      rulesFired(
        "import { Text } from '@omniviewdev/kit'; import '@omniviewdev/kit/styles.css'; export { Text };",
        'ui-next/Probe.tsx',
      ),
    ).toEqual([]);
  });
});

describe('an inline style is a data parameter or it is an error', () => {
  for (const file of NEW_TREE_FILES) {
    it(`static values in ${file}`, () => {
      expect(rulesFired('export const a = <i style={{ padding: 8 }} />;', file)).toContain(
        'kit/no-static-style',
      );
      expect(rulesFired('export const a = <i style={{ "--_c": "red" }} />;', file)).toContain(
        'kit/no-static-style',
      );
    });

    it(`a computed custom property in ${file}`, () => {
      expect(
        rulesFired('export const a = (c: string) => <i style={{ "--_c": c }} />;', file),
      ).toEqual([]);
    });
  }

  it('does not apply to tests', () => {
    expect(
      rulesFired('export const a = <i style={{ padding: 8 }} />;', 'ui-next/Probe.test.tsx'),
    ).toEqual([]);
  });
});

describe('a custom property is never written at run time', () => {
  const writes = [
    "document.documentElement.style.setProperty('--ov-x', '1');",
    "element.style.setProperty('--_x', '1');",
    "document.documentElement.style.color = 'red';",
    "document.body.style.margin = '0';",
    "element.style.cssText = '--x: 1';",
  ];
  for (const file of NEW_TREE_FILES) {
    for (const code of writes) {
      it(`${code} in ${file}`, () => {
        expect(rulesFired(code, file)).toContain('kit/no-runtime-style-write');
      });
    }
  }
});

describe('a token is named through tokenVar, which is typed', () => {
  for (const file of ['ui-next/Probe.tsx', 'packages/kit/src/Probe.tsx']) {
    it(`raw strings are errors in ${file}`, () => {
      expect(rulesFired("export const a = 'var(--ov-bg-windw)';", file)).toContain(
        'kit/no-raw-token-string',
      );
      expect(rulesFired('export const a = `var(--ov-${name})`;', file)).toContain(
        'kit/no-raw-token-string',
      );
    });

    it(`tokenVar("--ov-…") is not in ${file}`, () => {
      expect(
        rulesFired(
          "import { tokenVar } from './tokenVar'; export const a = tokenVar('--ov-bg-window');",
          file,
        ),
      ).toEqual([]);
    });
  }

  it('the generated names are exempt', () => {
    expect(
      rulesFired(
        "export const A = ['--ov-bg-window'] as const;",
        'packages/kit/src/generated/tokenNames.ts',
      ),
    ).toEqual([]);
  });
});

describe('a kit part is closed', () => {
  const part = 'packages/kit/src/components/Probe/Probe.tsx';
  it('takes no className, no style and no HTML attribute types, and spreads nothing', () => {
    expect(rulesFired('export type P = { className?: string };', part)).toContain(
      'kit/closed-props',
    );
    expect(rulesFired('export type P = { style?: object };', part)).toContain('kit/closed-props');
    expect(rulesFired('export type P = React.HTMLAttributes<HTMLDivElement>;', part)).toContain(
      'kit/closed-props',
    );
    expect(rulesFired('export const A = (p: P) => <div {...p} />;', part)).toContain(
      'kit/closed-props',
    );
  });

  it('allows the kit’s fixed menu attributes from the public or local entry', () => {
    const example = 'packages/kit/src/components/Probe/Probe.examples.tsx';
    const code = (source) =>
      `import { menuTrigger } from "${source}"; export const Example = () => <button {...menuTrigger('actions')} />;`;
    expect(rulesFired(code('@omniviewdev/kit'), example)).toEqual([]);
    expect(rulesFired(code('../Menu'), part)).toEqual([]);
    expect(rulesFired(code('./Menu'), part)).toContain('kit/closed-props');
  });

  it('the rule is for parts, not for every kit file', () => {
    expect(
      rulesFired('export type P = { className?: string };', 'packages/kit/src/shared/Probe.ts'),
    ).not.toContain('kit/closed-props');
  });

  it('a consumer cannot restyle a kit part', () => {
    const code =
      'import { Stack } from \'@omniviewdev/kit\'; export const A = () => <Stack className="x" />;';
    expect(rulesFired(code, 'ui-next/Probe.tsx')).toContain('kit/no-restyle');
  });
});

describe('the kit knows nothing of the host, and the host uses the kit by its entries', () => {
  it('the kit cannot import the runtime, the backend bindings or the host trees', () => {
    for (const specifier of [
      '@omniviewdev/runtime',
      '@omniviewdev/runtime/api',
      '@wailsio/runtime',
    ]) {
      expect(
        rulesFired(
          `import * as host from '${specifier}'; export { host };`,
          'packages/kit/src/Probe.tsx',
        ),
        specifier,
      ).toContain('no-restricted-imports');
    }
  });

  it('ui-next cannot reach into the kit', () => {
    expect(
      rulesFired(
        "import { tokenVar } from '@omniviewdev/kit/src/theme/tokenVar'; export { tokenVar };",
        'ui-next/Probe.tsx',
      ),
    ).toContain('no-restricted-imports');
    expect(
      rulesFired(
        "import { tokenVar } from '../packages/kit/src/theme/tokenVar'; export { tokenVar };",
        'ui-next/Probe.tsx',
      ),
    ).toContain('no-restricted-imports');
  });
});

describe('the examples entry is for the parts page, the workshop and the kit tests, and for nothing else', () => {
  const examples = "import { examples } from '@omniviewdev/kit/examples'; export { examples };";

  it('the parts page may import it', () => {
    expect(rulesFired(examples, 'ui-next/parts/PartsPage.tsx')).toEqual([]);
    expect(rulesFired(examples, 'ui-next/parts/nested/Probe.tsx')).toEqual([]);
  });

  it('no other file of ui-next may import it', () => {
    for (const file of [
      'ui-next/Probe.tsx',
      'ui-next/App.tsx',
      'ui-next/plugins/Probe.tsx',
      'ui-next/shell/Probe.tsx',
    ]) {
      expect(rulesFired(examples, file), file).toContain('no-restricted-imports');
    }
  });

  it('the parts page still cannot reach into the kit or use the previous libraries', () => {
    expect(
      rulesFired(
        "import { tokenVar } from '@omniviewdev/kit/src/theme/tokenVar'; export { tokenVar };",
        'ui-next/parts/Probe.tsx',
      ),
    ).toContain('no-restricted-imports');
    expect(
      rulesFired(
        "import * as old from '@omniviewdev/base-ui'; export { old };",
        'ui-next/parts/Probe.tsx',
      ),
    ).toContain('no-restricted-imports');
  });

  it('no product code of the kit may import an examples file or the entry', () => {
    for (const code of [
      "import { Primary } from './Button.examples'; export { Primary };",
      "import * as all from './components/Button/Button.examples'; export { all };",
      "import { examples } from './examples'; export { examples };",
      "import { examples } from '@omniviewdev/kit/examples'; export { examples };",
    ]) {
      for (const file of [
        'packages/kit/src/components/Button/Button.tsx',
        'packages/kit/src/index.ts',
        'packages/kit/src/shared/Probe.ts',
      ]) {
        expect(rulesFired(code, file), `${code} in ${file}`).toContain('no-restricted-imports');
      }
    }
  });

  it('the entry file collects the examples files, and an examples file is a consumer of the kit', () => {
    expect(
      rulesFired(
        "import * as buttons from './components/Button/Button.examples'; export const examples = { buttons };",
        'packages/kit/src/examples.ts',
      ),
    ).toEqual([]);
    expect(
      rulesFired(
        "import { Button } from '@omniviewdev/kit'; export const Primary = () => <Button>Create</Button>;",
        'packages/kit/src/components/Button/Button.examples.tsx',
      ),
    ).toEqual([]);
    expect(
      rulesFired(
        'import { Button } from \'@omniviewdev/kit\'; export const A = () => <Button className="x">a</Button>;',
        'packages/kit/src/components/Button/Button.examples.tsx',
      ),
    ).toContain('kit/no-restyle');
    expect(
      rulesFired(
        "import * as old from '@omniviewdev/base-ui'; export { old };",
        'packages/kit/src/components/Button/Button.examples.tsx',
      ),
    ).toContain('no-restricted-imports');
  });

  it('tests may import examples', () => {
    expect(
      rulesFired(
        "import * as all from './Button.examples'; export { all };",
        'packages/kit/src/components/Button/Button.test.tsx',
      ),
    ).toEqual([]);
  });
});

describe('the published configs are the one place for their rules', () => {
  const read = (file) =>
    JSON.parse(readFileSync(path.join(root, 'packages/omniviewdev-vite-plugin', file), 'utf8'));
  const base = read('oxlint.json');
  const strict = read('oxlint-strict.json');
  /** The rules a published config turns on, at its root or in one of its overrides. */
  const turnedOn = (published) =>
    [published, ...published.overrides].flatMap(({ rules }) =>
      Object.entries(rules)
        .filter(([, level]) => level !== 'off')
        .map(([rule]) => rule),
    );
  /** The host's overrides that hold published rules back from the trees not yet held to them. */
  const heldBack = config.overrides.filter(
    (override) => override.files[0] === '**/*' && override.excludeFiles !== undefined,
  );

  it('no rule stands in both', () => {
    const inBase = new Set(turnedOn(base));
    expect(turnedOn(strict).filter((rule) => inBase.has(rule))).toEqual([]);
  });

  it('every published rule is held back by name, or is one that holds in every tree', () => {
    const off = new Set(heldBack.flatMap((override) => Object.keys(override.rules)));
    // A new rule of a published config lands here: add it to one of those overrides as "off", or fix what it finds in every tree.
    const everywhere = [...new Set([...turnedOn(base), ...turnedOn(strict)])].filter(
      (rule) => !off.has(rule) && !rule.startsWith('plugin-view/'),
    );
    expect(everywhere.sort()).toEqual([
      'no-cond-assign',
      'no-constant-binary-expression',
      'no-debugger',
      'no-dupe-keys',
      'no-duplicate-case',
      'no-unsafe-finally',
    ]);
    expect(
      heldBack
        .flatMap((override) => Object.values(override.rules))
        .filter((level) => level !== 'off'),
    ).toEqual([]);
  });

  it('the host bans the retired libraries that plugins are refused, and more of its own', () => {
    // An override replaces a rule's options, so the host's layers cannot inherit the ban: they repeat it, and the published one is its source.
    const retired = base.rules['no-restricted-imports'][1].patterns[0].group;
    const bans = config.overrides
      .flatMap((override) => override.rules?.['no-restricted-imports']?.[1]?.patterns ?? [])
      .filter(({ group }) => group?.includes(retired[0]));
    expect(bans.length).toBeGreaterThan(0);
    for (const { group } of bans)
      expect(group).toEqual([...retired, '@mui/**', '@emotion/**', '@material-ui/**']);
  });
});
