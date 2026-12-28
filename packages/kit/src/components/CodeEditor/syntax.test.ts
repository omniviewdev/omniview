import { describe, expect, it } from 'vitest';
import { THEME_DEFINITIONS } from '../../../tokens/themes.ts';
import type { EditorSyntaxRole } from './editorState';
import {
  isSyntaxRole,
  opaqueTokenColor,
  SYNTAX_ROLES,
  themeRulesOf,
  type SyntaxRule,
} from './syntax';

it('preserves translucent syntax against the editor surface when Monaco discards alpha', () => {
  expect(opaqueTokenColor('#FF000080', '#0000FF')).toBe('#80007f');
  expect(opaqueTokenColor('#FF000000', '#0000FF')).toBe('#0000ff');
  expect(opaqueTokenColor('#FF0000', '#0000FF')).toBe('#FF0000');
});

// A language names a role of the theme for each of its tokens, and the editor gives it the colour that the theme which is on holds for the role: in each of the nine themes, and again when the person changes theme.

const ROLES = Object.keys(SYNTAX_ROLES) as EditorSyntaxRole[];
const EVERY_ROLE: readonly SyntaxRule[] = ROLES.map((role) => ({ token: `${role}.ov1`, role }));

/** What `getComputedStyle` answers for the theme `id`: the value of the token a reference (`var(--ov-syntax-keyword)`) names. */
function colorsOf(id: string): (reference: string) => string {
  const theme = THEME_DEFINITIONS.find((one) => one.id === id);
  return (reference) =>
    (theme?.colors as Readonly<Record<string, string>> | undefined)?.[
      reference.slice('var(--ov-'.length, -1)
    ] ?? '';
}

describe('the roles of a language', () => {
  it('are the ten syntax tokens of the theme, and no others', () => {
    expect(ROLES.toSorted()).toEqual([
      'annotation',
      'comment',
      'function',
      'key',
      'keyword',
      'number',
      'operator',
      'string',
      'type',
      'variable',
    ]);
    for (const role of ROLES) {
      expect(SYNTAX_ROLES[role]).toBe(`var(--ov-syntax-${role})`);
    }
  });

  it('are known by name, and a word that is no role (nor a member of every object) is not one', () => {
    expect(ROLES.every((role) => isSyntaxRole(role))).toBe(true);
    expect(isSyntaxRole('sparkle')).toBe(false);
    expect(isSyntaxRole('toString')).toBe(false);
  });

  it.each(THEME_DEFINITIONS.map((theme) => theme.id))(
    'each has a colour in the theme %s, the one the theme holds for it',
    (id) => {
      const rules = themeRulesOf(EVERY_ROLE, colorsOf(id));
      const theme = THEME_DEFINITIONS.find((one) => one.id === id);

      expect(rules.map((rule) => rule.token)).toEqual(EVERY_ROLE.map((rule) => rule.token));
      for (const { token, foreground } of rules) {
        const role = token.split('.')[0] as EditorSyntaxRole;
        expect(foreground, `${role} in ${id}`).toBe(
          (theme?.colors as Readonly<Record<string, string>> | undefined)?.[`syntax-${role}`],
        );
        expect(foreground, `${role} in ${id}`).toMatch(/^#[0-9a-f]{6}$/iu);
      }
    },
  );
});

describe('the colours of a language in the dark and in the light theme', () => {
  const dark = themeRulesOf(EVERY_ROLE, colorsOf('dark'));
  const light = themeRulesOf(EVERY_ROLE, colorsOf('light'));
  const of = (
    rules: ReadonlyArray<{ readonly token: string; readonly foreground: string }>,
    role: string,
  ) => rules.find((rule) => rule.token === `${role}.ov1`)?.foreground;

  it('are the colours of each theme, so that the same token is drawn in the ink of the theme that is on', () => {
    for (const role of [
      'keyword',
      'string',
      'number',
      'comment',
      'function',
      'annotation',
      'key',
    ]) {
      expect(of(dark, role), role).not.toBe(of(light, role));
    }

    expect(of(dark, 'keyword')).toBe('#CF8E6D');
    expect(of(light, 'keyword')).toBe('#0033B3');
  });

  it('follow the theme as it changes: the rules are made again from what the theme that is on holds', () => {
    let on = 'dark';
    const read = (reference: string) => colorsOf(on)(reference);
    const before = themeRulesOf(EVERY_ROLE, read);
    on = 'light';
    const after = themeRulesOf(EVERY_ROLE, read);

    expect(before).toEqual(dark);
    expect(after).toEqual(light);
  });

  it('draw a role the theme has no colour for as plain text, and the others as they are', () => {
    const rules = themeRulesOf(EVERY_ROLE, (reference) =>
      reference === SYNTAX_ROLES.keyword ? '' : colorsOf('dark')(reference),
    );

    expect(rules.map((rule) => rule.token)).not.toContain('keyword.ov1');
    expect(rules).toHaveLength(EVERY_ROLE.length - 1);
  });

  it('applies combined styles, clears an inherited style, and leaves an absent style to Monaco', () => {
    const styles = { keyword: 'bold italic', comment: 'normal' };
    const rules = themeRulesOf(
      EVERY_ROLE,
      colorsOf('void'),
      (role) => styles[role as keyof typeof styles] ?? '',
    );
    expect(rules.find((rule) => rule.token === 'keyword.ov1')?.fontStyle).toBe('bold italic');
    expect(rules.find((rule) => rule.token === 'comment.ov1')?.fontStyle).toBe('');
    expect(rules.find((rule) => rule.token === 'number.ov1')).not.toHaveProperty('fontStyle');
  });
  it('are rules for the tokens of the language and for no other', () => {
    expect(themeRulesOf([{ token: 'word.ov7', role: 'keyword' }], colorsOf('dark'))).toEqual([
      { token: 'word.ov7', foreground: '#CF8E6D' },
    ]);
    expect(themeRulesOf([], colorsOf('dark'))).toEqual([]);
  });
});
