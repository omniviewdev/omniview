// @vitest-environment node
import { spawnSync } from 'node:child_process';
import {
  cpSync,
  globSync,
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

const GUARD = /^(?:kit\/|(?:typescript\/)?no-restricted-(?:imports|globals|properties|types)$)/;

/** A diagnostic's code, `plugin(rule)`, as the config names the rule. */
function ruleOf(code = 'parse') {
  const [, plugin, rule] = /^(.+)\((.+)\)$/.exec(code) ?? [undefined, undefined, code];
  return plugin === undefined || plugin === 'eslint' ? rule : `${plugin}/${rule}`;
}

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
    .diagnostics.map(({ code: id }) => ruleOf(id))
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

// The models of ui-next/shell are pure TypeScript (.oxlintrc.json, the overrides of kit/closed-imports): no framework, no DOM, no tree above them, no plugin. Each line of a probe
// breaks one rule in one folder, and every line has to be reported; the lines a folder is allowed have to pass.
const DOM = [
  'document',
  'window',
  'navigator',
  'location',
  'localStorage',
  'sessionStorage',
  'requestAnimationFrame',
  'HTMLElement',
  'self',
  'globalThis',
];
const TIMERS = ['setTimeout', 'clearTimeout', 'setInterval', 'performance'];
const CLOCKED = [...TIMERS, 'clearInterval', 'queueMicrotask', 'console'];
const FRAMEWORK = [
  "import a from 'react'; export { a };",
  "export * from '../../tabs/store';",
  "export const b = () => import('react');",
  "export const c = require('react');",
  "export type D = import('react').FC;",
  'export type E = HTMLElement;',
];
const TEST_SUPPORT = "export * from './testing';";
const NOW = 'export const now = Date.now();';
const reads = (names) => names.map((name, i) => `export const g${i} = ${name};`);
const named = (names) => names.map((name, i) => `export const p${i} = '${name}';`);

const ABC = ['acme', 'beta', 'gamma'];
const FIVE = ['acme', 'atlas', 'borealis', 'cirrus', 'delta-vault'];
const MODELS = {
  'core/context': [
    ...reads([
      ...DOM,
      'requestIdleCallback',
      'setTimeout',
      'setInterval',
      'setImmediate',
      'queueMicrotask',
    ]),
    ...named(['acme', 'widgets', 'gadgets', 'fixture-plugin']),
  ],
  'core/fields': [...reads([...DOM, ...TIMERS, 'console']), NOW],
  'core/notices': [...reads([...DOM, ...TIMERS]), NOW, ...named(ABC)],
  'core/palette': [
    ...reads([...DOM, ...TIMERS]),
    NOW,
    ...named(ABC),
    "export { Text } from '@omniviewdev/kit';",
    "import * as kit from '@omniviewdev/kit'; export { kit };",
  ],
  'core/panel': [...reads(DOM), ...named(ABC)],
  'core/tabs': [
    ...reads(DOM),
    "export { readViewParams } from '@omniviewdev/runtime/internal/extensions-v2';",
  ],
  'credentials-page/core': [...reads([...DOM, ...CLOCKED]), NOW, ...named(FIVE)],
  'dev-plugins-page/core': [...reads([...DOM, ...CLOCKED]), NOW, ...named(FIVE)],
  session: [...reads(DOM), ...named(ABC)],
  'settings/model': [...reads([...DOM, ...TIMERS, 'queueMicrotask', 'console']), NOW],
};

const ALLOWED = {
  'core/context/probe.ts': "export * from './types'; export * from '../tabs/store';",
  'core/context/probe.test.ts': "export { a } from 'react'; export const w = window;",
  'core/fields/store.ts': 'export const t = setTimeout;',
  'core/notices/testing.ts': "export * from './testing'; export const p = 'acme';",
  'core/palette/probe.ts':
    "import { searchWords } from '@omniviewdev/kit'; // acme\nexport const o = { location: '', a: (s) => s.setTimeout() };",
  'core/tabs/route.ts':
    "import { readViewParams } from '@omniviewdev/runtime/internal/extensions-v2';",
  // A store's default scheduler is the platform's.
  'core/panel/store.ts': 'export const s = globalThis;',
  'session/lifecycle.ts': 'export const w = window;',
};

describe('a model of the shell stays pure', () => {
  const probes = Object.fromEntries(
    Object.entries(MODELS).map(([folder, lines]) => [
      `ui-next/shell/${folder}/probe.ts`,
      [...FRAMEWORK, TEST_SUPPORT, ...lines],
    ]),
  );
  /** The lines of each file that a guard reported. */
  const reported = (files) => {
    for (const [file, source] of Object.entries(files)) {
      const absolute = path.join(sandbox, file);
      mkdirSync(path.dirname(absolute), { recursive: true });
      writeFileSync(absolute, source);
    }
    const result = spawnSync(process.execPath, [oxlint, '--format=json', ...Object.keys(files)], {
      cwd: sandbox,
      encoding: 'utf8',
      maxBuffer: 16 * 1024 * 1024,
    });
    for (const file of Object.keys(files)) rmSync(path.join(sandbox, file));
    const lines = Object.fromEntries(Object.keys(files).map((file) => [file, new Set()]));
    for (const { code, filename, labels } of JSON.parse(result.stdout).diagnostics) {
      if (GUARD.test(ruleOf(code))) {
        lines[filename].add(labels[0].span.line);
      }
    }
    return lines;
  };

  it('every forbidden line is reported, in every folder', () => {
    const found = reported(
      Object.fromEntries(Object.entries(probes).map(([file, lines]) => [file, lines.join('\n')])),
    );
    const missed = Object.entries(probes).flatMap(([file, lines]) =>
      lines.filter((_, i) => !found[file].has(i + 1)).map((line) => `${file}: ${line}`),
    );
    expect(missed).toEqual([]);
  });

  // A folder that is renamed leaves its override matching nothing, and the probes above would still pass at the old path.
  it('every glob of a model override matches a source file', () => {
    const expand = (glob) => {
      const braces = /\{([^}]+)\}/.exec(glob);
      return braces
        ? braces[1].split(',').flatMap((part) => expand(glob.replace(braces[0], part)))
        : [glob];
    };
    const globs = config.overrides
      .filter(({ rules }) => rules['kit/closed-imports'] ?? rules['no-restricted-globals'])
      .flatMap(({ files }) => files.flatMap(expand));
    expect(globs.length).toBeGreaterThan(Object.keys(MODELS).length);
    const empty = globs.filter(
      (glob) => !globSync(glob, { cwd: root }).some((file) => !file.includes('.test.')),
    );
    expect(empty).toEqual([]);
  });

  it('what a folder may do passes', () => {
    const files = Object.fromEntries(
      Object.entries(ALLOWED).map(([file, source]) => [`ui-next/shell/${file}`, source]),
    );
    const found = Object.entries(reported(files)).filter(([, lines]) => lines.size > 0);
    expect(found.map(([file, lines]) => [file, [...lines]])).toEqual([]);
  });
});
