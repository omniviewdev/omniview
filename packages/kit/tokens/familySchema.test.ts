// @vitest-environment node
import { readFileSync } from 'node:fs';
import { Ajv2020 } from 'ajv/dist/2020.js';
import { describe, expect, expectTypeOf, it } from 'vitest';
import type { ThemeFamilyInput, ThemeFamilyVariantInput } from './family.ts';
import { COLOR_ROLES, CONTRACT_2_ROLES } from './manifest.ts';
import { THEME_DEFINITIONS } from './themes.ts';

const schema = JSON.parse(readFileSync(new URL('../schema/theme/v1.json', import.meta.url), 'utf8'));
const validate = new Ajv2020().compile(schema);

const literalFamily = {
  schema: 'omniview.theme/v1',
  contract: 3,
  id: 'arctic',
  name: 'Arctic',
  variants: [{
    id: 'night',
    name: 'Night',
    scheme: 'dark',
    extends: 'builtin:void',
    colors: { accent: '#81A1C1', 'hover-row': '#81a1c120' },
  }],
} as const satisfies ThemeFamilyInput;

const minimalExample = {
  schema: 'omniview.theme/v1',
  contract: 3,
  id: 'frost',
  name: 'Frost',
  palette: { night: '#1A2030', island: '#263246', snow: '#E9F7FF', frost: '#A2D3FF' },
  variants: [{
    id: 'dark',
    name: 'Frost Dark',
    scheme: 'dark',
    extends: 'builtin:void',
    colors: {
      'bg-window': '{palette.night}',
      'bg-island': '{palette.island}',
      'bg-editor': '{palette.night}',
      fg: '{palette.snow}',
      'fg-editor': '{palette.snow}',
      'fg-muted': '#A3B5CD',
      accent: '{palette.frost}',
      link: '{palette.frost}',
      'border-control': '#7B98B8',
      'hover-row': '#A2D3FF20',
    },
  }],
} as const satisfies ThemeFamilyInput;

const completeExample = {
  schema: 'omniview.theme/v1',
  contract: 3,
  id: 'polar',
  name: 'Polar',
  description: 'A complete palette in both schemes and at both contrast levels.',
  author: { name: 'Example Author', url: 'https://example.com/author' },
  variants: ['void', 'light', 'high-contrast-dark', 'high-contrast-light'].map((base) => {
    const theme = THEME_DEFINITIONS.find(({ id }) => id === base);
    if (!theme) {
      throw new Error(`Missing example palette ${base}`);
    }

    const highContrast = base.startsWith('high-contrast-');
    return {
      id: highContrast ? base : theme.scheme,
      name: `Polar ${theme.name}`,
      scheme: theme.scheme,
      colors: theme.colors,
      contrast: highContrast ? 'high' : 'normal',
      material: highContrast ? 'opaque-only' : 'any',
      presets: { shape: highContrast ? 'sharp' : 'round' },
      syntaxStyle: { 'syntax-comment': 'bold italic', 'syntax-variable': 'italic underline' },
    };
  }),
};

const longKey = `a${'b'.repeat(63)}`;
const paletteAtLimit = Object.fromEntries(
  Array.from({ length: 256 }, (_, i) => [i === 255 ? longKey : `blue-${i}`, '#81A1C1']),
);
const inheritedFamily = {
  $schema: 'https://omniview.dev/schema/theme/v1.json',
  schema: 'omniview.theme/v1',
  contract: 3,
  id: 'arctic-1',
  name: '🌌'.repeat(80),
  palette: { ...paletteAtLimit, 'blue-0': '#81A1C1aa' },
  variants: [
    { id: longKey, name: 'Dawn', scheme: 'light', extends: 'variant:base', colors: { link: `{palette.${longKey}}` } },
    { id: 'base', name: 'Base', scheme: 'light', extends: 'builtin:high-contrast-light', colors: {} },
  ],
} as const satisfies ThemeFamilyInput;

const [literalVariant] = literalFamily.variants;
const contract2Family = {
  ...literalFamily,
  contract: 2,
  variants: [{
    ...literalVariant,
    colors: { 'chart-purple': '#B48EAD', 'chart-teal': '#88C0D0' },
  }],
} as const satisfies ThemeFamilyInput;

