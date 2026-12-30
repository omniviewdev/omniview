import path from 'node:path';
import stylelint from 'stylelint';
import { describe, expect, it } from 'vitest';

const root = path.join(import.meta.dirname, '..');
const configFile = path.join(root, 'stylelint.config.mjs');
// The other cases write bare rules; the layer rule has its own cases.
const otherRules = ({ rule }: { rule: string }) => rule !== 'ov/components-layer';

async function lint(
  code: string,
  file = 'src/components/Probe/Probe.module.css',
): Promise<string[]> {
  const result = await stylelint.lint({ code, codeFilename: path.join(root, file), configFile });
  return (result.results[0]?.warnings ?? []).filter(otherRules).map((warning) => warning.rule);
}

describe('the stylelint config accepts a stylesheet that uses the closed scales and the tokens', () => {
  it('passes', async () => {
    const css = `@layer ov.components {
      .a {
        --_swatch: 1;
        color: var(--ov-fg);
        background-color: var(--ov-fill);
        font: inherit;
        font-size: var(--ov-fs-13);
        line-height: var(--ov-lh-16);
        font-weight: 600;
        font-family: var(--ov-font-ui);
        gap: var(--ov-spacing-8);
        padding: var(--ov-spacing-4) var(--ov-spacing-12);
        margin: 0 auto;
        border-radius: var(--ov-radius-sheet);
        width: var(--ov-field-width-normal);
      }
      .b { border-radius: 50%; fill: var(--_swatch); }
    }`;
    expect(await lint(css)).toEqual([]);
  });
});

describe('the stylelint config rejects', () => {
  const cases: Array<[string, string, string]> = [
    [
      'the font shorthand',
      '.a { font: 14px/1.5 Arial; }',
      'declaration-property-value-allowed-list',
    ],
    [
      'a font size off the type scale',
      '.a { font-size: 14px; }',
      'declaration-property-value-allowed-list',
    ],
    [
      'a font size that is a literal of the scale',
      '.a { font-size: 13px; }',
      'declaration-property-value-allowed-list',
    ],
    ['a font weight of 500', '.a { font-weight: 500; }', 'declaration-property-value-allowed-list'],
    [
      'a unitless line height',
      '.a { line-height: 1.5; }',
      'declaration-property-value-allowed-list',
    ],
    ['letter spacing', '.a { letter-spacing: 0.08em; }', 'declaration-property-value-allowed-list'],
    ['spacing off the scale', '.a { padding: 5px; }', 'declaration-property-value-allowed-list'],
    ['a margin of 7px', '.a { margin: 0 7px; }', 'declaration-property-value-allowed-list'],
    [
      'a gap that is a literal of the scale',
      '.a { gap: 8px; }',
      'declaration-property-value-allowed-list',
    ],
    [
      'a radius off the scale',
      '.a { border-radius: 999px; }',
      'declaration-property-value-allowed-list',
    ],
    ['a hex colour', '.a { color: #fff; }', 'color-no-hex'],
    ['a named colour', '.a { color: red; }', 'color-named'],
    ['a colour function', '.a { background-color: rgb(0 0 0); }', 'function-disallowed-list'],
    [
      'a colour mix',
      '.a { background-color: color-mix(in srgb, var(--ov-fg), red); }',
      'function-disallowed-list',
    ],
    [
      'a token that is not defined',
      '.a { color: var(--ov-fg-mutd); }',
      'no-unknown-custom-properties',
    ],
    [
      'a fallback on a token',
      '.a { color: var(--ov-fg, red); }',
      'declaration-property-value-disallowed-list',
    ],
    [
      'a token declared outside the generated sheet',
      '.a { --ov-fg: red; }',
      'property-disallowed-list',
    ],
    ['a custom property that is not private', '.a { --swatch: 1; }', 'property-disallowed-list'],
    ['a rule for body', 'body { margin: 0; }', 'selector-disallowed-list'],
    ['a rule for html', 'html { margin: 0; }', 'selector-disallowed-list'],
    ['a rule for every element', '* { margin: 0; }', 'selector-disallowed-list'],
    // WebKit restyles the whole page at every move of the focus for one (docs: the comment in SearchField.module.css).
    [
      'a negated :focus-within that reaches a descendant',
      '.a:not(:focus-within) .b { color: var(--ov-fg); }',
      'selector-disallowed-list',
    ],
    [
      'one in a list of states, past a :has',
      '.a:not([data-x], :focus-within):has(> .c) .b { color: var(--ov-fg); }',
      'selector-disallowed-list',
    ],
    [
      'one that reaches a child',
      '.a:not(:focus-within) > .b { color: var(--ov-fg); }',
      'selector-disallowed-list',
    ],
    ['!important', '.a { color: var(--ov-fg) !important; }', 'declaration-no-important'],
    ['an @import', '@import url(other.css);', 'at-rule-disallowed-list'],
    ['a backdrop filter', '.a { backdrop-filter: blur(4px); }', 'property-disallowed-list'],
    [
      'a field width of the scale written as a literal',
      '.a { width: 280px; }',
      'declaration-property-value-disallowed-list',
    ],
    [
      'the other two steps of the field scale',
      '.a { width: 112px; }',
      'declaration-property-value-disallowed-list',
    ],
    [
      'depth math with a literal step',
      '.a { inline-size: calc(var(--_depth, 0) * 16px); }',
      'declaration-property-value-disallowed-list',
    ],
    [
      'depth math with a literal inset and step',
      '.a { padding-inline-start: calc(7px + var(--_level) * 26px); }',
      'declaration-property-value-disallowed-list',
    ],
    [
      'depth math with the literal first',
      '.a { margin-inline-start: calc(20px * var(--_depth)); }',
      'declaration-property-value-disallowed-list',
    ],
  ];
  for (const [name, css, rule] of cases) {
    it(name, async () => {
      expect(await lint(css)).toContain(rule);
    });
  }
});

