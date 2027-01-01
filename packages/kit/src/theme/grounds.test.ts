import { describe, expect, it } from 'vitest';
import { contrastRatio } from '../../tokens/contrast';
import { THEME_DEFINITIONS } from '../../tokens/themes';
import { groundProperties } from './grounds';

const themes = THEME_DEFINITIONS.map((theme) => ({
  ...theme,
  contrast: theme.id.startsWith('high-contrast-') ? ('high' as const) : ('normal' as const),
}));
const of = (theme: (typeof themes)[number], solid?: boolean) =>
  new Map(groundProperties(theme, solid));
const mix = (top: string, under: string, share: number) =>
  `#${[1, 3, 5]
    .map((at) => {
      const [a, b] = [top, under].map((hex) => Number.parseInt(hex.slice(at, at + 2), 16));
      return Math.round((a ?? 0) * share + (b ?? 0) * (1 - share))
        .toString(16)
        .padStart(2, '0');
    })
    .join('')}`;
const share = (hex: string) => (hex.length === 9 ? Number.parseInt(hex.slice(7), 16) / 255 : 1);

// The system's material over a black and over a white desktop, as a real window shows it.
const MATERIAL = { dark: ['#2A2723', '#5D5A58'], light: ['#D0CECC', '#E5E3E1'] };

