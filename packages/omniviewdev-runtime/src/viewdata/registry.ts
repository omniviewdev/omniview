import React from 'react';
import { CancelledError, type QueryClient } from '@tanstack/react-query';
import { connectionReadinessStore, isConnectionReadinessCurrent } from '../connection/connectionReadiness';
import { onConnectionReturned } from '../connection/returned';
import { parseAppError } from '../errors/parseAppError';
import { isResetRequired } from '../hooks/resource/useResolvedResourceTarget';
import { usePanelVisible } from '../context/visibility/PanelVisibilityContext';
import type { Binding } from './binding';
import { openSourceDenial } from './failure';
import { MAX_LINGERING_RECORDS, MAX_LINGERING_VIEWS, PREFETCH_VIEW_LINGER_MS, VIEW_LINGER_MS } from './limits';
import { lostOpens, openWhenFree } from './retry';
import type { SourceViewClient } from './store';

/**
 * The views of one window, shared by `useBinding` and `useResources`. A view that its last observer left lingers within shared bounds, unless it has told nothing yet, or its source failed or was denied: it closes then, and an
 * open that the host has not answered is cancelled. A `read` view never lingers: it holds a
 * slot of the window at the host and may keep running an action, so it closes as soon as its last observer leaves.
 *
 * An open that is refused for a reason that can pass leaves the host nothing to try again, so it is asked for again here, for as long as a reader that is shown waits for it. A source that opened and failed is the host's to
 * open again.
 */

/** What a hook asks the registry to hold a view for: where the view reads, which tells when it is never to be asked for again, and how it is opened. */
export interface ViewSpec {
  readonly pluginID: string;
  readonly connectionID: string;
  /** `signal` ends the open, and every open again of the view after it, once the registry closes the view. */
  readonly open: (signal: AbortSignal) => Promise<SourceViewClient>;
  /** What the binding is, by the key its readers share: the count of fresh answers carries on from the view of an earlier connection generation of the same binding. A reader that holds no binding (`useResources`) names none. */
  readonly bindingKey?: string;
}

/** `view` is set once the open resolves. */
export type ViewAttempt = {
  client: Promise<SourceViewClient>;
  /** The last time the host was asked: a busy host is asked again. */
  opening: Promise<SourceViewClient>;
  /** Ends what the attempt asks of the host. */
  stop: AbortController;
  state: 'pending' | 'opened' | 'failed';
  view?: SourceViewClient;
  /** Why the open was refused. */
  error?: unknown;
};
export type ViewEntry = {
  refs: number;
  /** The view is hidden when every observer's panel is hidden, and when there are no observers. */
  hiddenRefs: number;
  /** Monotonic time when we hid the client, so a returning reader can mark its first commit stale before effects run. */
  hiddenAt?: number;
  syncQueued?: boolean;
  attempt: ViewAttempt;
  listeners: Set<(attempt: ViewAttempt) => void>;
  /** The count of fresh answers that the readers of this binding had before this view opened: its own count starts at 0, and the readers' only goes up. They all add it to the view's, so they all report the same number. */
  base: number;
  bindingKey?: string;
  /** Where the view was opened: it is never asked for again once the connection generation has moved on. */
  pluginID: string;
  connectionID: string;
  generation: number;
  open: ViewSpec['open'];
  /** The wait that runs before a refused open is asked for again, and how many came before it. */
  timer?: ReturnType<typeof setTimeout>;
  asks: number;
  /** Set when that wait ended while no panel that reads the view was shown. */
  owed?: () => void;
  /** Closes the view if nobody has acquired it again by then. */
  lingerTimer?: ReturnType<typeof setTimeout>;
  stopLingerWatch?: () => void;
  /** Only reads ahead (`ResourcePrefetchScope`) acquired it so far: released, it lingers PREFETCH_VIEW_LINGER_MS. A page's acquisition clears this for good. */
  speculative: boolean;
};
export type ViewRegistry = {
  views: Map<string, ViewEntry>;
  lingering: Map<string, ViewEntry>;
  /**
   * The count of fresh answers of a binding whose view was closed because its connection generation moved on, for the view that replaces it. It is kept only for a binding that a reader holds (`readers`), for as long as one does,
   * and the view that replaces it takes it: no count of a reader that stays is ever let go of, and none outlives its last reader.
   */
  carried: Map<string, number>;
  /** How many readers hold each binding (by its key), through every view they are given: a reader that waits for its connection holds it too. */
  readers: Map<string, number>;
};

