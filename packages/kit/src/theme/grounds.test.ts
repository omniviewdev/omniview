import { describe, expect, it } from 'vitest';
import { contrastRatio } from '../../tokens/contrast';
import { THEME_DEFINITIONS } from '../../tokens/themes';
import glass from './glass.fixture.json';
import { DEFAULT_TRANSPARENCY, groundProperties, ROW_INKS } from './grounds';

const themes = THEME_DEFINITIONS.map((theme) => ({
  ...theme,
  contrast: theme.id.startsWith('high-contrast-') ? ('high' as const) : ('normal' as const),
}));
const of = (
  theme: (typeof themes)[number],
  options?: { readonly solid?: boolean; readonly transparency?: number },
) => new Map(groundProperties(theme, options));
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

// The system's glass over every desktop that was measured, in front and behind another app, with the system's own glass clear, as it comes and tinted.
const TINTS = Object.values(glass.tints);
const MATERIAL = {
  dark: [...new Set(TINTS.flatMap(({ dark }) => [...dark.behind, ...dark.front]))],
  light: [...new Set(TINTS.flatMap(({ light }) => [...light.behind, ...light.front]))],
};
/** The one that a new system has. */
const USUAL = glass.tints['0.5'];
const WHITE = glass.desktops.indexOf('#FFFFFF');
const WORDS = [
  '--_frame-fg-full',
  '--_frame-fg-muted',
  '--_frame-link',
  '--_frame-icon',
  '--_frame-success-fg',
  '--_frame-warning-fg',
  '--_frame-error-fg',
];
const STEPS = Array.from({ length: 21 }, (_, step) => step * 5);
/** From here on a share of two desktops must be told apart in the frame: a default that shows nothing is no glass. */
const SEEN = 10;
const lightness = (hex: string) => {
  const y = (contrastRatio(hex, '#000000') - 1) * 0.05;
  return y > 0.008856 ? 116 * Math.cbrt(y) - 16 : 903.3 * y;
};

describe('the grounds of a theme', () => {
  it.each(themes)(
    '$id: at every transparency the words of the frame read over every desktop, and the ring and what is disabled are seen',
    (theme) => {
      const high = theme.contrast === 'high';
      const low: string[] = [];
      for (const transparency of STEPS) {
        const ground = of(theme, { transparency });
        const at = (name: string) => ground.get(name) ?? '';
        const paint = (top: string, under: string) => mix(top, under, share(top));
        for (const desktop of MATERIAL[theme.scheme]) {
          const frame = paint(at('--_frame-tinted'), desktop);
          const group = paint(at('--_frame-group'), frame);
          const quiet = at('fill-quiet');
          const check = (ink: string, under: string, where: string, least: number) => {
            const ratio = contrastRatio(paint(at(ink), under), under);
            if (ratio < least) {
              low.push(`${ink} on ${where}, ${transparency}, ${desktop}: ${ratio.toFixed(2)}`);
            }
          };
          const places = { 'the frame': frame, 'a group': group, 'a control': paint(quiet, frame) };
          for (const [where, under] of Object.entries(places)) {
            for (const ink of WORDS) {
              check(ink, under, where, high ? 7 : 4.5);
            }

            check('focus-ring', under, where, 3);
            check('fg-disabled', under, where, 2.3);
          }
          const row = paint(at('selection-quiet'), frame);
          for (const ink of [
            '--_frame-fg-full',
            ...ROW_INKS.map((name) => `--_frame-row-${name}`),
          ]) {
            check(ink, row, 'a chosen row', high ? 7 : 4.5);
          }
        }
      }

      expect(low).toEqual([]);
    },
  );

  it.each(themes.filter(({ contrast }) => contrast === 'normal'))(
    '$id: each step shows more of the desktop than the one before, none at 0',
    (theme) => {
      const apart = STEPS.map((transparency) => {
        const tinted = of(theme, { transparency }).get('--_frame-tinted') ?? '';
        const shown = (desktop: number) =>
          lightness(mix(tinted, USUAL[theme.scheme].behind[desktop] ?? '', share(tinted)));
        return shown(WHITE) - shown(0);
      });
      expect(apart[0]).toBe(0);
      for (const [step, value] of apart.entries()) {
        expect(value).toBeGreaterThanOrEqual(apart[step - 1] ?? 0);
      }

      const full = apart.at(-1) ?? 0;
      expect(apart[STEPS.indexOf(DEFAULT_TRANSPARENCY)]).toBeGreaterThan(full / 3);
      expect(full).toBeGreaterThan(SEEN);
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
      const ground = of(theme, { solid: theme.contrast === 'normal' });
      expect(ground.get('--_frame-tinted')).toBe(theme.colors['bg-window']);
      expect(ground.get('edge')).toBe(
        theme.contrast === 'high' ? theme.colors['border-control'] : 'transparent',
      );
    }
  });
});
