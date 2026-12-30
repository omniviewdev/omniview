import assert from 'node:assert/strict';
import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { TOKEN_NAMES } from '../../kit/src/generated/tokenNames.ts';
import { COLOR_ROLE_GROUPS } from '../../kit/tokens/manifest.ts';
import { THEME_DEFINITIONS } from '../../kit/tokens/themes.ts';
import { iconTags } from '../content/icon-tags.ts';
import { spacingNotes, tokenGroupNotes } from '../content/tokens.ts';
import {
  buildIcons,
  buildScales,
  buildThemes,
  buildTokens,
  groupDescriptions,
  readGlyphs,
  readTextVariants,
  tokenUsers,
  tokenValuesOf,
  type IconsFile,
  type ScalesFile,
  type ThemesFile,
  type TokensFile,
} from './foundations.ts';
import type { TokenUse } from './tokenUsage.ts';

const docs = fileURLToPath(new URL('..', import.meta.url));
const kit = join(docs, '../kit');
const readKit = (path: string) => readFileSync(join(kit, path), 'utf8');

const use = (name: string, kind: TokenUse['kind']): TokenUse => ({
  name: name as TokenUse['name'],
  kind,
  property: 'color',
  selector: '.root',
  path: 'x.css',
});

const tokens = buildTokens({
  revision: 'abc',
  manifest: readKit('tokens/manifest.ts'),
  users: tokenUsers({
    Button: [use('--ov-accent', 'direct'), use('--ov-fg', 'shared')],
    Menu: [use('--ov-accent', 'composed'), use('--ov-fg', 'direct')],
  }),
  fallbackDescriptions: tokenGroupNotes,
});
const all = tokens.groups.flatMap((group) => group.tokens);
const find = (name: string) => all.find((token) => token.name === name)!;
/** What a token that differs by theme or by density is in each, and the one value of one that does not. */
const valuesOf = (name: string) => {
  const token = find(name);
  assert.notEqual(token.by, 'none', `${name} differs by theme or density`);
  return token.by === 'none' ? {} : token.values;
};
const valueOf = (name: string) => {
  const token = find(name);
  assert.equal(token.by, 'none', `${name} is one value`);
  return token.by === 'none' ? token.value : undefined;
};