/** Holds a binding for a reader for as long as the reader reads it, so that the count of its fresh answers goes on when its view is replaced. Answers what lets go. */
export function holdBinding(registry: ViewRegistry, bindingKey: string): () => void {
  registry.readers.set(bindingKey, (registry.readers.get(bindingKey) ?? 0) + 1);
  return () => {
    const left = (registry.readers.get(bindingKey) ?? 1) - 1;
    if (left > 0) {
      registry.readers.set(bindingKey, left);
      return;
    }
    registry.readers.delete(bindingKey);
    registry.carried.delete(bindingKey);
  };
}
const registries = new WeakMap<QueryClient, ViewRegistry>();
/** The order in which lingering views close past the bounds, oldest first within each: those only reads ahead acquired (`speculative`), then those a page left. */
const EVICTED_FIRST = [true, false] as const;

export function registryFor(client: QueryClient): ViewRegistry {
  let registry = registries.get(client);
  if (!registry) {
    const made: ViewRegistry = registry = { views: new Map(), lingering: new Map(), carried: new Map(), readers: new Map() };
    registries.set(client, made);
    onConnectionReturned((pluginID, connectionID) => {
      for (const [key, entry] of made.views) {
        if (entry.pluginID === pluginID && entry.connectionID === connectionID) askLater(made, key, entry, true);
      }
    });
  }
  return registry;
}

function openViewAttempt(registry: ViewRegistry, key: string, open: ViewSpec['open']): ViewAttempt {
  let opening!: Promise<SourceViewClient>;
  const stop = new AbortController();
  const client = openWhenFree(() => opening = open(stop.signal), stop.signal);
  const attempt: ViewAttempt = { client, get opening() { return opening; }, stop, state: 'pending' };
  void attempt.client.then((client) => {
    attempt.state = 'opened';
    attempt.view = client;
    // The host opens every view shown: one whose readers hid while it opened is told so now.
    const held = registry.views.get(key);
    if (held?.attempt !== attempt) return;
    held.asks = 0;
    syncShown(held);
    // A view can be lost long after it opened, or already while it was synchronized first. Closing it lets go of this.
    const lost = () => askLater(registry, key, held);
    client.subscribe(lost);
    lost();
  }, (error: unknown) => {
    attempt.state = 'failed';
    attempt.error = error;
    const entry = registry.views.get(key);
    if (entry?.attempt === attempt) askLater(registry, key, entry);
  });
  return attempt;
}

function openAgain(registry: ViewRegistry, key: string, entry: ViewEntry): ViewAttempt {
  const attempt = openViewAttempt(registry, key, entry.open);
  entry.attempt = attempt;
  for (const observe of entry.listeners) observe(attempt);
  return attempt;
}

/**
 * Whether the view waits for an open that was refused and may be answered later: a reader reads it, its connection is the one it was opened on and answers, and the refusal is no denial and not of a request that can never be
 * answered. A source that opened and failed is not such an open.
 */
function awaitsOpen(entry: ViewEntry): boolean {
  const { attempt, pluginID, connectionID } = entry;
  // A first open that was refused says why on its attempt; one that was given up after it, by its view.
  const error = attempt.error || lostOpens.get(attempt.view!);
  if (!error || !entry.refs || openSourceDenial(error)
    || !isConnectionReadinessCurrent(pluginID, connectionID, entry.generation) || connectionReadinessStore(pluginID, connectionID).getSnapshot().silent) return false;
  // The host names the class of each refusal. What names none never reached it, and may pass.
  const kind = parseAppError(error).class;
  // A target that is out of date is refused for as long as it is asked for: the page resolves it again.
  return kind !== 'denied' && kind !== 'invalid' && !isResetRequired(error);
}

/**
 * Starts the wait before such an open: 5, 10, 20, 40 and then 60 s, each up to a quarter longer at random, which are the host's own for a source that it opens again. `returned`: the server has just answered again, which
 * starts the waits over, the first of them 1 to 2 s, so that the views of a window do not all ask at once.
 */
function askLater(registry: ViewRegistry, key: string, entry: ViewEntry, returned?: boolean) {
  if (returned) {
    clearTimeout(entry.timer);
    entry.timer = undefined;
    entry.asks = 0;
  }
  if (entry.timer || !awaitsOpen(entry)) return;
  const ask = () => {
    clearTimeout(entry.timer);
    entry.timer = entry.owed = undefined;
    if (!awaitsOpen(entry)) return;
    // Nobody sees it: it is asked for when a panel that reads it is shown.
    if (entry.hiddenRefs === entry.refs) {
      entry.owed = ask;
      return;
    }
    entry.asks++;
    // A view that opened is asked through itself, and tells its readers what comes of it.
    if (entry.attempt.view) void entry.attempt.view.refresh().catch(() => undefined);
    else openAgain(registry, key, entry);
  };
  // A returned server's ask is 1 to 2 s away.
  entry.timer = setTimeout(ask, Math.min(returned ? 1000 : 5000 * 2 ** entry.asks, 60_000) * (1 + Math.random() / (returned ? 1 : 4)));
}