describe('the stylelint config makes its exceptions, each in one file only', () => {
  it('leaves a width of its own to a place that is not a field, and to an example stage', async () => {
    expect(
      await lint('.a { width: 280px; }', 'src/components/Probe/Probe.examples.module.css'),
    ).toEqual([]);
    expect(await lint('.a { width: 240px; }', 'src/components/Probe/Probe.module.css')).toEqual([]);
    expect(
      await lint(
        '.a { max-width: 280px; min-width: 280px; }',
        'src/components/Probe/Probe.module.css',
      ),
    ).toEqual([]);
    // The host is held to the same scale: a view that names a field width names the token.
    expect(
      await lint('.a { width: 280px; }', '../../ui-next/shell/settings/view/Fake.module.css'),
    ).toContain('declaration-property-value-disallowed-list');
  });

  it('enforces the indent token for depth math, and leaves unit casts and the tree internals alone', async () => {
    expect(
      await lint(
        '.a { --_depth: 0; inline-size: calc(var(--ov-row-inset) + var(--_depth) * var(--ov-indent-step)); }',
      ),
    ).toEqual([]);
    expect(await lint('.a { height: calc(var(--_total, 0) * 1px); }')).toEqual([]);
    expect(
      await lint(
        '.a { inline-size: calc(var(--_depth, 0) * 16px); }',
        'src/components/PathTree/PathTree.module.css',
      ),
    ).toContain('declaration-property-value-disallowed-list');
    expect(
      await lint(
        '.a { inline-size: calc(var(--_depth, 0) * 16px); }',
        'src/components/PipelineTree/PipelineTree.module.css',
      ),
    ).toContain('declaration-property-value-disallowed-list');
    expect(
      await lint(
        '.a { inline-size: calc(var(--_depth, 0) * 16px); }',
        'src/components/Tree/Probe.module.css',
      ),
    ).toEqual([]);
    expect(
      await lint(
        '.a { inline-size: calc(var(--_depth, 0) * 16px); }',
        'src/components/Probe/Probe.examples.module.css',
      ),
    ).toContain('declaration-property-value-disallowed-list');
  });

  it('lets a row be spaced by the indentation scale and refuses a literal for the same spacing', async () => {
    expect(
      await lint(
        '.a { --_depth: 0; gap: var(--ov-indent-gap); padding-inline-end: var(--ov-row-inset); padding-inline-start: calc(var(--ov-row-inset) + var(--_depth) * var(--ov-indent-step)); }',
      ),
    ).toEqual([]);
    expect(await lint('.a { gap: 4px; }')).toContain('declaration-property-value-allowed-list');
    expect(await lint('.a { padding-inline-start: calc(var(--ov-row-inset) + 3px); }')).toContain(
      'declaration-property-value-allowed-list',
    );
  });

  it("lets the font stylesheet name its families, and only the kit's two, only there", async () => {
    const face =
      "@font-face { font-family: 'Int UI Inter'; src: url('../../fonts/Inter-Regular.latin.woff2') format('woff2'); font-style: normal; font-weight: 400; font-display: swap; unicode-range: U+0020-007E; }";
    expect(await lint(face, 'src/styles/fonts.css')).toEqual([]);
    expect(
      await lint(
        "@font-face { font-family: 'Comic Sans'; src: url(x.woff2); font-weight: 400; }",
        'src/styles/fonts.css',
      ),
    ).toContain('declaration-property-value-allowed-list');
    expect(
      await lint(
        "@font-face { font-family: 'Int UI Inter'; src: url(x.woff2); font-weight: 500; }",
        'src/styles/fonts.css',
      ),
    ).toContain('declaration-property-value-allowed-list');
    expect(await lint(face, 'src/components/Probe/Probe.module.css')).toContain(
      'declaration-property-value-allowed-list',
    );
  });

  it('lets the stylesheets that draw code name the code face, and no other', async () => {
    const css = '.a { font-family: var(--ov-font-code); }';
    expect(await lint(css, 'src/components/Markdown/Markdown.module.css')).toEqual([]);
    expect(await lint(css)).toEqual(['declaration-property-value-allowed-list']);
    // The other scales hold there as everywhere.
    expect(
      await lint('.a { font-weight: 500; }', 'src/components/Markdown/Markdown.module.css'),
    ).toEqual(['declaration-property-value-allowed-list']);
  });

  it('lets the generated stylesheet define tokens, not mix arbitrary colours', async () => {
    const generated = 'src/generated/tokens.css';
    expect(await lint('.a { --ov-fg: #D1D3D9; }', generated)).toEqual([]);
    const shadow = 'color-mix(in srgb, var(--ov-shadow-color) 40%, transparent)';
    expect(await lint(`.a { --ov-shadow-tooltip: 0 2px 8px ${shadow}; }`, generated)).toEqual([]);
    expect(await lint(`.a { --ov-fill: ${shadow}; }`, generated)).toContain(
      'declaration-property-value-disallowed-list',
    );
    expect(
      await lint(
        '.a { --ov-shadow-popup: color-mix(in srgb, transparent, currentcolor); }',
        generated,
      ),
    ).toContain('declaration-property-value-disallowed-list');
  });

  it('lets a negated :focus-within be asked of the element that the rule is for, and reach its sibling', async () => {
    expect(await lint('.a:not([data-x], :focus-within):has(> .c) { --_room: 4px; }')).toEqual([]);
    expect(await lint('.a:not(:focus-within) + .b { color: var(--ov-fg); }')).toEqual([]);
    expect(await lint('.a:focus-within .b { color: var(--ov-fg); }')).toEqual([]);
  });

  it("lets the host's document reset write a rule for body, and only that file", async () => {
    expect(await lint('body { margin: 0; }', '../../ui-next/global.css')).toEqual([]);
    expect(await lint('body { margin: 0; }', '../../ui-next/App.module.css')).toContain(
      'selector-disallowed-list',
    );
  });
});

