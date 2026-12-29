import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { declarationsOf } from '../../../scripts/cssRules.ts';

const css = await readFile(path.join(import.meta.dirname, 'Field.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);
const ROW = ".root[data-ov-layout='row']";

// The row layout (design 16 S126, S127): the mock's `.setting-row--setting` (base.css 1527 to 1541) with the settings page's own overrides (the 20 px gutter,
// the glyph of the lane hung in it, the slot of 24 px, the title of a row that cannot change: shell-page-settings.css 35 to 42). The old two layouts are
// judged by Field.test.tsx; these are the rules that are the row's alone.
describe('the stylesheet of the row layout', () => {
  it('is as wide as its place and as tall as its content, whatever the container does with a flex item: it never grows, so a list that is taller than its rows stretches none', () => {
    const root = rule(ROW);
    expect(root.flex).toBe('0 0 auto');
    expect(root.width).toBe('100%');
  });

  it('gives a select in the control column the 200 px the mock gives it in a row: its own minimum names a percentage that a column as wide as its contents cannot resolve', () => {
    expect(
      rule(`${ROW} .control > [data-ov-part='select'][data-ov-width='normal']`)['min-width'],
    ).toBe('200px');
  });

  it('keeps the focus ring of what the slot holds inside the slot: the row has no room beyond its end (shell-page-settings.css 40)', () => {
    expect(rule(`${ROW} .trailing > :focus-visible`)['outline-offset']).toBe('-2px');
  });
});
