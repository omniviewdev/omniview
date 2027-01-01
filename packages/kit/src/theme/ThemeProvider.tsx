/*
 * Adapted from omniviewdev/ui `packages/base-ui/src/theme/ThemeProvider.tsx` and `context.ts` at 65bbefb. Carried over:
 * requested versus active resolution with a safe fallback and the pre-paint attribute flip.
 * Changed: every axis is controlled by the host through props,
 * where the old provider took `initial*` props plus setters; `useTheme()` outside a provider throws instead of returning a
 * silent default. The catalog owns runtime stylesheets; the provider only reads their metadata and flips attributes.
 */
import {
  createContext,
  useContext,
  useInsertionEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useSyncExternalStore,
  type ReactNode,
} from 'react';
import {
  DEFAULT_DENSITY,
  DEFAULT_TEXT_SIZE,
  DEFAULT_THEME_ID,
  type Density,
  type TextSize,
  type ThemeScheme,
} from '../generated/tokenNames';
import { adoptProperties, chosenProperties } from './chosen';
import { applyRootAttributes } from './applyRoot';
import { ThemeCatalog, type ThemeCatalogTheme } from './ThemeCatalog';
import { addListener } from '../shared/listen';

export type ThemeState = {
  /** The id the host asked for, as given. */
  readonly requestedThemeId: string;
  /** The theme that renders: the requested one, a matching sibling, or the scheme default. */
  readonly activeTheme: {
    readonly id: string;
    readonly name: string;
    readonly scheme: ThemeScheme;
  };
  readonly isFallback: boolean;
  readonly density: Density;
  readonly textSize: TextSize;
};

export type ThemeProviderProps = {
  /** Keep the requested ID even when `useTheme().isFallback` reports a substitute. */
  readonly themeId?: string;
  readonly catalog?: ThemeCatalog | undefined;
  /** Paint from a separate catalog without exposing its themes to pickers. */
  readonly previewCatalog?: ThemeCatalog | undefined;
  /** System preference for the scheme, absent for a fixed theme. */
  readonly scheme?: ThemeScheme | undefined;
  /** Prefer an admitted high-contrast sibling in the chosen scheme. */
  readonly highContrast?: boolean | undefined;
  /** The accent that the person chose for the system, as `#RRGGBB`, in a dark and a light window. Only a theme that follows the system takes it. */
  readonly accent?: Readonly<Record<ThemeScheme, string>> | undefined;
  /**
   * How much of the desktop shows through the frame of a window that the host makes glass: 0 is none, 100 as much as the words of the theme allow. Without it the theme's own. Themes that are solid, and those of
   * high contrast, take none.
   */
  readonly transparency?: number | undefined;
  readonly density?: Density;
  readonly textSize?: TextSize;
  readonly children?: ReactNode;
};

const ThemeContext = createContext<ThemeState | null>(null);

const builtinCatalog = new ThemeCatalog();
const CatalogContext = createContext(builtinCatalog);

// The scheme of the document's one provider, for what is drawn outside its tree (a menu of a host that stands above it).
let documentScheme: ThemeScheme | undefined;
const schemeListeners = new Set<() => void>();
const subscribeScheme = (listener: () => void) => addListener(schemeListeners, listener);

function publishScheme(scheme: ThemeScheme | undefined): void {
  documentScheme = scheme;
  for (const listener of schemeListeners) {
    listener();
  }
}

/** The admitted themes available for selection, in picker order. */
export function useCatalogThemes(): readonly ThemeCatalogTheme[] {
  const catalog = useContext(CatalogContext);
  return useSyncExternalStore(catalog.subscribe, catalog.getSnapshot, catalog.getSnapshot);
}

/**
 * Flips the document to a theme, a density and a text size by attributes on `<html>`. Mount only one provider per document.
 */
export function ThemeProvider({
  themeId = DEFAULT_THEME_ID,
  catalog = builtinCatalog,
  previewCatalog,
  scheme: systemScheme,
  highContrast,
  accent,
  transparency,
  density = DEFAULT_DENSITY,
  textSize = DEFAULT_TEXT_SIZE,
  children,
}: ThemeProviderProps) {
  const paintCatalog = previewCatalog ?? catalog;
  const resolve = () => paintCatalog.resolve(themeId, systemScheme, highContrast);
  const theme = useSyncExternalStore(paintCatalog.subscribe, resolve, resolve);
  const { id, name, scheme, base, contrast, revision } = theme;
  const installed = theme.owner !== undefined;
  const appliedRevision = useRef(0);

  useInsertionEffect(
    () =>
      applyRootAttributes(paintCatalog.documentRoot ?? document.documentElement, [
        ['data-ov-theme-base', base ?? null],
        ['data-ov-theme-contrast', installed ? contrast : null],
        ['data-ov-theme-revision', installed ? String(++appliedRevision.current) : null],
      ]),
    [paintCatalog, base, contrast, installed, revision],
  );

  useInsertionEffect(
    () =>
      applyRootAttributes(paintCatalog.documentRoot ?? document.documentElement, [
        ['data-ov-theme', id],
        ['data-ov-density', density],
        ['data-ov-text-size', textSize],
      ]),
    [paintCatalog, id, density, textSize],
  );

  const taken = accent?.[scheme];
  const shown = theme.material === 'opaque-only' ? undefined : transparency;
  useInsertionEffect(() => {
    const definition = paintCatalog.getDefinition(id);
    return definition === undefined
      ? undefined
      : adoptProperties(
          (paintCatalog.documentRoot ?? document.documentElement).ownerDocument,
          chosenProperties(id, definition, taken, shown),
        );
  }, [paintCatalog, id, revision, taken, shown]);

  useLayoutEffect(() => {
    publishScheme(scheme);
    return () => {
      publishScheme(undefined);
    };
  }, [scheme]);

  const state = useMemo(
    () => ({
      requestedThemeId: themeId,
      activeTheme: { id, name, scheme },
      isFallback: id !== themeId,
      density,
      textSize,
    }),
    [themeId, id, name, scheme, density, textSize],
  );
  return (
    <CatalogContext.Provider value={catalog}>
      <ThemeContext.Provider value={state}>{children}</ThemeContext.Provider>
    </CatalogContext.Provider>
  );
}

/** The scheme of the theme that paints: the provider's above, else the document's (a part in a layer of its own); none without a provider. */
export function useThemeScheme(): ThemeScheme | undefined {
  const provided = useContext(ThemeContext)?.activeTheme.scheme;
  // The provider publishes to the document after its first commit: a part under it must not be drawn again for that.
  const read = () => provided ?? documentScheme;
  return useSyncExternalStore(subscribeScheme, read, read);
}

export function useTheme(): ThemeState {
  const state = useContext(ThemeContext);
  if (state === null) {
    throw new Error('useTheme must be used inside a ThemeProvider');
  }

  return state;
}
