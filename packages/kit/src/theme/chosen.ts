import { THEME_TOKEN_PREFIX } from '../generated/themePalettes';
import { DEFAULT_TRANSPARENCY, groundProperties, type GroundTheme } from './grounds';
import { isSystemTheme } from './systemThemes';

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

  const own = new Map(groundProperties(theme));
  const wearing = (fill: string, ring: string) =>
    new Map(
      groundProperties(
        { ...theme, colors: { ...theme.colors, accent: fill, 'focus-ring': ring } },
        { transparency },
      ),
    );
  // A fill of the accent carries the same text as what is chosen.
  const taken =
    taking === undefined
      ? new Map(groundProperties(theme, { transparency }))
      : wearing(wearing(taking, taking).get('selection') ?? taking, taking);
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