describe('the stylelint config keeps text selection in one stylesheet', () => {
  const hint = 'put data-ov-selectable on it (Text: selectable)';
  const warnings = async (code: string, file = 'src/components/Probe/Probe.module.css') => {
    const result = await stylelint.lint({ code, codeFilename: path.join(root, file), configFile });
    return (result.results[0]?.warnings ?? [])
      .filter(otherRules)
      .map(({ rule, text }) => ({ rule, text }));
  };

  for (const [name, css] of [
    ['user-select: none in a component stylesheet', '.a { user-select: none; }'],
    [
      'user-select: text in a component stylesheet: the opt-in is the attribute',
      '.a { user-select: text; }',
    ],
    ['-webkit-user-select in a component stylesheet', '.a { -webkit-user-select: none; }'],
  ] as const) {
    it(`rejects ${name}, and tells the author the attribute`, async () => {
      const found = await warnings(css);
      expect(found.map(({ rule }) => rule)).toEqual(['property-disallowed-list']);
      expect(found[0]?.text).toContain(hint);
    });
  }

  it('rejects it in the host stylesheets too', async () => {
    expect(await lint('.a { user-select: none; }', '../../ui-next/App.module.css')).toContain(
      'property-disallowed-list',
    );
  });

  it('accepts it in styles/base.css, and only there, with the other refusals still in force', async () => {
    expect(
      await lint('.a { -webkit-user-select: none; user-select: none; }', 'src/styles/base.css'),
    ).toEqual([]);
    expect(
      await lint('.a { -webkit-user-select: none; user-select: none; }', 'src/styles/fonts.css'),
    ).toContain('property-disallowed-list');
    expect(await warnings('.a { backdrop-filter: blur(4px); }', 'src/styles/base.css')).toEqual([
      expect.objectContaining({ rule: 'property-disallowed-list' }),
    ]);
  });

  it('keeps the message of each other refusal', async () => {
    expect((await warnings('.a { --swatch: 1; }'))[0]?.text).toContain('--_name');
    expect((await warnings('.a { backdrop-filter: blur(4px); }'))[0]?.text).not.toContain(hint);
  });
});

