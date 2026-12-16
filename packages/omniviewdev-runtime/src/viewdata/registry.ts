import { CancelledError, type QueryClient } from '@tanstack/react-query';
import { isConnectionReadinessCurrent } from '../connection/connectionReadiness';
import type { Binding } from './binding';
import { MAX_LINGERING_RECORDS, MAX_LINGERING_VIEWS, PREFETCH_VIEW_LINGER_MS, VIEW_LINGER_MS } from './limits';
import type { SourceViewClient } from './store';

/**
 * The views of one window, shared by `useBinding` and `useResources`. A view that its last observer left lingers within shared bounds, unless its source failed or was denied. A `read` view never lingers: it holds a
 * slot of the window at the host and may keep running an action, so it closes as soon as its last observer leaves.
 */

/** What a hook asks the registry to hold a view for: where the view reads, which tells when it is never to be asked for again, and how it is opened. */
export interface ViewSpec {
  readonly pluginID: string;
  readonly connectionID: string;
  readonly open: () => Promise<SourceViewClient>;
}

/** `view` is set once the open resolves. */
export type ViewAttempt = { client: Promise<SourceViewClient>; state: 'pending' | 'opened' | 'failed'; view?: SourceViewClient };
export type ViewEntry = {
  refs: number;
  /** How many of the observers hold a panel that is hidden (`setObserverHidden`): the view is hidden for the host when every observer's panel is, and when it has none. */
  hiddenRefs: number;
  /** What the host was last told of the view's panel: shown, as a new view is. */
  shown: boolean;
  attempt: ViewAttempt;
  listeners: Set<(attempt: ViewAttempt) => void>;
  /** Where the view was opened: it is never asked for again once the connection generation has moved on. */
  pluginID: string;
  connectionID: string;
  generation: number;
  /** Closes the view if nobody has acquired it again by then. */
  lingerTimer?: ReturnType<typeof setTimeout>;
  stopLingerWatch?: () => void;
  /** Only reads ahead (`ResourcePrefetchScope`) acquired it so far: released, it lingers PREFETCH_VIEW_LINGER_MS. A page's acquisition clears this for good. */
  speculative: boolean;
};
export type ViewRegistry = { views: Map<string, ViewEntry>; lingering: Map<string, ViewEntry> };
const registries = new WeakMap<QueryClient, ViewRegistry>();
/** The order in which lingering views close past the bounds, oldest first within each: those only reads ahead acquired (`speculative`), then those a page left. */
const EVICTED_FIRST = [true, false] as const;

export function registryFor(client: QueryClient): ViewRegistry {
  let registry = registries.get(client);
  if (!registry) {
    registry = { views: new Map(), lingering: new Map() };
    registries.set(client, registry);
  }
  return registry;
}

function openViewAttempt(registry: ViewRegistry, key: string, spec: ViewSpec): ViewAttempt {
  const attempt: ViewAttempt = {
    client: spec.open(),
    state: 'pending',
  };
  void attempt.client.then((client) => {
    attempt.state = 'opened';
    attempt.view = client;
    // The host opens every view shown: one whose readers left or hid while it opened is told so now.
    const held = registry.views.get(key);
    if (held?.attempt === attempt && !held.shown) void client.visible(false);
    const entry = registry.lingering.get(key);
    if (entry?.attempt === attempt) watchLinger(registry, key, entry);
  }, () => {
    attempt.state = 'failed';
    // A failed open leaves nothing to return to: a released entry holding it must not linger.
    const entry = registry.views.get(key);
    if (entry?.refs === 0 && entry.attempt === attempt) closeView(registry, key, entry);
  });
  return attempt;
}

export function acquireView(registry: ViewRegistry, key: string, spec: ViewSpec, generation: number, speculative: boolean): ViewEntry {
  let entry = registry.views.get(key);
  // A released view whose source went down while it lingered has nothing to return to: close it and open afresh.
  if (entry && registry.lingering.get(key) === entry && isSourceDown(entry)) {
    closeView(registry, key, entry);
    entry = undefined;
  }
  if (!entry) {
    entry = {
      refs: 0, hiddenRefs: 0, shown: true, attempt: openViewAttempt(registry, key, spec), listeners: new Set(),
      pluginID: spec.pluginID, connectionID: spec.connectionID, generation, speculative,
    };
    registry.views.set(key, entry);
  } else stopLingering(registry, key, entry);
  if (!speculative) entry.speculative = false;
  entry.refs++;
  syncShown(entry);
  return entry;
}

