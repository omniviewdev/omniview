// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { COLOR_ROLES, type ColorRole } from '../generated/tokenNames.js';
import { isThemeColorRole } from '../../tokens/manifest.js';
import { THEME_PALETTES } from '../generated/themePalettes.js';
import type { ThemeFamilyVariantInput } from '../../tokens/family.js';
import {
  compileThemeVariant,
  type CompileThemeFamily,
  type ThemeCompileError,
  type ThemeCompileResult,
} from '../themeCompiler.js';
import { getBuiltinDefinition } from './compiler.js';

// A normal-contrast dark palette independent of the stricter built-in audit baseline. Neutral repeated hues intentionally warn.
const darkPaints: Partial<Record<ColorRole, true>> = {
  'bg-window': true,
  'bg-island': true,
  'bg-editor': true,
  'bg-dialog': true,
  'bg-inline': true,
  'bg-popup': true,
  'bg-feedback': true,
  'error-bg': true,
  'warning-bg': true,
  'success-bg': true,
  'diff-added-bg': true,
  'diff-removed-bg': true,
  'terminal-bg': true,
  'focus-ring-inner': true,
  'fg-on-data': true,
  'fg-over-accent': true,
  'icon-active': true,
};
const darkColors = Object.fromEntries<`#${string}`>(
  COLOR_ROLES.filter(isThemeColorRole).map((role) => [
    role,
    darkPaints[role]
      ? '#000000'
      : role.startsWith('tint-') || role.endsWith('-tint')
        ? '#333333'
        : '#FFFFFF',
  ]),
) as Record<ColorRole, `#${string}`>;
const root = { id: 'root', name: 'Root', scheme: 'dark', colors: darkColors } as const;

function family(
  variants: CompileThemeFamily['variants'],
  palette?: CompileThemeFamily['palette'],
): CompileThemeFamily {
  return {
    schema: 'omniview.theme/v1',
    contract: 3,
    id: 'neutral',
    name: 'Neutral',
    variants,
    ...(palette && { palette }),
  };
}

function success(result: ThemeCompileResult) {
  if (!result.ok) {
    throw new Error(result.errors.map((error) => error.message).join('\n'));
  }

  return result;
}

function failure(result: ThemeCompileResult) {
  if (result.ok) {
    throw new Error(`Compiled invalid theme ${result.definition.id}`);
  }

  return result;
}

const context = { owner: 'theme-author' };

function sibling(id: string, parent: string): ThemeFamilyVariantInput {
  return { id, name: id, scheme: 'dark', extends: `variant:${parent}` };
}

