// @vitest-environment node
import { describe, expect, it } from 'vitest';
import { THEME_PALETTES } from '../generated/themePalettes.js';
import { mergeResolvedPalette, type ResolvedPaletteResult } from './resolvedPalette.js';

function resolved(result: ResolvedPaletteResult) {
  if (!result.ok) {
    throw new Error(result.errors.map((error) => error.message).join('\n'));
  }

  return result.colors;
}

const voidPalette = THEME_PALETTES.find((palette) => palette.id === 'void')!;

describe('mergeResolvedPalette', () => {
  it.each([
    ['solarized-dark', '#2E0000'],
    ['solarized-light', '#380000'],
  ] as const)(
    'keeps %s built-in paints and their tint share when deriving changed colors',
    (id, tint) => {
      const base = THEME_PALETTES.find((palette) => palette.id === id)!;
      expect(resolved(mergeResolvedPalette(base.colors, {}, id))).toEqual(base.colors);
      const colors = resolved(
        mergeResolvedPalette(base.colors, { 'data-blue': '#FF0000', 'bg-island': '#000000' }, id),
      );
      expect(colors['tint-blue']).toBe(tint);
      expect(colors['status-info-tint']).toBe(tint);
    },
  );

  it('retains curated Solarized Light swatches until their dependencies change', () => {
    const id = 'solarized-light';
    const base = THEME_PALETTES.find((palette) => palette.id === id)!.colors;
    const customized = resolved(
      mergeResolvedPalette(
        base,
        { 'fg-secondary': '#596F61', 'fg-disabled': base['fg-disabled'] },
        id,
      ),
    );
    expect(customized).toMatchObject({
      'ansi-black': base['ansi-black'],
      'data-gray': base['data-gray'],
      'status-running': base['status-running'],
      'graph-edge': '#596F61',
    });

    const recolored = resolved(
      mergeResolvedPalette(
        base,
        { 'fg-disabled': '#777777', 'fg-muted': '#000000', 'icon-success': '#365A3D' },
        id,
      ),
    );
    expect(recolored).toMatchObject({
      'ansi-black': '#777777',
      'data-gray': '#000000',
      'status-running': '#365A3D',
      'tint-gray': '#C5C0B1',
      'status-stopped-tint': '#C5C0B1',
    });
  });

  it('mixes premultiplied alpha for changed default tints without clobbering explicit tints', () => {
    const colors = resolved(
      mergeResolvedPalette(voidPalette.colors, {
        'data-blue': '#FF000080',
        'bg-island': '#00000000',
        'tint-red': '#11223344',
      }),
    );
    expect(colors['tint-blue']).toBe('#FF00001F');
    expect(colors['status-info-tint']).toBe('#FF00001F');
    expect(colors['status-error-tint']).toBe('#11223344');
  });

  it('refuses missing inputs and non-hex overrides before attempting derivations', () => {
    const incomplete = mergeResolvedPalette(undefined, { link: 'white' });
    expect(incomplete).toMatchObject({
      ok: false,
      errors: expect.arrayContaining([
        expect.objectContaining({ code: 'color_invalid', role: 'link' }),
        expect.objectContaining({ code: 'role_missing', role: 'bg-island' }),
      ]),
    });
  });
});
