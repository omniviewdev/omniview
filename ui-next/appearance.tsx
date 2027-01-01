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
  /** How a preview reaches the app's other windows and its host. Absent: it paints this window alone. */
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
  // The runtime's events reach every window of the app, and the host, which puts the desktop behind a window that was solid. Nothing is stored: a lost message is cosmetic, and focusing a window drops what it holds for another.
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

/** Why a window is solid whatever a person chose for it: what the one setting, the theme or the system asks for. */
export type SolidReason =
  | 'reduced'
  | 'high-contrast-theme'
  | 'solid-theme'
  | 'system-contrast'
  | 'system-transparency'
  | 'system';
type Capabilities = {
  /** The system can show the desktop through a window's ground. */
  readonly glass: boolean;
  /** The web view keeps its own ground, on a system that could show the desktop. */
  readonly webview: boolean;
  readonly solid: SolidReason | undefined;
};
type WindowSelection = ThemeSelection & ThemeChoice;
type View = {
  readonly selection: WindowSelection | undefined;
  readonly density: Density;
  readonly textSize: TextSize;
  readonly tabLabels: TabLabels;
  readonly accent: { readonly dark: string; readonly light: string };
  /** What the frame's ink is worked out for; none where the window is solid whatever was chosen. */
  readonly transparency: number | undefined;
  readonly capabilities: Capabilities;
};
const initial: View = {
  selection: undefined,
  density: DEFAULT_DENSITY,
  textSize: DEFAULT_TEXT_SIZE,
  tabLabels: DEFAULT_TAB_LABELS,
  accent: { dark: '', light: '' },
  transparency: undefined,
  capabilities: { glass: false, webview: false, solid: undefined },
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

/** The one setting that is painted while its slider is held. A preview is painted at most once a frame per window and told to the app's other windows. Between gestures a window keeps only its ear on that: no frame, timer or observer. */
const LIVE_SETTING = 'appearance.transparency';

/** A value shown over the saved one. `from`: the window it came from, `undefined` for this one. `sent` and `saved` go with the host's next answers. */
type Hold = {
  value: number;
  state: 'open' | 'sent' | 'saved';
  /** Nobody will tell how its save ended: the next news answers for it. */
  lost?: boolean;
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
    setting === LIVE_SETTING &&
    (hold === null ||
      (typeof hold === 'object' &&
        'value' in hold &&
        typeof hold.value === 'number' &&
        'state' in hold &&
        (hold.state === 'open' || hold.state === 'sent' || hold.state === 'saved')))
  );
}

/** Theme and controls belong in React. What only the root says must not wake either one. */
function viewOf(
  { preferences: p, material }: AppearanceSnapshot,
  selection: WindowSelection,
  solid: SolidReason | undefined,
  previous: View,
  held?: number,
): View {
  const transparency =
    solid !== undefined || !material.available ? undefined : (held ?? percentage(p.transparency));
  const capabilities = previous.capabilities;
  const accent = previous.accent;
  const sameAccent = accent.dark === material.accentDark && accent.light === material.accentLight;
  const sameCapabilities =
    capabilities.glass === material.available &&
    capabilities.webview === (material.reason === 'webview') &&
    capabilities.solid === solid;
  const tabLabels = tabLabelsOf(p.tabLabels);
  if (
    sameCapabilities &&
    sameAccent &&
    previous.transparency === transparency &&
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
    transparency,
    capabilities: sameCapabilities
      ? capabilities
      : { glass: material.available, webview: material.reason === 'webview', solid },
  };
}

function selectedTheme(catalog: ThemeCatalog, selection: ThemeChoice) {
  return catalog.resolve(selection.id, selection.scheme || undefined, selection.highContrast);
}

