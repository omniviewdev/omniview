import { THEME_FAMILY_CONTRACT } from '../../tokens/family';
import { COLOR_ROLES, DEFAULT_THEME_ID, type ThemeScheme } from '../generated/tokenNames';
import { SYSTEM_PALETTES, THEME_PALETTES } from '../generated/themePalettes';
import type { CompiledThemeDefinition, PluginColorRole } from './compiler';
import { isThemeColor } from './pluginColor';
import { isColorRole } from './resolvedPalette';
import { ThemeCatalog, type ThemeCatalogOwnerInput } from './ThemeCatalog';
import { themeVariantOwner } from './themeOwner';
import { compileDefinition } from './variants';

export type FirstThemePaint = { readonly backdrop: string; readonly dispose: () => void };

export type FirstThemePaintInput = {
  readonly id: string;
  readonly scheme?: ThemeScheme;
  readonly highContrast?: boolean;
  readonly owners?: readonly ThemeCatalogOwnerInput[];
  readonly lastSelected?: { readonly id: string; readonly scheme: ThemeScheme } | null;
  /** Untrusted serialized paint. Never registers a catalog entry. */
  readonly cache?: unknown;
};

const record = (value: unknown): value is Record<string, unknown> =>
  value !== null && typeof value === 'object' && !Array.isArray(value);

function cachedPaint(input: FirstThemePaintInput) {
  const cache = input.cache;
  if (!record(cache)) {
    return undefined;
  }

  const { themeId, contract, colors, scheme, contrast, material, shape, syntaxStyle } = cache;
  // The focused source, not a receipt, decides whether another same-family
  // variant can supersede the configured ID.
  if (
    themeId !== input.id ||
    !themeVariantOwner(input.id) ||
    contract !== THEME_FAMILY_CONTRACT ||
    !record(colors)
  ) {
    return undefined;
  }

  if (
    (scheme !== 'dark' && scheme !== 'light') ||
    (input.scheme !== undefined && input.scheme !== scheme)
  ) {
    return undefined;
  }

  if (
    (contrast !== 'normal' && contrast !== 'high') ||
    (input.highContrast && contrast !== 'high')
  ) {
    return undefined;
  }

  if (material !== 'any' && material !== 'opaque-only') {
    return undefined;
  }

  if (shape !== 'default' && shape !== 'sharp' && shape !== 'round') {
    return undefined;
  }

  if (syntaxStyle !== undefined && !record(syntaxStyle)) {
    return undefined;
  }

  const palette: Partial<Record<string, string>> = Object.create(null);
  const pluginColors: Record<PluginColorRole, string> = Object.create(null);
  let colorCount = 0;
  for (const [role, color] of Object.entries(colors)) {
    if (!isThemeColor(color)) {
      return undefined;
    }

    if (isColorRole(role)) {
      palette[role] = color;
      colorCount++;
    } else if (role.includes('.')) {
      pluginColors[role as PluginColorRole] = color;
    } else {
      return undefined;
    }
  }

  const bg = palette['bg-window'];
  if (colorCount !== COLOR_ROLES.length || !bg) {
    return undefined;
  }

  // Recheck admission under this build's policy, not just its color grammar.
  const paint = compileDefinition({
    schemaVersion: contract,
    id: themeId,
    colors: palette as CompiledThemeDefinition['colors'],
    pluginColors,
    scheme,
    contrast,
    material,
    presets: { shape },
    syntaxStyle: syntaxStyle ?? {},
  });
  return paint.ok ? { id: themeId, scheme, backdrop: bg.slice(0, 7), css: paint.css } : undefined;
}

function originalPaint(target: Document, input: FirstThemePaintInput) {
  const catalog = new ThemeCatalog(target);
  if (input.lastSelected?.id === input.id) {
    catalog.rememberScheme(input.id, input.lastSelected.scheme);
  }

  const owners = input.owners ?? [];
  let personal: ThemeCatalogOwnerInput | undefined;
  for (const owner of owners) {
    if (owner.ownerKind === 'user') {
      personal = owner;
    } else {
      catalog.replace(owner.ownerID, owner.families, owner);
    }
  }

  const user = { kind: 'user' } as const;
  if (personal) {
    catalog.replace(user, personal.families, personal);
  }

  const { id, scheme, owner } = catalog.resolve(input.id, input.scheme, input.highContrast);
  const palette =
    (owner === undefined ? undefined : catalog.getDefinition(id)) ??
    [...SYSTEM_PALETTES, ...THEME_PALETTES].find((theme) => theme.id === id) ??
    SYSTEM_PALETTES[0];
  return {
    id,
    scheme,
    backdrop: palette.colors['bg-window'].slice(0, 7),
    css: '',
    dispose: () => {
      if (personal) {
        catalog.replace(user, []);
      }

      for (const source of owners) {
        if (source.ownerKind !== 'user') {
          catalog.replace(source.ownerID, []);
        }
      }
    },
  };
}

/** Paint a trusted window backdrop while its ordinary theme provider starts. */
export function applyFirstThemePaint(
  target: Document,
  input: FirstThemePaintInput = { id: DEFAULT_THEME_ID },
): FirstThemePaint {
  const root = target.documentElement;
  const Sheet = target.defaultView?.CSSStyleSheet;
  const canAdopt =
    target.adoptedStyleSheets !== undefined && typeof Sheet?.prototype?.replaceSync === 'function';
  const cache = canAdopt ? cachedPaint(input) : undefined;
  const paint = cache ?? originalPaint(target, input);
  root.setAttribute('data-ov-theme', paint.id);
  let sheet: CSSStyleSheet | undefined;
  if (canAdopt) {
    sheet = new Sheet();
    // The short-lived backdrop must win even before the kit stylesheet has loaded.
    sheet.replaceSync(
      `${paint.css}\n:root[data-ov-boot-pending] { background-color: ${paint.backdrop}; color-scheme: ${paint.scheme}; }`,
    );
    target.adoptedStyleSheets = [...target.adoptedStyleSheets, sheet];
  }

  return {
    backdrop: paint.backdrop,
    dispose() {
      if (sheet) {
        target.adoptedStyleSheets = target.adoptedStyleSheets.filter((entry) => entry !== sheet);
      }

      if ('dispose' in paint && typeof paint.dispose === 'function') {
        paint.dispose();
      }
    },
  };
}