/**
 * Tells the host whether any panel that reads the view is shown, when that changed. The host closes the view of a panel that stays hidden for 5 s and its upstream with its last reader (after the upstream's own
 * linger), so a forgotten tab holds no watch of a plugin; a reader that is shown again after that finds its view gone, and the client opens another (`SourceViewClient.visible`) and keeps its rows, as stale, until
 * the new snapshot arrives. A view that nobody observes counts as hidden.
 */
function syncShown(entry: ViewEntry) {
  const shown = entry.refs > entry.hiddenRefs;
  if (shown === entry.shown) return;
  entry.shown = shown;
  void entry.attempt.view?.visible(shown);
}

/** Says that the panel of one of the view's observers is hidden, or shown again. An observer says it once for each change, and releases the view with the state it left it in (`releaseView`). */
export function setObserverHidden(entry: ViewEntry, hidden: boolean) {
  entry.hiddenRefs += hidden ? 1 : -1;
  syncShown(entry);
}

function stopLingering(registry: ViewRegistry, key: string, entry: ViewEntry) {
  clearTimeout(entry.lingerTimer);
  entry.lingerTimer = undefined;
  entry.stopLingerWatch?.();
  entry.stopLingerWatch = undefined;
  if (registry.lingering.get(key) === entry) registry.lingering.delete(key);
}

/** Retire a view nobody observes. Its client closes exactly once, however late its open settles. */
function closeView(registry: ViewRegistry, key: string, entry: ViewEntry) {
  stopLingering(registry, key, entry);
  if (registry.views.get(key) === entry) registry.views.delete(key);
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

// A schema can fail after its last reader left, even while the open was settling.
// Source sessions have their own status and need no subscription to each record update.
function watchLinger(registry: ViewRegistry, key: string, entry: ViewEntry) {
  const view = entry.attempt.view;
  if (!view || view.getSnapshot().status) return;
  const check = () => {
    if (registry.lingering.get(key) === entry && isSourceDown(entry)) closeView(registry, key, entry);
  };
  entry.stopLingerWatch = view.subscribe(check);
  check();
}

export function releaseView(registry: ViewRegistry, key: string, entry: ViewEntry, source: Binding['source'], hidden = false) {
  // An observer that leaves with its panel hidden stops counting against the view's visibility before it stops being an observer, so the view is never told that it is shown on the way out.
  if (hidden) entry.hiddenRefs--;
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
  // A released view counts as hidden: the host closes its upstream about 35 s after the page left (5 s of pause, then the upstream's own 30 s linger), while the runtime keeps the rows for its own linger.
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
  for (const held of registry.lingering.values()) records += held.attempt.view?.recordCount() ?? 0;
  const exceeded = () => registry.lingering.size > MAX_LINGERING_VIEWS || records > MAX_LINGERING_RECORDS;
  for (const speculative of EVICTED_FIRST) {
    if (entry.speculative && !speculative) break;
    for (const [oldestKey, oldest] of registry.lingering) {
      if (!exceeded()) return;
      if (oldest === entry || oldest.speculative !== speculative) continue;
      records -= oldest.attempt.view?.recordCount() ?? 0;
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
  let attempt = entry.attempt;
  const refreshOpened = attempt.state === 'opened';
  if (attempt.state === 'failed') {
    attempt = openViewAttempt(registry, key, spec);
    entry.attempt = attempt;
    for (const observe of entry.listeners) observe(attempt);
  }
  const client = await attempt.client;
  if (!current()) throw new CancelledError({ revert: true });
  if (refreshOpened) {
    await client.refresh();
    if (!current()) throw new CancelledError({ revert: true });
  }
}
