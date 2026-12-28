// @vitest-environment node
import { expect, it } from 'vitest';
import { checkColorVision, checkContrast, type ContrastTheme } from './contrast.ts';
import { contrastPairs } from './contrastPairs.ts';
import { THEME_DEFINITIONS } from './themes.ts';

it.each(THEME_DEFINITIONS)('$id meets required and advisory contrast thresholds', (theme) => {
  const contrast = theme.id.startsWith('high-contrast-') ? 'high' : 'normal';
  const palette: ContrastTheme = { ...theme, contrast };
  const failures = [
    ...checkContrast(palette, contrastPairs).filter((result) => result.level !== 'info'),
    ...checkColorVision(palette, contrastPairs),
  ];
  expect(
    failures.map(({ id, measured, min }) => `${id}: ${String(measured)} (target ${String(min)})`),
  ).toEqual([]);
});