const pluginFamily = {
  ...literalFamily,
  palette: { ice: '#81A1C1' },
  variants: [{
    ...literalVariant,
    pluginColors: {
      'example-plugin': { retrying: '{palette.ice}' },
      [longKey]: { [longKey]: '#81a1c120' },
    },
  }],
} as const satisfies ThemeFamilyInput;

const expandedColors = {
  'focus-ring': '#81A1C1',
  'terminal-bg': '#2E3440',
  'ansi-blue': '#81A1C1',
  'status-healthy-tint': '#A3BE8C40',
  'data-purple': '#B48EAD',
  'data-cyan': '#88C0D0',
  'chart-grid': '#4C566A',
  'graph-edge': '#D8DEE9',
  'diff-added-bg': '#A3BE8C40',
  'shadow-color': '#66339980',
} as const;

const expandedFamily = {
  ...literalFamily,
  variants: [
    { ...literalVariant, colors: expandedColors },
    {
      ...literalVariant,
      id: 'dusk',
      extends: 'variant:night',
      colors: { 'chart-purple': '#B48EAD', 'chart-teal': '#88C0D0' },
    },
    {
      ...literalVariant,
      id: 'twilight',
      extends: 'variant:dusk',
      colors: { 'chart-purple': '#B48EAD', 'data-cyan': '#88C0D0' },
    },
  ],
} as const satisfies ThemeFamilyInput;

const metadataFamily = {
  ...literalFamily,
  description: '🌌'.repeat(500),
  author: { name: '雪'.repeat(120), url: 'https://example.com/author?theme=arctic' },
  variants: [{
    ...literalVariant,
    contrast: 'high',
    syntaxStyle: { 'syntax-comment': 'bold italic underline' },
    presets: { shape: 'round' },
    material: 'opaque-only',
  }],
} as const satisfies ThemeFamilyInput;

const completeRoot = {
  id: 'night',
  name: 'Night',
  scheme: 'dark',
  colors: Object.fromEntries(COLOR_ROLES.map((role) => [role, '#81A1C1' as const])),
} as const satisfies ThemeFamilyVariantInput<3>;
const legacyRoot = {
  ...completeRoot,
  colors: Object.fromEntries(CONTRACT_2_ROLES.map((role) => [role, '#81A1C1' as const])),
} satisfies ThemeFamilyVariantInput<2>;

const mixedPurple = { 'chart-purple': '#B48EAD', 'data-purple': '#B48EAD' } as const;
const mixedCyan = { 'chart-teal': '#88C0D0', 'data-cyan': '#81A1C1' } as const;

const variantWith = (overrides: Record<string, unknown>) => ({
  ...literalFamily, variants: [{ ...literalVariant, ...overrides }],
});
const colorsWith = (value: unknown) => variantWith({ colors: { accent: value } });
const pluginColorsWith = (value: unknown) => variantWith({ pluginColors: value });
const pluginRoleWith = (value: unknown) => pluginColorsWith({ 'example-plugin': { retrying: value } });
const invalidPluginSegments = ['', 'Example', '1example', 'example.plugin', 'example_plugin', `${longKey}a`, 'example\n'];
const omit = (record: Record<string, unknown>, key: string) => {
  const { [key]: _omitted, ...rest } = record;
  return rest;
};

