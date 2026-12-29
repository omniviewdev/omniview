import { describe, expect, it } from 'vitest';
import { contrastRatio } from './contrast.ts';
import { COLOR_ROLE_GROUPS } from './manifest.ts';
import { THEME_DEFINITIONS } from './themes.ts';

const fills = COLOR_ROLE_GROUPS.identity.filter((role) => role !== 'identity-ink');

describe('the identity roles', () => {
  it('are the ink and one fill for each visual tone', () => {
    expect(fills).toHaveLength(8);
  });

  it.each(THEME_DEFINITIONS.map((theme) => [theme.id, theme] as const))(
    'read in %s: the ink on every fill, and every fill on the island',
    (id, { colors }) => {
      const high = id.startsWith('high-contrast');
      for (const fill of fills) {
        expect(
          contrastRatio(colors['identity-ink'], colors[fill]),
          `ink on ${fill}`,
        ).toBeGreaterThanOrEqual(high ? 7 : 4.5);
        expect(
          contrastRatio(colors[fill], colors['bg-island']),
          `${fill} on the island`,
        ).toBeGreaterThanOrEqual(high ? 4.5 : 3);
      }
    },
  );

  it('are one color in every theme that is not of high contrast', () => {
    const [first, ...others] = THEME_DEFINITIONS.filter(
      ({ id }) => !id.startsWith('high-contrast'),
    );
    for (const { id, colors } of others) {
      for (const role of COLOR_ROLE_GROUPS.identity) {
        expect(colors[role], `${id} ${role}`).toBe(first?.colors[role]);
      }
    }
  });
});
