import { THEME_TOKEN_PREFIX } from '../generated/themePalettes';
import { groundProperties, type GroundTheme } from './grounds';

/** The themes that look like the system, and so take the accent that the person chose for it. */
const SYSTEM_THEMES: ReadonlySet<string> = new Set(['system-dark', 'system-light']);

/** The custom properties that a theme which follows the system changes for an accent, held to the same contrast as its own. Every other theme keeps its own accent. */
export function accentProperties(
  id: string,
  theme: GroundTheme,
  accent: string | undefined,
): ReadonlyMap<string, string> {
  const changed = new Map<string, string>();
  if (!SYSTEM_THEMES.has(id) || accent === undefined || !/^#[0-9A-F]{6}$/i.test(accent)) {
    return changed;
  }

  const own = new Map(groundProperties(theme));
  const taken = new Map(
    groundProperties({ ...theme, colors: { ...theme.colors, accent, 'focus-ring': accent } }),
  );
  for (const [name, value] of taken) {
    if (own.get(name) !== value) {
      changed.set(name.startsWith('--') ? name : THEME_TOKEN_PREFIX + name, value);
    }
  }

  // A fill of the accent carries the same text as what is chosen.
  for (const name of ['accent', 'graph-selected']) {
    changed.set(THEME_TOKEN_PREFIX + name, taken.get('selection') ?? accent);
  }

  return changed;
}

/** Paints them on the document, over its theme's own rule and under every part; a theme shown inside the page keeps its own. */
export function adoptAccent(target: Document, properties: ReadonlyMap<string, string>): () => void {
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
