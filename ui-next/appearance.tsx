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
import {
  LivePreviewContext,
  type LivePreview,
  type PreviewChannel,
  type PreviewMessage,
} from './livePreview';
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
  /** How a preview reaches the app's other windows. Absent: it paints this window alone. */
  readonly previews?: PreviewChannel;
};

const PREVIEW_EVENT = 'appearance/preview';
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
  // The runtime's events reach every window of the app. Nothing is stored: a lost message is cosmetic, and focusing a window drops what it holds for another.
  previews: {
    send: (message) => {
      void Events.Emit(PREVIEW_EVENT, message).catch((error: unknown) => {
        console.warn('[appearance] a preview did not reach the other windows', error);
      });
    },
    listen: (listener) =>
      Events.On(PREVIEW_EVENT, (event) => {
        listener(event.data);
      }),
  },
};

type Capabilities = {
  readonly glass: boolean;
  readonly translucent: boolean;
  readonly forcedOpaque: boolean;
};
type WindowSelection = ThemeSelection & ThemeChoice;
type View = {
  readonly selection: WindowSelection | undefined;
  readonly density: Density;
  readonly textSize: TextSize;
  readonly tabLabels: TabLabels;
  readonly capabilities: Capabilities;
};
const initial: View = {
  selection: undefined,
  density: DEFAULT_DENSITY,
  textSize: DEFAULT_TEXT_SIZE,
  tabLabels: DEFAULT_TAB_LABELS,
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
type SurfaceRow = {
  readonly setting: string;
  readonly preference: 'chromeOpacity' | 'contentOpacity' | 'menuOpacity' | 'sheetOpacity';
  readonly attribute: string;
  readonly live?: boolean;
};
/**
 * The background percentages painted as attributes on the root, and the one place that says which of them preview live while a slider is dragged (`live`). Turning a setting's preview off is deleting its `live`.
 * A preview goes through the same attribute write as a saved value, at most once a frame per window, and is relayed to the app's other windows. Between gestures a window keeps only its ear on that relay: no frame, timer or observer.
 */
const surfaces: readonly SurfaceRow[] = [
  {
    setting: 'appearance.chromeOpacity',
    preference: 'chromeOpacity',
    attribute: 'data-ov-chrome-opacity',
    live: true,
  },
  {
    setting: 'appearance.contentOpacity',
    preference: 'contentOpacity',
    attribute: 'data-ov-content-opacity',
    live: true,
  },
  {
    setting: 'appearance.menuOpacity',
    preference: 'menuOpacity',
    attribute: 'data-ov-menu-opacity',
    live: true,
  },
  {
    setting: 'appearance.sheetOpacity',
    preference: 'sheetOpacity',
    attribute: 'data-ov-sheet-opacity',
    live: true,
  },
];
export function liveSurface(
  setting: string,
  rows: readonly SurfaceRow[] = surfaces,
): SurfaceRow | undefined {
  return rows.find((row) => row.live === true && row.setting === setting);
}

type HoldState = 'open' | 'sent' | 'saved';
/** A value shown over the saved one. `from`: the window it came from, `undefined` for this one. `sent` and `saved` go with the host's next answers. */
type Hold = {
  value: number;
  state: HoldState;
  readonly from: string | undefined;
  readonly gesture: number;
};
let gestures = 0;

const percentage = (value: number) => Math.max(0, Math.min(100, Math.round(value)));

function isPreviewMessage(message: unknown): message is PreviewMessage {
  if (
    typeof message !== 'object' ||
    message === null ||
    !('from' in message) ||
    !('seq' in message) ||
    !('setting' in message) ||
    !('hold' in message)
  ) {
    return false;
  }

  const { from, seq, setting, hold } = message;
  return (
    typeof from === 'string' &&
    typeof seq === 'number' &&
    typeof setting === 'string' &&
    (hold === null ||
      (typeof hold === 'object' &&
        'value' in hold &&
        typeof hold.value === 'number' &&
        'state' in hold &&
        (hold.state === 'open' || hold.state === 'sent' || hold.state === 'saved')))
  );
}

/** Theme and controls belong in React. Updating one background percentage must not wake either one. */
function viewOf(
  { preferences: p, material }: AppearanceSnapshot,
  selection: WindowSelection,
  forcedOpaque: boolean,
  previous: View,
): View {
  const capabilities = previous.capabilities;
  const sameCapabilities =
    capabilities.glass === material.glass &&
    capabilities.translucent === material.translucent &&
    capabilities.forcedOpaque === forcedOpaque;
  const tabLabels = tabLabelsOf(p.tabLabels);
  if (
    sameCapabilities &&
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
    capabilities: sameCapabilities
      ? capabilities
      : { glass: material.glass, translucent: material.translucent, forcedOpaque },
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
  const engine = useRef<Omit<LivePreview, 'supports'>>(undefined);
  const livePreview = useMemo<LivePreview>(
    () => ({
      supports: (setting) => liveSurface(setting) !== undefined,
      preview: (setting, value) => engine.current?.preview(setting, value),
      end: (setting) => engine.current?.end(setting),
      commit: (setting) => engine.current?.commit(setting),
      release: (gesture, outcome) => engine.current?.release(gesture, outcome),
    }),
    [],
  );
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
    const attributes = [
      materialAttribute,
      motionAttribute,
      ...surfaces.map((surface) => surface.attribute),
    ];
    const prior = attributes.map((key) => [key, root.getAttribute(key)] as const);
    let snapshot = boot?.appearance;
    // Boot has conservative material, not this caller's actual native backing.
    let revision = 0;
    let generation = 0;
    let queued = false;
    let live = true;
    // Values under a person's thumb, here or in another window, by setting.
    const held = new Map<string, Hold>();
    const channel = source.previews;
    const self = Math.random().toString(36).slice(2);
    let sequence = 0;
    // This window's holds that have changed since the other windows last heard of them.
    const unsent = new Set<string>();
    // The latest message heard, by window and setting.
    const heard = new Map<string, number>();
    let frame = 0;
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

    // Held values win over the snapshot, so a refresh in the middle of a drag cannot fight the preview.
    const paintSurfaces = () => {
      if (!snapshot) {
        return;
      }

      for (const surface of surfaces) {
        attribute(
          root,
          surface.attribute,
          String(held.get(surface.setting)?.value ?? snapshot.preferences[surface.preference]),
        );
      }
    };

    const send = (setting: string) => {
      unsent.delete(setting);
      const hold = held.get(setting);
      sequence += 1;
      channel?.send({
        from: self,
        seq: sequence,
        setting,
        hold: hold && hold.from === undefined ? { value: hold.value, state: hold.state } : null,
      });
    };

    const paintHeld = () => {
      frame = 0;
      paintSurfaces();
      for (const setting of unsent) {
        send(setting);
      }
    };

    const schedule = () => {
      frame ||= requestAnimationFrame(paintHeld);
    };

    // A gesture's end is told at once: a window being hidden or closed runs no more frames.
    const drop = (setting: string) => {
      held.delete(setting);
      send(setting);
      schedule();
    };

    engine.current = {
      preview: (setting, value) => {
        if (!liveSurface(setting)) {
          return;
        }

        const next = percentage(value);
        const hold = held.get(setting);
        if (hold?.from === undefined && hold?.state === 'open') {
          if (hold.value === next) {
            return;
          }

          hold.value = next;
        } else {
          gestures += 1;
          held.set(setting, { value: next, state: 'open', from: undefined, gesture: gestures });
        }

        unsent.add(setting);
        schedule();
      },
      end: (setting) => {
        const hold = held.get(setting);
        if (hold?.from === undefined && hold?.state === 'open') {
          drop(setting);
        }
      },
      commit: (setting) => {
        const hold = held.get(setting);
        if (hold?.from !== undefined || hold?.state !== 'open') {
          return undefined;
        }

        hold.state = 'sent';
        send(setting);
        return hold.gesture;
      },
      release: (gesture, outcome) => {
        for (const [setting, hold] of held) {
          if (hold.from !== undefined || hold.gesture !== gesture) {
            continue;
          }

          if (outcome === 'failed') {
            drop(setting);
          } else if (outcome === 'saved') {
            hold.state = 'saved';
            send(setting);
            refresh();
          }
        }
      },
    };

    const hear = (message: unknown) => {
      if (!isPreviewMessage(message) || message.from === self || !liveSurface(message.setting)) {
        return;
      }

      const { from, seq, setting, hold } = message;
      const key = `${from} ${setting}`;
      if (seq <= (heard.get(key) ?? 0)) {
        return;
      }

      heard.set(key, seq);
      if (hold) {
        held.set(setting, { value: percentage(hold.value), state: hold.state, from, gesture: 0 });
        if (hold.state === 'saved') {
          refresh();
        }
      } else if (held.get(setting)?.from === from) {
        held.delete(setting);
      } else {
        return;
      }

      schedule();
    };

    // Another window cannot be in a gesture once this one has the focus: its slider cancels on blur. This also ends the hold of a window that died without a word.
    const dropForeign = () => {
      for (const [setting, hold] of held) {
        if (hold.from === undefined) {
          continue;
        }

        if (hold.state === 'open') {
          held.delete(setting);
          schedule();
        } else {
          hold.state = 'saved';
        }
      }
    };

    // This window is going: its holds that no save stands behind go with it.
    const leave = () => {
      for (const [setting, hold] of held) {
        if (hold.from === undefined && hold.state === 'open') {
          drop(setting);
        }
      }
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
      const mode =
        !forced &&
        p.windowMaterial !== 'opaque' &&
        (effective === 'translucent' || effective === 'glass' || effective === 'in-page')
          ? effective
          : 'opaque';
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
        void source.read().then(
          (next) => {
            if (!live || ticket !== generation) {
              return;
            }

            const news = next.revision > revision;
            // A read asked after a save took answers for it, with news or without; a save of unknown fate waits for news.
            let dropped = false;
            for (const [setting, hold] of held) {
              if (hold.state === 'saved' || (news && hold.state === 'sent')) {
                held.delete(setting);
                dropped = true;
              }
            }

            if (news) {
              revision = next.revision;
              snapshot = next;
              paint();
            } else if (dropped) {
              paintSurfaces();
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
    const offPreviews = channel?.listen(hear);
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
    window.addEventListener('focus', dropForeign);
    window.addEventListener('focus', refresh);
    window.addEventListener('pagehide', leave);
    window.addEventListener('online', refresh);
    paint();
    refresh();
    return () => {
      leave();
      live = false;
      engine.current = undefined;
      offPreviews?.();
      cancelAnimationFrame(frame);
      held.clear();
      accept.current = undefined;
      settle();
      offChange();
      offReconnect();
      offCatalog();
      for (const query of queries) {
        query.removeEventListener('change', paintVisible);
      }

      document.removeEventListener('visibilitychange', onVisibility);
      window.removeEventListener('focus', dropForeign);
      window.removeEventListener('focus', refresh);
      window.removeEventListener('pagehide', leave);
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
      density={view.density}
      textSize={view.textSize}
      catalog={catalog}
      previewCatalog={registryPaint?.catalog}
    >
      <CapabilitiesContext.Provider value={view.capabilities}>
        <TabLabelsSetting.Provider value={view.tabLabels}>
          <PreviewContext.Provider value={controller}>
            <LivePreviewContext.Provider value={livePreview}>
              <RegistryThemePreviewContext.Provider value={registryPreview}>
                <TextSizeFailures value={unsaved}>{children}</TextSizeFailures>
                <Suspense fallback={null}>
                  <TextZoom commands={source.commands} size={paintedTextSize} save={saveTextSize} />
                </Suspense>
              </RegistryThemePreviewContext.Provider>
            </LivePreviewContext.Provider>
          </PreviewContext.Provider>
        </TabLabelsSetting.Provider>
      </CapabilitiesContext.Provider>
    </ThemeProvider>
  );
}
