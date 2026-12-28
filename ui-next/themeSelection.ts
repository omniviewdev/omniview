import type { AppearanceSnapshot } from '@omniviewdev/runtime/api';

export type AppearanceMedia = {
  readonly dark: MediaQueryList;
  readonly contrast: MediaQueryList;
  readonly solid: MediaQueryList;
};

export function readAppearanceMedia(): AppearanceMedia {
  return {
    dark: window.matchMedia('(prefers-color-scheme: dark)'),
    contrast: window.matchMedia('(prefers-contrast: more)'),
    solid: window.matchMedia('(prefers-reduced-transparency: reduce), (forced-colors: active)'),
  };
}

export type ThemeChoice = {
  readonly id: string;
  readonly scheme: '' | 'light' | 'dark';
  readonly highContrast: boolean;
};

export function themeSelection(
  p: AppearanceSnapshot['preferences'],
  dark: boolean,
  highContrast: boolean,
  previous?: ThemeChoice,
): ThemeChoice {
  const scheme = p.themeMode === 'system' ? (dark ? 'dark' : 'light') : '';
  const id = scheme === 'dark' ? p.themeDark : scheme === 'light' ? p.themeLight : p.theme;
  const contrast = scheme !== '' && highContrast;
  return previous?.id === id && previous.scheme === scheme && previous.highContrast === contrast
    ? previous
    : { id, scheme, highContrast: contrast };
}