describe('the values of the tokens', () => {
  // Read off tokens/themes.ts by hand: the build reads the same file, so these three are what the test does not take on trust.
  test('a colour role is the literal that the theme says, in every theme', () => {
    assert.equal(valuesOf('--ov-bg-island').void, '#191A1C');
    assert.equal(valuesOf('--ov-accent').void, '#3871E1');
    assert.equal(valuesOf('--ov-fg').void, '#D1D3D9');
    assert.equal(valuesOf('--ov-hover-row').void, '#FFFFFF10');
  });

  test('documents the resting edge alongside borders and preserves high contrast', () => {
    const edges = valuesOf('--ov-border-rest');
    assert.equal(edges.void, '#40434A');
    assert.equal(
      edges['high-contrast-dark'],
      valuesOf('--ov-border-control')['high-contrast-dark'],
    );
    assert.equal(
      edges['high-contrast-light'],
      valuesOf('--ov-border-control')['high-contrast-light'],
    );
    assert.ok(
      tokens.groups.find(({ id }) => id === 'border')?.tokens.includes(find('--ov-border-rest')),
    );
  });

  const derived: ReadonlySet<string> = new Set(['border-subtle', 'focus-ring']);
  test('every colour role of every theme is in the file, and as the theme writes it', () => {
    for (const [group, roles] of Object.entries(COLOR_ROLE_GROUPS)) {
      // What follows from the grounds is read in the kit's own tests.
      for (const role of roles.filter((name) => !derived.has(name))) {
        const token = find(`--ov-${role}`);
        assert.equal(token.by, 'theme', role);
        for (const { id, colors } of THEME_DEFINITIONS)
          assert.equal(
            token.by === 'theme' && token.values[id],
            colors[role],
            `${group}: ${role} in ${id}`,
          );
      }
    }
  });

  test('a scale is one value, a row token one for each density, and a surface the plane it paints', () => {
    assert.deepEqual(find('--ov-spacing-12'), {
      name: '--ov-spacing-12',
      by: 'none',
      value: '12px',
      usedBy: [],
    });
    assert.equal(valueOf('--ov-radius-floating'), '12px');
    assert.equal(valueOf('--ov-radius-popup'), '12px', 'a name that leaves is its role');
    assert.equal(valueOf('--ov-fs-13'), '13px');
    assert.deepEqual(valuesOf('--ov-row-height'), { comfortable: '24px', compact: '22px' });
    assert.equal(
      valuesOf('--ov-surface-chrome').void,
      THEME_DEFINITIONS.find(({ id }) => id === 'void')!.colors['bg-window'],
    );
    assert.equal(
      valuesOf('--ov-surface-chrome').light,
      THEME_DEFINITIONS.find(({ id }) => id === 'light')!.colors['bg-window'],
    );
  });

  test('every token of the manifest is in exactly one group, and every group says what it is', () => {
    assert.deepEqual(all.map(({ name }) => name).sort(), [...TOKEN_NAMES].sort());
    for (const group of tokens.groups) {
      assert.ok(group.tokens.length > 0, group.id);
      assert.ok(group.description.length > 10, `${group.id} has a description`);
    }
    assert.equal(new Set(tokens.groups.map(({ id }) => id)).size, tokens.groups.length);
  });

  test('a group of the manifest with no description in it or in the notes fails the build', () => {
    assert.throws(
      () =>
        buildTokens({
          revision: 'x',
          manifest: readKit('tokens/manifest.ts'),
          users: new Map(),
          fallbackDescriptions: {},
        }),
      /The token group "icon" has no description/,
    );
  });

  test('the descriptions are the JSDoc above a group of the manifest', () => {
    const found = groupDescriptions(
      'const coreColorRoleGroups = {\n  /** Planes. The window\n   * is lighter. */\n  surface: ["a"],\n  icon: ["b"],\n} as const;',
    );
    assert.deepEqual([...found], [['surface', 'Planes. The window is lighter.']]);
    assert.match(tokens.groups.find(({ id }) => id === 'surface')!.description, /^Planes\./);
  });

  test('a token is read by the parts that use it, those that set it themselves first', () => {
    assert.deepEqual(find('--ov-accent').usedBy, ['Button', 'Menu']);
    assert.deepEqual(find('--ov-fg').usedBy, ['Menu', 'Button']);
    assert.deepEqual(find('--ov-syntax-keyword').usedBy, []);
  });

  test('a text role has its contrast over the surface it is drawn on, in each theme', () => {
    const fg = find('--ov-fg');
    assert.equal(fg.contrast?.against, 'bg-island');
    assert.equal(fg.contrast?.ratios.void, 11.64);
    assert.equal(fg.contrast?.ratios['high-contrast-dark'], 21);
    assert.equal(find('--ov-fg-over-accent').contrast?.against, 'accent');
    assert.equal(find('--ov-accent').contrast, undefined);
  });

  test('an agent gets the same values', () => {
    const values = tokenValuesOf(tokens);
    assert.equal(Object.keys(values).length, TOKEN_NAMES.length);
    assert.deepEqual(values['--ov-spacing-4'], { by: 'none', value: '4px' });
    assert.equal(
      values['--ov-accent']?.by === 'theme' && values['--ov-accent'].values['solarized-light'],
      '#2079BA',
    );
  });
});

