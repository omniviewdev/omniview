import {
  activate,
  activateOffset,
  canGo,
  consumeReveal,
  goto,
  historyList,
  keep,
  last,
  markAttention,
  pin,
  refresh,
  reload,
  reorder,
  setKeepAlive,
  setPageState,
  setDraft,
  setViewTitle,
  step,
} from './arrange';
import { areaOfTab, inArea, sameArea } from './area';
import {
  adopt,
  canReopen,
  close,
  closeMany,
  closePlugin,
  closeSet,
  detach,
  duplicate,
  reopen,
} from './close';
import { normaliseKeepAlive } from './keepAlive';
import { ensureHome, navigate, open, replace } from './open';
import { serialise } from './persist';
import { guardContributions, logError, type ErrorHook } from './plugins';
import type { Context } from './resolve';
import { createSelectors } from './selectors';
import { applyKeepAlive, emptyState, patch, type Step } from './state';
import type {
  AreaFace,
  AreaKey,
  Attention,
  CloseResult,
  CloseScope,
  Contributions,
  TabDestination,
  Guard,
  HistoryDirection,
  HistoryItem,
  KeepAlive,
  NavigateOptions,
  NavigationGuard,
  OpenOptions,
  OpenResult,
  PersistedTabs,
  Preferences,
  ReopenCheck,
  ReopenOptions,
  RouteInput,
  Selectors,
  ExtensionViewRoute,
  TabId,
  TabResult,
  TabRoute,
  TabsState,
  TabWindows,
  ViewWords,
} from './types';
import { addListener, tellPresent } from '../../../listen';

// The store: one immutable snapshot, `subscribe`, and the operations. It is the shape `useSyncExternalStore` wants (`getSnapshot` and `subscribe`), and nothing in it knows
// React. A selector from `selectors` applied to the snapshot gives each consumer its own slice.

export type TabsStoreOptions = {
  /** What the plugins say; see `Contributions`. */
  readonly contributions: Contributions;
  /** A state from `restoreTabs`. Default: an empty strip, which opens the home page when one is offered. */
  readonly initial?: TabsState | undefined;
  /** Overrides the policy of `initial`; see `KeepAlive` and `DEFAULT_KEEP_ALIVE`. */
  readonly keepAlive?: Partial<KeepAlive> | undefined;
  /** The settings that change where a search result opens; read at each open. Default: smart, with a preview tab. */
  readonly preferences?: (() => Preferences) | undefined;
  /** Which moves keep the page that is drawn, and so the mark of its forms (`Context.keepsPage`). Default: none. */
  readonly keepsPage?: Context['keepsPage'];
  /** `Context.samePage`. */
  readonly samePage?: Context['samePage'];
  /** `Context.holds`. */
  readonly holds?: Context['holds'];
  /** Makes a tab id. Default: a random UUID. */
  readonly newId?: (() => TabId) | undefined;
  /** Hears every failure of a plugin's code. Default: the console. */
  readonly onError?: ErrorHook | undefined;
};