interface ViewObserver {
  shown: boolean;
  entry?: ViewEntry;
}

/** Track the panel independently of the effect that owns its view. A visibility change neither releases the reader nor restarts its subscription. */
export function useViewObserver() {
  const shown = usePanelVisible();
  const observer = React.useRef<ViewObserver>({ shown });
  React.useEffect(() => {
    const panel = observer.current;
    if (panel.shown === shown) return;
    panel.shown = shown;
    if (panel.entry) {
      panel.entry.hiddenRefs += shown ? -1 : 1;
      syncShown(panel.entry);
    }
  }, [shown]);
  return observer;
}

export function acquireView(registry: ViewRegistry, key: string, spec: ViewSpec, generation: number, speculative: boolean, panel: ViewObserver): ViewEntry {
  let entry = registry.views.get(key);
  // A released view whose source went down while it lingered has nothing to return to: close it and open afresh.
  if (entry && registry.lingering.get(key) === entry && isSourceDown(entry)) {
    closeView(registry, key, entry);
    entry = undefined;
  }
  if (!entry) {
    const carried = spec.bindingKey === undefined ? undefined : registry.carried.get(spec.bindingKey);
    if (spec.bindingKey !== undefined) registry.carried.delete(spec.bindingKey);
    entry = {
      refs: 0, hiddenRefs: 0, attempt: openViewAttempt(registry, key, spec.open), listeners: new Set(), open: spec.open, asks: 0,
      base: carried ?? 0, bindingKey: spec.bindingKey,
      pluginID: spec.pluginID, connectionID: spec.connectionID, generation, speculative,
    };
    registry.views.set(key, entry);
  } else stopLingering(registry, key, entry);
  if (!speculative) entry.speculative = false;
  panel.entry = entry;
  entry.refs++;
  if (!panel.shown) entry.hiddenRefs++;
  syncShown(entry);
  return entry;
}

/** Apply the final count after all releases and acquisitions in this commit. A same-commit handoff never starts or interrupts the host's pause. */
function syncShown(entry: ViewEntry) {
  if (entry.refs > entry.hiddenRefs) entry.owed?.();
  if (!entry.attempt.view || entry.syncQueued || (entry.refs > entry.hiddenRefs) === (entry.hiddenAt === undefined)) return;
  entry.syncQueued = true;
  queueMicrotask(() => {
    if (!entry.syncQueued) return;
    entry.syncQueued = false;
    const shown = entry.refs > entry.hiddenRefs;
    if (shown === (entry.hiddenAt === undefined)) return;
    void entry.attempt.view?.visible(shown);
    entry.hiddenAt = shown ? undefined : performance.now();
  });
}

function stopLingering(registry: ViewRegistry, key: string, entry: ViewEntry) {
  clearTimeout(entry.lingerTimer);
  entry.lingerTimer = undefined;
  entry.stopLingerWatch?.();
  entry.stopLingerWatch = undefined;
  if (registry.lingering.get(key) === entry) registry.lingering.delete(key);
}

/** Retire a view nobody observes. An open that the host has not answered is cancelled, and one that it has answered closes its view, exactly once. */
function closeView(registry: ViewRegistry, key: string, entry: ViewEntry) {
  entry.syncQueued = false;
  clearTimeout(entry.timer);
  stopLingering(registry, key, entry);
  if (registry.views.get(key) === entry) registry.views.delete(key);
  // The view of a binding whose connection was replaced is followed by that of the new generation, and its readers' count goes on from this one's.
  if (entry.bindingKey !== undefined && registry.readers.has(entry.bindingKey) && !isConnectionReadinessCurrent(entry.pluginID, entry.connectionID, entry.generation)) {
    registry.carried.set(entry.bindingKey, entry.base + (entry.attempt.view?.getSnapshot().answers ?? 0));
  }
  entry.attempt.stop.abort();
  if (entry.attempt.view) void entry.attempt.view.close();
  else void entry.attempt.client.then((client) => client.close(), () => {});
}

/** A failed or closed source has nothing left to serve: its view is not kept once its last observer leaves, nor reused after. */
function isSourceDown(entry: ViewEntry): boolean {
  const snapshot = entry.attempt.view?.getSnapshot();
  if (snapshot?.status) return snapshot.status.state === 'failed' || snapshot.status.state === 'closed';
  const phase = snapshot?.state.phase;
  return phase === 'failed' || phase === 'denied' || phase === 'unavailable';
}

