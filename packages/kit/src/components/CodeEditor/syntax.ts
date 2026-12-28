import { tokenVar } from '../../theme/tokenVar';
import type { EditorSyntaxRole } from './editorState';

// The colours of a language a caller defines. The kit knows no language: a language names a role of the theme for each of its tokens, and the kit gives it the theme's colour for that role, in whichever theme is on.

/** The token of the theme that colours each role. */
export const SYNTAX_ROLES = {
  keyword: tokenVar('--ov-syntax-keyword'),
  string: tokenVar('--ov-syntax-string'),
  number: tokenVar('--ov-syntax-number'),
  comment: tokenVar('--ov-syntax-comment'),
  type: tokenVar('--ov-syntax-type'),
  variable: tokenVar('--ov-syntax-variable'),
  key: tokenVar('--ov-syntax-key'),
  operator: tokenVar('--ov-syntax-operator'),
  annotation: tokenVar('--ov-syntax-annotation'),
  function: tokenVar('--ov-syntax-function'),
} as const satisfies Record<EditorSyntaxRole, string>;

/** One token of a language that is coloured: the name the editor reads it by, and the role of its colour. */
export type SyntaxRule = { readonly token: string; readonly role: EditorSyntaxRole };

/** A rule of the editor's theme. */
export type ThemeRule = {
  readonly token: string;
  readonly foreground: string;
  readonly fontStyle?: string;
};

/** Whether a name is a role of the theme: a language is given by a caller, and a role it names that does not exist is plain text, not an error in the middle of typing. */
export const isSyntaxRole = (name: string): name is EditorSyntaxRole =>
  Object.hasOwn(SYNTAX_ROLES, name);

/** Monaco's token color map ignores alpha. Flatten token colors against the editor paint first. */
export function opaqueTokenColor(color: string, background: string): string {
  if (!/^#[\da-f]{8}$/i.test(color)) {
    return color;
  }

  const alpha = Number.parseInt(color.slice(7), 16) / 255;
  const channels = [1, 3, 5].map((offset) => {
    const foreground = Number.parseInt(color.slice(offset, offset + 2), 16);
    const backdrop = Number.parseInt(background.slice(offset, offset + 2), 16);
    return Math.round(foreground * alpha + backdrop * (1 - alpha))
      .toString(16)
      .padStart(2, '0');
  });

  return `#${channels.join('')}`;
}

/**
 * The rules of the theme for the tokens of a language, in the colours `color` gives the theme that is on (it is called with the reference of a token of the theme, `var(--ov-syntax-keyword)`, and answers its value). A role the theme gives no
 * colour is left out, so that its tokens are plain text.
 */
export function themeRulesOf(
  rules: readonly SyntaxRule[],
  color: (reference: string) => string,
  style?: (role: EditorSyntaxRole) => string,
): readonly ThemeRule[] {
  const found: ThemeRule[] = [];
  for (const { token, role } of rules) {
    const foreground = color(SYNTAX_ROLES[role]);
    if (foreground !== '') {
      const value = style?.(role);
      // Monaco distinguishes an absent style (inherit its default) from an empty style (explicitly plain).
      found.push(
        value
          ? { token, foreground, fontStyle: value === 'normal' ? '' : value }
          : { token, foreground },
      );
    }
  }

  return found;
}
