import assert from 'node:assert/strict';
import { join } from 'node:path';
import test from 'node:test';
import { pathToFileURL } from 'node:url';

const kit = join(process.cwd(), 'packages/kit');
const { default: stylelint } = await import(
  pathToFileURL(join(kit, 'node_modules/stylelint/lib/index.mjs')).href
);
const { default: shipped } = await import(pathToFileURL(join(kit, 'stylelint.config.mjs')).href);

const RULES = ['ov/scroll-region-no-ring', 'ov/page-layout', 'ov/focus-ring', 'ov/scroll-lane'];

// Lint with the shipped config; `off` names a layout rule to switch off (the control: the same fault then passes).
async function lint(code, file, off) {
  const config = {
    ...shipped,
    rules: { ...shipped.rules },
    overrides: shipped.overrides.map((o) => ({ ...o, rules: { ...o.rules } })),
  };
  for (const scope of [config, ...config.overrides]) {
    if (off !== undefined && off in scope.rules) {
      scope.rules[off] = null;
    }
  }

  const result = await stylelint.lint({
    code,
    codeFilename: join(kit, file),
    config,
    configBasedir: kit,
  });
  return result.results[0].warnings
    .filter((w) => RULES.includes(w.rule))
    .map((w) => `${w.rule}:${w.line}`);
}

const KIT = 'src/components/Probe/Probe.module.css';
const PAGE = '../../ui-next/shell/Probe.module.css';

const cases = [
  // [name, file, css, the warnings expected]
  [
    'a ring on a class that scrolls',
    KIT,
    '.body { overflow: auto; padding: var(--ov-spacing-4); }\n.body:focus-visible { outline-color: var(--ov-focus-ring); }',
    ['ov/scroll-region-no-ring:2'],
  ],
  [
    'a ring on a region role',
    KIT,
    ".x[role='region']:focus-visible { outline-color: var(--ov-focus-ring); }",
    ['ov/scroll-region-no-ring:1'],
  ],
  [
    'a ring on a tabpanel',
    KIT,
    '.x[role=tabpanel]:focus { outline-color: var(--ov-focus-ring); }',
    ['ov/scroll-region-no-ring:1'],
  ],
  [
    'a ring on a region inside :is()',
    KIT,
    '.pre { overflow: auto; padding: var(--ov-spacing-8); }\n.root :is(a, .pre):focus-visible { outline-color: var(--ov-focus-ring); }',
    ['ov/scroll-region-no-ring:2'],
  ],
  [
    'a gutter for a scrollbar of its own on a page',
    PAGE,
    '.body { overflow: auto; scrollbar-gutter: stable; }',
    ['ov/scroll-lane:1'],
  ],
  [
    'a scrollbar that always stands on a page',
    PAGE,
    '.body { overflow-y: scroll; }',
    ['ov/scroll-lane:1'],
  ],
  [
    'an inset less the lane in a part that owns no edge',
    KIT,
    '.body { padding-inline-end: var(--ov-view-inset-end); }',
    ['ov/scroll-lane:1'],
  ],
  [
    'a negative margin on a page',
    PAGE,
    '.rows { margin-inline: calc(-1 * var(--ov-spacing-12)); }',
    ['ov/page-layout:1'],
  ],
  [
    'a size that subtracts an inset on a page',
    PAGE,
    '.a { height: calc(100% - 12px); }',
    ['ov/page-layout:1'],
  ],
  [
    'a literal padding on a page',
    PAGE,
    '/* stylelint-disable-next-line declaration-property-value-allowed-list */\n.a { padding: 3px var(--ov-spacing-8); }',
    ['ov/page-layout:2'],
  ],
  [
    'grid rows set on a data view (the old Problems and Operations rule)',
    PAGE,
    '.view > [data-ov-state] {\n  grid-template-rows: minmax(0, 1fr) auto;\n}',
    ['ov/page-layout:2'],
  ],
  [
    'a lane set on a part in a selector list and an at-rule',
    PAGE,
    ".a, .page [data-ov-part='body']:has(> .x) {\n  @container (width > 1px) { grid-row: 2; }\n}",
    ['ov/page-layout:2'],
  ],
  [
    'the grid shorthand on a part in a nested rule',
    PAGE,
    ".page {\n  & [data-ov-view='table'] { grid: auto / auto; }\n}",
    ['ov/page-layout:2'],
  ],
  [
    'a ring that is not the token',
    KIT,
    '.a:focus-visible { outline: 1px solid var(--ov-accent); }',
    ['ov/focus-ring:1'],
  ],
  [
    'a ring offset off the list',
    KIT,
    '.a:focus-visible { outline-offset: -1px; }',
    ['ov/focus-ring:1'],
  ],
  [
    'a second copy of the ring',
    KIT,
    '.a:focus-visible { outline: var(--ov-focus-ring-width) solid var(--ov-focus-ring); }',
    ['ov/focus-ring:1'],
  ],
];