export type TabsStore = {
  readonly getSnapshot: () => TabsState;
  /** Called after every change of the snapshot, and never for an operation that changed nothing. Returns the function that stops it. */
  readonly subscribe: (listener: () => void) => () => void;
  /** Called with the new value when what `select` reads changed by `equals` (default `Object.is`). */
  readonly subscribeTo: <T>(
    select: (state: TabsState) => T,
    listener: (value: T, previous: T) => void,
    equals?: (a: T, b: T) => boolean,
  ) => () => void;
  readonly selectors: Selectors;

  /** Where a destination lands (ch16 S64); see `OpenResult`. */
  readonly open: (destination: TabDestination, options?: OpenOptions) => OpenResult;
  /** Moves a tab to a destination: pushes history (or replaces the current entry), clears the page. */
  readonly navigate: (
    id: TabId,
    destination: TabDestination,
    options?: NavigateOptions,
  ) => TabResult;
  /** A change inside the page that is part of its route: replaces the current history entry and keeps the page. A mounted view changes its parameters alone. */
  readonly replace: (id: TabId, route: RouteInput | ExtensionViewRoute) => TabResult;

  /** The area of a tab (`area.ts`); `undefined` for one that waits for a choice of its connection, and for no tab. */
  readonly areaOf: (id: TabId) => AreaKey | undefined;
  /** What a person knows the area of a tab by. */
  readonly areaFace: (id: TabId) => AreaFace;
  /** The tabs of the area of a tab, in the order of the strip. */
  readonly inArea: (id: TabId) => readonly TabId[];
  /** Whether the tab can go to `route` itself; anything else opens as another tab. */
  readonly sameArea: (id: TabId, route: TabRoute) => boolean;

  readonly activate: (id: TabId) => TabResult;
  readonly next: () => TabResult;
  readonly previous: () => TabResult;
  /** The Nth tab, from 1. */
  readonly goto: (n: number) => TabResult;
  readonly last: () => TabResult;

  /** Defaults to the tab on screen. */
  readonly close: (id?: TabId, guard?: Guard) => CloseResult;
  /** Takes a tab out of the strip because it now lives in another window: like `close`, but it is not offered under Recently closed. */
  readonly detach: (id: TabId, guard?: Guard) => CloseResult;
  /** Shows a tab that arrives from another window, as `serialise` saved it there: with its id, route, history and pin. */
  readonly adopt: (tab: unknown) => TabResult;
  /** Closes tabs of the area of a tab; `closing` says which. */
  readonly closeMany: (scope: CloseScope, id?: TabId, guard?: Guard) => CloseResult;
  readonly closing: (scope: CloseScope, id: TabId) => readonly TabId[];
  readonly closePlugin: (plugin: string, guard?: Guard) => CloseResult;
  readonly reopen: (options?: ReopenOptions) => TabResult;
  readonly canReopen: (options?: ReopenOptions) => ReopenCheck;
  readonly duplicate: (id?: TabId) => TabResult;

  readonly pin: (id?: TabId, pinned?: boolean) => TabResult;
  readonly reorder: (
    id: TabId,
    to: number,
    options?: { readonly pinned?: boolean | undefined },
  ) => TabResult;
  /** Makes a preview tab permanent. */
  readonly keep: (id?: TabId) => TabResult;

  readonly back: (id?: TabId, guard?: NavigationGuard) => TabResult;
  readonly forward: (id?: TabId, guard?: NavigationGuard) => TabResult;
  readonly canBack: (id?: TabId) => boolean;
  readonly canForward: (id?: TabId) => boolean;
  /** The titles in a direction, nearest first, at most 10. */
  readonly historyList: (id?: TabId, direction?: HistoryDirection) => readonly HistoryItem[];
  readonly reload: (id?: TabId, guard?: NavigationGuard) => TabResult;

  /** Runs an operation on the state that is not the store's own, for one that only a part loaded later has (`reroute.ts`). */
  readonly apply: <R>(operation: (state: TabsState, ctx: Context) => Step<R>) => R;
  /** What a page reports about its tab. Each answers whether anything changed. */
  readonly setPageState: (id: TabId, state: unknown) => boolean;
  readonly setUnsaved: (id: TabId, unsaved: boolean) => boolean;
  /** What the view of a sidebar on the tab says its title shows (`undefined`: its own entry's label). Nothing changes when the view is not the one on the tab. */
  readonly setViewTitle: (
    id: TabId,
    view: ExtensionViewRoute,
    words: ViewWords | undefined,
  ) => boolean;
  /** Whether a form in the tab's page holds typed text (`Flags.holding`). */
  readonly setHolding: (id: TabId, holding: boolean) => boolean;
  /** Whether the window keeps typed text for the tab (`Flags.keeping`). */
  readonly setKeeping: (id: TabId, keeping: boolean) => boolean;
  readonly markAttention: (id: TabId, attention: Attention) => boolean;
  readonly consumeReveal: (id: TabId, seq: number) => boolean;

  /** Describes the tabs again (of one plugin, or all) because what the plugins say changed. Done by itself when `Contributions.subscribe` exists. */
  readonly refresh: (plugin?: string) => boolean;
  readonly setKeepAlive: (change: Partial<KeepAlive>) => boolean;
  /** What the session saves; see `restoreTabs` for the way back and `createSaver` for the writing. */
  readonly serialise: () => PersistedTabs;
  /** What a tab can do about the other windows of the app. Absent where the app has one window (a browser tab). */
  readonly windows?: TabWindows | undefined;
  /** Stops listening to the plugins and drops the listeners. */
  readonly dispose: () => void;
};

const DEFAULT_PREFERENCES: Preferences = Object.freeze({
  openResults: 'smart',
  reusePreview: true,
});

/** A random id from the platform; without one the clock and a counter stand in, which is unique within a run. */
let fallbackCounter = 0;
export function newUuid(): TabId {
  const crypto: Crypto | undefined = (globalThis as { crypto?: Crypto }).crypto;
  if (typeof crypto?.randomUUID === 'function') {
    return crypto.randomUUID();
  }

  fallbackCounter += 1;
  return `tab-${Date.now().toString(36)}-${fallbackCounter.toString(36)}-${Math.random().toString(36).slice(2, 8)}`;
}

function begin(options: TabsStoreOptions, ctx: Context): TabsState {
  const base = options.initial ?? emptyState(normaliseKeepAlive(options.keepAlive));
  const configured =
    options.initial && options.keepAlive
      ? applyKeepAlive(
          patch(base, { keepAlive: normaliseKeepAlive(options.keepAlive, base.keepAlive) }),
        )
      : base;
  return ensureHome(configured, ctx);
}