const invalid: Array<[string, unknown]> = [
  ['non-object family', []],
  ['missing schema version', omit(literalFamily, 'schema')],
  ['future schema version', { ...literalFamily, schema: 'omniview.theme/v2' }],
  ['unsupported older contract', { ...literalFamily, contract: 1 }],
  ['future contract', { ...literalFamily, contract: 4 }],
  ['string contract', { ...literalFamily, contract: '3' }],
  ...Object.entries(expandedColors).map(([role, color]): [string, unknown] => [
    `contract 2 family using ${role}`,
    { ...variantWith({ colors: { [role]: color } }), contract: 2 },
  ]),
  ['contract 3 variant declaring both purple spellings', variantWith({ colors: mixedPurple })],
  ['contract 3 variant declaring both cyan spellings', variantWith({ colors: mixedCyan })],
  ['noncanonical $schema', { ...literalFamily, $schema: 'https://example.com/theme.json' }],
  ['null $schema', { ...literalFamily, $schema: null }],
  ['unknown family member', { ...literalFamily, css: ':root { color: red }' }],
  ['invalid family ID', { ...literalFamily, id: '-arctic' }],
  ['digit-led family ID', { ...literalFamily, id: '1arctic' }],
  ['overlong family ID', { ...literalFamily, id: 'a'.repeat(65) }],
  ['blank family name', { ...literalFamily, name: ' \u0085\u00a0\u2003\n' }],
  ['overlong family name', { ...literalFamily, name: '🌌'.repeat(81) }],
  ['overlong description', { ...literalFamily, description: '🌌'.repeat(501) }],
  ['null description', { ...literalFamily, description: null }],
  ['null author', { ...literalFamily, author: null }],
  ['missing author name', { ...literalFamily, author: {} }],
  ['blank author name', { ...literalFamily, author: { name: '\u3000' } }],
  ['overlong author name', { ...literalFamily, author: { name: '雪'.repeat(121) } }],
  ['unknown author member', { ...literalFamily, author: { name: 'Author', handle: '@author' } }],
  ['non-HTTPS author URL', { ...literalFamily, author: { name: 'Author', url: 'http://example.com' } }],
  ['hostless author URL', { ...literalFamily, author: { name: 'Author', url: 'https:///author' } }],
  ['null author URL', { ...literalFamily, author: { name: 'Author', url: null } }],
  ['missing variants', omit(literalFamily, 'variants')],
  ['empty variant list', { ...literalFamily, variants: [] }],
  ['too many variants', {
    ...literalFamily, variants: Array.from({ length: 9 }, (_, i) => ({ ...literalVariant, id: `night-${i}` })),
  }],
  ['non-object variant', { ...literalFamily, variants: [null] }],
  ['invalid variant ID', variantWith({ id: 'ARCTIC' })],
  ['digit-led variant ID', variantWith({ id: '1night' })],
  ['blank variant name', variantWith({ name: '\u2028\u3000' })],
  ['overlong variant name', variantWith({ name: '🌌'.repeat(81) })],
  ['unknown scheme', variantWith({ scheme: 'auto' })],
  ['unknown variant member', variantWith({ icon: 'https://example.com/icon.svg' })],
  ['sparse root without inheritance', { ...literalFamily, variants: [omit(literalVariant, 'extends')] }],
  ['root setting additive shadow ink instead of a required role', {
    ...literalFamily, variants: [{ ...completeRoot, colors: omit(completeRoot.colors, 'tint-blue') }],
  }],
  ['null extends on a complete root', { ...literalFamily, variants: [{ ...completeRoot, extends: null }] }],
  ['invalid contrast', variantWith({ contrast: 'automatic' })],
  ['null contrast', variantWith({ contrast: null })],
  ['null syntax styles', variantWith({ syntaxStyle: null })],
  ['syntax styles for non-syntax role', variantWith({ syntaxStyle: { fg: 'bold' } })],
  ['invalid syntax combination', variantWith({ syntaxStyle: { 'syntax-comment': 'italic bold' } })],
  ['null presets', variantWith({ presets: null })],
  ['font preset', variantWith({ presets: { font: 'mono' } })],
  ['invalid shape', variantWith({ presets: { shape: 'square' } })],
  ['null shape', variantWith({ presets: { shape: null } })],
  ['invalid material', variantWith({ material: 'glass' })],
  ['null material', variantWith({ material: null })],
  ['no inheritance prefix', variantWith({ extends: 'void' })],
  ['unknown built-in target', variantWith({ extends: 'builtin:missing' })],
  ['built-in scheme mismatch', variantWith({ extends: 'builtin:light' })],
  ['cross-owner target', variantWith({ extends: 'plugin:other/arctic/night' })],
  ['invalid sibling ID', variantWith({ extends: 'variant:../night' })],
  ['digit-led sibling ID', variantWith({ extends: 'variant:1night' })],
  ['missing colors on a root', { ...literalFamily, variants: [omit(completeRoot, 'colors')] }],
  ['null colors', variantWith({ colors: null })],
  ['array colors', variantWith({ colors: [] })],
  ['unknown role', variantWith({ colors: { 'bg-unknown': '#81A1C1' } })],
  ['CSS property instead of role', variantWith({ colors: { '--ov-accent': '#81A1C1' } })],
  ['short hex role value', colorsWith('#abc')],
  ['invalid hex role value', colorsWith('#81A1C1xz')],
  ['non-string role value', colorsWith(0x81a1c1)],
  ['CSS expression role value', colorsWith('rgb(129, 161, 193)')],
  ['padded palette reference', colorsWith('{palette.blue} ')],
  ['palette reference with a suffix', colorsWith('{palette.blue}/50')],
  ['palette reference with invalid key', colorsWith('{palette.0-blue}')],
  ['palette reference with extra path', colorsWith('{palette.blue.light}')],
  ['flat plugin role among built-in roles', variantWith({ colors: { 'example-plugin.retrying': '#81A1C1' } })],
  ['null plugin colors', pluginColorsWith(null)],
  ['array plugin colors', pluginColorsWith([])],
  ['null plugin role map', pluginColorsWith({ 'example-plugin': null })],
  ['array plugin role map', pluginColorsWith({ 'example-plugin': [] })],
  ...invalidPluginSegments.flatMap((key): Array<[string, unknown]> => [
    [`invalid plugin owner ${JSON.stringify(key)}`, pluginColorsWith({ [key]: { retrying: '#81A1C1' } })],
    [`invalid plugin role ${JSON.stringify(key)}`, pluginColorsWith({ 'example-plugin': { [key]: '#81A1C1' } })],
  ]),
  ['null plugin color', pluginRoleWith(null)],
  ['numeric plugin color', pluginRoleWith(0x81a1c1)],
  ['short hex plugin color', pluginRoleWith('#abc')],
  ['CSS plugin color', pluginRoleWith('var(--ov-accent)')],
  ['padded plugin palette reference', pluginRoleWith('{palette.ice}\n')],
  ['plugin palette reference with extra path', pluginRoleWith('{palette.ice.blue}')],
  ['null palette', { ...literalFamily, palette: null }],
  ['array palette', { ...literalFamily, palette: ['#81A1C1'] }],
  ['uppercase palette key', { ...literalFamily, palette: { Blue: '#81A1C1' } }],
  ['overlong palette key', { ...literalFamily, palette: { [`${longKey}a`]: '#81A1C1' } }],
  ['too many palette entries', { ...literalFamily, palette: { ...paletteAtLimit, extra: '#81A1C1' } }],
  ['palette reference inside palette', { ...literalFamily, palette: { blue: '{palette.other}' } }],
];

