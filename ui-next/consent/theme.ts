import { THEMES } from '@omniviewdev/kit';

/**
 * Draw the question in the theme of the app, where the host names one: `fixed`, or `dark` and `light` where the app follows the system.
 * Only the kit's own themes are known here. A theme never decides whether the question is asked: one that is not known changes nothing.
 */
export function paintTheme(theme: unknown) {
  if (typeof theme !== 'object' || theme === null) {
    return;
  }

  const { fixed, dark, light } = theme as {
    readonly fixed?: unknown;
    readonly dark?: unknown;
    readonly light?: unknown;
  };
  const scheme = window.matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  const isSystem = dark !== undefined && light !== undefined;
  const wanted = !isSystem
    ? fixed
    : window.matchMedia('(prefers-contrast: more)').matches
      ? `high-contrast-${scheme}`
      : { dark, light }[scheme];
  const known = THEMES.find(({ id }) => id === wanted);
  if (known !== undefined) {
    document.documentElement.setAttribute('data-ov-theme', known.id);
  }
}