describe('the grounds of a theme', () => {
  it.each(themes.filter(({ contrast }) => contrast === 'normal'))(
    '$id: the text of the frame reads on the system material over black and white',
    (theme) => {
      const ground = of(theme);
      const tinted = ground.get('--_frame-tinted') ?? '';
      const quiet = ground.get('selection-quiet') ?? '';
      for (const material of MATERIAL[theme.scheme]) {
        const under = mix(tinted, material, share(tinted));
        const row = mix(quiet, under, share(quiet));
        for (const ink of ['--_frame-fg-full', '--_frame-fg-muted', '--_frame-icon']) {
          expect(contrastRatio(ground.get(ink) ?? '', under), ink).toBeGreaterThanOrEqual(4.45);
        }
        expect(contrastRatio(ground.get('--_frame-fg-full') ?? '', row)).toBeGreaterThanOrEqual(
          4.45,
        );
      }
    },
  );

  it.each(themes.filter(({ contrast }) => contrast === 'normal'))(
    '$id: a black and a white desktop can be told apart in the frame, and are no more than 9 L* apart',
    (theme) => {
      const tinted = of(theme).get('--_frame-tinted') ?? '';
      const lightness = (hex: string) => {
        const y = (contrastRatio(hex, '#000000') - 1) * 0.05;
        return y > 0.008856 ? 116 * Math.cbrt(y) - 16 : 903.3 * y;
      };
      const [black = '', white = ''] = MATERIAL[theme.scheme].map((material) =>
        mix(tinted, material, share(tinted)),
      );
      const apart = lightness(white) - lightness(black);
      expect(apart).toBeGreaterThanOrEqual(2);
      expect(apart).toBeLessThanOrEqual(9);
    },
  );

  it.each(themes)('$id: text reads on what is chosen and on what is raised', (theme) => {
    const ground = of(theme);
    const at = (name: string) => ground.get(name) ?? '';
    expect(contrastRatio(at('selection-fg'), at('selection'))).toBeGreaterThanOrEqual(4.5);
    const quiet = at('--_chosen-quiet');
    expect(
      contrastRatio(at('selection-fg'), mix(quiet, at('selection'), share(quiet))),
    ).toBeGreaterThanOrEqual(4.5);
    const edge = at('--_chosen-edge');
    expect(
      contrastRatio(mix(edge, at('selection'), share(edge)), at('selection')),
    ).toBeGreaterThanOrEqual(2.95);
    expect(contrastRatio(theme.colors.fg, at('fill-raised'))).toBeGreaterThanOrEqual(4.5);
    const ring = at('focus-ring');
    expect(contrastRatio(mix(ring, at('fill'), share(ring)), at('fill'))).toBeGreaterThanOrEqual(3);
  });

  it.each(themes)('$id: a disabled word is made out on every ground', (theme) => {
    const ground = of(theme);
    const at = (name: string) => ground.get(name) ?? '';
    for (const place of ['--_frame', '--_sheet', '--_sheet-group', '--_float', '--_float-group']) {
      const quiet = at('fill-quiet');
      for (const under of [at(place), mix(quiet, at(place), share(quiet))]) {
        for (const name of ['fg-disabled', 'icon-disabled']) {
          const ink = at(name);
          expect(
            contrastRatio(mix(ink, under, share(ink)), under),
            `${name} on ${place}`,
          ).toBeGreaterThanOrEqual(2.35);
        }
      }
    }
  });

  it.each(themes)(
    '$id: the muted ink, every tone and the word of a link read on each ground they are drawn on',
    (theme) => {
      const ground = of(theme);
      const at = (name: string) =>
        ground.get(name) ?? theme.colors[name as keyof typeof theme.colors];
      const paint = (top: string, under: string) => mix(top, under, share(top));
      const least = theme.contrast === 'high' ? 7 : 4.5;
      const places = [
        { inks: 'frame', on: 'the frame', color: at('--_frame') },
        {
          inks: 'frame',
          on: 'a group of the frame',
          color: paint(at('--_frame-group'), at('--_frame')),
        },
        { inks: 'sheet', on: 'the page', color: at('--_sheet') },
        { inks: 'sheet', on: 'a group of the page', color: at('--_sheet-group') },
        { inks: 'float', on: 'what floats', color: at('--_float') },
        { inks: 'float', on: 'a group of what floats', color: at('--_float-group') },
        { inks: 'card', on: 'a graph card', color: at('--_card') },
      ];
      const tones = [
        ['fg-muted'],
        ['link', 'info-bg'],
        ['success-fg', 'success-bg'],
        ['warning-fg', 'warning-bg'],
        ['error-fg', 'error-bg'],
      ] as const;
      const low = places.flatMap(({ inks, on, color }) =>
        tones.flatMap(([ink, own]) => {
          // A graph card has words of the muted ink alone; a tone stands there on its own fill.
          const drawn = at(`--_${inks === 'card' && own !== undefined ? 'sheet' : inks}-${ink}`);
          const fills = {
            ...(inks === 'card' && own !== undefined
              ? {}
              : { itself: color, 'a quiet fill': paint(at('fill-quiet'), color) }),
            ...(own === undefined ? {} : { 'its own fill': paint(at(own), color) }),
          };
          return Object.entries(fills)
            .map(([fill, under]) => ({ fill, ratio: contrastRatio(drawn ?? at(ink), under) }))
            .filter(({ ratio }) => ratio < least)
            .map(({ fill, ratio }) => `${ink} on ${fill} (${on}): ${ratio.toFixed(2)}`);
        }),
      );
      expect(low).toEqual([]);
    },
  );

  it.each(themes)('$id: text reads on a row under the pointer and on every second one', (theme) => {
    const ground = of(theme);
    const sheet = ground.get('fill') ?? '';
    for (const name of ['hover', '--_band']) {
      const fill = ground.get(name) ?? '';
      if (fill === 'transparent') {
        continue;
      }

      const row = mix(fill, sheet, share(fill));
      for (const ink of [
        'fg',
        'fg-muted',
        'link',
        'success-fg',
        'warning-fg',
        'error-fg',
      ] as const) {
        const color = theme.colors[ink];
        if (contrastRatio(color, sheet) >= 4.5) {
          expect(contrastRatio(color, row), `${ink} on ${name}`).toBeGreaterThanOrEqual(4.5);
        }
      }
    }
  });

  it.each(themes.filter(({ contrast }) => contrast === 'high'))(
    '$id: a chosen row is told apart without the keyboard, and its text reads',
    (theme) => {
      const chosen = of(theme).get('selection-quiet') ?? '';
      expect(contrastRatio(chosen, theme.colors['bg-island'])).toBeGreaterThanOrEqual(1.8);
      expect(contrastRatio(theme.colors.fg, chosen)).toBeGreaterThanOrEqual(7);
    },
  );

  it('knows every ground: a new one names its inks in the check above, or here what else it is', () => {
    const known = new Set([
      '--_frame',
      '--_frame-group',
      '--_sheet',
      '--_sheet-group',
      '--_float',
      '--_float-group',
      '--_card',
    ]);
    const other =
      /-(?:fg|fg-(?:full|muted|faint)|(?:success|warning|error)-fg|link|icon|accent)$|^--_(?:chosen-.+|on-.+|line-quiet|rail|band-lines|rail-edge|full|band|group|backdrop|frame-(?:ground|tinted))$/;
    for (const theme of themes) {
      expect(
        [...of(theme).keys()].filter(
          (name) => name.startsWith('--_') && !known.has(name) && !other.test(name),
        ),
      ).toEqual([]);
    }
  });

  it('has no veil in high contrast, nor in a theme that asks to be solid', () => {
    for (const theme of themes) {
      const ground = of(theme, theme.contrast === 'normal');
      expect(ground.get('--_frame-tinted')).toBe(theme.colors['bg-window']);
      expect(ground.get('edge')).toBe(
        theme.contrast === 'high' ? theme.colors['border-control'] : 'transparent',
      );
    }
  });
});