describe('the stylelint config keeps the places of a window to the theme', () => {
  const text = async (code: string, file = 'src/components/Probe/Probe.module.css') => {
    const result = await stylelint.lint({ code, codeFilename: path.join(root, file), configFile });
    return (result.results[0]?.warnings ?? []).filter(otherRules).map((warning) => warning.text);
  };
  const host = '../../ui-next/shell/Fake.module.css';

  it.each([
    ['.a { background-color: var(--ov-bg-island); }', 'read --ov-fill.'],
    ['.a { background-color: var(--ov-surface-content-cover); }', 'read --ov-fill.'],
    ['.a { color: var(--ov-border-rest); }', 'read --ov-edge.'],
    [
      '.a { background-image: linear-gradient(var(--ov-hover-row), var(--ov-hover-row)); }',
      'read --ov-hover.',
    ],
  ])('refuses a leaving name and says what stands in its place: %s', async (code, says) => {
    for (const file of [undefined, host]) {
      const found = await text(code, file);
      expect(found).toHaveLength(1);
      expect(found[0]).toContain(says);
    }
  });

  it.each([
    ':global([data-ov-glass]) .a { background-color: transparent; }',
    ':global([data-window-inactive]) .a { color: var(--ov-fg-muted); }',
    "[data-ov-area='sidebar'] .a { color: var(--ov-fg-muted); }",
  ])('refuses a question about the window: %s', async (code) => {
    for (const file of [undefined, host]) {
      expect(await lint(code, file), file).toContain('selector-disallowed-list');
    }
  });

  it('accepts the ground and what stands on it', async () => {
    expect(
      await lint(
        '.a { background-color: var(--ov-fill); } .b { background-color: var(--ov-fill-quiet); border: 1px solid var(--ov-edge); }',
      ),
    ).toEqual([]);
  });

  it('keeps the plain message for every other refused value', async () => {
    const other = await text('.a { inline-size: calc(var(--_depth) * 16px); }');
    expect(other).toContain(
      'Unexpected value "calc(var(--_depth) * 16px)" for property "inline-size" (declaration-property-value-disallowed-list)',
    );
  });
});

describe('the stylelint config keeps a part inside the components layer', () => {
  const layered = async (code: string, file = 'src/components/Probe/Probe.module.css') => {
    const result = await stylelint.lint({ code, codeFilename: path.join(root, file), configFile });
    return (result.results[0]?.warnings ?? []).map(({ rule }) => rule);
  };

  it('rejects a rule, a media block or another layer outside it', async () => {
    for (const code of [
      '.a { color: var(--ov-fg); }',
      '@layer ov.components { .a { color: var(--ov-fg); } } .b { color: var(--ov-fg); }',
      '@media (forced-colors: active) { .a { color: var(--ov-fg); } }',
      '@layer ov.base { .a { color: var(--ov-fg); } }',
    ]) {
      expect(await layered(code), code).toEqual(['ov/components-layer']);
    }
  });

  it('holds a plain stylesheet of a part to it too', async () => {
    expect(
      await layered('.a { color: var(--ov-fg); }', 'src/components/Probe/selection.css'),
    ).toEqual(['ov/components-layer']);
  });

  it('accepts comments, keyframes and everything inside the layer, and leaves examples alone', async () => {
    expect(
      await layered(
        '/* a part */ @layer ov.components { @media (forced-colors: active) { .a { color: var(--ov-fg); } } } @keyframes spin { to { rotate: 1turn; } }',
      ),
    ).toEqual([]);
    expect(
      await layered(
        '@layer ov.plugin { .a { color: var(--ov-fg); } }',
        'src/components/Probe/Probe.examples.module.css',
      ),
    ).toEqual([]);
  });
});

