import { jsonBytes } from './json';
import { enforce } from './keepAlive';
import { sameMount, sameRoute } from './route';
import {
  LIMITS,
  STATE_VERSION,
  type Attention,
  type ClosedTab,
  type Face,
  type Flags,
  type History,
  type Json,
  type KeepAlive,
  type Location,
  type NavigationOrigin,
  type PressedAt,
  type Noop,
  type Refused,
  type RefusedReason,
  type Reveal,
  type TabRoute,
  type Tab,
  type TabId,
  type TabsState,
  type ViewWords,
} from './types';

// The state's shape and the helpers every operation uses. An operation is a function from a state to a new state and a result: it returns the same state object when it
// changed nothing, so the store has nobody to notify (docs/ui-next/optimisations.md HSH-24), and everything it makes is frozen.

/** What an operation answers: the state after it, and what happened. */
export type Step<R> = { readonly state: TabsState; readonly result: R };

export const NOOP: Noop = Object.freeze({ status: 'noop' });
export const unchanged = (state: TabsState): Step<Noop> => ({ state, result: NOOP });
export const refuse = (
  state: TabsState,
  reason: RefusedReason,
  message: string,
): Step<Refused> => ({ state, result: { status: 'refused', reason, message } });

export function emptyState(keepAlive: KeepAlive): TabsState {
  return Object.freeze({
    version: STATE_VERSION,
    tabs: Object.freeze({}),
    order: Object.freeze([]),
    active: null,
    activeVisit: 0,
    mounted: Object.freeze([]),
    recent: Object.freeze([]),
    closed: Object.freeze([]),
    keepAlive,
    serial: 0,
    started: false,
  });
}

/** The state with some of its fields replaced. */
export function patch(state: TabsState, changes: Partial<TabsState>): TabsState {
  return Object.freeze({ ...state, ...changes });
}

export const NO_ATTENTION: Attention = false;

/** `unsaved` follows from `reported`, `holding` and `keeping`: what is passed as it is not read. */
export const flagsOf = (flags: Partial<Flags> = {}): Flags => {
  const reported = flags.reported === true;
  const holding = flags.holding === true;
  const keeping = flags.keeping === true;
  return Object.freeze({
    pinned: flags.pinned === true,
    unsaved: reported || holding || keeping,
    reported,
    holding,
    keeping,
    attention: flags.attention ?? NO_ATTENTION,
  });
};

/**
 * A history of these routes, with what the page of each kept when it was left (`History.states`). The states are taken only when there is one for every entry and one of them is something: a history that
 * saved nothing is `{ entries, index }`, as it always was.
 */
export function historyOf(
  entries: readonly TabRoute[],
  index: number,
  states?: readonly Json[],
  own?: readonly boolean[],
): History {
  const kept =
    states?.length === entries.length && states.some((held) => held !== null)
      ? Object.freeze(states.slice())
      : undefined;
  const linked =
    own?.length === entries.length && own.includes(true) ? Object.freeze(own.slice()) : undefined;
  return Object.freeze({
    entries: Object.freeze(entries.slice()),
    index,
    ...(kept === undefined ? {} : { states: kept }),
    ...(linked === undefined ? {} : { own: linked }),
  });
}

/** The history as a closed tab and a saved session hold it: the routes and the entry on screen, and none of what the pages kept (H7). The same object when it holds none. */
export const withoutStates = (history: History): History =>
  history.states === undefined ? history : historyOf(history.entries, history.index);

/** Whether a page state is within the limit a tab keeps (`LIMITS.pageStateBytes`). */
export const fits = (state: Json): boolean =>
  state === null || jsonBytes(state) <= LIMITS.pageStateBytes;

export type TabInput = {
  readonly id: TabId;
  readonly route: TabRoute;
  readonly key: string;
  readonly face: Face;
  readonly said?: ViewWords | undefined;
  readonly generation?: number;
  readonly history?: History;
  readonly flags?: Partial<Flags>;
  readonly pageState?: Json;
  readonly beside?: Tab['beside'];
  readonly reveal?: Reveal | undefined;
};

export function makeTab(input: TabInput): Tab {
  const place: Location = Object.freeze({
    route: input.route,
    key: input.key,
    generation: input.generation ?? 0,
  });
  return Object.freeze({
    id: input.id,
    location: place,
    face: input.face,
    ...(input.said === undefined ? {} : { said: input.said }),
    history: input.history ?? historyOf([input.route], 0),
    flags: flagsOf(input.flags),
    pageState: input.pageState ?? null,
    moves: 0,
    ...(input.beside === undefined ? {} : { beside: input.beside }),
    ...(input.reveal ? { reveal: input.reveal } : {}),
  });
}

/** The tab with some of its parts replaced; everything it does not name is the same object. */
export function changeTab(tab: Tab, changes: Partial<Omit<Tab, 'id'>>): Tab {
  const { reveal, ...rest } = { ...tab, ...changes };
  // What a view said of itself is of the place it was said at: a tab that moves says none of it, whichever way it moved.
  const next =
    changes.location === undefined || sameMount(tab.location.route, changes.location.route)
      ? rest
      : { ...rest, said: undefined };
  return Object.freeze(reveal ? { ...next, reveal } : next);
}

