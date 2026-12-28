import { COLOR_ROLES, type ColorRole } from '../generated/tokenNames.js';
import { THEME_COLOR_DERIVATIONS } from '../generated/themePalettes.js';
import { checkContrast, type ContrastFinding, type ContrastTheme } from '../../tokens/contrast.js';
import { contrastPairs } from '../../tokens/contrastPairs.js';
import { COLOR_ROLE_DEFAULTS } from '../../tokens/manifest.js';
import { fillDerivedColors, type ColorDerivation } from './deriveColors.js';
import { isThemeColor } from './pluginColor.js';

export type ResolvedColors = Readonly<Record<ColorRole, string>>;
type PartialPalette = Readonly<Partial<ResolvedColors>>;

export type PaletteIssue = {
  [Code in 'role_unknown' | 'role_missing' | 'color_invalid']: {
    readonly code: Code;
    readonly role: string;
    readonly message: string;
  };
}['role_unknown' | 'role_missing' | 'color_invalid'];

export type ResolvedPaletteResult =
  | { readonly ok: true; readonly colors: ResolvedColors }
  | { readonly ok: false; readonly errors: readonly PaletteIssue[] };

const roles = new Set<string>(COLOR_ROLES);
export const colorDerivations: ReadonlyMap<ColorRole, ColorDerivation<ColorRole>> = new Map(
  THEME_COLOR_DERIVATIONS.map((rule) => [rule[0], rule]),
);

export function isColorRole(role: string): role is ColorRole {
  return roles.has(role);
}

/** Resolve a palette with all authored overrides, including any inherited explicit derived paints. */
export function mergeResolvedPalette(
  base: ResolvedColors | undefined,
  overrides: PartialPalette = {},
  baseId = 'void',
): ResolvedPaletteResult {
  const colors = { ...COLOR_ROLE_DEFAULTS, ...base, ...overrides };
  const errors: PaletteIssue[] = [];
  for (const [role, color] of Object.entries(colors)) {
    if (!isColorRole(role)) {
      errors.push({ code: 'role_unknown', role, message: `Unknown color role "${role}".` });
    } else if (!isThemeColor(color)) {
      errors.push({
        code: 'color_invalid',
        role,
        message: `Color role "${role}" requires a 6- or 8-digit hex literal.`,
      });
    }
  }

  // The generated derivations are in dependency order. Every input is either an earlier derivation or a required role.
  for (const role of COLOR_ROLES) {
    if (!Object.hasOwn(colors, role) && !colorDerivations.has(role)) {
      errors.push({ code: 'role_missing', role, message: `Missing color role "${role}".` });
    }
  }

  if (errors.length) {
    return { ok: false, errors };
  }

  const resolved = fillDerivedColors(colors, THEME_COLOR_DERIVATIONS, baseId, overrides, base);
  return { ok: true, colors: resolved };
}

export type ResolvedPaletteContrast = {
  readonly errors: readonly ContrastFinding[];
  readonly warnings: readonly ContrastFinding[];
  readonly info: readonly ContrastFinding[];
};

export function builtinContrast(id: string): 'high' | 'normal' {
  return id.startsWith('high-contrast-') ? 'high' : 'normal';
}

export function validateResolvedPalette(theme: ContrastTheme): ResolvedPaletteContrast {
  const findings = {
    errors: [] as ContrastFinding[],
    warnings: [] as ContrastFinding[],
    info: [] as ContrastFinding[],
  };
  for (const finding of checkContrast(theme, contrastPairs)) {
    (finding.level === 'error'
      ? findings.errors
      : finding.level === 'warning'
        ? findings.warnings
        : findings.info
    ).push(finding);
  }

  return findings;
}
