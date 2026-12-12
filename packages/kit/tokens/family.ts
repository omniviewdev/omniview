import type { THEMES } from '../src/generated/tokenNames.ts';
import type { ThemeSyntaxStyle } from '../src/theme/syntaxStyles.ts';
import { CONTRACT_VERSION } from './manifest.ts';
import type { ColorRole, Contract2Role } from './manifest.ts';
import type { ThemeScheme } from './schema.ts';
import type { THEME_FAMILY_ROLE_ALIASES } from './upgrades.ts';

export { THEME_SYNTAX_STYLES } from '../src/theme/syntaxStyles.ts';
export type { ThemeSyntaxStyle } from '../src/theme/syntaxStyles.ts';
export { THEME_FAMILY_ROLE_ALIASES } from './upgrades.ts';

export const THEME_FAMILY_SCHEMA_ID = 'https://omniview.dev/schema/theme/v1.json';
export const THEME_FAMILY_FORMAT = 'omniview.theme/v1';
export const THEME_FAMILY_LEGACY_CONTRACT = 2;
export const THEME_FAMILY_CONTRACT = CONTRACT_VERSION;

export const THEME_CONTRASTS = ['normal', 'high'] as const;
export const THEME_MATERIALS = ['any', 'opaque-only'] as const;
export const THEME_SHAPES = ['default', 'sharp', 'round'] as const;

export type ThemeContrast = (typeof THEME_CONTRASTS)[number];
export type ThemeMaterial = (typeof THEME_MATERIALS)[number];
export type ThemeShape = (typeof THEME_SHAPES)[number];
export type SyntaxRole = Extract<ColorRole, `syntax-${string}`>;
export type ThemeColorInput = `#${string}` | `{palette.${string}}`;

type RoleAliases = typeof THEME_FAMILY_ROLE_ALIASES;
type RoleInputs<Role extends string, Value = ThemeColorInput> = Readonly<Partial<Record<Role, Value>>>;
type AlternateColor<Alias extends keyof RoleAliases> =
  | (RoleInputs<Alias> & RoleInputs<RoleAliases[Alias], never>)
  | (RoleInputs<RoleAliases[Alias]> & RoleInputs<Alias, never>);

type ColorsByContract = {
  [THEME_FAMILY_LEGACY_CONTRACT]: RoleInputs<Contract2Role> & RoleInputs<Exclude<ColorRole, Contract2Role>, never>;
  [THEME_FAMILY_CONTRACT]: RoleInputs<ColorRole> & AlternateColor<'chart-purple'> & AlternateColor<'chart-teal'>;
};
type FamilyContract = keyof ColorsByContract;

/** Authoring shapes, not validation. The schema and host check syntax, limits and references. */
export type ThemeFamilyInput = {
  [Contract in FamilyContract]: {
    readonly $schema?: typeof THEME_FAMILY_SCHEMA_ID;
    readonly schema: typeof THEME_FAMILY_FORMAT;
    readonly contract: Contract;
    readonly id: string;
    readonly name: string;
    readonly description?: string;
    readonly author?: { readonly name: string; readonly url?: `https://${string}` };
    readonly palette?: Readonly<Record<string, `#${string}`>>;
    readonly variants: ReadonlyArray<ThemeFamilyVariantInput<Contract>>;
  };
}[FamilyContract];

type BuiltinTheme = (typeof THEMES)[number];
type VariantInheritance = {
  [Scheme in ThemeScheme]: {
    readonly scheme: Scheme;
    /** A theme-qualified parent is allowed only in a personal theme. */
    readonly extends?:
      | `builtin:${Extract<BuiltinTheme, { scheme: Scheme }>['id']}`
      | `variant:${string}`
      | `theme:plugin:${string}/${string}/${string}`;
  };
}[ThemeScheme];

export type ThemeFamilyVariantInput<Contract extends FamilyContract = FamilyContract> = VariantInheritance & {
  readonly id: string;
  readonly name: string;
  readonly colors?: ColorsByContract[Contract];
  readonly contrast?: ThemeContrast;
  readonly syntaxStyle?: Readonly<Partial<Record<SyntaxRole, ThemeSyntaxStyle>>>;
  readonly presets?: { readonly shape?: ThemeShape };
  readonly material?: ThemeMaterial;
  /** Color overrides by plugin ID, then role ID. */
  readonly pluginColors?: Readonly<Record<string, Readonly<Record<string, ThemeColorInput>>>>;
};
