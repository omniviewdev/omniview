import { THEME_FAMILY_CONTRACT } from '../../tokens/family';
import { COLOR_ROLES } from '../generated/tokenNames';
import { THEME_RADII, THEME_SURFACE_FILLS, THEME_TOKEN_PREFIX } from '../generated/themePalettes';
import type { CompiledThemeDefinition } from './compiler';
import { isThemeColor, pluginColorProperty } from './pluginColor';
import { renderThemeRule } from './renderThemeRule';
import { isColorRole, mergeResolvedPalette, validateResolvedPalette } from './resolvedPalette';
import { THEME_SYNTAX_STYLES } from './syntaxStyles';

export type ThemeContrastDiagnostic = {
  readonly id: string;
  readonly level: 'error' | 'warning' | 'info';
  readonly min: number | null;
  readonly measured: number | null;
  readonly message: string;
};

export type ThemeAdmissionIssue =
  | {
      readonly code:
        | 'duplicate_id'
        | 'id_invalid'
        | 'schema_unsupported'
        | 'stylesheets_unavailable';
    }
  | { readonly code: 'color_invalid' | 'role_unknown' | 'role_missing'; readonly role: string }
  | { readonly code: 'metadata_invalid'; readonly field: string; readonly role?: string }
  | {
      readonly code: 'contrast_failed';
      readonly report: Readonly<
        Record<'errors' | 'warnings' | 'info', readonly ThemeContrastDiagnostic[]>
      >;
    };

type Refused = { readonly ok: false; readonly issues: readonly ThemeAdmissionIssue[] };
export type ThemePaint = {
  readonly ok: true;
  readonly css: string;
  readonly contrast: CompiledThemeDefinition['contrast'];
  readonly material: CompiledThemeDefinition['material'];
};

const syntaxStyles = new Set<string>(THEME_SYNTAX_STYLES);
const groups = [['colors', COLOR_ROLES]] as const;
const radii = Object.entries(THEME_RADII);

const refuse = (issue: ThemeAdmissionIssue): Refused => ({ ok: false, issues: [issue] });

function addPluginColor(
  properties: Map<string, string>,
  role: string,
  color: string | undefined,
): ThemeAdmissionIssue | undefined {
  const dot = role.indexOf('.');
  const property =
    dot < 0 ? undefined : pluginColorProperty(role.slice(0, dot), role.slice(dot + 1));
  if (!property) {
    return { code: 'role_unknown', role };
  }

  if (!isThemeColor(color)) {
    return { code: 'color_invalid', role };
  }

  properties.set(property, color);
  return undefined;
}

type PaintDefinition = Pick<
  CompiledThemeDefinition,
  | 'id'
  | 'schemaVersion'
  | 'scheme'
  | 'colors'
  | 'pluginColors'
  | 'syntaxStyle'
  | 'presets'
  | 'material'
  | 'contrast'
>;

export function compileDefinition(
  definition: PaintDefinition,
  admitted = false,
): ThemePaint | Refused {
  const {
    id,
    scheme,
    syntaxStyle,
    presets: { shape },
    material,
    contrast,
  } = definition;
  if (definition.schemaVersion !== THEME_FAMILY_CONTRACT) {
    return refuse({ code: 'schema_unsupported' });
  }

  if (scheme !== 'dark' && scheme !== 'light') {
    return refuse({ code: 'metadata_invalid', field: 'scheme' });
  }

  if (shape !== 'default' && shape !== 'sharp' && shape !== 'round') {
    return refuse({ code: 'metadata_invalid', field: 'shape' });
  }

  if (material !== 'any' && material !== 'opaque-only') {
    return refuse({ code: 'metadata_invalid', field: 'material' });
  }

  if (contrast !== 'normal' && contrast !== 'high') {
    return refuse({ code: 'metadata_invalid', field: 'contrast' });
  }

  // A public register() caller may supply its own definition. The family
  // replacement path passes the private result of the pure compiler instead.
  let colors = definition.colors;
  if (!admitted) {
    const palette = mergeResolvedPalette(undefined, colors);
    if (!palette.ok) {
      return { ok: false, issues: palette.errors };
    }

    colors = palette.colors;
    const report = validateResolvedPalette({ scheme, colors, contrast });
    if (report.errors.length) {
      return refuse({ code: 'contrast_failed', report });
    }
  }

  const properties = new Map<string, string>();
  for (const [role, color] of Object.entries(definition.pluginColors)) {
    const issue = addPluginColor(properties, role, color);
    if (issue) {
      return refuse(issue);
    }
  }

  const resets = new Map<string, string>();
  for (const property of properties.keys()) {
    resets.set(property, 'initial');
  }

  for (const [role, style] of Object.entries(syntaxStyle ?? {})) {
    if (!role.startsWith('syntax-') || !isColorRole(role) || !syntaxStyles.has(style)) {
      return refuse({ code: 'metadata_invalid', field: 'syntaxStyle', role });
    }

    const property = `${THEME_TOKEN_PREFIX}${role}-style`;
    properties.set(property, style);
    resets.set(property, 'initial');
  }

  if (shape !== 'default') {
    const scale = shape === 'sharp' ? 0.5 : 1.5;
    for (const [role, radius] of radii) {
      const property = `${THEME_TOKEN_PREFIX}radius-${role}`;
      properties.set(property, `${radius * scale}px`);
      resets.set(property, `${radius}px`);
    }
  }

  const forceOpaque = contrast === 'high' || material === 'opaque-only';
  const rule = renderThemeRule(
    { id, scheme, colors, contrast },
    groups,
    THEME_SURFACE_FILLS,
    THEME_TOKEN_PREFIX,
    false,
    forceOpaque,
    properties,
    true,
  );
  // A nested palette must not inherit another theme's optional paint or geometry.
  const reset = resets.size
    ? `  :where([data-ov-theme]) {\n${Array.from(resets, ([key, value]) => `    ${key}: ${value};`).join('\n')}\n  }\n`
    : '';
  return { ok: true, css: `@layer ov.tokens {\n${reset}${rule}\n}`, material, contrast };
}
