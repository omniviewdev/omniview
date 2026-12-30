import { describe, expect, it } from 'vitest';
import { contrastRatio } from '../../tokens/contrast';
import { THEME_DEFINITIONS } from '../../tokens/themes';
import { accentProperties } from './accent';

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

describe('the accent of the system', () => {
  it.each(ACCENTS)('%s: what is chosen has it, and its text reads', (accent) => {
    for (const id of ['system-dark', 'system-light']) {
      const got = accentProperties(id, themeOf(id), accent);
      const fill = got.get('--ov-selection') ?? '';
      expect(got.get('--ov-accent')).toBe(fill);
      expect(contrastRatio(themeOf(id).colors['fg-over-accent'], fill)).toBeGreaterThanOrEqual(4.5);
      expect(got.has('--ov-fg')).toBe(false);
    }
  });

  it('changes no theme that has an accent of its own, and takes nothing that is no color', () => {
    expect(accentProperties('void', themeOf('void'), '#7D2A8E').size).toBe(0);
    for (const nonsense of ['', 'red', '#12', 'url(x)', undefined]) {
      expect(accentProperties('system-dark', themeOf('system-dark'), nonsense).size).toBe(0);
    }
  });
});
