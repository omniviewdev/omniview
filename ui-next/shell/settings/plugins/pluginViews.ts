import {
  admitSettingsViews,
  type SettingsViewRegistrations,
} from '../../../plugins/contract/settingsViews';
import { BundleTimeoutError } from '../../../plugins/loader/failure';
import { importBundle } from '../../../plugins/loader/importBundle';

// The Settings window's dealing with the code of a plugin's custom views. A plugin's bundle is imported only when a person opens a row or a page that declares a view of the plugin (`handle.open`), never at the window's start and never for a search (a view is
// searched by what its setting declares). The import is bounded (4 s), a bundle that does not load, does not provide the view or whose view throws gives the standard control, and a view that throws three times in a window's life is switched off for it. The epoch
// moves when the host is told the plugins changed (`fence`): what a view of the old epoch held is refused from then on, and the views are asked for again.
//
// Plain TypeScript, no React: `pluginSlots.tsx` draws what these handles say.

/** How long a bundle has to load in Settings. */
export const SETTINGS_IMPORT_TIMEOUT_MS = 4000;
/** How many times one view may throw while it draws before it is switched off for the life of the window. */
export const SLOT_FAILURE_LIMIT = 3;

export type SlotKind = 'editor' | 'page';
export type SlotReason = 'import' | 'timeout' | 'missing' | 'render' | 'disabled';

/** What the host tells its telemetry of a view that failed (`settings.slot.failed`): never a message of the plugin's own. */
export type SlotFailure = {
  readonly pluginId: string;
  readonly slotId: string;
  readonly kind: SlotKind;
  readonly reason: SlotReason;
  readonly error?: unknown;
};

const SENTENCES: Readonly<Record<SlotReason, string>> = {
  import: 'its interface could not be loaded',
  timeout: 'its interface took too long to load',
  missing: 'the plugin does not provide it',
  render: 'it stopped working',
  disabled: 'it stopped working repeatedly',
};

export type SlotState =
  | { readonly phase: 'idle' }
  | { readonly phase: 'loading' }
  | { readonly phase: 'ready'; readonly epoch: number; readonly component: unknown }
  | { readonly phase: 'failed'; readonly reason: SlotReason; readonly sentence: string }
  | { readonly phase: 'disabled'; readonly reason: SlotReason; readonly sentence: string };

export type SlotHandle = {
  readonly pluginId: string;
  readonly id: string;
  readonly kind: SlotKind;
  readonly getSnapshot: () => SlotState;
  readonly subscribe: (listener: () => void) => () => void;
  /** Starts the import when nothing has: the one place a plugin's code is asked for. */
  readonly open: () => void;
  /** Asks again after a failure. A view that was switched off is not asked again. */
  readonly retry: () => void;
  /** The view threw while it drew or ran. */
  readonly crashed: (error: unknown) => void;
  /** Whether `epoch` is the live one and this view is still the one drawn: what a call from the view is checked against. */
  readonly valid: (epoch: number) => boolean;
};

export type PluginViewsOptions = {
  /** Fetches and links a plugin's bundle and answers its exports. The loader's (`importBundle`) unless a test gives its own. */
  readonly load?:
    | ((pluginId: string, timeoutMs: number, signal: AbortSignal) => Promise<unknown>)
    | undefined;
  readonly timeoutMs?: number | undefined;
  readonly report?: ((failure: SlotFailure) => void) | undefined;
};

export type PluginViews = {
  readonly handle: (kind: SlotKind, pluginId: string, id: string) => SlotHandle;
  /** These plugins were reloaded, updated, stopped or removed: their epoch moves, their bundles are dropped, and their views that loaded or failed are asked for again by whatever shows them. A view switched off stays off; other plugins' are untouched. */
  readonly fence: (pluginIds: readonly string[]) => void;
  readonly epoch: (pluginId: string) => number;
  /** Sets where failures are told (the window's telemetry). */
  readonly setReporter: (report: ((failure: SlotFailure) => void) | undefined) => void;
  readonly dispose: () => void;
};

const isTimeout = (error: unknown): boolean =>
  error instanceof BundleTimeoutError ||
  (error instanceof Error && error.name === 'BundleTimeoutError');

