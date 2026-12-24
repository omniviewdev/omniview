import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';

const css = await readFile(path.join(import.meta.dirname, 'Field.module.css'), 'utf8');

// A label is the words of whoever wrote the form, and a plugin writes its own: up to 64 characters that need not have a break. The label's track is 96 to 140 px, so a label that cannot break
// runs out of it, under the control and past the edge of the form, and what holds the form scrolls sideways. These are the rules of the label in every layout; the engines' layout of them is judged
// by the form probe and by the pages that draw a plugin's words.
describe('the stylesheet of the label', () => {
  it('breaks a word that is longer than its track where it must, and may shrink below the width of that word, in every layout', () => {
    const label = declarationsOf(css, '.label');
    expect(label['overflow-wrap']).toBe('anywhere');
    expect(label['min-width']).toBe('0');
  });
});