for (const [name, file, css, expected] of cases) {
  test(`reports ${name}, and only its own rule reports it`, async () => {
    assert.deepEqual(await lint(css, file), expected);
    for (const rule of new Set(expected.map((w) => w.split(':')[0]))) {
      assert.deepEqual(
        await lint(css, file, rule),
        expected.filter((w) => !w.startsWith(`${rule}:`)),
        `with ${rule} off`,
      );
    }
  });
}

test('accepts what the contract allows', async () => {
  const css = `
    .row:focus-visible { outline-offset: calc(-1 * var(--ov-focus-ring-width)); }
    .sort:focus-visible { outline-offset: 0; }
    .island:focus-visible { outline: 0; }
    .cell { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
    .said { position: absolute; overflow: hidden; clip-path: inset(50%); }
    .clamp { overflow: hidden; -webkit-line-clamp: 2; }
    .pane { overflow: auto; padding: var(--ov-spacing-4) var(--ov-spacing-12); }
    .rows { overflow-y: auto; padding-block: var(--ov-spacing-4); }
    .lane { overflow-x: auto; padding-inline: var(--ov-spacing-8); contain: layout; }
    .body { padding: var(--ov-spacing-4); }
    .body[data-ov-fill] { overflow: hidden; }
    .a { overflow: visible; margin-inline: auto; padding: var(--ov-spacing-12); }
    .list { overflow: auto; padding: var(--ov-spacing-4); }
    .list:focus-visible .option[data-ov-active] { outline: var(--ov-focus-ring-width) solid var(--ov-focus-ring); outline-offset: calc(-1 * var(--ov-focus-ring-width)); }
    .frame:has(> .list:focus-visible) { outline: var(--ov-focus-ring-width) solid var(--ov-focus-ring); }
    .face[aria-invalid]:focus-visible { outline-color: var(--ov-error-control); }
    .hidden { position: absolute; margin: -1px; overflow: hidden; clip-path: inset(50%); }
    @media (forced-colors: active) {
      .list:focus-visible { outline: 2px solid Highlight; outline-style: dashed; }
    }`;
  assert.deepEqual(await lint(css, PAGE), []);
});

test('accepts columns on a part, and rows on an element of the page', async () => {
  const css = `
    .rows [data-ov-part='control'] { grid-template-columns: minmax(0, 1fr) auto; }
    .view { grid-template-rows: minmax(0, 1fr); }
    .numbers[data-ov-state='short'] { grid-template-rows: auto; }
    [data-ov-part='body'] > .own { grid-row: 2; }
    .own:has(> [data-ov-part='body']) { grid-template-rows: auto; }
    [data-ov-tone] { grid-row: 1; }`;
  assert.deepEqual(await lint(css, PAGE), []);
});

test('the page rules apply to host stylesheets only', async () => {
  assert.deepEqual(await lint('.a { height: calc(100% - 12px); }', KIT), []);
});

test('a focused textbox that scrolls is a control and keeps its ring', async () => {
  const css =
    ".value { overflow: auto; }\n.value[role='textbox']:focus-visible { outline-color: var(--ov-focus-ring); }";
  assert.deepEqual(await lint(css, KIT), []);
  assert.deepEqual(await lint(css.replace("[role='textbox']", ''), KIT), [
    'ov/scroll-region-no-ring:2',
  ]);
});