// A schema can fail after its last reader left.
// Source sessions have their own status and need no subscription to each record update.
function watchLinger(registry: ViewRegistry, key: string, entry: ViewEntry) {
  const view = entry.attempt.view!;
  if (view.getSnapshot().status) return;
  const check = () => {
    if (registry.lingering.get(key) === entry && isSourceDown(entry)) closeView(registry, key, entry);
  };
  entry.stopLingerWatch = view.subscribe(check);
  check();
}

export function releaseView(registry: ViewRegistry, key: string, panel: ViewObserver, source: Binding['source']) {
  const entry = panel.entry!;
  panel.entry = undefined;
  if (!panel.shown) entry.hiddenRefs--;
  if (--entry.refs !== 0) {
    syncShown(entry);
    return;
  }
  // An action keeps a host slot and may keep running while open. Release it
  // before the next page asks for that window's share, even if Open is pending.
  if (source === 'read') {
    closeView(registry, key, entry);
    return;
  }
  // A view that lingers is never asked for again once its connection generation has moved on. Any release finds it out,
  // and it must not count toward the cap.
  for (const [heldKey, held] of registry.lingering) {
    if (!isConnectionReadinessCurrent(held.pluginID, held.connectionID, held.generation)) closeView(registry, heldKey, held);
  }
  // A failed open or a source that is down leaves nothing to return to, and neither does a replaced connection generation.
  if (registry.views.get(key) !== entry || entry.attempt.state === 'failed' || isSourceDown(entry)
    || !isConnectionReadinessCurrent(entry.pluginID, entry.connectionID, entry.generation)) {
    closeView(registry, key, entry);
    return;
  }
  // One that has told its readers nothing leaves nothing to return to either, and the host stops what it does for it. A reader that takes it up in the same commit keeps it.
  if (!entry.attempt.view?.getSnapshot().complete) {
    queueMicrotask(() => {
      if (registry.views.get(key) === entry && entry.refs === 0) closeView(registry, key, entry);
    });
    return;
  }
  // A released view counts as hidden: the host closes it after 5 s and keeps its upstream for as long as it has the memory, while the runtime keeps the rows for its own linger.
  syncShown(entry);
  // Keep applying source updates while released, so a quick remount can use the current snapshot.
  registry.lingering.set(key, entry);
  entry.lingerTimer = setTimeout(() => {
    if (registry.views.get(key) === entry && entry.refs === 0) closeView(registry, key, entry);
  }, entry.speculative ? PREFETCH_VIEW_LINGER_MS : VIEW_LINGER_MS);
  watchLinger(registry, key, entry);
  // Past either bound the views released longest ago close at once, those that only reads ahead acquired before those a page left:
  // a pointer that rests on one row after another releases a view for each, and they must not cost a list the person left its
  // linger. The view a page just released always stays, so no page returns to less than it did when one view lingered. One that
  // only reads ahead acquired is the last of its kind to go, and then it goes itself, never a page's view in its place: a hover
  // that lingers 30 s must not cost a list the person left its 300 s. Records are counted now (a lingering view keeps following its
  // source), by `recordCount`: a snapshot read would make the next change to every one of these views copy all its records.
  let records = 0;
  for (const held of registry.lingering.values()) records += held.attempt.view!.recordCount();
  const exceeded = () => registry.lingering.size > MAX_LINGERING_VIEWS || records > MAX_LINGERING_RECORDS;
  for (const speculative of EVICTED_FIRST) {
    if (entry.speculative && !speculative) break;
    for (const [oldestKey, oldest] of registry.lingering) {
      if (!exceeded()) return;
      if (oldest === entry || oldest.speculative !== speculative) continue;
      records -= oldest.attempt.view!.recordCount();
      closeView(registry, oldestKey, oldest);
    }
  }
  if (entry.speculative && exceeded()) closeView(registry, key, entry);
}

/** Refresh the shared owner, coalescing failed-open retries before notifying every subscriber. */
export async function refreshView(registry: ViewRegistry, key: string, expected: ViewEntry, spec: ViewSpec, generation: number) {
  const entry = registry.views.get(key);
  const current = () => registry.views.get(key) === expected
    && isConnectionReadinessCurrent(spec.pluginID, spec.connectionID, generation);
  if (!entry || entry !== expected || !current()) throw new CancelledError({ revert: true });
  const refreshOpened = entry.attempt.state === 'opened';
  const attempt = entry.attempt.state === 'failed' ? openAgain(registry, key, entry) : entry.attempt;
  const client = await attempt.client.catch((error: unknown) => {
    // A view that closed while it opened was cancelled: that is no failure to tell a reader.
    throw current() ? error : new CancelledError({ revert: true });
  });
  if (!current()) throw new CancelledError({ revert: true });
  if (refreshOpened) {
    await client.refresh();
    if (!current()) throw new CancelledError({ revert: true });
  }
}