describe('the rules of the look', () => {
  const rejected: ReadonlyArray<readonly [name: string, code: string, rule: string]> = [
    [
      'a card with an outline',
      '.a { border: 1px solid var(--ov-border-subtle); }',
      'ov/closed-line',
    ],
    [
      'an outline by shadow',
      '.a { box-shadow: inset 0 0 0 1px var(--ov-border-control); }',
      'ov/closed-line',
    ],
    [
      'the rim of a popup on what does not float',
      '.a { border: 1px solid var(--ov-border-popup); }',
      'ov/closed-line',
    ],
    [
      'a private colour that is no edge',
      '.a { --_b: var(--ov-link); border: 1px solid var(--_b); }',
      'ov/closed-line',
    ],
    ['hover at rest', '.a { background-color: var(--ov-hover); }', 'ov/state-fill'],
    [
      'an accent for what is chosen',
      '.a[aria-selected] { background-color: var(--ov-accent); }',
      'ov/accent-place',
    ],
    ['a height by hand', '.a { min-height: 34px; }', 'ov/height-scale'],
    [
      'the corner of a button on a small box',
      '.a { height: 16px; border-radius: var(--ov-radius-control); }',
      'ov/small-corner',
    ],
    [
      'text that is small and muted',
      '.a { color: var(--ov-fg-muted); font-size: var(--ov-fs-12); }',
      'ov/small-muted',
    ],
    ['a corner set alone', '.a { border-start-start-radius: 0; }', 'ov/single-corner'],
    [
      'a second focus ring',
      '.a:focus-visible { outline: var(--ov-focus-ring-width) solid var(--ov-focus-ring); }',
      'ov/focus-ring',
    ],
    [
      'a ring at an offset of its own',
      '.a:focus-visible { outline-offset: 2px; }',
      'ov/focus-ring',
    ],
  ];
  it.each(rejected)('refuse %s', async (_name, code, rule) => {
    expect(await lint(code)).toEqual([rule]);
  });

  it.each([
    ['the edge that high contrast draws', '.a { border: 1px solid var(--ov-edge); }'],
    ['an edge that a state colours', '.a { --_b: var(--ov-edge); border: 1px solid var(--_b); }'],
    ['a line on one side', '.a { border-block-end: 1px solid var(--ov-border-subtle); }'],
    [
      'the rim of what floats',
      '.a { border: 1px solid var(--ov-border-popup); box-shadow: var(--ov-shadow-popup); }',
    ],
    ['a hover', '.a:hover { background-image: linear-gradient(var(--ov-hover) 0 0); }'],
    ['a step of the scale', '.a { block-size: var(--ov-height-32); }'],
    ['a square picture', '.a { width: 24px; height: 24px; }'],
    [
      'the ring of an element that stands for another',
      '.a:has(> input:focus-visible) { outline: var(--ov-focus-ring-width) solid var(--ov-focus-ring); }',
    ],
    [
      'a ring drawn inside',
      '.a:focus-visible { outline-offset: calc(-1 * var(--ov-focus-ring-width)); }',
    ],
  ])('accept %s', async (_name, code) => {
    expect(await lint(code)).toEqual([]);
  });

  it('refuse a private name that the theme has for its own', async () => {
    const file = 'src/components/Badge/Badge.module.css';
    expect(await lint('.a { --_rail: 0px; }', file)).toEqual(['ov/theme-names']);
    expect(await lint('.a { --_rail-track: 0px; }', file)).toEqual([]);
  });

  it('hold a file to its listed number, and ask for a lower one when it does better', async () => {
    const file = 'src/components/AxisHead/AxisHead.module.css';
    const line = '.a { border-block-end: 2px solid var(--ov-accent); }';
    expect(await lint(line, file)).toEqual([]);
    expect(await lint(`${line} ${line.replace('.a', '.b')}`, file)).toContain('ov/accent-place');
    expect(await lint('.a { color: var(--ov-fg); }', file)).toEqual(['ov/accent-place']);
  });
});
