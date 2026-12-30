export { compileThemeVariant } from './theme/compiler.js';
export { applyFirstThemePaint } from './theme/firstPaint.js';
export type { FirstThemePaint, FirstThemePaintInput } from './theme/firstPaint.js';
export type {
  CompiledThemeDefinition,
  EffectiveThemeDefinition,
  CompileThemeFamily,
  PluginColorRole,
  ThemeCompileContext,
  ThemeCompileError,
  ThemeCompileReport,
  ThemeCompileResult,
  ThemeRoleProvenance,
} from './theme/compiler.js';
export {
  THEME_FAMILY_CONTRACT,
  THEME_FAMILY_FORMAT,
  THEME_FAMILY_SCHEMA_ID,
  THEME_SYNTAX_STYLES,
} from '../tokens/family.js';
export { COLOR_ROLE_GROUPS, isThemeColorRole } from '../tokens/manifest.js';
export { isThemeColor } from './theme/pluginColor.js';
export { isSystemTheme } from './theme/systemThemes.js';
export type {
  SyntaxRole,
  ThemeColorInput,
  ThemeContrast,
  ThemeFamilyInput,
  ThemeFamilyVariantInput,
  ThemeMaterial,
  ThemeShape,
  ThemeSyntaxStyle,
} from '../tokens/family.js';
export { checkContrast, inspectContrastPair } from '../tokens/contrast.js';
export type {
  ContrastFinding,
  ContrastPair,
  ContrastPolicy,
  ContrastTheme,
} from '../tokens/contrast.js';
export { contrastPairs } from '../tokens/contrastPairs.js';
export type { ColorRole, ThemeScheme } from './generated/tokenNames.js';
