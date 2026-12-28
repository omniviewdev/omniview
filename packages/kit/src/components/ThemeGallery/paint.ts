import { COLOR_ROLES, type ColorRole, type ThemeScheme } from '../../generated/tokenNames';
import {
  THEME_PALETTES,
  THEME_RADII,
  THEME_SURFACE_FILLS,
  THEME_TOKEN_PREFIX,
} from '../../generated/themePalettes';
import type { CompiledThemeDefinition } from '../../theme/compiler';
import { isThemeColor } from '../../theme/pluginColor';
import { renderThemeRule } from '../../theme/renderThemeRule';

/** A resolved palette can be previewed before passing admission checks. */
export type ThemeGalleryDefinition = Pick<CompiledThemeDefinition, 'scheme' | 'colors'> & {
  readonly contrast?: CompiledThemeDefinition['contrast'] | undefined;
  readonly syntaxStyle?: CompiledThemeDefinition['syntaxStyle'] | undefined;
  readonly presets?: CompiledThemeDefinition['presets'] | undefined;
};

const groups = [['colors', COLOR_ROLES]] as const;
const radii = Object.entries(THEME_RADII);
const fallback = {
  dark: THEME_PALETTES[0].colors,
  light: THEME_PALETTES.find((theme) => theme.id === 'light')!.colors,
} satisfies Record<ThemeScheme, ThemeGalleryDefinition['colors']>;

export function galleryPaint(
  id: string,
  { scheme, colors, presets, contrast = 'normal' }: ThemeGalleryDefinition,
): string {
  const mode = scheme === 'light' ? 'light' : 'dark';
  // Only literal colors enter CSS. A malformed entry cannot publish a rule or borrow the installed paint.
  let safe: Record<ColorRole, string> | undefined;
  for (const role of COLOR_ROLES) {
    if (!isThemeColor(colors[role])) {
      (safe ??= { ...colors })[role] = fallback[mode][role];
    }
  }

  // Don't inherit the installed theme's optional radius preset.
  const scale = presets?.shape === 'sharp' ? 0.5 : presets?.shape === 'round' ? 1.5 : 1;
  const properties = new Map(
    radii.map(([role, radius]) => [`${THEME_TOKEN_PREFIX}radius-${role}`, `${radius * scale}px`]),
  );
  const rule = renderThemeRule(
    { id, scheme: mode, contrast, colors: safe ?? colors },
    groups,
    THEME_SURFACE_FILLS,
    THEME_TOKEN_PREFIX,
    false,
    true,
    properties,
    true,
  );
  return `@layer ov.tokens {\n${rule}\n}`;
}