export function createTabsStore(options: TabsStoreOptions): TabsStore {
  const onError = options.onError ?? logError;
  const ctx: Context = {
    plugins: guardContributions(options.contributions, onError),
    newId: options.newId ?? newUuid,
    preferences: options.preferences ?? (() => DEFAULT_PREFERENCES),
    keepsPage: options.keepsPage,
    samePage: options.samePage,
    holds: options.holds,
  };
  let state = begin(options, ctx);
  const listeners = new Set<() => void>();
  const selectors = createSelectors();

  const commit = (next: TabsState): void => {
    if (next === state) {
      return;
    }

    state = next;
    tellPresent(listeners);
  };

  const run = <R>(result: Step<R>): R => {
    commit(result.state);
    return result.result;
  };

  const subscribe = (listener: () => void) => addListener(listeners, listener);

  const target = (id: TabId | undefined): TabId | null => id ?? state.active;
  const refreshNow = (plugin?: string): boolean => {
    const before = state;
    commit(refresh(state, ctx, plugin));
    return state !== before;
  };

  let stop: (() => void) | undefined;
  try {
    stop = options.contributions.subscribe?.(() => {
      refreshNow();
    });
  } catch (error) {
    onError(error, 'subscribe() of the contributions');
  }

  return {
    getSnapshot: () => state,
    subscribe,
    subscribeTo: (select, listener, equals = Object.is) => {
      let previous = select(state);
      return subscribe(() => {
        const next = select(state);
        if (!equals(previous, next)) {
          const before = previous;
          previous = next;
          listener(next, before);
        }
      });
    },
    selectors,

    open: (destination, openOptions) => run(open(state, ctx, destination, openOptions)),
    navigate: (id, destination, navigateOptions) =>
      run(navigate(state, ctx, id, destination, navigateOptions)),
    replace: (id, route) => run(replace(state, ctx, id, route)),

    areaOf: (id) => {
      const tab = state.tabs[id];
      return tab && areaOfTab(ctx.plugins, tab);
    },
    areaFace: (id) => {
      const { location, face } = state.tabs[id];
      return (
        ctx.plugins.describeArea(location.route) ?? {
          name:
            [face.context?.connection?.name, face.scope?.label, face.pluginName].find(
              (name) => name !== undefined && name !== '',
            ) ?? face.title,
        }
      );
    },
    inArea: (id) => inArea(state, ctx.plugins, id),
    sameArea: (id, route) => {
      const tab = state.tabs[id];
      return tab !== undefined && sameArea(ctx.plugins, tab, route);
    },

    activate: (id) => run(activate(state, id)),
    next: () => run(activateOffset(state, 1)),
    previous: () => run(activateOffset(state, -1)),
    goto: (n) => run(goto(state, n)),
    last: () => run(last(state)),

    close: (id, guard) => run(close(state, ctx, target(id), guard)),
    detach: (id, guard) => run(detach(state, ctx, id, guard)),
    adopt: (saved) => run(adopt(state, ctx, saved)),
    closeMany: (scope, id, guard) => run(closeMany(state, ctx, scope, target(id), guard)),
    closing: (scope, id) => closeSet(state, ctx, scope, id),
    closePlugin: (plugin, guard) => run(closePlugin(state, plugin, guard)),
    reopen: (reopenOptions) => run(reopen(state, ctx, reopenOptions)),
    canReopen: (reopenOptions) => canReopen(state, ctx, reopenOptions),
    duplicate: (id) => run(duplicate(state, ctx, target(id))),

    pin: (id, pinned) => run(pin(state, target(id), pinned)),
    reorder: (id, to, reorderOptions) => run(reorder(state, id, to, reorderOptions)),
    keep: (id) => run(keep(state, target(id))),

    back: (id, guard) => run(step(state, ctx, target(id), 'back', guard)),
    forward: (id, guard) => run(step(state, ctx, target(id), 'forward', guard)),
    canBack: (id) => canGo(ctx, state.tabs[target(id) ?? ''], 'back'),
    canForward: (id) => canGo(ctx, state.tabs[target(id) ?? ''], 'forward'),
    historyList: (id, direction = 'back') => historyList(state, ctx, target(id), direction),
    reload: (id, guard) => run(reload(state, target(id), guard)),

    apply: (operation) => run(operation(state, ctx)),
    setPageState: (id, value) => run(setPageState(state, id, value)),
    setUnsaved: (id, unsaved) => run(setDraft(state, id, 'reported', unsaved)),
    setViewTitle: (id, view, words) => run(setViewTitle(state, ctx, id, view, words)),
    setHolding: (id, holding) => run(setDraft(state, id, 'holding', holding)),
    setKeeping: (id, keeping) => run(setDraft(state, id, 'keeping', keeping)),
    markAttention: (id, attention) => run(markAttention(state, id, attention)),
    consumeReveal: (id, seq) => run(consumeReveal(state, id, seq)),

    refresh: refreshNow,
    setKeepAlive: (change) => run(setKeepAlive(state, change)),
    serialise: () => serialise(state),
    dispose: () => {
      stop?.();
      stop = undefined;
      listeners.clear();
    },
  };
}