function solidReason(
  snapshot: AppearanceSnapshot,
  media: AppearanceMedia,
  theme?: { readonly contrast: string; readonly material: string },
): SolidReason | undefined {
  // What a person can change in these settings comes first; the system turns on both of its own for more contrast.
  if (snapshot.preferences.reduceTransparency) {
    return 'reduced';
  }

  if (media.contrast.matches) {
    return 'system-contrast';
  }

  if (media.solid.matches) {
    return 'system-transparency';
  }

  if (theme?.contrast === 'high') {
    return 'high-contrast-theme';
  }

  if (theme?.material === 'opaque-only') {
    return 'solid-theme';
  }

  return snapshot.material.forcedOpaque ? 'system' : undefined;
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
    return viewOf(snapshot, selection, solidReason(snapshot, media, theme), initial);
  });
  const catalog = useThemeCatalog(themeSource, view.selection, boot?.catalog);
  const applied = useRef(view);
  /** Reads again after a save and answers whether the host now holds the value. */
  const accept =
    useRef<(key: ThemeSlot | 'textSize', value: string) => Promise<boolean>>(undefined);
  const engine = useRef<Omit<LivePreview, 'supports'>>(undefined);
  const livePreview = useMemo<LivePreview>(
    () => ({
      supports: (setting) => setting === LIVE_SETTING,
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
    const attributes = [glassAttribute, inactiveAttribute, motionAttribute];
    const prior = attributes.map((key) => [key, root.getAttribute(key)] as const);
    let snapshot = boot?.appearance;
    // Boot has conservative material, not this caller's actual native backing.
    let revision = 0;
    let generation = 0;
    let queued = false;
    let live = true;
    /** What is under a person's thumb, here or in another window. */
    let held: Hold | undefined;
    const channel = source.previews;
    const self = Math.random().toString(36).slice(2);
    let sequence = 0;
    /** This window's hold has changed since the other windows last heard of it. */
    let unsent = false;
    /** The latest message heard from each window. */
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

    const send = () => {
      unsent = false;
      sequence += 1;
      channel?.send({
        from: self,
        seq: sequence,
        setting: LIVE_SETTING,
        hold: held && held.from === undefined ? { value: held.value, state: held.state } : null,
      });
    };

    const schedule = () => {
      frame ||= requestAnimationFrame(() => {
        frame = 0;
        paint();
        if (unsent) {
          send();
        }
      });
    };

    // A gesture's end is told at once: a window being hidden or closed runs no more frames.
    const drop = () => {
      held = undefined;
      send();
      schedule();
    };

    engine.current = {
      preview: (setting, value) => {
        if (setting !== LIVE_SETTING) {
          return;
        }

        const next = percentage(value);
        if (held?.from === undefined && held?.state === 'open') {
          if (held.value === next) {
            return;
          }

          held.value = next;
        } else {
          gestures += 1;
          held = { value: next, state: 'open', from: undefined, gesture: gestures };
        }

        unsent = true;
        schedule();
      },
      end: (setting) => {
        if (setting === LIVE_SETTING && held?.from === undefined && held?.state === 'open') {
          drop();
        }
      },
      commit: (setting) => {
        if (setting !== LIVE_SETTING || held?.from !== undefined || held?.state !== 'open') {
          return undefined;
        }

        held.state = 'sent';
        send();
        return held.gesture;
      },
      release: (gesture, outcome) => {
        if (held?.from !== undefined || held?.gesture !== gesture) {
          return;
        }

        if (outcome === 'failed') {
          drop();
        } else if (outcome === 'saved') {
          held.state = 'saved';
          send();
          refresh();
        } else {
          held.lost = true;
        }
      },
    };

    const hear = (message: unknown) => {
      if (!isPreviewMessage(message) || message.from === self) {
        return;
      }

      const { from, seq, hold } = message;
      if (seq <= (heard.get(from) ?? 0)) {
        return;
      }

      heard.set(from, seq);
      if (hold) {
        held = { value: percentage(hold.value), state: hold.state, from, gesture: 0 };
        if (hold.state === 'saved') {
          refresh();
        }
      } else if (held?.from === from) {
        held = undefined;
      } else {
        return;
      }

      schedule();
    };

    // Another window cannot be in a gesture once this one has the focus: its slider cancels on blur. This also ends the hold of a window that died without a word.
    const dropForeign = () => {
      if (held?.from === undefined) {
        return;
      }

      if (held.state === 'open') {
        held = undefined;
        schedule();
      } else {
        held.state = 'saved';
      }
    };

    // This window is going: its hold that no save stands behind goes with it.
    const leave = () => {
      if (held?.from === undefined && held?.state === 'open') {
        drop();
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

      const solid = solidReason(snapshot, media, selectedTheme(catalog, selection));
      // Never before this window's own backing is ready: until the host says so, the ground is solid.
      const transparency = held?.value ?? p.transparency;
      root.toggleAttribute(
        glassAttribute,
        solid === undefined && transparency > 0 && material.glass,
      );
      // Keep the preference, not a sample of the OS: system CSS follows live media changes in each window.
      attribute(root, motionAttribute, p.motion);

      const next = viewOf(snapshot, selection, solid, applied.current, held?.value);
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
            // A read asked after a save ended answers for it. One in the middle of a save does so only where it holds another value than before: the material that a drag brought is news too.
            const dropped =
              held?.state === 'saved' ||
              (news &&
                held?.state === 'sent' &&
                (held.lost === true ||
                  next.preferences.transparency !== snapshot?.preferences.transparency));
            if (dropped) {
              held = undefined;
            }

            if (news) {
              revision = next.revision;
              snapshot = next;
            }

            if (news || dropped) {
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
    window.addEventListener('focus', paintActive);
    window.addEventListener('blur', paintActive);
    window.addEventListener('focus', dropForeign);
    window.addEventListener('pagehide', leave);
    window.addEventListener('focus', refresh);
    window.addEventListener('online', refresh);
    paintActive();
    paint();
    refresh();
    return () => {
      leave();
      live = false;
      engine.current = undefined;
      offPreviews?.();
      cancelAnimationFrame(frame);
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
      window.removeEventListener('focus', dropForeign);
      window.removeEventListener('pagehide', leave);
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
      transparency={view.transparency}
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