export function withTab(state: TabsState, tab: Tab): TabsState {
  return patch(state, { tabs: Object.freeze({ ...state.tabs, [tab.id]: tab }) });
}

/** A tab id the state has not used and holds no closed tab under, even from a generator that repeats. */
export function freshId(state: TabsState, newId: () => TabId): TabId {
  for (let attempt = 0; attempt < 1000; attempt += 1) {
    const id = newId();
    if (
      id !== '' &&
      state.tabs[id] === undefined &&
      !state.closed.some((entry) => entry.id === id)
    ) {
      return id;
    }
  }

  throw new Error('newId keeps answering ids that are taken');
}

/** How many tabs lead the strip pinned (the pinned zone is never interleaved: ch16 S38). */
export function pinnedCount(state: TabsState, order: readonly TabId[] = state.order): number {
  let count = 0;
  while (count < order.length && state.tabs[order[count] ?? '']?.flags.pinned) {
    count += 1;
  }

  return count;
}

export const activeTab = (state: TabsState): Tab | undefined =>
  state.active === null ? undefined : state.tabs[state.active];

export const navigationOrigin = (state: TabsState): NavigationOrigin => ({
  id: state.active,
  location: activeTab(state)?.location,
  visit: state.activeVisit,
});

/** The key of the place a tab came to, which stays while its route is said in fuller words (`Location.place`). */
export const placeOf = (at: Pick<Location, 'key' | 'place'> | undefined): string =>
  at?.place ?? at?.key ?? '';

/** Where the person is, for something that may end later. */
export const pressedAt = (state: TabsState): PressedAt => ({
  tab: state.active ?? '',
  moves: activeTab(state)?.moves ?? 0,
  visit: state.activeVisit,
});

/** The person is not where something was asked for any more: they went to another tab or moved this one, also where they are back since. */
export function movedOn(state: TabsState, from: PressedAt): boolean {
  const now = pressedAt(state);
  return now.tab !== from.tab || now.moves !== from.moves || now.visit !== from.visit;
}

/** Reference equality also detects a reload or a traversal away and back to an equal route. */
export function staleOrigin(
  state: TabsState,
  origin: NavigationOrigin | undefined,
  target = state.active,
): boolean {
  return (
    origin !== undefined &&
    (state.activeVisit !== origin.visit ||
      state.active !== origin.id ||
      target !== origin.id ||
      firstOf(activeTab(state)?.location) !== firstOf(origin.location))
  );
}

// The location that a chain of parameters that a view set itself began at (`stayed`). Every other move is another location, also back to an equal route.
const firsts = new WeakMap<Location, Location>();
const firstOf = (at: Location | undefined): Location | undefined => at && (firsts.get(at) ?? at);

/** `next` is `from` with other parameters of its view: nobody moved, and what holds an origin at one holds it at the other. */
export function stayed(from: Location, next: Location): void {
  firsts.set(next, firsts.get(from) ?? from);
}

/** The state with `id` on screen: it leads the mounted pages and the order of use, attention is read, and the cap evicts from the other end. The same state when it already is. */
export function show(state: TabsState, id: TabId): TabsState {
  const tab = state.tabs[id];
  if (!tab) {
    return state;
  }

  const cleared = tab.flags.attention !== NO_ATTENTION;
  if (state.active === id && state.mounted[0] === id && !cleared) {
    return state;
  }

  const tabs = cleared
    ? Object.freeze({
        ...state.tabs,
        [id]: changeTab(tab, { flags: flagsOf({ ...tab.flags, attention: NO_ATTENTION }) }),
      })
    : state.tabs;
  const mounted = enforce(
    [id, ...state.mounted.filter((other) => other !== id)],
    tabs,
    state.keepAlive,
  );
  const recent =
    state.recent[0] === id
      ? state.recent
      : Object.freeze([id, ...state.recent.filter((other) => other !== id)]);
  return patch(state, {
    tabs,
    recent,
    active: id,
    left: undefined,
    activeVisit: state.active === id ? state.activeVisit : state.activeVisit + 1,
    mounted,
    started: true,
  });
}

/** The state after the policy: used when a flag or the cap changed what may stay mounted. */
export function applyKeepAlive(state: TabsState): TabsState {
  const mounted = enforce(state.mounted, state.tabs, state.keepAlive);
  return mounted === state.mounted ? state : patch(state, { mounted });
}

/** A closed tab's record: its place and the page state of the entry it was on, and its history as routes only (the saved states of its pages go with it: H7). */
export const closedEntry = (tab: Tab, index: number): ClosedTab =>
  Object.freeze({
    id: tab.id,
    location: tab.location,
    face: tab.face,
    history: withoutStates(tab.history),
    pageState: tab.pageState,
    pinned: tab.flags.pinned,
    index,
  });

