// The rules of the strip's box that no layout test of jsdom can see: it never sizes from its content. It is a flex item that takes what the row leaves it and no more, so the row's other controls never move for a chip,
// and what does not fit is cut by the box (the strip decides what to show from the box's width, with one observer, and never from what the chips would like).
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import postcss from 'postcss';
import { describe, expect, it } from 'vitest';

const css = await readFile(path.join(import.meta.dirname, 'SourceChips.module.css'), 'utf8');
const declarationsOf = (selector: string) => {
  const declarations: Record<string, string> = {};
  postcss.parse(css).walkRules(selector, (rule) => {
    rule.walkDecls((declaration) => {
      declarations[declaration.prop] = declaration.value;
    });
  });
  return declarations;
};

describe('the box of the strip of sources', () => {
  it('is drawn in the component layer', () => {
    expect(css).toMatch(/@layer ov\.components\s*\{/);
  });

  it('takes the room the row leaves, never sizes from its content, and cuts what does not fit', () => {
    const box = declarationsOf('.box');
    expect(box.flex).toBe('1 1 0');
    expect(box['min-width']).toBe('0');
    expect(box.overflow).toBe('hidden');
  });

  it('keeps every chip on the one line, and caps its width', () => {
    const chip = declarationsOf('.chip');
    expect(chip['white-space']).toBe('nowrap');
    expect(chip.flex).toBe('0 0 auto');
    expect(chip['max-width']).toBe('240px');
  });
});
