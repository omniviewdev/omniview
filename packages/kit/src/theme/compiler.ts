import { COLOR_ROLES, THEMES, type ColorRole, type ThemeScheme } from '../generated/tokenNames.js';
import { SYSTEM_PALETTES, THEME_PALETTES } from '../generated/themePalettes.js';
import {
  checkColorVision,
  type ContrastFinding,
  type ContrastTheme,
} from '../../tokens/contrast.js';
import { contrastPairs } from '../../tokens/contrastPairs.js';
import {
  THEME_FAMILY_CONTRACT,
  THEME_FAMILY_FORMAT,
  THEME_SYNTAX_STYLES,
  type ThemeFamilyInput,
  type ThemeContrast,
  type ThemeMaterial,
  type ThemeShape,
  type ThemeSyntaxStyle,
  type SyntaxRole,
} from '../../tokens/family.js';
import {
  COLOR_ROLE_DEFAULTS,
  isThemeColorRole,
  REQUIRED_COLOR_ROLES,
} from '../../tokens/manifest.js';
import { mixTint, tintPercentage } from './deriveColors.js';
import { isThemeColor } from './pluginColor.js';
import {
  builtinContrast,
  colorDerivations,
  isColorRole,
  mergeResolvedPalette,
  validateResolvedPalette,
  type PaletteIssue,
  type ResolvedColors,
  type ResolvedPaletteContrast,
} from './resolvedPalette.js';
import { themeOwnerPrefix, themeVariantOwner, type ThemeOwner } from './themeOwner.js';

export type ThemeCompileContext = {
  readonly owner: ThemeOwner;
  /** Look up the exact admitted variant, without family or scheme fallback. */
  readonly resolveParent?: (id: string) => EffectiveThemeDefinition | undefined;
};

/** Author tools can supply a contract number and get a structured error when it is unsupported. */
export type CompileThemeFamily = Omit<ThemeFamilyInput, 'contract'> & { readonly contract: number };

type FamilyVariant = ThemeFamilyInput['variants'][number];
export type PluginColorRole = `${string}.${string}`;

type ThemeDefinition = {
  readonly schemaVersion: typeof THEME_FAMILY_CONTRACT;
  readonly id: string;
  readonly name: string;
  readonly scheme: ThemeScheme;
  readonly contrast: ThemeContrast;
  readonly base?: string;
  readonly colors: ResolvedColors;
  readonly pluginColors: Readonly<Record<PluginColorRole, string>>;
  readonly syntaxStyle: Readonly<Partial<Record<SyntaxRole, ThemeSyntaxStyle>>>;
  readonly presets: { readonly shape: ThemeShape };
  readonly material: ThemeMaterial;
  readonly report: ThemeCompileReport;
};

export type CompiledThemeDefinition = ThemeDefinition & {
  readonly family: { readonly id: string; readonly name: string };
  readonly owner: Exclude<ThemeOwner, string> | { readonly kind: 'plugin'; readonly id: string };
  /** Exact plugin variant named by the original personal theme, if any. */
  readonly parent?: string;
  /** An unavailable or incompatible plugin parent. The scheme default supplies the base instead. */
  readonly missingParent?: string;
};

type BuiltinThemeDefinition = ThemeDefinition & {
  readonly owner: { readonly kind: 'builtin' };
  readonly family?: never;
  readonly parent?: never;
  readonly missingParent?: never;
};
export type EffectiveThemeDefinition = CompiledThemeDefinition | BuiltinThemeDefinition;

type AuthorSource = {
  readonly variantId: string;
  readonly declaredRole: string;
  readonly paletteKey?: string;
};

export type ThemeRoleProvenance =
  | ({ readonly kind: 'authored' } & AuthorSource)
  | ({ readonly kind: 'inherited'; readonly from: 'variant' } & AuthorSource)
  | { readonly kind: 'inherited'; readonly from: 'builtin'; readonly builtinId: string }
  | {
      readonly kind: 'inherited';
      readonly from: 'theme';
      readonly themeId: string;
      readonly origin?: ThemeRoleProvenance;
    }
  | { readonly kind: 'derived'; readonly source: ColorRole; readonly backdrop?: 'bg-island' }
  | { readonly kind: 'derived'; readonly source: 'kit-default'; readonly backdrop?: never };

type DeclarationIssue =
  | { readonly code: 'colors_invalid' }
  | { readonly code: 'palette_unknown'; readonly role: string; readonly paletteKey: string }
  | {
      readonly code: 'metadata_invalid';
      readonly field: 'scheme' | 'contrast' | 'syntaxStyle' | 'presets.shape' | 'material';
      readonly role?: string;
    };

