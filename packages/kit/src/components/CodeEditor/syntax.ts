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
export type ThemeRule = { readonly token: string; readonly foreground: string };

/** Whether a name is a role of the theme: a language is given by a caller, and a role it names that does not exist is plain text, not an error in the middle of typing. */
export const isSyntaxRole = (name: string): name is EditorSyntaxRole => Object.hasOwn(SYNTAX_ROLES, name);

/**
 * The rules of the theme for the tokens of a language, in the colours `color` gives the theme that is on (it is called with the reference of a token of the theme, `var(--ov-syntax-keyword)`, and answers its value). A role the theme gives no
 * colour is left out, so that its tokens are plain text.
 */
export function themeRulesOf(rules: readonly SyntaxRule[], color: (reference: string) => string): readonly ThemeRule[] {
  const found: ThemeRule[] = [];
  for (const { token, role } of rules) {
    const foreground = color(SYNTAX_ROLES[role]);
    if (foreground !== '') {
      found.push({ token, foreground });
    }
  }

  return found;
}
