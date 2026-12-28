// The rules of the strip's box that no layout test of jsdom can see: it never sizes from its content. It is a flex item that takes what the row leaves it and no more, so the row's other controls never move for a chip,
// and what does not fit is cut by the box (the strip decides what to show from the box's width, with one observer, and never from what the chips would like).
import { readFile } from 'node:fs/promises';
import path from 'node:path';
import postcss from 'postcss';
import { describe, expect, it } from 'vitest';
import { CHIP_CHROME, CHIP_MAX, MARK_WIDTH } from './fit';

const css = await readFile(path.join(import.meta.dirname, 'SourceChips.module.css'), 'utf8');
const tokens = await readFile(path.join(import.meta.dirname, '../../generated/tokens.css'), 'utf8');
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

// The strip decides chips or summary from sizes it adds up in `fit.ts` before a chip is drawn; the chip is drawn from this stylesheet. The two are separate numbers, and nothing in a layout-less test ties them:
// a chip that is wider than the strip thinks overflows the box and is cut without the strip switching to its summary. Each number of `fit.ts` is read here from the stylesheet's own rules.
describe('the sizes the strip adds up (fit.ts) and the sizes the stylesheet draws', () => {
  /** The px a length is: a `px` number, or a token that the generated tokens say in px. */
  const px = (length: string | undefined): number => {
    const token = /^var\((--[\w-]+)\)$/.exec(length ?? '')?.[1];
    const value =
      token === undefined ? length : new RegExp(`${token}:\\s*([^;]+);`).exec(tokens)?.[1]?.trim();
    const match = /^(\d+(?:\.\d+)?)px$/.exec(value ?? '');
    if (match?.[1] === undefined) {
      throw new Error(`"${length ?? ''}" is not a length in px`);
    }

    return Number(match[1]);
  };

  /** The right and the left side of a padding shorthand of one, two, three or four lengths. */
  const insets = (
    shorthand: string | undefined,
  ): { readonly right: string; readonly left: string } => {
    const [top = '', right = top, , left = right] = (shorthand ?? '').split(/\s+/);
    return { right, left };
  };

  const chip = declarationsOf('.chip');
  const swatch = declarationsOf('.chip::before');

  it('draws a chip with the chrome that the strip counts: the edge and the inset on both sides, the swatch and its gap', () => {
    const edge = px(chip.border?.split(/\s+/)[0]);
    const { right, left } = insets(chip.padding);
    expect(
      2 * edge + px(left) + px(right) + px(swatch.flex?.split(/\s+/).at(-1)) + px(chip.gap),
    ).toBe(CHIP_CHROME);
  });

  it('draws the swatch as wide as the space it is given, so that the chrome is what it says', () => {
    expect(px(swatch.width)).toBe(px(swatch.flex?.split(/\s+/).at(-1)));
  });

  it('draws the glyph of a state with the width that the strip counts, and the gap before it', () => {
    expect(px(declarationsOf('.mark').flex?.split(/\s+/).at(-1)) + px(chip.gap)).toBe(MARK_WIDTH);
  });

  it('cuts a chip at the width the strip caps it at', () => {
    expect(px(chip['max-width'])).toBe(CHIP_MAX);
  });
});
