import { useSyncExternalStore } from 'react';
import {
  DEFAULT_DENSITY,
  DEFAULT_TEXT_SIZE,
  DEFAULT_THEME_ID,
  DENSITIES,
  TEXT_SIZES,
  THEMES,
  type Density,
  type TextSize,
  type ThemeId,
} from '@omniviewdev/kit';

/** How the whole site looks: its chrome and every preview. The header's theme menu owns it. */
export type Appearance = { theme: ThemeId; density: Density; textSize: TextSize };

export const defaultAppearance: Appearance = {
  theme: DEFAULT_THEME_ID,
  density: DEFAULT_DENSITY,
  textSize: DEFAULT_TEXT_SIZE,
};

// `index.html` reads this key before the page paints, so that a light theme never flashes dark. Keep the two in step.
const storageKey = 'kit-docs:appearance';

const isTheme = (value: unknown): value is ThemeId => THEMES.some(({ id }) => id === value);
const isDensity = (value: unknown): value is Density =>
  DENSITIES.some((density) => density === value);
const isTextSize = (value: unknown): value is TextSize => TEXT_SIZES.some((size) => size === value);
const field = (value: unknown, key: string): unknown =>
  typeof value === 'object' && value !== null ? Reflect.get(value, key) : undefined;

/** What the visitor chose last time, and `?theme=light` over it for a link that wants to be seen in one theme. */
function read(): Appearance {
  let saved: unknown;
  try {
    saved = JSON.parse(localStorage.getItem(storageKey) ?? 'null');
  } catch {
    saved = undefined;
  }
  const linked = new URLSearchParams(window.location.search).get('theme');
  const theme = isTheme(linked) ? linked : field(saved, 'theme');
  const density = field(saved, 'density');
  const textSize = field(saved, 'textSize');
  return {
    theme: isTheme(theme) ? theme : defaultAppearance.theme,
    density: isDensity(density) ? density : defaultAppearance.density,
    textSize: isTextSize(textSize) ? textSize : defaultAppearance.textSize,
  };
}

let current = read();
const listeners = new Set<() => void>();

/** Change some of the three: the rest stay as they are, whatever the caller last saw. */
export function setAppearance(patch: Partial<Appearance>) {
  current = { ...current, ...patch };
  try {
    localStorage.setItem(storageKey, JSON.stringify(current));
  } catch {
    // The choice holds for this visit when storage is unavailable.
  }
  for (const listener of listeners) listener();
}

export function useAppearance(): Appearance {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => void listeners.delete(listener);
    },
    () => current,
  );
}