describe('theme family authoring schema', () => {
  it.each([
    ['minimal ten-role family', minimalExample],
    ['complete four-variant family', completeExample],
    ['literal colors', literalFamily],
    ['all colors inherited', { ...literalFamily, variants: [omit(literalVariant, 'colors')] }],
    ['palette references and sibling inheritance', inheritedFamily],
    ['contract 2 colors', contract2Family],
    ['contract 3 colors and synonyms across variants', expandedFamily],
    ['contract 3 plugin colors', pluginFamily],
    ['contract 2 plugin colors', { ...pluginFamily, contract: 2 }],
    ['empty plugin colors', pluginColorsWith({})],
    ['display metadata and variant controls', metadataFamily],
    ['complete root', { ...literalFamily, variants: [completeRoot] }],
    ['complete contract 3 root written before shadow ink was added', {
      ...literalFamily, variants: [{ ...completeRoot, colors: omit(completeRoot.colors, 'shadow-color') }],
    }],
    ['complete root of the older contract', { ...literalFamily, contract: 2, variants: [legacyRoot] }],
    ['complete root using an alias', {
      ...literalFamily,
      variants: [{
        ...completeRoot,
        colors: { ...omit(completeRoot.colors, 'data-purple'), 'chart-purple': '#81A1C1' },
      }],
    }],
  ] as const)('accepts %s', (_name, family) => {
    expect(validate(family), JSON.stringify(validate.errors)).toBe(true);
  });

  it.each(invalid)('rejects %s', (_name, family) => {
    expect(validate(family)).toBe(false);
  });

  it('types authoring colors by contract and allows only one spelling per role', () => {
    expectTypeOf(expandedColors).not.toExtend<ThemeFamilyVariantInput<2>['colors']>();
    expectTypeOf(mixedPurple).not.toExtend<ThemeFamilyVariantInput<3>['colors']>();
    expectTypeOf(mixedCyan).not.toExtend<ThemeFamilyVariantInput<3>['colors']>();
  });

  it('types plugin colors as nested maps of color inputs', () => {
    expectTypeOf({ 'example-plugin.retrying': '#81A1C1' } as const)
      .not.toExtend<ThemeFamilyVariantInput['pluginColors']>();
    expectTypeOf({ 'example-plugin': { retrying: 'red' } } as const)
      .not.toExtend<ThemeFamilyVariantInput['pluginColors']>();
  });
});