export function createPluginViews(options: PluginViewsOptions = {}): PluginViews {
  const load =
    options.load ??
    (async (pluginId: string, timeoutMs: number, signal: AbortSignal) =>
      importBundle(pluginId, timeoutMs, signal));
  const timeoutMs = options.timeoutMs ?? SETTINGS_IMPORT_TIMEOUT_MS;
  let report = options.report;
  const stop = new AbortController();
  const epochs = new Map<string, number>();
  const epochOf = (pluginId: string): number => epochs.get(pluginId) ?? 0;
  const bundles = new Map<
    string,
    { readonly epoch: number; readonly promise: Promise<SettingsViewRegistrations> }
  >();
  const handles = new Map<string, SlotHandle & { readonly reset: () => void }>();

  const bundleOf = async (pluginId: string): Promise<SettingsViewRegistrations> => {
    const known = bundles.get(pluginId);
    if (known?.epoch === epochOf(pluginId)) {
      return known.promise;
    }

    // The loader holds its own deadline; this one holds a loader that does not.
    const { promise: late, reject } = Promise.withResolvers<never>();
    const timer = setTimeout(() => {
      reject(new BundleTimeoutError(timeoutMs));
    }, timeoutMs);
    const promise = Promise.race([load(pluginId, timeoutMs, stop.signal), late])
      .then(admitSettingsViews)
      .finally(() => {
        clearTimeout(timer);
      });
    const entry = { epoch: epochOf(pluginId), promise };
    bundles.set(pluginId, entry);
    // A bundle that failed is not remembered: the next ask imports again.
    promise.catch(() => {
      if (bundles.get(pluginId) === entry) {
        bundles.delete(pluginId);
      }
    });
    return promise;
  };

  const make = (
    kind: SlotKind,
    pluginId: string,
    id: string,
  ): SlotHandle & { readonly reset: () => void } => {
    let state: SlotState = { phase: 'idle' };
    let crashes = 0;
    const listeners = new Set<() => void>();
    const set = (next: SlotState): void => {
      state = next;
      for (const listener of [...listeners]) {
        listener();
      }
    };

    const fail = (reason: SlotReason, error?: unknown): void => {
      report?.({ pluginId, slotId: id, kind, reason, ...(error === undefined ? {} : { error }) });
      set({ phase: 'failed', reason, sentence: SENTENCES[reason] });
    };

    const self: SlotHandle & { readonly reset: () => void } = {
      pluginId,
      id,
      kind,
      getSnapshot: () => state,
      subscribe: (listener) => {
        listeners.add(listener);
        return () => {
          listeners.delete(listener);
        };
      },
      open: () => {
        if (state.phase !== 'idle') {
          return;
        }

        const mine = epochOf(pluginId);
        set({ phase: 'loading' });
        bundleOf(pluginId).then(
          (registrations) => {
            if (mine !== epochOf(pluginId) || state.phase !== 'loading') {
              return;
            }

            const found =
              kind === 'editor'
                ? registrations.editors.get(id)?.editor
                : registrations.pages.get(id)?.page;
            if (found === undefined) {
              fail('missing');
              return;
            }

            set({ phase: 'ready', epoch: mine, component: found });
          },
          (error: unknown) => {
            if (mine !== epochOf(pluginId) || state.phase !== 'loading') {
              return;
            }

            fail(isTimeout(error) ? 'timeout' : 'import', error);
          },
        );
      },
      retry: () => {
        if (state.phase === 'failed') {
          set({ phase: 'idle' });
          self.open();
        }
      },
      crashed: (error) => {
        if (state.phase === 'disabled') {
          return;
        }

        crashes += 1;
        if (crashes >= SLOT_FAILURE_LIMIT) {
          report?.({ pluginId, slotId: id, kind, reason: 'disabled', error });
          set({ phase: 'disabled', reason: 'disabled', sentence: SENTENCES.disabled });
          return;
        }

        fail('render', error);
      },
      valid: (at) => at === epochOf(pluginId) && state.phase === 'ready' && state.epoch === at,
      reset: () => {
        if (state.phase !== 'disabled' && state.phase !== 'idle') {
          set({ phase: 'idle' });
        }
      },
    };
    return self;
  };

  return {
    handle: (kind, pluginId, id) => {
      const key = `${kind}\u0000${pluginId}\u0000${id}`;
      let handle = handles.get(key);
      if (handle === undefined) {
        handle = make(kind, pluginId, id);
        handles.set(key, handle);
      }

      return handle;
    },
    fence: (pluginIds) => {
      for (const pluginId of pluginIds) {
        epochs.set(pluginId, epochOf(pluginId) + 1);
        bundles.delete(pluginId);
      }

      for (const handle of handles.values()) {
        if (pluginIds.includes(handle.pluginId)) {
          handle.reset();
        }
      }
    },
    epoch: epochOf,
    setReporter: (next) => {
      report = next;
    },
    dispose: () => {
      stop.abort();
      bundles.clear();
      handles.clear();
    },
  };
}