describe('the scales', () => {
  const scales = buildScales({
    revision: 'abc',
    textCss: readKit('src/components/Text/Text.module.css'),
    spacingNotes,
  });

  test('the type ramp is what Text sets: a size and a line height of the closed scale, and a weight', () => {
    assert.deepEqual(
      scales.variants.find(({ name }) => name === 'heading'),
      { name: 'heading', size: 18, lineHeight: 24, weight: 600 },
    );
    assert.deepEqual(
      scales.variants.find(({ name }) => name === 'caption'),
      { name: 'caption', size: 12, lineHeight: 16, weight: 400 },
    );
    for (const { size, lineHeight } of scales.variants) {
      assert.ok(scales.fontSizes.includes(size) && scales.lineHeights.includes(lineHeight));
    }
  });

  test("the text sizes, the spacing steps and the radii are the manifest's", () => {
    assert.deepEqual(
      scales.textSizes.map(({ id }) => id),
      ['80', '90', '100', '110', '125'],
    );
    assert.deepEqual(
      scales.spacing.map(({ step }) => step),
      [2, 4, 6, 8, 12, 16, 20, 24],
    );
    assert.deepEqual(
      scales.radii.map(({ role, value }) => [role, value]),
      [
        ['mark', '2px'],
        ['small', '4px'],
        ['control', '6px'],
        ['group', '10px'],
        ['floating', '12px'],
        ['sheet', '12px'],
        ['window', '17px'],
        ['pill', '999px'],
        ['tile', '22%'],
      ],
    );
    assert.deepEqual(
      scales.rows.find(({ token }) => token === '--ov-table-header-height')?.values,
      { comfortable: 25, compact: 23 },
    );
  });

  test('a spacing step with no note, and a variant with no size, fail the build', () => {
    assert.throws(
      () =>
        buildScales({
          revision: 'x',
          textCss: readKit('src/components/Text/Text.module.css'),
          spacingNotes: { ...spacingNotes, 12: '' },
        }),
      /no note for the spacing step 12/,
    );
    assert.throws(
      () => readTextVariants(".root[data-ov-variant='body'] { font-weight: 400; }"),
      /"body"/,
    );
    assert.throws(() => readTextVariants('.root { margin: 0; }'), /no variants/);
  });
});

describe('the icons', () => {
  const glyphs = `
export const GLYPHS = {
  /* Lucide arrow-down (ISC). */
  'arrow-down': { box: 24, layers: [{ d: 'M0', fill: 'ink' }] },
  /* Lucide star (ISC; see NOTICE). The mock uses this outline. */
  star: { box: 24, layers: [{ d: 'M1', stroke: 'ink', width: 2 }] },
  'star-filled': { box: 24, layers: [{ d: 'M1', fill: 'ink', stroke: 'ink' }] },
  /* Lucide text-select, named select-all for what it is used for (ISC). */
  'select-all': { box: 24, layers: [{ d: 'M2', stroke: 'ink' }] },
  /* A filled dot, drawn for the kit: the live mark. */
  dot: { box: 24, layers: [{ d: 'M3', fill: 'ink' }] },
  /* Lucide circle-check (ISC). */
  'status-success': { box: 24, layers: [{ d: 'M4', fill: 'success' }, { d: 'M5', stroke: '#FFFFFF' }] },
};`;

  test('a glyph says where it comes from in the comment above it, and one with no comment is a variant of the one above', () => {
    const read = readGlyphs(glyphs);
    assert.deepEqual(
      read.map(({ name, box, source, origin }) => [name, box, source, origin]),
      [
        ['arrow-down', 24, 'Lucide', 'arrow-down'],
        ['star', 24, 'Lucide', 'star'],
        ['star-filled', 24, 'Lucide', 'star'],
        ['select-all', 24, 'Lucide', 'text-select'],
        ['dot', 24, 'Kit', undefined],
        ['status-success', 24, 'Lucide', 'circle-check'],
      ],
    );
  });

  test('a glyph with paint of its own is fixed, and one that is ink is not', () => {
    const read = readGlyphs(glyphs);
    assert.deepEqual(
      read.filter(({ fixed }) => fixed).map(({ name }) => name),
      ['status-success'],
    );
  });

  test('a glyph of an unknown source, one with no comment first, and a tag for no glyph fail the build', () => {
    assert.throws(
      () =>
        readGlyphs(
          "export const GLYPHS = {\n  /* Somewhere else. */\n  x: { box: 16, layers: [{ d: 'M', fill: 'ink' }] },\n};",
        ),
      /"x" comes from/,
    );
    assert.throws(
      () =>
        readGlyphs(
          "export const GLYPHS = {\n  x: { box: 16, layers: [{ d: 'M', fill: 'ink' }] },\n};",
        ),
      /"x" has no comment/,
    );
    assert.throws(() => buildIcons({ revision: 'x', glyphs, tags: { nope: ['a'] } }), /"nope"/);
  });

  test('the registry of Kit has 185 glyphs from two sources, and every tag names one of them', () => {
    const icons = buildIcons({
      revision: 'abc',
      glyphs: readKit('src/components/Icon/glyphs.ts'),
      tags: iconTags,
    });
    assert.equal(icons.icons.length, 185);
    assert.equal(
      icons.sources.reduce((sum, { count }) => sum + count, 0),
      185,
    );
    assert.deepEqual(
      icons.sources.map(({ id }) => id),
      ['Lucide', 'Kit'],
    );
    const named = (name: string) => icons.icons.find((icon) => icon.name === name);
    assert.deepEqual(named('arrow-down'), {
      name: 'arrow-down',
      box: 24,
      source: 'Lucide',
      origin: 'arrow-down',
    });
    assert.equal(named('chevron-down')?.fixed, true);
    assert.equal(named('dot')?.source, 'Kit');
    assert.deepEqual(named('trash')?.tags, iconTags.trash);
  });
});

