import { describe, expect, it } from 'vitest';
import { contrastRatio } from '../../tokens/contrast';
import { THEME_DEFINITIONS } from '../../tokens/themes';
import { chosenProperties } from './chosen';
import glass from './glass.fixture.json';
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
      const got = chosenProperties(id, themeOf(id), accent);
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
    expect(chosenProperties('void', themeOf('void'), '#7D2A8E').size).toBe(0);
    for (const nonsense of ['', 'red', '#12', 'url(x)', undefined]) {
      expect(chosenProperties('system-dark', themeOf('system-dark'), nonsense).size).toBe(0);
    }
  });

  it('keeps its ring seen on the frame over every desktop, however much of it a person lets through', () => {
    for (const id of ['system-dark', 'system-light']) {
      const theme = themeOf(id);
      const desktops = Object.values(glass.tints).flatMap((tint) => [
        ...tint[theme.scheme].front,
        ...tint[theme.scheme].behind,
      ]);
      for (const accent of ACCENTS) {
        for (const transparency of [5, 30, 80, 100]) {
          const got = chosenProperties(id, theme, accent, transparency);
          const ring = got.get('--ov-focus-ring') ?? '';
          for (const desktop of desktops) {
            const frame = painted(got.get('--_frame-tinted') ?? '', desktop);
            expect(
              contrastRatio(painted(ring, frame), frame),
              `${id} ${accent} at ${transparency} over ${desktop}`,
            ).toBeGreaterThanOrEqual(3);
          }
        }
      }
    }
  });
});

describe('the transparency that a person chose', () => {
  it('changes the frame of every theme but those of high contrast, and of the page no more than the tones that stand in both', () => {
    for (const theme of THEME_DEFINITIONS) {
      const contrast = theme.id.startsWith('high-contrast-') ? ('high' as const) : undefined;
      const changed = chosenProperties(theme.id, { ...theme, contrast }, undefined, 100);
      if (contrast === 'high') {
        expect(changed.size).toBe(0);
        continue;
      }

      expect(changed.has('--_frame-tinted'), theme.id).toBe(true);
      for (const name of changed.keys()) {
        expect(name, theme.id).toMatch(
          /^--_frame-|^--ov-(?:focus-ring|(?:fg|icon)-disabled|(?:info|success|warning|error)-bg|link)$|^--_(?:sheet|float)-(?:link|(?:success|warning|error)-fg)$/,
        );
      }
    }
  });

  it('is the theme’s own where nobody chose', () => {
    expect(chosenProperties('void', themeOf('void'), undefined, undefined).size).toBe(0);
  });
});
