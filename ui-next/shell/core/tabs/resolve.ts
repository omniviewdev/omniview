import { flagsOf, historyOf } from './state';
import { normaliseTabRoute, sameRoute } from './route';
import { isObject, isPlainObject } from './json';
import type { Plugins } from './plugins';
import {
  LIMITS,
  type Availability,
  type Face,
  type History,
  type Json,
  type TabDestination,
  type TabRoute,
  type TabId,
  type Tab,
} from './types';

// What every operation needs besides the state, and how a destination becomes a route, a face and a key.

export type Context = {
  readonly plugins: Plugins;
  readonly newId: () => TabId;
  /** Whether the page that is drawn in the tab `from` is the one that is drawn at `to`, and so keeps what is typed in it. Without it no move keeps a page. */
  readonly keepsPage?: ((from: Tab, to: Resolved) => boolean) | undefined;
  /** Whether two routes are the same page in the same connection, about the same thing, so that only its filters (or the part of it that is shown) differ. Without it no two routes are. */
  readonly samePage?: ((from: TabRoute, to: TabRoute) => boolean) | undefined;
  /** Whether a form in the tab's page holds typed text now. The mark (`Flags.holding`) follows the forms a moment later, so a form that is sent and leads away in one step is not asked about. Without it the mark is taken. */
  readonly holds?: ((id: TabId) => boolean) | undefined;
};

export type Resolved = { readonly route: TabRoute; readonly face: Face; readonly key: string };

/**
 * Whether a move of the tab would lose an edit (ch16 S27): what the page says of itself always, and the typed text of its forms but where the move is the page's own (`byPage`): its `setParams`, or a step between entries it pushed. A move by a link, the
 * sidebar or `open` may draw the page anew also where it is the same page, for a plugin can key what it draws by its parameters.
 */
export const losesDraft = (ctx: Context, tab: Tab, byPage: boolean): boolean =>
  tab.flags.reported || (tab.flags.holding && !byPage && ctx.holds?.(tab.id) !== false);

/** Whether a tab keeps its page: it is pinned, or it has an edit, also one whose text the window keeps through a move. What is opened from it opens beside it (`open.ts`). */
export const holdsPage = (ctx: Context, tab: Tab): boolean =>
  tab.flags.pinned || tab.flags.keeping || losesDraft(ctx, tab, false);

/** The flags of a tab that moved to `to`: the page starts clean, but where the page stays drawn, and what is typed in it with it. */
export const movedFlags = (ctx: Context, tab: Tab, to: Resolved) => {
  const stays = ctx.keepsPage?.(tab, to) === true;
  return flagsOf({
    ...tab.flags,
    reported: tab.flags.reported && stays,
    holding: tab.flags.holding && stays,
  });
};

export type Resolution =
  | { readonly ok: true; readonly resolved: Resolved; readonly availability: Availability }
  | { readonly ok: false; readonly reason: 'invalid' | 'unavailable'; readonly message: string };

/**
 * The route a destination opens, as its plugin completes it from the route the user is on, and what the plugin says about it. Refused when the route is not valid data, when
 * the plugin refuses to complete it, and when the plugin cannot serve it (ch16 S65: a degraded one opens, to a recovery page).
 */
export function resolveDestination(
  ctx: Context,
  input: TabDestination['route'],
  source: string,
  from: TabRoute | undefined,
): Resolution {
  const asked = normaliseTabRoute(input);
  if (!asked) {
    return {
      ok: false,
      reason: 'invalid',
      message: 'The destination is not a valid tab location.',
    };
  }

  const route = ctx.plugins.complete(asked, from, source);
  if (!route) {
    return {
      ok: false,
      reason: 'unavailable',
      message: `${asked.plugin} did not open ${asked.kind === 'extension-view' ? asked.offer : asked.contribution}.`,
    };
  }

  const availability = ctx.plugins.availability(route);
  if (availability.state === 'unavailable') {
    return { ok: false, reason: 'unavailable', message: availability.reason };
  }

  const { face, key } = ctx.plugins.look(route);
  return { ok: true, resolved: { route, face, key }, availability };
}

/** Where a history and the page state on screen are after a move: the history, and what the page of the entry the tab is now on has kept (`null`: nothing, a clean page). */
export type Moved = { readonly history: History; readonly pageState: Json };

/** The member of a page state that says where the page is scrolled (ch16 S141): the one thing in it the model reads. */
export const PAGE_SCROLL = 'scroll';

/** The member of a page state that says which filter a list page has taken from its route (`ui-next/page/ListPage.tsx`): a new navigation to the place asks for it again, so it is not seeded either. */
export const PAGE_ASKED_FILTER = 'askedFilter';

/** What a page is left with that is of the one visit. */
const OF_A_VISIT: readonly string[] = [PAGE_SCROLL, PAGE_ASKED_FILTER];

// A seed is another holder of the same kept view. Its volatile lineage never retains the JSON or enters the session.
export type PageStateLineage = { readonly kind: 'page-state-lineage' };
const pageStateLineages = new WeakMap<Readonly<Record<string, unknown>>, PageStateLineage>();

export function pageStateLineage(
  state: Readonly<Record<string, unknown>>,
): PageStateLineage | undefined {
  return pageStateLineages.get(state);
}

