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
        for (const ink of ['--_frame-fg', '--_frame-fg-muted', '--_frame-icon']) {
          expect(contrastRatio(ground.get(ink) ?? '', under), ink).toBeGreaterThanOrEqual(4.45);
        }
        expect(contrastRatio(ground.get('--_frame-fg') ?? '', row)).toBeGreaterThanOrEqual(4.45);
      }
    },
  );

  it.each(themes.filter(({ contrast }) => contrast === 'normal'))(
    '$id: most of what the material lets through reaches a person',
    (theme) => {
      const tinted = of(theme).get('--_frame-tinted') ?? '';
      expect(share(tinted)).toBeLessThanOrEqual(0.31);
    },
  );

  it.each(themes)('$id: text reads on what is chosen and on what is raised', (theme) => {
    const ground = of(theme);
    const at = (name: string) => ground.get(name) ?? '';
    expect(contrastRatio(at('selection-fg'), at('selection'))).toBeGreaterThanOrEqual(4.5);
    expect(contrastRatio(theme.colors.fg, at('fill-raised'))).toBeGreaterThanOrEqual(4.5);
    const ring = at('focus-ring');
    expect(contrastRatio(mix(ring, at('fill'), share(ring)), at('fill'))).toBeGreaterThanOrEqual(3);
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
