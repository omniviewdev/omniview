import {
  DEFAULT_DENSITY, DEFAULT_TEXT_SIZE, DEFAULT_THEME_ID, DENSITIES, TEXT_SIZES,
  ThemeProvider, type Density, type TextSize, type ThemeCatalog,
} from '@omniviewdev/kit';
import { SettingsService, type AppearanceSnapshot } from '@omniviewdev/runtime/api';
import { Events, onEventsReconnect } from '@omniviewdev/runtime/runtime';
import { createContext, useContext, useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import type { ThemeSelection } from '../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/settings/models';
import { DEFAULT_TAB_LABELS, tabLabelsOf, type TabLabels } from './shell/labels';
import { LivePreviewContext, type LivePreview } from './livePreview';
import { HOST_SCOPE } from './shell/settings/model/types';
import { RegistryThemePreviewContext, useRegistryThemeSession } from './registryThemePreview';
import type { FirstPaint } from './themeBootstrap';
import { useThemeCatalog, type ThemeCatalogSource } from './themeCatalog';
import { readAppearanceMedia, themeSelection, type AppearanceMedia, type ThemeChoice } from './themeSelection';

type ThemeSlot = 'theme' | 'themeDark' | 'themeLight';

export type AppearanceSource = {
  readonly read: () => Promise<AppearanceSnapshot>;
  readonly changed: (listener: (revision: number) => void) => () => void;
  readonly reconnect: (listener: () => void) => () => void;
  readonly commitTheme?: (id: string, slot: ThemeSlot) => Promise<boolean>;
};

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
  changed: (listener) => Events.On('appearance/changed', (event) => {
    listener(event.data);
  }),
  reconnect: (listener) => onEventsReconnect(listener),
  commitTheme: async (id, slot) => {
    const result = await SettingsService.Commit(HOST_SCOPE, { [`appearance.${slot}`]: id });
    return result.applied && !result.uncertain;
  },
};

