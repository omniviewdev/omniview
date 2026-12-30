import { readFile } from 'node:fs/promises';
import path from 'node:path';
import { describe, expect, it } from 'vitest';
import { cssRules, declarationsOf } from '../../../scripts/cssRules.ts';

const css = await readFile(path.join(import.meta.dirname, 'Field.module.css'), 'utf8');
const rule = (selector: string) => declarationsOf(css, selector);
const ROW = ".root[data-ov-layout='row']";

// The row layout (design 16 S126, S127): the mock's `.setting-row--setting` (base.css 1527 to 1541) with the settings page's own overrides (the 20 px gutter,
// the glyph of the lane hung in it, the slot of 24 px, the title of a row that cannot change: shell-page-settings.css 35 to 42). The old two layouts are
// judged by Field.test.tsx; these are the rules that are the row's alone.
describe('the stylesheet of the row layout', () => {
  it('leaves a gutter of 20 px at the start, in which the glyph of the lane hangs, so that every message starts where the title starts', () => {
    expect(rule(ROW)['padding-inline-start']).toBe('var(--ov-spacing-20)');
    expect(rule(`${ROW} .lane`).position).toBe('relative');
    const glyph = rule(`${ROW} .lane > svg`);
    expect(glyph.position).toBe('absolute');
    expect(glyph['inset-inline-start']).toBe('calc(-1 * var(--ov-spacing-20))');
    expect(glyph['inset-block-start']).toBe('0');
  });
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

  it('reserves the trailing slot at 24 by 24 px with 2 px above and below, in every state, so that what it comes to hold moves nothing', () => {
    const slot = rule('.trailing');
    expect(slot.display).toBe('flex');
    expect(slot.flex).toBe('0 0 24px');
    expect(slot.width).toBe('24px');
    expect(slot.height).toBe('24px');
    expect(slot['margin-block']).toBe('var(--ov-spacing-2)');
    expect(slot['align-items']).toBe('center');
    expect(slot['justify-content']).toBe('center');
  });

  it('keeps the focus ring of what the slot holds inside the slot: the row has no room beyond its end (shell-page-settings.css 40)', () => {
    expect(rule(`${ROW} .trailing > :focus-visible`)['outline-offset']).toBe(
      'calc(-1 * var(--ov-focus-ring-width))',
    );
  });

  it('writes no colour of its own, no z-index and no animation of geometry', () => {
    const own = cssRules(css).filter(
      (entry) =>
        entry.selector.includes(ROW) ||
        /^\.(?:text|control|trailing)\b/.test(entry.selector) ||
        entry.selector.includes('.text >') ||
        entry.selector.includes('.trailing >'),
    );
    expect(own.length).toBeGreaterThanOrEqual(9);
    for (const entry of own) {
      for (const [property, value] of Object.entries(entry.declarations)) {
        if (property.endsWith('color')) {
          expect(value, `${entry.selector} ${property}`).toMatch(/^var\(--ov-[a-z0-9-]+\)$/);
        }

        expect(property, entry.selector).not.toMatch(/^(?:z-index|transition|animation)/);
      }
    }
  });
});

const LINE = ".root[data-ov-layout='line']";

// The line layout: the label at the start and the control at the end of one line, centred on it. The Graph page's filter pane had a settings row there, whose
// held slot of 32 px kept the switch from the end of the line and whose top alignment put it 4 px under the centre of its label.
describe('the stylesheet of the line layout', () => {
  it('is one flex line that centres both ends on it, as wide as its place and 24 px high at least', () => {
    const root = rule(LINE);
    expect(root.display).toBe('flex');
    expect(root['align-items']).toBe('center');
    expect(root['justify-content']).toBe('space-between');
    expect(root.width).toBe('100%');
    expect(root['min-height']).toBe('var(--ov-height-24)');
    expect(root['box-sizing']).toBe('border-box');
    expect(root.flex).toBe('0 0 auto');
  });

  it('lets the label take what the control leaves and wrap, and keeps the size of the control', () => {
    const label = rule(`${LINE} > .label`);
    expect(label.flex).toBe('1 1 auto');
    expect(label['min-width']).toBe('0');
    expect(label['overflow-wrap']).toBe('anywhere');
    expect(rule(`${LINE} > :not(.label)`).flex).toBe('none');
  });

  it('holds no gutter, no padding and no slot: the line starts and ends where its place does', () => {
    const root = rule(LINE);
    expect(root['padding-inline-start']).toBeUndefined();
    expect(root['padding-block']).toBeUndefined();
    expect(root.padding).toBeUndefined();
  });
});
