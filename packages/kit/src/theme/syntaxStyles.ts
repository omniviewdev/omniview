export const THEME_SYNTAX_STYLES = [
  'normal',
  'italic',
  'bold',
  'underline',
  'bold italic',
  'bold underline',
  'italic underline',
  'bold italic underline',
] as const;

export type ThemeSyntaxStyle = (typeof THEME_SYNTAX_STYLES)[number];