type Capabilities = { readonly glass: boolean; readonly translucent: boolean; readonly forcedOpaque: boolean };
type WindowSelection = ThemeSelection & ThemeChoice;
type View = {
  readonly selection: WindowSelection | undefined;
  readonly density: Density;
  readonly textSize: TextSize;
  readonly tabLabels: TabLabels;
  readonly capabilities: Capabilities;
};
const initial: View = {
  selection: undefined, density: DEFAULT_DENSITY, textSize: DEFAULT_TEXT_SIZE, tabLabels: DEFAULT_TAB_LABELS,
  capabilities: { glass: false, translucent: true, forcedOpaque: false },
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
const materialAttribute = 'data-ov-material';
const motionAttribute = 'data-ov-motion';
/**
 * The background percentages painted as attributes on the root, and the one place that says which of them preview live while a slider is dragged (`live`). Turning a setting's preview off is deleting its `live`.
 * A live preview goes through the same attribute write as a saved value, at most once a frame, and costs nothing while nobody drags: no listener, observer or timer is kept between gestures.
 */
const surfaces = [
  { setting: 'appearance.chromeOpacity', preference: 'chromeOpacity', attribute: 'data-ov-chrome-opacity', live: true },
  { setting: 'appearance.contentOpacity', preference: 'contentOpacity', attribute: 'data-ov-content-opacity', live: true },
  { setting: 'appearance.menuOpacity', preference: 'menuOpacity', attribute: 'data-ov-menu-opacity', live: true },
  { setting: 'appearance.sheetOpacity', preference: 'sheetOpacity', attribute: 'data-ov-sheet-opacity', live: true },
] as const;
type Surface = (typeof surfaces)[number];
const liveSurface = (setting: string): Surface | undefined => surfaces.find((surface) => surface.live && surface.setting === setting);

/** Theme and controls belong in React. Updating one background percentage must not wake either one. */
function viewOf({ preferences: p, material }: AppearanceSnapshot, selection: WindowSelection, forcedOpaque: boolean, previous: View): View {
  const capabilities = previous.capabilities;
  const sameCapabilities = capabilities.glass === material.glass && capabilities.translucent === material.translucent && capabilities.forcedOpaque === forcedOpaque;
  const tabLabels = tabLabelsOf(p.tabLabels);
  if (sameCapabilities && previous.selection === selection && previous.density === p.density && previous.textSize === p.textSize && previous.tabLabels === tabLabels) {
    return previous;
  }

  return {
    selection,
    density: DENSITIES.find((density) => density === p.density) ?? DEFAULT_DENSITY,
    textSize: TEXT_SIZES.find((size) => size === p.textSize) ?? DEFAULT_TEXT_SIZE,
    tabLabels,
    capabilities: sameCapabilities ? capabilities : { glass: material.glass, translucent: material.translucent, forcedOpaque },
  };
}

function selectedTheme(catalog: ThemeCatalog, selection: ThemeChoice) {
  return catalog.resolve(selection.id, selection.scheme || undefined, selection.highContrast);
}

function requiresOpaque(snapshot: AppearanceSnapshot, media: AppearanceMedia, theme?: { readonly contrast: string; readonly material: string }) {
  return media.solid.matches || media.contrast.matches || snapshot.preferences.reduceTransparency || snapshot.material.forcedOpaque || theme?.contrast === 'high' || theme?.material === 'opaque-only';
}

function attribute(root: HTMLElement, key: string, value: string) {
  if (root.getAttribute(key) !== value) {
    root.setAttribute(key, value);
  }
}

/** One reader per window. Preview only changes the provider's palette, never the committed projection. */
export function WindowAppearance({ children, source = host, themeSource, boot }: {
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
  const acceptTheme = useRef<AppearanceSource['commitTheme']>(undefined);
  const engine = useRef<Pick<LivePreview, 'preview' | 'release'>>(undefined);
  const livePreview = useMemo<LivePreview>(() => ({
    supports: (setting) => liveSurface(setting) !== undefined,
    preview: (setting, value) => engine.current?.preview(setting, value),
    release: (setting, saved) => engine.current?.release(setting, saved),
  }), []);
  const [previewId, setPreviewId] = useState<string>();
  const registryPreview = useRegistryThemeSession();
  const closeRegistryPreview = registryPreview.close;
  const controller = useMemo<ThemePreview>(() => ({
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
      if (!theme || !selection || !source.commitTheme) {
        return false;
      }

      const slot = selection.scheme === '' ? 'theme' : theme.scheme === 'dark' ? 'themeDark' : 'themeLight';
      try {
        if (!await source.commitTheme(id, slot)) {
          return false;
        }

        const accepted = await acceptTheme.current?.(id, slot) ?? false;
        if (accepted) {
          closeRegistryPreview();
        }

        return accepted;
      } catch {
        return false;
      }
    },
  }), [catalog, closeRegistryPreview, source]);
  useLayoutEffect(() => {
    boot?.handoff();
  }, [boot]);

  useEffect(() => {
    const root = document.documentElement;
    const attributes = [materialAttribute, motionAttribute, ...surfaces.map((surface) => surface.attribute)];
    const prior = attributes.map((key) => [key, root.getAttribute(key)] as const);
    let snapshot = boot?.appearance;
    // Boot has conservative material, not this caller's actual native backing.
    let revision = 0;
    let generation = 0;
    let queued = false;
    let live = true;
    // A value under a person's thumb, by setting. `released`: the save was sent, and the value stays until the next saved snapshot replaces it.
    const held = new Map<string, { value: number; released: boolean }>();
    let frame = 0;
    let accepted: { readonly id: string; readonly slot: ThemeSlot; readonly resolve: (ok: boolean) => void } | undefined;

    const settle = (next?: AppearanceSnapshot) => {
      const waiting = accepted;
      accepted = undefined;
      if (waiting) {
        waiting.resolve(next?.preferences[waiting.slot] === waiting.id);
      }
    };

    // Held values win over the snapshot, so a refresh in the middle of a drag cannot fight the preview.
    const paintSurfaces = () => {
      if (!snapshot) {
        return;
      }

      for (const surface of surfaces) {
        attribute(root, surface.attribute, String(held.get(surface.setting)?.value ?? snapshot.preferences[surface.preference]));
      }
    };

    const paintHeld = () => {
      frame = 0;
      if (live) {
        paintSurfaces();
      }
    };

    engine.current = {
      preview: (setting, value) => {
        const surface = liveSurface(setting);
        if (!surface || !snapshot) {
          return;
        }

        const next = Math.max(0, Math.min(100, Math.round(value)));
        if (next === snapshot.preferences[surface.preference]) {
          held.delete(setting);
        } else {
          held.set(setting, { value: next, released: false });
        }

        frame ||= requestAnimationFrame(paintHeld);
      },
      release: (setting, saved) => {
        const entry = held.get(setting);
        if (!entry) {
          return;
        }

        if (saved) {
          entry.released = true;
        } else {
          held.delete(setting);
          frame ||= requestAnimationFrame(paintHeld);
        }
      },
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
      // No desktop reveal until this window's native backing is ready. Unrecognized modes stay solid.
      const effective = material.effective;
      const mode = !forced && p.windowMaterial !== 'opaque' && (effective === 'translucent' || effective === 'glass' || effective === 'in-page') ? effective : 'opaque';
      attribute(root, materialAttribute, mode);
      // Keep the preference, not a sample of the OS: system CSS follows live media changes in each window.
      attribute(root, motionAttribute, p.motion);
      paintSurfaces();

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
        void source.read().then((next) => {
          if (!live || ticket !== generation) {
            return;
          }

          if (next.revision > revision) {
            revision = next.revision;
            snapshot = next;
            for (const [setting, entry] of held) {
              if (entry.released) {
                held.delete(setting);
              }
            }

            paint();
          }

          settle(snapshot);
        }, () => {
          // Keep the last committed paints (solid before the first read). Reconnect or showing the window asks again.
          if (live && ticket === generation) {
            settle();
          }
        });
      });
    };

    // The application targets ES2023; only its test project has Promise.withResolvers.
    acceptTheme.current = async (id, slot) => new Promise((resolve) => {
      settle();
      accepted = { id, slot, resolve };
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
      setPreviewId((id) => id && catalog.getSnapshot().some((theme) => theme.id === id) ? id : undefined);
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
    window.addEventListener('focus', refresh);
    window.addEventListener('online', refresh);
    paint();
    refresh();
    return () => {
      live = false;
      engine.current = undefined;
      cancelAnimationFrame(frame);
      held.clear();
      acceptTheme.current = undefined;
      settle();
      offChange();
      offReconnect();
      offCatalog();
      for (const query of queries) {
        query.removeEventListener('change', paintVisible);
      }

      document.removeEventListener('visibilitychange', onVisibility);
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
  const scheme = previewId !== undefined || registryPaint !== undefined || selection?.scheme === '' ? undefined : selection?.scheme;
  return (
    <ThemeProvider themeId={previewId ?? registryPaint?.variant.id ?? selection?.id ?? DEFAULT_THEME_ID}
      scheme={scheme} highContrast={scheme !== undefined && selection?.highContrast} density={view.density}
      textSize={view.textSize} catalog={catalog} previewCatalog={registryPaint?.catalog}>
      <CapabilitiesContext.Provider value={view.capabilities}>
        <TabLabelsSetting.Provider value={view.tabLabels}>
          <PreviewContext.Provider value={controller}>
            <LivePreviewContext.Provider value={livePreview}>
              <RegistryThemePreviewContext.Provider value={registryPreview}>{children}</RegistryThemePreviewContext.Provider>
            </LivePreviewContext.Provider>
          </PreviewContext.Provider>
        </TabLabelsSetting.Provider>
      </CapabilitiesContext.Provider>
    </ThemeProvider>
  );
}