describe('compileThemeVariant', () => {
  it('resolves a built-in and sibling ancestry, recomputes automatic tints and keeps authored origins', () => {
    const {
      'brand-orange': _brand,
      'data-blue': _blue,
      'tint-blue': _tint,
      'status-info-tint': _info,
      ...colors
    } = darkColors;
    const input = family(
      [
        {
          id: 'child',
          name: 'Child',
          scheme: 'dark',
          extends: 'variant:parent',
          colors: { 'bg-island': '#101010' },
          syntaxStyle: { 'syntax-keyword': 'normal' },
          presets: {},
          pluginColors: { 'first-owner': { edge: '{palette.ink}' } },
        },
        {
          id: 'parent',
          name: 'Parent',
          scheme: 'dark',
          extends: 'builtin:void',
          colors: { ...colors, link: '{palette.ink}', 'tint-red': '#080808' },
          syntaxStyle: { 'syntax-comment': 'bold italic underline', 'syntax-keyword': 'bold' },
          material: 'opaque-only',
          presets: { shape: 'round' },
          pluginColors: {
            'first-owner': { edge: '#111111', ink: '#222222' },
            'second-owner': { edge: '#333333' },
          },
        },
      ],
      { ink: '#DDDDDD' },
    );
    const original = structuredClone(input);
    const owner = "author/50%!'()* café";
    const { definition, report } = success(compileThemeVariant(input, 'child', { owner }));

    expect(input).toEqual(original);
    expect(definition).toMatchObject({
      schemaVersion: 3,
      id: 'plugin:author%2F50%25%21%27%28%29%2A%20caf%C3%A9/neutral/child',
      owner: { kind: 'plugin', id: owner },
      family: { id: 'neutral', name: 'Neutral' },
      scheme: 'dark',
      contrast: 'normal',
      colors: {
        link: '#DDDDDD',
        'data-blue': '#DDDDDD',
        'tint-blue': '#414141',
        'status-info-tint': '#414141',
        'tint-red': '#080808',
      },
      syntaxStyle: { 'syntax-comment': 'bold italic underline', 'syntax-keyword': 'normal' },
      presets: { shape: 'round' },
      material: 'opaque-only',
      pluginColors: {
        'first-owner.edge': '#DDDDDD',
        'first-owner.ink': '#222222',
        'second-owner.edge': '#333333',
      },
    });
    expect(report.roles).toMatchObject({
      'bg-island': { kind: 'authored', variantId: 'child', declaredRole: 'bg-island' },
      'brand-orange': { kind: 'inherited', from: 'builtin', builtinId: 'void' },
      link: {
        kind: 'inherited',
        from: 'variant',
        variantId: 'parent',
        declaredRole: 'link',
        paletteKey: 'ink',
      },
      'data-blue': { kind: 'derived', source: 'link' },
      'tint-blue': { kind: 'derived', source: 'data-blue', backdrop: 'bg-island' },
      'status-info-tint': { kind: 'derived', source: 'tint-blue' },
      'tint-red': {
        kind: 'inherited',
        from: 'variant',
        variantId: 'parent',
        declaredRole: 'tint-red',
      },
      'first-owner.edge': {
        kind: 'authored',
        variantId: 'child',
        declaredRole: 'first-owner.edge',
        paletteKey: 'ink',
      },
      'second-owner.edge': {
        kind: 'inherited',
        from: 'variant',
        variantId: 'parent',
        declaredRole: 'second-owner.edge',
      },
    });
    expect(Object.keys(report.roles).sort()).toEqual(
      [...COLOR_ROLES, 'first-owner.edge', 'first-owner.ink', 'second-owner.edge'].sort(),
    );
  });

  it('inherits an exact installed theme only for personal themes and recomputes automatic roles', () => {
    const parent = success(
      compileThemeVariant(
        family([
          {
            id: 'parent',
            name: 'Parent',
            scheme: 'dark',
            extends: 'builtin:void',
            colors: {
              'border-control': '#808A98',
              'fg-secondary': '#98A4B0',
              'ansi-red': '#DD1122',
            },
            pluginColors: { user: { edge: '#AA0011' } },
            syntaxStyle: { 'syntax-comment': 'italic' },
            presets: { shape: 'round' },
            material: 'opaque-only',
          },
        ]),
        'parent',
        { owner: 'user' },
      ),
    ).definition;
    const input = family([
      {
        id: 'mine',
        name: 'Mine',
        scheme: 'dark',
        extends: 'theme:plugin:user/neutral/parent',
        colors: { link: '#72A1FE', 'icon-success': '#80AE85' },
      },
    ]);
    const resolveParent = (id: string) => (id === parent.id ? parent : undefined);
    const { definition, report } = success(
      compileThemeVariant(input, 'mine', { owner: { kind: 'user' }, resolveParent }),
    );

    expect(definition).toMatchObject({
      id: 'user:neutral/mine',
      parent: parent.id,
      owner: { kind: 'user' },
      colors: {
        'data-blue': '#72A1FE',
        'ansi-red': '#DD1122',
        'border-control': '#808A98',
        'status-healthy': '#80AE85',
      },
      pluginColors: { 'user.edge': '#AA0011' },
      syntaxStyle: { 'syntax-comment': 'italic' },
      presets: { shape: 'round' },
      material: 'opaque-only',
    });
    expect(report.roles).toMatchObject({
      'data-blue': { kind: 'derived', source: 'link' },
      'status-healthy': { kind: 'derived', source: 'icon-success' },
      'ansi-red': { kind: 'inherited', from: 'theme', themeId: parent.id },
      'user.edge': { kind: 'inherited', from: 'theme', themeId: parent.id },
      link: { kind: 'authored', variantId: 'mine' },
    });
    expect(
      failure(compileThemeVariant(input, 'mine', { owner: 'user', resolveParent })).errors,
    ).toMatchObject([{ code: 'extends_unknown' }]);
  });

  it('falls back to the same-scheme built-in and retains its color provenance', () => {
    const input = family([
      { id: 'mine', name: 'Mine', scheme: 'light', extends: 'theme:plugin:user/neutral/missing' },
    ]);
    const { definition, report } = success(
      compileThemeVariant(input, 'mine', { owner: { kind: 'user' } }),
    );

    expect(definition).toMatchObject({
      base: 'light',
      missingParent: 'plugin:user/neutral/missing',
    });
    expect(report.roles['border-control']).toMatchObject({
      kind: 'inherited',
      from: 'builtin',
      builtinId: 'light',
    });
  });

  it('rejects worsening a built-in pair and offers safe temporary paint only for a missing external parent', () => {
    const broken = {
      id: 'mine',
      name: 'Mine',
      scheme: 'dark',
      extends: 'builtin:void',
      colors: { 'border-control': '#191A1C' },
    } as const;
    const context = { owner: { kind: 'user' } } as const;
    const direct = failure(compileThemeVariant(family([broken]), 'mine', context));
    expect(direct.errors).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          code: 'contrast_failed',
          finding: expect.objectContaining({ foreground: 'border-control' }),
        }),
      ]),
    );
    expect(direct.draft?.colors['border-control']).toBe('#191A1C');
    expect(direct.fallback).toBeUndefined();

    const missing = 'plugin:absent/ice/night';
    const result = failure(
      compileThemeVariant(family([{ ...broken, extends: `theme:${missing}` }]), 'mine', context),
    );
    expect(result.fallback).toMatchObject({
      id: 'user:neutral/mine',
      base: 'void',
      missingParent: missing,
      colors: THEME_PALETTES.find((theme) => theme.id === 'void')?.colors,
    });
  });

  it('does not borrow normal-contrast built-in exceptions for a high-contrast personal variant', () => {
    const input = family([
      { id: 'mine', name: 'Mine', scheme: 'dark', extends: 'builtin:void', contrast: 'high' },
    ]);
    const { errors } = failure(compileThemeVariant(input, 'mine', { owner: { kind: 'user' } }));
    expect(errors).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          code: 'contrast_failed',
          finding: expect.objectContaining({ foreground: 'border-control', level: 'error' }),
        }),
      ]),
    );
  });

  it('refuses a fill of an identity, which no theme sets', () => {
    const { errors } = failure(
      compileThemeVariant(
        family([{ ...root, colors: { ...darkColors, 'identity-blue': '#112233' } }]),
        'root',
        context,
      ),
    );
    expect(errors).toEqual([
      expect.objectContaining({ code: 'role_unknown', role: 'identity-blue' }),
    ]);
  });

  it('compiles a complete parentless contract 3 palette without inheriting a built-in', () => {
    const { definition, report } = success(compileThemeVariant(family([root]), 'root', context));
    expect(definition.colors).toMatchObject(darkColors);
    expect(definition.colors['identity-blue'], "the fills of an identity are the kit's own").toBe(
      '#3670CF',
    );
    expect(report.roles['brand-orange']).toEqual({
      kind: 'authored',
      variantId: 'root',
      declaredRole: 'brand-orange',
    });
    expect(definition.presets).toEqual({ shape: 'default' });
    expect(definition.material).toBe('any');
  });

  it('supplies kit shadow ink to a complete root and inherits an authored override', () => {
    const { 'shadow-color': _shadow, ...beforeShadow } = root.colors;
    const previous = { ...root, colors: beforeShadow };
    const { definition, report } = success(
      compileThemeVariant(family([previous]), 'root', context),
    );
    expect(definition.colors['shadow-color']).toBe('#000000');
    expect(report.roles['shadow-color']).toEqual({ kind: 'derived', source: 'kit-default' });

    const authored = {
      ...root,
      colors: { ...beforeShadow, 'shadow-color': '{palette.ink}' },
    } as const;
    const { definition: child } = success(
      compileThemeVariant(
        family([authored, sibling('child', 'root')], { ink: '#66339980' }),
        'child',
        context,
      ),
    );
    expect(child.colors['shadow-color']).toBe('#66339980');
    expect(child.report.roles['shadow-color']).toEqual({
      kind: 'inherited',
      from: 'variant',
      variantId: 'root',
      declaredRole: 'shadow-color',
      paletteKey: 'ink',
    });
  });

  it('accepts a child with no colors and three sibling edges to a parentless root', () => {
    const input = family([
      sibling('fourth', 'third'),
      sibling('third', 'second'),
      sibling('second', 'root'),
      root,
    ]);
    const { definition, report } = success(compileThemeVariant(input, 'fourth', context));
    expect(definition.colors.fg).toBe(root.colors.fg);
    expect(report.roles.fg).toEqual({
      kind: 'inherited',
      from: 'variant',
      variantId: 'root',
      declaredRole: 'fg',
    });
  });

  it('accepts three edges to a built-in and counts the built-in when rejecting four', () => {
    const input = family([
      sibling('fourth', 'third'),
      sibling('third', 'second'),
      sibling('second', 'root'),
      { ...root, extends: 'builtin:void' },
    ]);
    expect(success(compileThemeVariant(input, 'third', context)).definition.colors.fg).toBe(
      root.colors.fg,
    );
    expect(failure(compileThemeVariant(input, 'fourth', context)).errors).toMatchObject([
      { code: 'extends_depth', chain: ['fourth', 'third', 'second', 'root', 'builtin:void'] },
    ]);
  });

  it('reports only matching derivations for a built-in and for a pack that inherits its paints', () => {
    const input = family([{ id: 'dark', name: 'Dark', scheme: 'dark', extends: 'builtin:void' }]);
    const { definition } = success(compileThemeVariant(input, 'dark', context));
    for (const theme of [getBuiltinDefinition('void')!, definition]) {
      expect(theme.colors['status-healthy']).toBe('#4F9761');
      expect(theme.report.roles).toMatchObject({
        'border-control': { kind: 'inherited', from: 'builtin', builtinId: 'void' },
        'status-healthy': { kind: 'inherited', from: 'builtin', builtinId: 'void' },
        'status-attention': { kind: 'derived', source: 'icon-warning' },
        'tint-blue': { kind: 'derived', source: 'data-blue', backdrop: 'bg-island' },
      });
    }
  });

  it('rejects unreadable diff marker and editor-value paint even when severity colors pass', () => {
    const colors = { ...darkColors, 'diff-removed-bg': '#FFFFFF' } as const;
    const { errors } = failure(compileThemeVariant(family([{ ...root, colors }]), 'root', context));
    expect(
      errors.map((error) => (error.code === 'contrast_failed' ? error.finding.id : error.code)),
    ).toEqual([
      'body-text:fg/diff-removed-bg@bg-island>bg-window',
      'body-text:fg-editor/diff-removed-bg@bg-editor>bg-window~bg-editor>bg-window',
      'non-text:diff-removed-fg/diff-removed-bg@bg-island>bg-window',
    ]);
  });

  it('applies high-contrast limits and keeps contrast warnings and info in the report', () => {
    const variant = { ...root, colors: { ...darkColors, 'syntax-comment': '#777777' } } as const;
    const normal = success(compileThemeVariant(family([variant]), 'root', context));
    expect(normal.report.info).toEqual(
      expect.arrayContaining([
        expect.objectContaining({ foreground: 'fg-disabled', level: 'info' }),
      ]),
    );
    expect(normal.report.warnings).toEqual(
      expect.arrayContaining([expect.objectContaining({ kind: 'distance', level: 'warning' })]),
    );
    expect(normal.report.warnings.some((finding) => finding.id.endsWith('@deuteranopia'))).toBe(
      true,
    );

    const high = failure(
      compileThemeVariant(family([{ ...variant, contrast: 'high' }]), 'root', context),
    );
    expect(high.errors).toEqual(
      expect.arrayContaining([
        expect.objectContaining({
          code: 'contrast_failed',
          finding: expect.objectContaining({
            foreground: 'syntax-comment',
            background: 'bg-editor',
            min: 7,
          }),
        }),
      ]),
    );
    expect(high.report.warnings).toEqual(
      expect.arrayContaining([expect.objectContaining({ kind: 'distance', level: 'warning' })]),
    );
  });
});

