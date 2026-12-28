import { applyFirstThemePaint, type FirstThemePaint } from '@omniviewdev/kit/theme';
import type { ThemeBootData } from './themeBootData';
import { readAppearanceMedia, themeSelection } from './themeSelection';

function readBootData(): ThemeBootData | undefined {
  const node = document.getElementById('ov-theme-boot');
  node?.remove();
  const screen = new URLSearchParams(window.location.search).get('screen');
  if (screen === 'parts' || screen === 'tooltip-stress') {
    return undefined;
  }

  const json = node?.textContent;
  if (!json) {
    return undefined;
  }

  try {
    return JSON.parse(json) as ThemeBootData;
  } catch (error) {
    if (!(error instanceof SyntaxError)) {
      throw error;
    }

    return undefined;
  }
}

const data = readBootData();
const media = readAppearanceMedia();
const prior = data?.catalog.lastSelected;
const lastSelected =
  prior && (prior.scheme === 'light' || prior.scheme === 'dark')
    ? ({ id: prior.id, scheme: prior.scheme } as const)
    : null;
let current: FirstThemePaint | undefined;
const paint = () => {
  const selection =
    data && themeSelection(data.appearance.preferences, media.dark.matches, media.contrast.matches);
  const scheme = selection?.scheme === '' ? undefined : selection?.scheme;
  const mode = !scheme ? 'fixed' : selection?.highContrast ? (`${scheme}-high` as const) : scheme;
  const next = applyFirstThemePaint(
    document,
    selection && {
      id: selection.id,
      ...(scheme && { scheme }),
      highContrast: selection.highContrast,
      owners: data?.catalog.owners ?? [],
      lastSelected,
      cache: data?.paints?.[mode],
    },
  );
  current?.dispose();
  current = next;
};

paint();
if (data?.appearance.preferences.themeMode === 'system') {
  media.dark.addEventListener('change', paint);
  media.contrast.addEventListener('change', paint);
}

window.__OMNIVIEW_THEME_BOOT__ = {
  ...(data && { data }),
  get backdrop() {
    return current!.backdrop;
  },
  dispose() {
    media.dark.removeEventListener('change', paint);
    media.contrast.removeEventListener('change', paint);
    current?.dispose();
  },
};
