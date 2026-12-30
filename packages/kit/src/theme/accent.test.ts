import { describe, expect, it } from 'vitest';
import { contrastRatio } from '../../tokens/contrast';
import { THEME_DEFINITIONS } from '../../tokens/themes';
import { accentProperties } from './accent';
import { groundProperties } from './grounds';

const themeOf = (id: string) => THEME_DEFINITIONS.find((theme) => theme.id === id)!;
/** The colors a Mac offers for its accent, in what it draws behind a chosen row. */
const ACCENTS = [
  '#0059D1',
  '#0064E1',
  '#7D2A8E',
  '#D93B86',
  '#C42B2B',
  '#C75E0A',
  '#D09E00',
  '#4DA033',
  '#808080',
];

/** A color with some of the ground in it, as it is painted. */
const painted = (color: string, ground: string): string => {
  const part = color.length === 9 ? Number.parseInt(color.slice(7), 16) / 255 : 1;
  return `#${[1, 3, 5]
    .map((at) => {
      const value = (hex: string) => Number.parseInt(hex.slice(at, at + 2), 16);
      return Math.round(value(color) * part + value(ground) * (1 - part))
        .toString(16)
        .padStart(2, '0');
    })
    .join('')}`;
};

it('stands off the page and its groups in every theme, as the focus ring does', () => {
  for (const theme of THEME_DEFINITIONS.filter(({ id }) => !id.startsWith('high-contrast-'))) {
    const got = new Map(groundProperties(theme));
    const over = theme.colors['fg-over-accent'];
    expect(contrastRatio(over, got.get('accent-fill') ?? ''), theme.id).toBeGreaterThanOrEqual(4.5);
    expect(contrastRatio(over, got.get('accent') ?? ''), theme.id).toBeGreaterThanOrEqual(3);
    for (const ground of ['--_sheet', '--_sheet-group']) {
      const under = got.get(ground) ?? '';
      expect(contrastRatio(got.get('accent') ?? '', under), theme.id).toBeGreaterThanOrEqual(3);
      expect(
        contrastRatio(painted(got.get('focus-ring') ?? '', under), under),
        theme.id,
      ).toBeGreaterThanOrEqual(3);
    }
  }
});

describe('the accent of the system', () => {
  it.each(ACCENTS)('%s: what is chosen has it, and its text reads', (accent) => {
    for (const id of ['system-dark', 'system-light']) {
      const got = accentProperties(id, themeOf(id), accent);
      const fill = got.get('--ov-selection') ?? '';
      expect(contrastRatio(themeOf(id).colors['fg-over-accent'], fill)).toBeGreaterThanOrEqual(4.5);
      expect(got.has('--ov-fg')).toBe(false);
      const grounds = new Map(groundProperties(themeOf(id)));
      const mark = got.get('--ov-accent') ?? '';
      expect(contrastRatio(themeOf(id).colors['fg-over-accent'], mark)).toBeGreaterThanOrEqual(4.5);
      for (const ground of ['--_sheet', '--_sheet-group']) {
        expect(contrastRatio(mark, grounds.get(ground) ?? ''), `${id} mark`).toBeGreaterThanOrEqual(
          3,
        );
      }

      const floating = got.get('--_float-accent') ?? '';
      expect(contrastRatio(themeOf(id).colors['fg-over-accent'], floating)).toBeGreaterThanOrEqual(
        3,
      );
      for (const ground of ['--_float', '--_float-group']) {
        expect(
          contrastRatio(floating, grounds.get(ground) ?? ''),
          `${id} mark on ${ground}`,
        ).toBeGreaterThanOrEqual(3);
      }

      const ring = got.get('--ov-focus-ring') ?? '';
      for (const ground of [
        '--_sheet',
        '--_sheet-group',
        '--_float',
        '--_float-group',
        '--_frame',
      ]) {
        const under = grounds.get(ground) ?? '';
        expect(contrastRatio(painted(ring, under), under), `${id} ring`).toBeGreaterThanOrEqual(3);
      }
    }
  });

  it('changes no theme that has an accent of its own, and takes nothing that is no color', () => {
    expect(accentProperties('void', themeOf('void'), '#7D2A8E').size).toBe(0);
    for (const nonsense of ['', 'red', '#12', 'url(x)', undefined]) {
      expect(accentProperties('system-dark', themeOf('system-dark'), nonsense).size).toBe(0);
    }
  });
});