// The file schema owns document shape. These cases test compiler diagnostics for bad values and unresolved semantics.
function rawVariant(fields: Record<string, unknown>): ThemeFamilyVariantInput {
  return { ...root, ...fields };
}

const builtin = { id: 'root', name: 'Root', scheme: 'dark', extends: 'builtin:void' } as const;
const { 'tint-green': _omittedTint, ...incompleteColors } = darkColors;
type ErrorCode = Exclude<ThemeCompileError['code'], 'contrast_failed'>;
type DiagnosticCase = {
  input: CompileThemeFamily;
  target?: string;
  owner?: string;
  detail?: Record<string, unknown>;
};
const diagnostics: Record<ErrorCode, DiagnosticCase> = {
  schema_unsupported: {
    input: { ...family([root]), schema: 'wrong' } as unknown as CompileThemeFamily,
    detail: { schema: 'wrong' },
  },
  contract_unsupported: { input: { ...family([root]), contract: 4 }, detail: { contract: 4 } },
  owner_invalid: { input: family([root]), owner: '\uD800' },
  id_invalid: { input: { ...family([root]), id: '1' }, detail: { field: 'family', id: '1' } },
  variant_unknown: { input: family([root]), target: 'missing', detail: { variantId: 'missing' } },
  variant_duplicate: { input: family([root, root]), detail: { variantId: 'root' } },
  extends_unknown: {
    input: family([sibling('root', 'missing')]),
    detail: { parent: 'variant:missing' },
  },
  extends_scheme: {
    input: family([rawVariant({ extends: 'builtin:light' })]),
    detail: { parent: 'builtin:light' },
  },
  extends_cycle: {
    input: family([sibling('root', 'other'), sibling('other', 'root')]),
    detail: { chain: ['root', 'other', 'root'] },
  },
  extends_depth: {
    input: family([
      sibling('root', 'second'),
      sibling('second', 'third'),
      sibling('third', 'fourth'),
      { ...builtin, id: 'fourth' },
    ]),
    detail: { chain: ['root', 'second', 'third', 'fourth', 'builtin:void'] },
  },
  role_unknown: {
    input: family([rawVariant({ ...builtin, colors: { 'chart-purple': '#112233' } })]),
    detail: { role: 'chart-purple' },
  },
  role_missing: {
    input: family([{ ...root, colors: incompleteColors }]),
    detail: { role: 'tint-green' },
  },
  color_invalid: {
    input: family([rawVariant({ ...builtin, colors: { fg: '#FFF' } })]),
    detail: { role: 'fg' },
  },
  colors_invalid: {
    input: family([rawVariant({ ...builtin, colors: null })]),
    detail: { variantId: 'root' },
  },
  palette_unknown: {
    input: family([{ ...builtin, colors: { fg: '{palette.constructor}' } }], {}),
    detail: { role: 'fg', paletteKey: 'constructor' },
  },
  metadata_invalid: {
    input: family([rawVariant({ ...builtin, syntaxStyle: { 'syntax-comment': 'italic bold' } })]),
    detail: { field: 'syntaxStyle' },
  },
};