describe('the themes', () => {
  const themes = buildThemes('abc');

  test("every theme is there with its audit, and Kit's own themes pass it", () => {
    assert.deepEqual(
      themes.themes.map(({ id }) => id),
      THEME_DEFINITIONS.map(({ id }) => id),
    );
    for (const { id, contrast, stats } of themes.themes) {
      assert.equal(contrast, id.startsWith('high-contrast-') ? 'high' : 'normal');
      assert.ok(stats.checks > 100, id);
      assert.equal(stats.passing, stats.checks, `${id} passes every check it has`);
    }
    assert.ok(
      themes.themes.find(({ id }) => id === 'high-contrast-dark')!.stats.checks >
        themes.themes.find(({ id }) => id === 'void')!.stats.checks,
    );
    assert.equal(themes.themes.find(({ id }) => id === 'void')!.stats.text, 11.64);
  });
});

// The page reads the files that `node scripts/generate.ts` writes: what is on disk is what the site loads.
describe('the files the pages load', () => {
  const read = <T>(file: string): T => {
    const path = join(docs, 'public', file);
    if (!existsSync(path))
      throw new Error(`Run \`node scripts/generate.ts\` first: ${file} is not there.`);
    return JSON.parse(readFileSync(path, 'utf8')) as T;
  };

  test('foundations/tokens.json is what the builder makes of Kit at the revision', () => {
    const written = read<TokensFile>('foundations/tokens.json');
    assert.deepEqual(
      written.groups.flatMap(({ tokens }) => tokens.map(({ name }) => name)).sort(),
      [...TOKEN_NAMES].sort(),
    );
    for (const group of written.groups) {
      const expected = tokens.groups.find(({ id }) => id === group.id)!;
      assert.deepEqual(
        group.tokens.map(({ name }) => name),
        expected.tokens.map(({ name }) => name),
      );
    }
    // The accent of the default theme, as themes.ts writes it.
    const accent = written.groups
      .flatMap((group) => group.tokens)
      .find(({ name }) => name === '--ov-accent');
    assert.equal(accent?.by === 'theme' && accent.values.void, '#3871E1');
  });

  test('the token index for agents has the values beside the names', () => {
    const { revision } = read<{ revision: string }>('foundations/tokens.json');
    const index = read<{
      tokens: string[];
      themes: { id: string }[];
      values: Record<string, { by: string; value?: string; values?: Record<string, string> }>;
    }>(`revisions/${revision}/tokens.json`);
    const expected = [...TOKEN_NAMES].sort();
    assert.deepEqual([...index.tokens].sort(), expected);
    assert.deepEqual(Object.keys(index.values).sort(), expected);
    assert.equal(index.themes.length, THEME_DEFINITIONS.length);
    assert.equal(index.values['--ov-bg-island']?.values?.void, '#191A1C');
    assert.equal(index.values['--ov-spacing-8']?.value, '8px');
  });

  test('the other pages have their files', () => {
    assert.equal(read<IconsFile>('foundations/icons.json').icons.length, 185);
    assert.equal(read<ThemesFile>('foundations/themes.json').themes.length, 9);
    assert.equal(read<ScalesFile>('foundations/scales.json').spacing.length, 8);
  });
});
