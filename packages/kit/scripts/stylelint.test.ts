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
        background-color: var(--ov-surface-content);
        font: inherit;
        font-size: var(--ov-fs-13);
        line-height: var(--ov-lh-16);
        font-weight: 600;
        font-family: var(--ov-font-code);
        gap: var(--ov-spacing-8);
        padding: var(--ov-spacing-4) var(--ov-spacing-12);
        margin: 0 auto;
        border-radius: var(--ov-radius-island);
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
        'src/components/Tree/Tree.module.css',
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

  it('lets the generated stylesheet define tokens and derive RGB surface paints, not mix arbitrary colours', async () => {
    expect(await lint('.a { --ov-fg: #D1D3D9; }', 'src/generated/tokens.css')).toEqual([]);
    expect(
      await lint('.a { --ov-surface-content: rgb(25 26 28 / 94%); }', 'src/generated/tokens.css'),
    ).toEqual([]);
    const generated = 'src/generated/tokens.css';
    const shadow = 'color-mix(in srgb, var(--ov-shadow-color) 40%, transparent)';
    expect(await lint(`.a { --ov-shadow-tooltip: 0 2px 8px ${shadow}; }`, generated)).toEqual([]);
    expect(await lint(`.a { --ov-surface-content: ${shadow}; }`, generated)).toContain(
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

describe('the stylelint config keeps a plane that has a material surface off backgrounds', () => {
  const text = async (code: string, file = 'src/components/Probe/Probe.module.css') => {
    const result = await stylelint.lint({ code, codeFilename: path.join(root, file), configFile });
    return (result.results[0]?.warnings ?? [])
      .filter(otherRules)
      .map((warning) => `${warning.rule}: ${warning.text}`);
  };

  const named =
    "declaration-property-value-disallowed-list: var(--ov-bg-island) in background-color ignores the window's material and opacity: paint var(--ov-surface-<role>) on a surface, or var(--ov-surface-<role>-cover) on a sticky part that content passes under.";

  for (const [name, css] of [
    [
      'a sticky header on the island colour',
      '.a { position: sticky; background-color: var(--ov-bg-island); }',
    ],
    ['the island colour in the background shorthand', '.a { background: var(--ov-bg-island); }'],
    [
      'the island colour as a background layer',
      '.a { background-image: linear-gradient(var(--ov-bg-island), var(--ov-bg-island)); }',
    ],
  ] as const) {
    it(`rejects ${name}, and names the cover`, async () => {
      const found = await text(css);
      expect(found).toHaveLength(1);
      // The message quotes the whole value, so a gradient layer is named as written.
      expect(found[0]).toMatch(
        /^declaration-property-value-disallowed-list: .*var\(--ov-bg-island\).* in background(?:-color|-image)? ignores the window's material/,
      );
      expect(found[0]).toContain('var(--ov-surface-<role>-cover)');
    });
  }

  it('rejects each plane a surface is made of, in the host stylesheets too, with the exact message', async () => {
    const host = await text(
      '.a { background-color: var(--ov-bg-island); }',
      '../../ui-next/shell/Fake.module.css',
    );
    expect(host).toHaveLength(1);
    expect(host[0]).toContain(named);
    for (const plane of ['bg-window', 'bg-dialog', 'bg-popup']) {
      expect(await lint(`.a { background-color: var(--ov-${plane}); }`), plane).toEqual([
        'declaration-property-value-disallowed-list',
      ]);
    }
  });

  it('accepts a surface, its cover, a plane with no surface and a plane outside a background', async () => {
    expect(
      await lint(
        '.a { background-color: var(--ov-surface-content); } .b { background-color: var(--ov-surface-content-cover); }',
      ),
    ).toEqual([]);
    expect(
      await lint(
        '.a { background-color: var(--ov-bg-inline); } .b { background-color: var(--ov-bg-editor); }',
      ),
    ).toEqual([]);
    expect(await lint('.a { border-color: var(--ov-bg-island); }')).toEqual([]);
  });

  it('lets an example stage paint a plane, as the root surface of its example, and keeps the old message for every other refused value', async () => {
    expect(
      await lint(
        '.a { background-color: var(--ov-bg-island); }',
        'src/components/Probe/Probe.examples.module.css',
      ),
    ).toEqual([]);
    expect(
      await lint(
        '.a { background-color: var(--ov-bg-island); }',
        'src/components/Tree/Tree.module.css',
      ),
    ).toEqual(['declaration-property-value-disallowed-list']);
    // Other rules refuse this value too; only this rule's own warning is read.
    const other = (await text('.a { inline-size: calc(var(--_depth) * 16px); }')).filter(
      (warning) => warning.startsWith('declaration-property-value-disallowed-list:'),
    );
    expect(other).toEqual([
      expect.stringContaining(
        'Unexpected value "calc(var(--_depth) * 16px)" for property "inline-size"',
      ),
    ]);
  });

  it("lets the generated stylesheet mix a cover from its surface's RGB, and nothing else", async () => {
    const generated = 'src/generated/tokens.css';
    expect(
      await lint(
        '.a { --ov-surface-content-cover: color-mix(in srgb, rgb(25 26 28) max(var(--_material-floor, 100%), var(--_content-opacity, 100%)), var(--ov-surface-chrome-cover)); }',
        generated,
      ),
    ).toEqual([]);
    expect(
      await lint(
        '.a { --ov-surface-content-cover: color-mix(in srgb, var(--ov-fg) 50%, transparent); }',
        generated,
      ),
    ).toContain('declaration-property-value-disallowed-list');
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
