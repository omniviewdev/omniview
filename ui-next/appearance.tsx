import {
  DEFAULT_DENSITY,
  DEFAULT_TEXT_SIZE,
  DEFAULT_THEME_ID,
  DENSITIES,
  TEXT_SIZES,
  ThemeProvider,
  type Density,
  type TextSize,
  type ThemeCatalog,
} from '@omniviewdev/kit';
import { SettingsService, type AppearanceSnapshot } from '@omniviewdev/runtime/api';
import { Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';
import {
  createContext,
  lazy,
  Suspense,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from 'react';
import type { ThemeSelection } from '../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/settings/models';
import { DEFAULT_TAB_LABELS, tabLabelsOf, type TabLabels } from './shell/labels';
import { HOST_SCOPE } from './shell/settings/model/types';
import { RegistryThemePreviewContext, useRegistryThemeSession } from './registryThemePreview';
import { TextSizeFailures } from './textSizeFailures';
import type { FirstPaint } from './themeBootstrap';
import { useThemeCatalog, type ThemeCatalogSource } from './themeCatalog';
import {
  readAppearanceMedia,
  themeSelection,
  type AppearanceMedia,
  type ThemeChoice,
} from './themeSelection';

type ThemeSlot = 'theme' | 'themeDark' | 'themeLight';

export type AppearanceSource = {
  readonly read: () => Promise<AppearanceSnapshot>;
  readonly changed: (listener: (revision: number) => void) => () => void;
  readonly reconnect: (listener: () => void) => () => void;
  readonly commit?: (value: string, key: ThemeSlot | 'textSize') => Promise<boolean>;
  /** The host commands the native menu sends: every window hears each one. */
  readonly commands?: (listener: (command: unknown) => void) => () => void;
};

const TextZoom = lazy(async () => import('./TextZoom'));

export type ThemePreview = {
  readonly catalog: Pick<ThemeCatalog, 'getDefinition' | 'getSnapshot' | 'subscribe'>;
  readonly committed: () => string;
  readonly preview: (id: string | undefined) => void;
  readonly commit: (id: string) => Promise<boolean>;
};

const PreviewContext = createContext<ThemePreview | undefined>(undefined);
export function useThemePreview(): ThemePreview | undefined {
  return useContext(PreviewContext);
}

const host: AppearanceSource = {
  read: async () => SettingsService.GetAppearance(),
  changed: (listener) =>
    Events.On('appearance/changed', (event) => {
      listener(event.data);
    }),
  reconnect: (listener) => onEventsReconnect(listener),
  commit: async (value, key) => {
    const result = await SettingsService.Commit(HOST_SCOPE, { [`appearance.${key}`]: value });
    return result.applied && !result.uncertain;
  },
  commands: (listener) =>
    Events.On('menu/command', ({ data }) => {
      listener(data);
    }),
};

type Capabilities = {
  /** The system can show the desktop through a window's ground. */
  readonly glass: boolean;
  readonly forcedOpaque: boolean;
};
type WindowSelection = ThemeSelection & ThemeChoice;
type View = {
  readonly selection: WindowSelection | undefined;
  readonly density: Density;
  readonly textSize: TextSize;
  readonly tabLabels: TabLabels;
  readonly accent: { readonly dark: string; readonly light: string };
  readonly capabilities: Capabilities;
};
const initial: View = {
  selection: undefined,
  density: DEFAULT_DENSITY,
  textSize: DEFAULT_TEXT_SIZE,
  tabLabels: DEFAULT_TAB_LABELS,
  accent: { dark: '', light: '' },
  capabilities: { glass: false, forcedOpaque: false },
};
const CapabilitiesContext = createContext(initial.capabilities);
export function useAppearanceCapabilities(): Capabilities {
  return useContext(CapabilitiesContext);
}

const TabLabelsSetting = createContext(initial.tabLabels);
/** How much of a tab's name its tab draws: the person's setting (Appearance, Tab labels), read with the rest of the appearance by the one reader of the window. */
export function useTabLabelsSetting(): TabLabels {
  return useContext(TabLabelsSetting);
}

let selectionGeneration = 0;
const motionAttribute = 'data-ov-motion';
/** The desktop shows through the ground of this window: the generated styles paint a tint there, and only the host's word turns it on. */
const glassAttribute = 'data-ov-glass';
/** The window is behind another app's: the generated styles calm the frame and what is chosen. */
const inactiveAttribute = 'data-window-inactive';

/** Theme and controls belong in React. What only the root says must not wake either one. */
function viewOf(
  { preferences: p, material }: AppearanceSnapshot,
  selection: WindowSelection,
  forcedOpaque: boolean,
  previous: View,
): View {
  const capabilities = previous.capabilities;
  const accent = previous.accent;
  const sameAccent = accent.dark === material.accentDark && accent.light === material.accentLight;
  const sameCapabilities =
    capabilities.glass === material.available && capabilities.forcedOpaque === forcedOpaque;
  const tabLabels = tabLabelsOf(p.tabLabels);
  if (
    sameCapabilities &&
    sameAccent &&
    previous.selection === selection &&
    previous.density === p.density &&
    previous.textSize === p.textSize &&
    previous.tabLabels === tabLabels
  ) {
    return previous;
  }

  return {
    selection,
    density: DENSITIES.find((density) => density === p.density) ?? DEFAULT_DENSITY,
    textSize: TEXT_SIZES.find((size) => size === p.textSize) ?? DEFAULT_TEXT_SIZE,
    tabLabels,
    accent: sameAccent ? accent : { dark: material.accentDark, light: material.accentLight },
    capabilities: sameCapabilities ? capabilities : { glass: material.available, forcedOpaque },
  };
}

function selectedTheme(catalog: ThemeCatalog, selection: ThemeChoice) {
  return catalog.resolve(selection.id, selection.scheme || undefined, selection.highContrast);
}

function requiresOpaque(
  snapshot: AppearanceSnapshot,
  media: AppearanceMedia,
  theme?: { readonly contrast: string; readonly material: string },
) {
  return (
    media.solid.matches ||
    media.contrast.matches ||
    snapshot.preferences.reduceTransparency ||
    snapshot.material.forcedOpaque ||
    theme?.contrast === 'high' ||
    theme?.material === 'opaque-only'
  );
}

function attribute(root: HTMLElement, key: string, value: string) {
  if (root.getAttribute(key) !== value) {
    root.setAttribute(key, value);
  }
}

/** One reader per window. Preview only changes the provider's palette, never the committed projection. */
export function WindowAppearance({
  children,
  source = host,
  themeSource,
  boot,
}: {
  readonly children: ReactNode;
  readonly source?: AppearanceSource;
  readonly themeSource?: ThemeCatalogSource;
  readonly boot?: FirstPaint;
}) {
  const [media] = useState(readAppearanceMedia);
  const [view, setView] = useState(() => {
    const snapshot = boot?.appearance;
    if (!snapshot) {
      return initial;
    }

    const choice = themeSelection(snapshot.preferences, media.dark.matches, media.contrast.matches);
    const selection: WindowSelection = { ...choice, epoch: performance.timeOrigin, generation: 0 };
    const theme = boot?.catalog && selectedTheme(boot.catalog.catalog, selection);
    return viewOf(snapshot, selection, requiresOpaque(snapshot, media, theme), initial);
  });
  const catalog = useThemeCatalog(themeSource, view.selection, boot?.catalog);
  const applied = useRef(view);
  /** Reads again after a save and answers whether the host now holds the value. */
  const accept =
    useRef<(key: ThemeSlot | 'textSize', value: string) => Promise<boolean>>(undefined);
  const [previewId, setPreviewId] = useState<string>();
  const registryPreview = useRegistryThemeSession();
  const closeRegistryPreview = registryPreview.close;
  const controller = useMemo<ThemePreview>(
    () => ({
      catalog,
      committed: () => {
        const selection = applied.current.selection;
        return selection ? selectedTheme(catalog, selection).id : DEFAULT_THEME_ID;
      },
      preview: (id) => {
        setPreviewId(id && catalog.getSnapshot().some((theme) => theme.id === id) ? id : undefined);
      },
      commit: async (id) => {
        const theme = catalog.getSnapshot().find((theme) => theme.id === id);
        const selection = applied.current.selection;
        if (!theme || !selection || !source.commit) {
          return false;
        }

        const slot =
          selection.scheme === '' ? 'theme' : theme.scheme === 'dark' ? 'themeDark' : 'themeLight';
        try {
          if (!(await source.commit(id, slot))) {
            return false;
          }

          const accepted = (await accept.current?.(slot, id)) ?? false;
          if (accepted) {
            closeRegistryPreview();
          }

          return accepted;
        } catch {
          return false;
        }
      },
    }),
    [catalog, closeRegistryPreview, source],
  );
  useLayoutEffect(() => {
    boot?.handoff();
  }, [boot]);

  const [unsaved, setUnsaved] = useState(0);
  // What the zoom (`TextZoom`) asks of the window's reader.
  const paintedTextSize = useCallback(
    () => (applied.current.selection ? applied.current.textSize : undefined),
    [],
  );
  const saveTextSize = useCallback(
    async (size: TextSize) => {
      if (!source.commit) {
        return false;
      }

      // A save that fails for any reason leaves the size as it was, and the person is told (`TextSizeFailures`).
      const held = await source.commit(size, 'textSize').catch(() => false);
      if (held) {
        await accept.current?.('textSize', size);
      }

      setUnsaved((count) => (held ? 0 : count + 1));
      return held;
    },
    [source],
  );

  useEffect(() => {
    const root = document.documentElement;
    const attributes = [glassAttribute, inactiveAttribute, motionAttribute];
    const prior = attributes.map((key) => [key, root.getAttribute(key)] as const);
    let snapshot = boot?.appearance;
    // Boot has conservative material, not this caller's actual native backing.
    let revision = 0;
    let generation = 0;
    let queued = false;
    let live = true;
    type Waiting = {
      readonly key: ThemeSlot | 'textSize';
      readonly value: string;
      readonly resolve: (ok: boolean) => void;
    };
    let accepting: Waiting[] = [];

    const settle = (next?: AppearanceSnapshot) => {
      const waiting = accepting;
      accepting = [];
      for (const { key, value, resolve } of waiting) {
        resolve(next?.preferences[key] === value);
      }
    };

    // `hasFocus` answers, so that the focus going into a frame of this window is not a loss.
    const paintActive = () => {
      root.toggleAttribute(inactiveAttribute, !document.hasFocus());
    };

    const paint = () => {
      if (!snapshot) {
        return;
      }

      const { preferences: p, material } = snapshot;
      const previous = applied.current.selection;
      const choice = themeSelection(p, media.dark.matches, media.contrast.matches, previous);
      let selection = previous;
      if (!selection || choice !== selection) {
        selectionGeneration = Math.max(selectionGeneration, previous?.generation ?? 0) + 1;
        selection = { ...choice, epoch: performance.timeOrigin, generation: selectionGeneration };
      }

      const forced = requiresOpaque(snapshot, media, selectedTheme(catalog, selection));
      // Never before this window's own backing is ready: until the host says so, the ground is solid.
      root.toggleAttribute(glassAttribute, !forced && p.glass && material.glass);
      // Keep the preference, not a sample of the OS: system CSS follows live media changes in each window.
      attribute(root, motionAttribute, p.motion);

      const next = viewOf(snapshot, selection, forced, applied.current);
      if (next !== applied.current) {
        applied.current = next;
        setView(next);
      }
    };

    const refresh = () => {
      generation += 1;
      if (document.hidden) {
        settle();
        return;
      }

      if (queued) {
        return;
      }

      queued = true;
      queueMicrotask(() => {
        queued = false;
        if (!live) {
          return;
        }

        if (document.hidden) {
          settle();
          return;
        }

        const ticket = generation;
        void source.read().then(
          (next) => {
            if (!live || ticket !== generation) {
              return;
            }

            const news = next.revision > revision;
            if (news) {
              revision = next.revision;
              snapshot = next;
              paint();
            }

            settle(snapshot);
          },
          () => {
            // Keep the last committed paints (solid before the first read). Reconnect or showing the window asks again.
            if (live && ticket === generation) {
              settle();
            }
          },
        );
      });
    };

    // The application targets ES2023; only its test project has Promise.withResolvers.
    accept.current = async (key, value) =>
      new Promise((resolve) => {
        accepting.push({ key, value, resolve });
        refresh();
      });

    // Subscribe before reading. A reconnect may reach a restarted host whose revisions start again at one.
    const offChange = source.changed((changed) => {
      if (changed > revision) {
        refresh();
      }
    });
    const offReconnect = source.reconnect(() => {
      revision = 0;
      closeRegistryPreview();
      refresh();
    });
    const offCatalog = catalog.subscribe(() => {
      setPreviewId((id) =>
        id && catalog.getSnapshot().some((theme) => theme.id === id) ? id : undefined,
      );
      paint();
    });
    const paintVisible = () => {
      if (!document.hidden) {
        paint();
      }
    };

    const onVisibility = () => {
      paintVisible();
      refresh();
    };

    const queries = Object.values(media);
    for (const query of queries) {
      query.addEventListener('change', paintVisible);
    }

    document.addEventListener('visibilitychange', onVisibility);
    window.addEventListener('focus', paintActive);
    window.addEventListener('blur', paintActive);
    window.addEventListener('focus', refresh);
    window.addEventListener('online', refresh);
    paintActive();
    paint();
    refresh();
    return () => {
      live = false;
      accept.current = undefined;
      settle();
      offChange();
      offReconnect();
      offCatalog();
      for (const query of queries) {
        query.removeEventListener('change', paintVisible);
      }

      document.removeEventListener('visibilitychange', onVisibility);
      window.removeEventListener('focus', paintActive);
      window.removeEventListener('blur', paintActive);
      window.removeEventListener('focus', refresh);
      window.removeEventListener('online', refresh);
      for (const [key, value] of prior) {
        if (value === null) {
          root.removeAttribute(key);
        } else {
          root.setAttribute(key, value);
        }
      }
    };
  }, [boot?.appearance, catalog, closeRegistryPreview, media, source]);

  const selection = view.selection;
  const registryPaint = previewId === undefined ? registryPreview.current : undefined;
  const scheme =
    previewId !== undefined || registryPaint !== undefined || selection?.scheme === ''
      ? undefined
      : selection?.scheme;
  return (
    <ThemeProvider
      themeId={previewId ?? registryPaint?.variant.id ?? selection?.id ?? DEFAULT_THEME_ID}
      scheme={scheme}
      highContrast={scheme !== undefined && selection?.highContrast}
      accent={view.accent}
      density={view.density}
      textSize={view.textSize}
      catalog={catalog}
      previewCatalog={registryPaint?.catalog}
    >
      <CapabilitiesContext.Provider value={view.capabilities}>
        <TabLabelsSetting.Provider value={view.tabLabels}>
          <PreviewContext.Provider value={controller}>
            <RegistryThemePreviewContext.Provider value={registryPreview}>
              <TextSizeFailures value={unsaved}>{children}</TextSizeFailures>
              <Suspense fallback={null}>
                <TextZoom commands={source.commands} size={paintedTextSize} save={saveTextSize} />
              </Suspense>
            </RegistryThemePreviewContext.Provider>
          </PreviewContext.Provider>
        </TabLabelsSetting.Provider>
      </CapabilitiesContext.Provider>
    </ThemeProvider>
  );
}