type Diagnostic<Code extends string, Detail> = {
  [Tag in Code]: Detail & { readonly code: Tag };
}[Code];

export type ThemeCompileError = { readonly message: string } & (
  | { readonly code: 'schema_unsupported'; readonly schema: string }
  | { readonly code: 'contract_unsupported'; readonly contract: number }
  | { readonly code: 'owner_invalid'; readonly owner: string }
  | {
      readonly code: 'id_invalid';
      readonly field: 'family' | 'variant' | 'qualified';
      readonly id: string;
    }
  | Diagnostic<'variant_unknown' | 'variant_duplicate', { readonly variantId: string }>
  | Diagnostic<
      'extends_unknown' | 'extends_scheme',
      { readonly variantId: string; readonly parent: string }
    >
  | Diagnostic<
      'extends_cycle' | 'extends_depth',
      { readonly variantId: string; readonly chain: readonly string[] }
    >
  | ({ readonly variantId: string } & (PaletteIssue | DeclarationIssue))
  | {
      readonly code: 'contrast_failed';
      readonly variantId: string;
      readonly finding: ContrastFinding;
    }
);

export type ThemeCompileReport = {
  readonly roles: Readonly<Partial<Record<ColorRole | PluginColorRole, ThemeRoleProvenance>>>;
  readonly warnings: readonly ContrastFinding[];
  readonly info: readonly ContrastFinding[];
};

export type ThemeCompileResult =
  | {
      readonly ok: true;
      readonly definition: CompiledThemeDefinition;
      readonly report: ThemeCompileReport;
    }
  | {
      readonly ok: false;
      readonly errors: readonly ThemeCompileError[];
      readonly report: ThemeCompileReport;
      /** Resolved draft available for preview only when contrast is the sole failure. */
      readonly draft?: CompiledThemeDefinition;
      /** Safe display for a saved variant whose missing base made its own edits fail contrast. Never admitted or cached. */
      readonly fallback?: CompiledThemeDefinition;
    };

const maxDepth = 3;
const maxIDLength = 256;
const slug = /^[a-z][a-z0-9-]{0,63}$/;
const reference = /^\{palette\.([a-z][a-z0-9-]{0,63})\}$/;
const syntaxStyles = new Set<string>(THEME_SYNTAX_STYLES);
const defaults: Partial<ResolvedColors> = COLOR_ROLE_DEFAULTS;

function refused(...errors: ThemeCompileError[]): ThemeCompileResult {
  return { ok: false, errors, report: { roles: {}, warnings: [], info: [] } };
}

function derivedRole(
  role: ColorRole,
  colors: ResolvedColors,
  percent: number,
): ThemeRoleProvenance | undefined {
  const derivation = colorDerivations.get(role);
  if (derivation) {
    const [, source, operation] = derivation;
    const value = colors[source];
    if (operation === 'tint') {
      return colors[role] === mixTint(value, colors['bg-island'], percent)
        ? { kind: 'derived', source, backdrop: 'bg-island' }
        : undefined;
    }

    return colors[role] === value ? { kind: 'derived', source } : undefined;
  }

  const fallback = defaults[role];
  return fallback !== undefined && colors[role] === fallback
    ? { kind: 'derived', source: 'kit-default' }
    : undefined;
}

function followsDerivation(origin: ThemeRoleProvenance | undefined): boolean {
  // A built-in hand swatch follows the rule only after a dependency changes.
  return origin?.kind === 'derived' || (origin?.kind === 'inherited' && origin.from === 'builtin');
}

function compileReport(
  theme: ContrastTheme,
  roles: ThemeCompileReport['roles'],
  contrast: ResolvedPaletteContrast,
): ThemeCompileReport {
  return {
    roles,
    info: contrast.info,
    warnings: [...contrast.warnings, ...checkColorVision(theme, contrastPairs)],
  };
}

const builtinDefinitions = new Map<string, BuiltinThemeDefinition>();

/** Effective built-in data for inspector and editor consumers; computed only when requested. */
export function getBuiltinDefinition(id: string): BuiltinThemeDefinition | undefined {
  const prior = builtinDefinitions.get(id);
  if (prior) {
    return prior;
  }

  const palette = [...SYSTEM_PALETTES, ...THEME_PALETTES].find((theme) => theme.id === id);
  if (!palette) {
    return undefined;
  }

  const roles: Partial<Record<ColorRole, ThemeRoleProvenance>> = {};
  const percent = tintPercentage(id);
  for (const role of COLOR_ROLES) {
    roles[role] = derivedRole(role, palette.colors, percent) ?? {
      kind: 'inherited',
      from: 'builtin',
      builtinId: id,
    };
  }

  const theme = { ...palette, contrast: builtinContrast(id) };
  const definition: BuiltinThemeDefinition = {
    ...theme,
    name: THEMES.find((summary) => summary.id === id)!.name,
    schemaVersion: THEME_FAMILY_CONTRACT,
    base: id,
    owner: { kind: 'builtin' },
    pluginColors: {},
    syntaxStyle: {},
    presets: { shape: 'default' },
    material: 'any',
    report: compileReport(theme, roles, validateResolvedPalette(theme)),
  };
  builtinDefinitions.set(id, definition);
  return definition;
}