export function ensurePageStateLineage(state: Readonly<Record<string, unknown>>): PageStateLineage {
  const present = pageStateLineage(state);
  if (present !== undefined) {
    return present;
  }

  const lineage: PageStateLineage = { kind: 'page-state-lineage' };
  pageStateLineages.set(state, lineage);
  return lineage;
}

/**
 * What a new navigation to a place the tab has been at takes of the page state that place kept: all of it but where it was scrolled. A page that is navigated to opens at its top; Back and Forward are
 * what give a place back as it was left, offset included.
 */
export function seeded(state: Json): Json {
  if (!isPlainObject(state) || !OF_A_VISIT.some((member) => Object.hasOwn(state, member))) {
    return state;
  }

  const rest = Object.fromEntries(
    Object.entries(state).filter(([member]) => !OF_A_VISIT.includes(member)),
  );
  if (Object.keys(rest).length === 0) {
    return null;
  }

  const copy = Object.freeze(rest);
  pageStateLineages.set(copy, ensurePageStateLineage(state));
  return copy;
}

/** What each entry's page kept when it was left, one for each entry: `null` where nothing was (`History.states`, which is absent while nothing was kept). */
const statesOf = (history: History): Json[] =>
  history.entries.map((_entry, i) => history.states?.[i] ?? null);
/** `History.own`, one for each entry. */
const ownOf = (history: History): boolean[] =>
  history.entries.map((_entry, i) => history.own?.[i] === true);

/**
 * A tab's place at one more step (ch16 S60): the entry after the current one, the entries ahead of it dropped with what their pages kept, at most 50 kept, the oldest and what its page kept going first.
 * The entry the tab leaves keeps `left`, the state of the page it leaves (H7). The page it goes to starts clean, but for a place the tab has been at: when an earlier entry of the history that is kept
 * holds this very route, the page starts with what the NEWEST such entry kept, except where it was scrolled (the mock keeps a list's state per tab while the list is the same, the mock's list module).
 * An entry the cap drops with this very step is not held, and does not give its state.
 */
export function pushed(history: History, route: TabRoute, left: Json, byPage = false): Moved {
  const upto = history.index + 1;
  const from = Math.max(0, upto - (LIMITS.history - 1));
  const entries = history.entries.slice(from, upto);
  const states = statesOf(history).slice(from, upto);
  const own = ownOf(history).slice(from, upto);
  states[states.length - 1] = left;
  let pageState: Json = null;
  for (let i = entries.length - 2; i >= 0; i -= 1) {
    const earlier = entries[i];
    if (earlier !== undefined && sameRoute(earlier, route)) {
      pageState = seeded(states[i] ?? null);
      break;
    }
  }

  return {
    history: historyOf([...entries, route], entries.length, [...states, null], [...own, byPage]),
    pageState,
  };
}

/** A step to the entry at `to` (ch16 S50): the entry the tab leaves keeps `left`, and the page of the entry it goes to is given what that entry kept, which it no longer holds: the page on screen keeps its own. */
export function stepped(history: History, to: number, left: Json): Moved {
  const states = statesOf(history);
  const pageState = states[to] ?? null;
  states[history.index] = left;
  states[to] = null;
  return { history: historyOf(history.entries, to, states, history.own), pageState };
}

/**
 * The current entry is another route (a change inside the page, or of its scope): what the other entries' pages kept stays with them. A change that is not the page's own (`byPage`) puts another page between its neighbours.
 */
export const replaced = (history: History, route: TabRoute, byPage: boolean): History =>
  historyOf(
    history.entries.map((entry, i) => (i === history.index ? route : entry)),
    history.index,
    history.states,
    byPage
      ? history.own
      : history.own?.map((linked, i) => linked && i !== history.index && i !== history.index + 1),
  );

const historyStart = (index: number, count: number, limit: number): number =>
  Math.min(Math.max(index - Math.floor(limit / 2), 0), Math.max(0, count - limit));

/** The history a saved tab keeps: at most 10 entries, around the current one (ch16 S32). */
export function windowHistory(history: History): History {
  const start = historyStart(history.index, history.entries.length, LIMITS.persistedHistory);
  return historyOf(
    history.entries.slice(start, start + LIMITS.persistedHistory),
    history.index - start,
  );
}

/**
 * A history read back from data that may be damaged: the entries that are routes (each as `mapEntry` has it, which may drop it), in order, around the entry that is the tab's own.
 * When that entry did not survive, or is not the tab's route, the history starts over at the route.
 */
export function repairHistory(
  raw: unknown,
  current: TabRoute,
  mapEntry: (route: TabRoute) => TabRoute | false,
  limit: number = LIMITS.history,
): History {
  const input: readonly unknown[] = isObject(raw) && Array.isArray(raw.entries) ? raw.entries : [];
  const at: unknown = isObject(raw) ? raw.index : undefined;
  const active = typeof at === 'number' && Number.isInteger(at) ? at : input.length - 1;
  const start = historyStart(active, input.length, limit);
  const entries: TabRoute[] = [];
  let index = -1;
  for (let i = start, end = Math.min(input.length, start + limit); i < end; i++) {
    const route = normaliseTabRoute(input[i]);
    const mapped = route ? mapEntry(route) : false;
    if (mapped) {
      if (i === active) {
        index = entries.length;
      }

      entries.push(mapped);
    }
  }

  const found = entries[index];
  if (found === undefined || !sameRoute(found, current)) {
    return historyOf([current], 0);
  }

  entries[index] = current;
  return historyOf(entries, index);
}
