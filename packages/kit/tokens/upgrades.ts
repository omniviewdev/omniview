import { fillDerivedColors } from '../src/theme/deriveColors.ts';
import { COLOR_DERIVATIONS, COLOR_ROLE_DEFAULTS, type ColorRole, type Contract2Role } from './manifest.ts';

/** The contract 2 names are accepted as input only. No legacy names reach a resolved palette. */
export const THEME_FAMILY_ROLE_ALIASES = {
  'chart-purple': 'data-purple',
  'chart-teal': 'data-cyan',
} as const satisfies Record<Exclude<Contract2Role, ColorRole>, ColorRole>;

export type AddedThemeColors = Readonly<Partial<Record<Exclude<ColorRole, Contract2Role>, string>>>;

/** Upgrade a complete contract 2 palette, preserving authored paint before deriving missing roles. */
export function upgradeContract2Colors(
  colors: Readonly<Record<Contract2Role, string>>,
  baseId: string,
  addedColors?: AddedThemeColors,
): Record<ColorRole, string> {
  const { 'chart-purple': purple, 'chart-teal': cyan, ...original } = colors;
  const canonical: Partial<Record<ColorRole, string>> = Object.assign(original, COLOR_ROLE_DEFAULTS);
  canonical[THEME_FAMILY_ROLE_ALIASES['chart-purple']] = purple;
  canonical[THEME_FAMILY_ROLE_ALIASES['chart-teal']] = cyan;
  return fillDerivedColors(Object.assign(canonical, addedColors), COLOR_DERIVATIONS, baseId);
}
