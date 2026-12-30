import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';

// One column, one scale: the width a field names is the width of its BOX, so that two fields of one width are one width wherever they stand and a
// view lines them up by naming one width instead of counting the buttons a field carries.
// stylelint refuses a literal of the scale (`stylelint.config.mjs`); this holds where the width is written, which a value rule cannot see.

const read = async (relative: string): Promise<string> =>
  readFile(path.join(import.meta.dirname, '..', relative), 'utf8');
const text = {
  TextInput: await read('TextInput/TextInput.module.css'),
  TextArea: await read('TextArea/TextArea.module.css'),
  SecretInput: await read('SecretInput/SecretInput.module.css'),
};

/** The element that carries the box of each part: the input of a text field is its own root. */
const ROOT = { TextInput: '.input', TextArea: '.root', SecretInput: '.root' } as const;

/** The steps each part offers. A secret offers none below `normal`: Show and Replace stand inside its box in every state, and 112 px does not hold them and a field. */
const STEPS = {
  TextInput: {
    short: 'var(--ov-field-width-short)',
    normal: 'var(--ov-field-width-normal)',
    wide: 'var(--ov-field-width-wide)',
  },
  TextArea: {
    short: 'var(--ov-field-width-short)',
    normal: 'var(--ov-field-width-normal)',
    wide: 'var(--ov-field-width-wide)',
  },
  SecretInput: { normal: 'var(--ov-field-width-normal)', wide: 'var(--ov-field-width-wide)' },
} as const;

const attr = (element: string, role: string): string => `${element}[data-ov-width=\'${role}\']`;

describe('the width a field names is the width of its box', () => {
  for (const part of Object.keys(ROOT) as Array<keyof typeof ROOT>) {
    it(`${part}: one step of the scale, on the box`, () => {
      for (const [role, token] of Object.entries(STEPS[part])) {
        expect(declarationsOf(text[part], attr(ROOT[part], role)).width, `${part} ${role}`).toBe(
          token,
        );
      }
    });
  }

  it('is `fill` in every part as the width of the place, never wider than it', () => {
    expect(declarationsOf(text.TextInput, attr('.input', 'fill')).width).toBe('100%');
    expect(declarationsOf(text.TextArea, attr('.root', 'fill')).width).toBe('100%');
    expect(declarationsOf(text.SecretInput, attr('.root', 'fill')).width).toBe('100%');
    expect(declarationsOf(text.TextInput, '.input')['max-width']).toBe('100%');
    expect(declarationsOf(text.TextArea, '.root')['max-width']).toBe('100%');
    expect(declarationsOf(text.SecretInput, '.root')['max-width']).toBe('100%');
  });

  it('is not written on the field inside a part that carries buttons: the field takes what the buttons leave', () => {
    const field = declarationsOf(text.SecretInput, '.input');
    expect(field.flex).toBe('1 1 auto');
    expect(field['min-width']).toBe('0');
    expect(field.width).toBeUndefined();
    // The buttons are the fixed part of the box, so it is the field that gives way and the box that keeps the width it was told.
    expect(declarationsOf(text.SecretInput, ".root > [data-ov-slot='show']").flex).toBe('0 0 auto');
    expect(declarationsOf(text.SecretInput, ".root > [data-ov-slot='action']").flex).toBe(
      '0 0 auto',
    );
    expect(declarationsOf(text.SecretInput, '.room').flex).toBe('0 0 var(--ov-control-height)');
  });

  it('gives a secret of several lines the same box as a text area of the width', () => {
    const multiline = declarationsOf(text.SecretInput, ".root[data-ov-multiline='true']");
    expect(multiline.display).toBe('grid');
    expect(multiline.width).toBeUndefined();
    expect(declarationsOf(text.SecretInput, ".root[data-ov-multiline='true'] > .input").width).toBe(
      '100%',
    );
  });
});
