import { THEME_TOKEN_PREFIX } from '../generated/themePalettes';
import { DEFAULT_TRANSPARENCY, groundProperties, type GroundTheme } from './grounds';
import { isSystemTheme } from './systemThemes';

/** What a theme's own rule says: asked for with each step of a slider. */
const ownProperties = new WeakMap<GroundTheme, ReadonlyMap<string, string>>();

/**
 * The custom properties that a person's choices change of a theme's own, held to the same contrast: how much of the desktop shows through the frame, and the accent of the system, which only a theme that
 * follows the system takes.
 */
export function chosenProperties(
  id: string,
  theme: GroundTheme,
  accent: string | undefined,
  transparency: number = DEFAULT_TRANSPARENCY,
): ReadonlyMap<string, string> {
  const changed = new Map<string, string>();
  const taking =
    isSystemTheme(id) && accent !== undefined && /^#[0-9A-F]{6}$/i.test(accent)
      ? accent
      : undefined;
  if (taking === undefined && transparency === DEFAULT_TRANSPARENCY) {
    return changed;
  }

  let own = ownProperties.get(theme);
  if (own === undefined) {
    own = new Map(groundProperties(theme));
    ownProperties.set(theme, own);
  }

  const wearing = (fill: string, ring: string): GroundTheme => ({
    ...theme,
    colors: { ...theme.colors, accent: fill, 'focus-ring': ring },
  });
  // A fill of the accent carries the same text as what is chosen, which no desktop changes.
  const selection = (accent: string) =>
    groundProperties(wearing(accent, accent), { solid: true }).find(
      ([name]) => name === 'selection',
    )?.[1] ?? accent;
  const taken = groundProperties(
    taking === undefined ? theme : wearing(selection(taking), taking),
    { transparency },
  );
  for (const [name, value] of taken) {
    if (own.get(name) !== value) {
      changed.set(name.startsWith('--') ? name : THEME_TOKEN_PREFIX + name, value);
    }
  }

  return changed;
}

/** Paints them on the document, over its theme's own rule and under every part; a theme shown inside the page keeps its own. */
export function adoptProperties(
  target: Document,
  properties: ReadonlyMap<string, string>,
): () => void {
  const Sheet = target.defaultView?.CSSStyleSheet ?? globalThis.CSSStyleSheet;
  if (
    properties.size === 0 ||
    target.adoptedStyleSheets === undefined ||
    typeof Sheet?.prototype?.replaceSync !== 'function'
  ) {
    return () => undefined;
  }

  const sheet = new Sheet();
  sheet.replaceSync(
    `@layer ov.tokens {\n:root:root {\n${Array.from(properties, ([name, value]) => `${name}: ${value};`).join('\n')}\n}\n}`,
  );
  target.adoptedStyleSheets = [...target.adoptedStyleSheets, sheet];
  return () => {
    target.adoptedStyleSheets = target.adoptedStyleSheets.filter((one) => one !== sheet);
  };
}