/** Compile one original family variant without the DOM. Validate the file structure against the family schema first. */
export function compileThemeVariant(
  family: CompileThemeFamily,
  variantId: string,
  context: ThemeCompileContext,
): ThemeCompileResult {
  const schema: string = family.schema;
  if (schema !== THEME_FAMILY_FORMAT) {
    return refused({
      code: 'schema_unsupported',
      schema,
      message: `Expected theme schema ${THEME_FAMILY_FORMAT}.`,
    });
  }

  if (family.contract !== THEME_FAMILY_CONTRACT) {
    return refused({
      code: 'contract_unsupported',
      contract: family.contract,
      message: `Unsupported theme contract ${family.contract}.`,
    });
  }

  const ownerPrefix = themeOwnerPrefix(context.owner);
  if (ownerPrefix === undefined) {
    return refused({
      code: 'owner_invalid',
      owner: typeof context.owner === 'string' ? context.owner : '',
      message: 'Theme owner must be a nonempty, valid Unicode plugin ID.',
    });
  }

  const owner =
    typeof context.owner === 'string'
      ? ({ kind: 'plugin', id: context.owner } as const)
      : context.owner;
  if (!slug.test(family.id) || family.id !== family.id.trim()) {
    return refused({
      code: 'id_invalid',
      field: 'family',
      id: family.id,
      message: `Invalid theme family ID "${family.id}".`,
    });
  }

  const variants = new Map<string, FamilyVariant>();
  for (const variant of family.variants) {
    if (variants.has(variant.id)) {
      return refused({
        code: 'variant_duplicate',
        variantId: variant.id,
        message: `Duplicate variant ID "${variant.id}".`,
      });
    }

    variants.set(variant.id, variant);
  }

  const selected = variants.get(variantId);
  if (selected === undefined) {
    return refused({
      code: 'variant_unknown',
      variantId,
      message: `Unknown variant "${variantId}".`,
    });
  }

  const prefix = `${ownerPrefix}${family.id}/`;
  const lineage: FamilyVariant[] = [];
  const schemeDefault = selected.scheme === 'light' ? 'light' : 'void';
  let builtin: (typeof THEME_PALETTES)[number] | undefined;
  let external: CompiledThemeDefinition | undefined;
  let parentId: string | undefined;
  let missingParent: string | undefined;
  let current = selected;
  while (true) {
    if (lineage.includes(current)) {
      const chain = [...lineage.map((variant) => variant.id), current.id];
      return refused({
        code: 'extends_cycle',
        variantId,
        chain,
        message: `Theme inheritance cycle: ${chain.join(' -> ')}.`,
      });
    }

    lineage.push(current);
    if (!slug.test(current.id) || current.id !== current.id.trim()) {
      return refused({
        code: 'id_invalid',
        field: 'variant',
        id: current.id,
        message: `Invalid theme variant ID "${current.id}".`,
      });
    }

    if (prefix.length + current.id.length > maxIDLength) {
      const id = prefix + current.id;
      return refused({
        code: 'id_invalid',
        field: 'qualified',
        id,
        message: `Theme ID exceeds ${maxIDLength} characters.`,
      });
    }

    const parent = current.extends;
    if (parent === undefined) {
      break;
    }

    const sibling = parent.startsWith('variant:') ? variants.get(parent.slice(8)) : undefined;
    if (parent.startsWith('builtin:')) {
      builtin = THEME_PALETTES.find((theme) => theme.id === parent.slice(8));
    }

    if (
      owner.kind === 'user' &&
      parent.startsWith('theme:plugin:') &&
      themeVariantOwner(parent.slice(6))
    ) {
      parentId = parent.slice(6);
      const candidate = context.resolveParent?.(parentId);
      if (
        candidate?.family &&
        candidate.owner.kind === 'plugin' &&
        candidate.id === parentId &&
        candidate.scheme === current.scheme
      ) {
        external = candidate;
      } else {
        missingParent = parentId;
        builtin = THEME_PALETTES.find((theme) => theme.id === schemeDefault);
      }
    }

    const parentScheme = sibling?.scheme ?? external?.scheme ?? builtin?.scheme;
    if (parentScheme === undefined) {
      return refused({
        code: 'extends_unknown',
        variantId: current.id,
        parent,
        message: `Unknown theme parent "${parent}".`,
      });
    }

    if (current.scheme !== parentScheme) {
      return refused({
        code: 'extends_scheme',
        variantId: current.id,
        parent,
        message: `Theme parent "${parent}" must use the same scheme.`,
      });
    }

    if (sibling === undefined) {
      break;
    }

    current = sibling;
  }

  // A compiled external parent is one terminal edge, just like a built-in.
  const depth = lineage.length - (builtin === undefined && external === undefined ? 1 : 0);
  if (depth > maxDepth) {
    const chain = lineage.map((variant) => variant.id);
    if (parentId) {
      chain.push(`theme:${parentId}`);
    } else if (builtin) {
      chain.push(`builtin:${builtin.id}`);
    }

    return refused({
      code: 'extends_depth',
      variantId,
      chain,
      message: `Theme inheritance exceeds ${maxDepth} edges.`,
    });
  }

  const overrides: Partial<Record<ColorRole, string>> = {};
  if (external) {
    for (const role of colorDerivations.keys()) {
      if (!followsDerivation(external.report.roles[role])) {
        overrides[role] = external.colors[role];
      }
    }
  }

  const pluginColors: Record<PluginColorRole, string> = { ...external?.pluginColors };
  const authors: Partial<Record<ColorRole | PluginColorRole, AuthorSource>> = {};
  const syntaxStyle: Partial<Record<SyntaxRole, ThemeSyntaxStyle>> = { ...external?.syntaxStyle };
  const errors: ThemeCompileError[] = [];
  let shape: ThemeShape = external?.presets.shape ?? 'default';
  let material: ThemeMaterial = external?.material ?? 'any';

  for (const variant of lineage.reverse()) {
    const record = (
      issue: (PaletteIssue | DeclarationIssue) & { readonly message: string },
    ): void => {
      errors.push({ variantId: variant.id, ...issue });
    };

    const resolve = (role: ColorRole | PluginColorRole, input: string): string | undefined => {
      const paletteKey = reference.exec(input)?.[1];
      let color: string | undefined = input;
      if (paletteKey !== undefined && input.endsWith('}')) {
        if (family.palette === undefined || !Object.hasOwn(family.palette, paletteKey)) {
          record({
            code: 'palette_unknown',
            role,
            paletteKey,
            message: `Unknown palette key "${paletteKey}" for "${role}".`,
          });
          return undefined;
        }

        color = family.palette[paletteKey];
      }

      if (!isThemeColor(color)) {
        record({
          code: 'color_invalid',
          role,
          message: `Color role "${role}" requires a hex literal or a valid palette reference.`,
        });
        return undefined;
      }

      authors[role] = {
        variantId: variant.id,
        declaredRole: role,
        ...(paletteKey !== undefined && { paletteKey }),
      };
      return color;
    };

    const colors = variant.colors;
    if (colors === null) {
      record({ code: 'colors_invalid', message: 'Colors must be an object when present.' });
      continue;
    }

    for (const [role, input] of Object.entries(colors ?? {})) {
      if (!isColorRole(role) || !isThemeColorRole(role)) {
        record({
          code: 'role_unknown',
          role,
          message: `Unknown color role "${role}" for contract ${family.contract}.`,
        });
        continue;
      }

      const color = resolve(role, input);
      if (color !== undefined) {
        overrides[role] = color;
      }
    }

    if (variant.extends === undefined) {
      for (const role of REQUIRED_COLOR_ROLES) {
        if (colors === undefined || !Object.hasOwn(colors, role)) {
          record({
            code: 'role_missing',
            role,
            message: `Variant without a parent must declare color role "${role}".`,
          });
        }
      }
    }

    if (variant.pluginColors !== undefined) {
      for (const [plugin, inputs] of Object.entries(variant.pluginColors)) {
        for (const [key, input] of Object.entries(inputs)) {
          const role = `${plugin}.${key}` as const;
          if (
            !slug.test(plugin) ||
            plugin !== plugin.trim() ||
            !slug.test(key) ||
            key !== key.trim()
          ) {
            record({ code: 'role_unknown', role, message: `Invalid plugin color role "${role}".` });
            continue;
          }

          const color = resolve(role, input);
          if (color !== undefined) {
            pluginColors[role] = color;
          }
        }
      }
    }

    if (variant.scheme !== 'dark' && variant.scheme !== 'light') {
      record({
        code: 'metadata_invalid',
        field: 'scheme',
        message: 'Scheme must be dark or light.',
      });
    }

    if (
      variant.contrast !== undefined &&
      variant.contrast !== 'normal' &&
      variant.contrast !== 'high'
    ) {
      record({
        code: 'metadata_invalid',
        field: 'contrast',
        message: 'Contrast must be normal or high.',
      });
    }

    if (variant.syntaxStyle !== undefined) {
      for (const [role, style] of Object.entries(variant.syntaxStyle)) {
        if (role.startsWith('syntax-') && isColorRole(role) && syntaxStyles.has(style)) {
          syntaxStyle[role as SyntaxRole] = style;
        } else {
          record({
            code: 'metadata_invalid',
            field: 'syntaxStyle',
            role,
            message: `Invalid syntax style for "${role}".`,
          });
        }
      }
    }

    const nextShape = variant.presets?.shape;
    if (nextShape !== undefined) {
      if (nextShape === 'default' || nextShape === 'sharp' || nextShape === 'round') {
        shape = nextShape;
      } else {
        record({
          code: 'metadata_invalid',
          field: 'presets.shape',
          message: 'Shape must be default, sharp or round.',
        });
      }
    }

    if (variant.material !== undefined) {
      if (variant.material === 'any' || variant.material === 'opaque-only') {
        material = variant.material;
      } else {
        record({
          code: 'metadata_invalid',
          field: 'material',
          message: 'Material must be any or opaque-only.',
        });
      }
    }
  }

  if (errors.length) {
    return refused(...errors);
  }

  // Authored overrides survive inheritance; automatic roles keep following their inputs.
  const base = external?.base ?? builtin?.id ?? schemeDefault;
  const merged = mergeResolvedPalette(external?.colors ?? builtin?.colors, overrides, base);
  if (!merged.ok) {
    return refused(...merged.errors.map((issue) => ({ ...issue, variantId })));
  }

  const roles: Partial<Record<ColorRole | PluginColorRole, ThemeRoleProvenance>> = {};
  const sourceOf = (author: AuthorSource): ThemeRoleProvenance =>
    author.variantId === variantId
      ? { kind: 'authored', ...author }
      : { kind: 'inherited', from: 'variant', ...author };
  const externalSource = (role: ColorRole | PluginColorRole): ThemeRoleProvenance | undefined => {
    if (!external) {
      return undefined;
    }

    const origin = external.report.roles[role];
    return { kind: 'inherited', from: 'theme', themeId: external.id, ...(origin && { origin }) };
  };

  const percent = tintPercentage(base);
  for (const role of COLOR_ROLES) {
    const author = authors[role];
    const source = author
      ? sourceOf(author)
      : ((!external || followsDerivation(external.report.roles[role])
          ? derivedRole(role, merged.colors, percent)
          : undefined) ??
        externalSource(role) ??
        (builtin && ({ kind: 'inherited', from: 'builtin', builtinId: builtin.id } as const)));
    if (source) {
      roles[role] = source;
    }
  }

  for (const role of Object.keys(pluginColors) as PluginColorRole[]) {
    const author = authors[role];
    const source = author ? sourceOf(author) : externalSource(role);
    if (source) {
      roles[role] = source;
    }
  }

  const theme = {
    colors: merged.colors,
    scheme: selected.scheme,
    contrast: selected.contrast ?? 'normal',
  } as const;
  const contrast = validateResolvedPalette(theme);
  const report = compileReport(theme, roles, contrast);
  const identity = {
    id: prefix + selected.id,
    name: selected.name,
    family: { id: family.id, name: family.name },
    owner,
    ...(parentId !== undefined && { parent: parentId }),
    ...(missingParent !== undefined && { missingParent }),
  };
  const definition: CompiledThemeDefinition = {
    ...theme,
    ...identity,
    schemaVersion: THEME_FAMILY_CONTRACT,
    base,
    report,
    pluginColors,
    syntaxStyle,
    presets: { shape },
    material,
  };
  if (contrast.errors.length) {
    // If a saved edit relies on its plugin base for contrast, show the known
    // scheme default until that base returns rather than stale or illegible paint.
    const safe = missingParent && getBuiltinDefinition(schemeDefault);
    return {
      ok: false,
      report,
      draft: definition,
      errors: contrast.errors.map((finding) => ({
        code: 'contrast_failed',
        variantId,
        finding,
        message: finding.message,
      })),
      ...(safe && { fallback: { ...safe, ...identity } }),
    };
  }

  return { ok: true, definition, report };
}
