import { describe, expect, it } from 'vitest';
import { GLYPHS, isIconName, type IconName } from './glyphs';

const names = Object.keys(GLYPHS) as IconName[];

// Bytes of the registry as JSON.
const BUDGET = 40000;

// The only layers that may be filled, by glyph name and layer index: a solid mark, which an outline cannot draw, or a status disc:
// it carries contrast on selected rows. Every other layer is a line.
const FILLED: readonly string[] = [
  'circle-half:1', // the filled right half is what says "partly there"
  'dot:0', // the live mark is a solid dot
  'key-round:1', // Lucide fills the key's pin
  'star-filled:0', // the solid star is the set rating, `star` the unset one
  'status-error:0', // status disc: carries contrast on selected rows
  'status-info:0', // status disc: carries contrast on selected rows
  'status-success:0', // status disc: carries contrast on selected rows
  'status-warning:0', // status disc: carries contrast on selected rows
  'tag:1', // Lucide fills the tag's dot
  'tags:1', // Lucide fills the tags' dot
];

describe('the glyph registry', () => {
  it('is plain data: nothing in it is a function, a markup string or an element', () => {
    expect(JSON.parse(JSON.stringify(GLYPHS))).toEqual(GLYPHS);
    for (const name of names) {
      expect(JSON.stringify(GLYPHS[name]), name).not.toMatch(/[<>]|<svg|<path/);
    }
  });

  it('names a glyph in lower-case words joined by hyphens, a word may end in a digit as the source names it (settings-2)', () => {
    for (const name of names) {
      expect(name).toMatch(/^[a-z]+(?:-[a-z0-9]+)*$/);
    }
  });

  it('draws every glyph on the 24 artboard, in layers of path data with coordinates of at most three decimals', () => {
    for (const name of names) {
      const glyph = GLYPHS[name];
      expect(glyph.box, name).toBe(24);
      expect(glyph.layers.length, name).toBeGreaterThan(0);
      for (const layer of glyph.layers) {
        expect(layer.d, name).toMatch(/^M[MmLlHhVvCcSsQqTtAaZz0-9.,\s-]*$/);
        expect(layer.d, name).not.toMatch(/\d\.\d{4,}/);
      }
    }
  });

  it('merges shapes into one path without a relative moveto: a lower-case m after the start would begin at the end of the previous shape, not at the artboard origin', () => {
    for (const name of names) {
      for (const layer of GLYPHS[name].layers) {
        expect(layer.d, name).not.toMatch(/m/);
      }
    }
  });

  // The width is `STROKE`, applied by whatever draws a layer: a layer that carries a setting of its own would be a second line weight.
  it('gives every line round caps and joins and no setting of its own, so that all draw at STROKE', () => {
    for (const name of names) {
      for (const layer of GLYPHS[name].layers) {
        expect(
          Object.keys(layer).filter((key) => !['d', 'fill', 'stroke', 'cap', 'join'].includes(key)),
          name,
        ).toEqual([]);
        if (layer.stroke === undefined) {
          expect(layer.fill, name).toBeDefined();
          expect(layer.cap, name).toBeUndefined();
          expect(layer.join, name).toBeUndefined();
        } else {
          expect(layer.cap, name).toBe('round');
          expect(layer.join, name).toBe('round');
        }
      }
    }
  });

  it('fills only the solid marks named in FILLED', () => {
    const filled = names.flatMap((name) =>
      GLYPHS[name].layers.flatMap((layer, index) =>
        layer.fill === undefined ? [] : [`${name}:${index}`],
      ),
    );
    expect(filled.sort()).toEqual([...FILLED].sort());
  });

  it('paints in ink, a role of the stylesheet or the white of a status mark', () => {
    const paints = [
      'ink',
      'chevron',
      'run',
      'success',
      'error',
      'info',
      'warning',
      'warning-mark',
      '#FFFFFF',
    ];
    for (const name of names) {
      for (const layer of GLYPHS[name].layers) {
        for (const paint of [layer.fill, layer.stroke]) {
          if (paint !== undefined) {
            expect(paints, name).toContain(paint);
          }
        }
      }
    }
  });

  it('costs one svg and one path per paint: two elements, three for the status glyphs and where a solid mark is a paint of its own', () => {
    const threeElements = [
      'circle-half',
      'key-round',
      'status-error',
      'status-info',
      'status-success',
      'status-warning',
      'tag',
      'tags',
    ];
    for (const name of names) {
      expect(1 + GLYPHS[name].layers.length, name).toBe(threeElements.includes(name) ? 3 : 2);
    }
  });

  it('keeps the eagerly shipped registry within its byte budget', () => {
    let total = 0;
    for (const name of names) {
      const bytes = JSON.stringify(GLYPHS[name]).length;
      expect(bytes, name).toBeLessThanOrEqual(800);
      total += bytes;
    }

    expect(total).toBeLessThanOrEqual(BUDGET);
  });

  it('guards a name from outside: true for every glyph, false for anything else', () => {
    for (const name of names) {
      expect(isIconName(name), name).toBe(true);
    }

    for (const name of ['', 'constructor', '__proto__', 'unknown-glyph']) {
      expect(isIconName(name), name).toBe(false);
    }
  });
});