describe('compileThemeVariant errors', () => {
  it.each(Object.entries(diagnostics))(
    'reports %s as structured data',
    (code, { input, target, owner, detail }) => {
      const { errors } = failure(
        compileThemeVariant(input, target ?? 'root', { owner: owner ?? context.owner }),
      );
      expect(errors).toEqual(
        expect.arrayContaining([expect.objectContaining({ code, ...detail })]),
      );
    },
  );

  it('refuses contract 2 even when all declarations use current roles', () => {
    const input = { ...family([builtin]), contract: 2 };
    expect(failure(compileThemeVariant(input, 'root', context)).errors).toMatchObject([
      { code: 'contract_unsupported', contract: 2 },
    ]);
  });

  it('does not accept an ID that fits only before percent-encoding', () => {
    expect(
      failure(compileThemeVariant(family([root]), 'root', { owner: 'é'.repeat(50) })).errors,
    ).toMatchObject([{ code: 'id_invalid', field: 'qualified' }]);
  });

  it('reports an inherited error on the variant declaring the missing palette key', () => {
    const input = family([
      sibling('child', 'root'),
      { ...builtin, colors: { fg: '{palette.absent}' } },
    ]);
    expect(failure(compileThemeVariant(input, 'child', context)).errors).toMatchObject([
      { code: 'palette_unknown', variantId: 'root', role: 'fg', paletteKey: 'absent' },
    ]);
  });
});
