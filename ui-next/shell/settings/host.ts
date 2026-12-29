import type { WorkspacePage } from './workspacePages';
import type { ComponentType } from 'react';
import { rememberFocus, restoreFocus, type Remembered } from '../palette/focus';
import type { SettingsSession } from './model/session';
import { KEYMAP_PAGE_ID, pageOfTarget } from './model/target';
import type { SettingsClient } from './model/types';

// The part of Settings that is always loaded: whether the sheet is open, the page it was last on, and the loading of everything else. The sheet itself (the adapter, the session, the parts it draws) is a chunk of the build that the
// window fetches when somebody first asks for Settings (`surface.tsx`), so a window that never opens it never pays for it. A closed sheet is this store and nothing else: no node, no listener, no timer.

/** The page of Settings that was last on screen: kept for the life of the window, so that Settings opens where it was left (the old window kept its location too). Not saved: a new window starts on the first page. */
export type PageMemory = {
  readonly get: () => string | undefined;
  readonly set: (id: string) => void;
};

/** The page Settings was last on, kept in memory by whoever holds it. */
export function createPageMemory(): PageMemory {
  let id: string | undefined;
  return {
    get: () => id,
    set: (next) => {
      id = next;
    },
  };
}

export type SurfaceProps = {
  readonly session: SettingsSession;
  readonly page: PageMemory;
  readonly onClose: () => void;
};

/** What the lazy chunk gives: the sheet's component and the way to make its session (so that the session, which holds the adapter and the form model, is part of the chunk too). */
export type SurfaceModule = {
  readonly Surface: ComponentType<SurfaceProps>;
  readonly createSession: (client: SettingsClient | undefined) => SettingsSession;
};

export type SettingsSheetState =
  | { readonly open: false }
  | { readonly open: true; readonly module: SurfaceModule; readonly session: SettingsSession };

export type SettingsControl = {
  /** Where Settings opens: a `sheet` in this window (a browser has no native windows) or the host's own `window`. */
  readonly mode: 'sheet' | 'window';
  readonly getSnapshot: () => SettingsSheetState;
  readonly subscribe: (listener: () => void) => () => void;
  /**
   * Asks for Settings, on the page `target` names (a settings address, as `pluginTarget` makes it: `model/target.ts`) or, with none, where it was left. As a window, the host shows it (and focuses the one that is open) and is given the target; as a sheet, it opens when its code has arrived, on that page. Action
   * Shortcuts stays in a sheet in the workspace because it uses the workspace's live action context. Asked again while a sheet loads or is open, it does nothing but name the page for the sheet that has not drawn yet.
   */
  readonly open: (target?: string) => void;
  /** Closes the sheet, whether it is open or still loading, and gives the focus back to what had it when it was asked for. */
  readonly close: () => void;
  /** Opens a page of the workspace that a setting leads to. The sheet closes once it is open. */
  readonly openPage?: ((page: WorkspacePage) => void) | undefined;
  readonly page: PageMemory;
};

export type SettingsControlOptions = {
  /** Fetches the sheet's code: `() => import('./surface')`. Called at most once while it succeeds. */
  readonly load: () => Promise<SurfaceModule>;
  /** Where there are native windows: asks the host to show its Settings window (one instance: a second ask focuses it), on the page `target` names, or where it was left when it is given none. Absent: Settings is the sheet. A host that cannot show it leaves the person with the sheet. */
  readonly openWindow?: ((target?: string) => Promise<unknown>) | undefined;
  /** Opens a page in the workspace, and says whether it did. A successful open dismisses the sheet. */
  readonly openPage?: ((page: WorkspacePage) => boolean) | undefined;
  /** The host's settings service. Absent: the sheet reads the runtime's. */
  readonly client?: SettingsClient | undefined;
  /** Hears why the code could not be loaded. The sheet stays closed and can be asked for again. Default: the console. */
  readonly onError?: ((error: unknown) => void) | undefined;
};

const CLOSED: SettingsSheetState = Object.freeze({ open: false });

export function createSettingsControl({
  load,
  client,
  openWindow,
  openPage,
  onError,
}: SettingsControlOptions): SettingsControl {
  let state: SettingsSheetState = CLOSED;
  let loading: Promise<SurfaceModule> | undefined;
  // Somebody asked and has not closed it again: the sheet is opening or open.
  let wanted = false;
  let opener: Remembered | undefined;
  const memory = createPageMemory();
  const listeners = new Set<() => void>();

  const emit = (): void => {
    for (const listener of [...listeners]) {
      if (listeners.has(listener)) {
        listener();
      }
    }
  };

  const openSheet = (): void => {
    if (wanted) {
      return;
    }

    wanted = true;
    // The element that has the focus now is where it goes back to: asked from the page, the Settings control or the palette's command (which gives its own focus back first).
    opener = rememberFocus();
    loading ??= load();
    loading.then(
      (loaded) => {
        if (wanted && !state.open) {
          state = { open: true, module: loaded, session: loaded.createSession(client) };
          emit();
        }
      },
      (error: unknown) => {
        loading = undefined;
        if (wanted) {
          wanted = false;
          opener = undefined;
        }

        (
          onError ??
          ((cause) => {
            console.error('[settings] the sheet could not be loaded', cause);
          })
        )(error);
      },
    );
  };

  const open = (target?: string): void => {
    // The page the sheet opens on is named before its code is loaded: the sheet reads where Settings was left when it draws.
    const page = target === undefined ? undefined : pageOfTarget(target);
    const sheet = (): void => {
      if (page !== undefined) {
        memory.set(page);
      }

      openSheet();
    };

    // The Keyboard page is in the window too, but only the workspace's sheet has the live action catalogue (a plugin's suggested shortcuts). Once a sheet is on
    // its way, another Settings request belongs to it, never to a second window.
    if (wanted || openWindow === undefined || page === KEYMAP_PAGE_ID) {
      sheet();
      return;
    }

    // The host's window: shown, or focused when it is open already. When the host cannot, the sheet is what is left (nothing traps the person).
    openWindow(target).catch((error: unknown) => {
      (
        onError ??
        ((cause) => {
          console.error('[settings] the host could not show its Settings window', cause);
        })
      )(error);
      sheet();
    });
  };

  const close = (): void => {
    if (!wanted) {
      return;
    }

    wanted = false;
    const back = opener;
    opener = undefined;
    const closing = state;
    if (closing.open) {
      state = CLOSED;
      closing.session.dispose();
      emit();
      // Once the sheet is gone from the page (the browser's modal would keep the rest inert, and a focus given back under it goes nowhere): to what had it, or to the page when that is gone.
      queueMicrotask(() => {
        if (back !== undefined) {
          restoreFocus(back);
        }
      });
    }
  };

  return {
    mode: openWindow === undefined ? 'sheet' : 'window',
    getSnapshot: () => state,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    open,
    close,
    openPage:
      openPage === undefined
        ? undefined
        : (page) => {
            if (openPage(page)) {
              close();
            }
          },
    page: memory,
  };
}