/** Every rule the model keeps, checked against a state: an empty list means it is sound. Used by the tests and by anyone who wants to assert a state they were handed. */
export function checkInvariants(state: TabsState): string[] {
  const bad: string[] = [];
  const ids = Object.keys(state.tabs);
  if (state.version !== STATE_VERSION) {
    bad.push(`the version is ${String(state.version)}`);
  }

  if (new Set(state.order).size !== state.order.length) {
    bad.push('a tab is in the strip twice');
  }

  if (state.order.length !== ids.length || state.order.some((id) => state.tabs[id] === undefined)) {
    bad.push('the strip and the tabs do not list the same tabs');
  }

  if (state.order.length === 0) {
    if (state.active !== null) {
      bad.push('a tab is on screen in an empty strip');
    }
  } else {
    if (!state.started) {
      bad.push('a tab is open in a window that has not started');
    }

    if (state.active !== null && !state.order.includes(state.active)) {
      bad.push('the tab on screen is not in the strip');
    }
  }

  checkTabs(state, bad);
  if (state.active !== null && state.left !== undefined) {
    bad.push('a tab is on screen in a window that was left with none');
  }

  if (state.active !== null && state.mounted[0] !== state.active) {
    bad.push('the tab on screen does not lead the mounted pages');
  }

  if (
    new Set(state.mounted).size !== state.mounted.length ||
    state.mounted.some((id) => state.tabs[id] === undefined)
  ) {
    bad.push('the mounted pages are not tabs, or are listed twice');
  }

  if (
    new Set(state.recent).size !== state.recent.length ||
    state.recent.some((id) => state.tabs[id] === undefined)
  ) {
    bad.push('the order of use holds what is not a tab, or a tab twice');
  }

  if (state.active !== null && state.recent[0] !== state.active) {
    bad.push('the tab on screen does not lead the order of use');
  }

  if (state.mounted.some((id) => !state.recent.includes(id))) {
    bad.push('a page is mounted that was never shown');
  }

  if (
    state.keepAlive.cap !== null &&
    (!Number.isInteger(state.keepAlive.cap) || state.keepAlive.cap < 1)
  ) {
    bad.push('the cap is not a whole number of at least one');
  }

  if (state.closed.length > LIMITS.closed) {
    bad.push(`${state.closed.length} closed tabs`);
  }

  if (
    new Set(state.closed.map((entry) => entry.id)).size !== state.closed.length ||
    state.closed.some((entry) => state.tabs[entry.id] !== undefined)
  ) {
    bad.push('a closed tab shares an id with another closed tab or a tab that is open');
  }

  if (state.closed.some((entry) => entry.history.states !== undefined)) {
    bad.push('a closed tab keeps the saved page states of its history');
  }

  if (state.closed.some((entry) => !fits(entry.pageState))) {
    bad.push('the page state of a closed tab is over the limit');
  }

  return bad;
}

function checkTabs(state: TabsState, bad: string[]): void {
  let loose = false;
  const besides: Tab[] = [];
  const singletons = new Set<string>();
  for (const id of state.order) {
    const tab = state.tabs[id];
    if (!tab) {
      continue;
    }

    if (tab.id !== id) {
      bad.push(`tab ${id} is filed under another id`);
    }

    if (tab.flags.pinned && loose) {
      bad.push(`pinned tab ${id} after an unpinned one`);
    }

    loose ||= !tab.flags.pinned;
    if (tab.beside !== undefined) {
      besides.push(tab);
      if (tab.flags.pinned || tab.beside === id) {
        bad.push(`tab ${id} is beside itself`);
      }
    }

    if (tab.face.singleton) {
      if (singletons.has(tab.location.key)) {
        bad.push(`the singleton ${tab.location.key} is open twice`);
      }

      singletons.add(tab.location.key);
    }

    const { entries, index } = tab.history;
    if (index < 0 || index >= entries.length || entries.length > LIMITS.history) {
      bad.push(`tab ${id}: history out of range`);
    } else if (entries[index] === undefined || !sameRoute(entries[index], tab.location.route)) {
      bad.push(`tab ${id}: the history entry is not its route`);
    }

    const { states } = tab.history;
    if (states !== undefined) {
      if (states.length !== entries.length) {
        bad.push(`tab ${id}: the saved page states do not line up with the history`);
      } else if ((states[index] ?? null) !== null) {
        bad.push(`tab ${id}: the entry on screen has a saved page state too`);
      }

      if (states.some((held) => !fits(held))) {
        bad.push(`tab ${id}: a saved page state is over the limit`);
      }
    }

    if (!fits(tab.pageState)) {
      bad.push(`tab ${id}: the page state is over the limit`);
    }

    if (tab.location.key === '') {
      bad.push(`tab ${id} has no key`);
    }
  }

  const keys = besides.flatMap(({ beside }) => (beside === 'pins' ? [] : [beside]));
  if (new Set(keys).size !== keys.length) {
    bad.push('two tabs are beside the same one');
  }
}
