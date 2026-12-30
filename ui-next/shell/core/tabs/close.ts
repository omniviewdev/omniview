import { areaOfTab, inArea, withinArea } from './area';
import { keepSaid } from './face';
import { findByKey, openHome } from './open';
import { readTab } from './persist';
import { repairHistory, type Context } from './resolve';
import { sameRoute } from './route';
import {
  closedEntry,
  freshId,
  historyOf,
  makeTab,
  patch,
  pinnedCount,
  refuse,
  show,
  unchanged,
  withTab,
  type Step,
} from './state';
import {
  LIMITS,
  type Availability,
  type ClosedTab,
  type CloseResult,
  type CloseScope,
  type Guard,
  type ReopenCheck,
  type ReopenOptions,
  type Tab,
  type TabId,
  type TabResult,
  type TabsState,
} from './types';

// Closing and reopening (ch16 S30, S41 to S43, S37), and the guard for unsaved changes (S27): a request that would discard a draft is answered `confirm` until it is repeated
// with `confirmed: true`.

const clamp = (value: number, low: number, high: number): number =>
  Math.min(Math.max(value, low), Math.max(low, high));

const without = <T extends Record<string, unknown>>(
  map: Readonly<Record<string, T>>,
  drop: ReadonlySet<string>,
): Record<string, T> => {
  const out: Record<string, T> = {};
  for (const [key, value] of Object.entries(map)) {
    if (!drop.has(key)) {
      out[key] = value;
    }
  }

  return out;
};

/**
 * Closes tabs in one step: each goes to the closed list in strip order with the index it had when its turn came, so reopening newest first rebuilds the strip (ch16 S42, S43). What is on screen after that is `next`'s to say.
 * A tab that is moving to another window (`detach`) is not recorded: it is not closed.
 */
function closeTabs(
  state: TabsState,
  ids: readonly TabId[],
  next: Next,
  record = true,
): Step<CloseResult> {
  const closing = new Set(ids.filter((id) => state.tabs[id] !== undefined));
  if (closing.size === 0) {
    return unchanged(state);
  }

  const closed: TabId[] = [];
  const records: ClosedTab[] = [];
  const survivors: TabId[] = [];
  state.order.forEach((id, original) => {
    const tab = state.tabs[id];
    if (tab && closing.has(id)) {
      closed.push(id);
      // An empty tab leaves nothing to bring back.
      if (!tab.face.empty) {
        records.push(closedEntry(tab, original - closed.length + 1));
      }
    } else {
      survivors.push(id);
    }
  });

  const was = state.active;
  const goes = was !== null && closing.has(was);
  const rest = patch(state, {
    tabs: Object.freeze(without(state.tabs, closing)),
    order: Object.freeze(survivors),
    mounted: Object.freeze(state.mounted.filter((id) => !closing.has(id))),
    recent: Object.freeze(state.recent.filter((id) => !closing.has(id))),
    closed: record
      ? Object.freeze([...records.slice().reverse(), ...state.closed].slice(0, LIMITS.closed))
      : state.closed,
    active: goes ? null : was,
  });
  const shown = goes ? next(state, rest, was) : rest;
  return { state: shown, result: { status: 'done', closed, active: shown.active } };
}

/** The state with what is on screen after the tab `was` closed: `before` has it, `rest` has not. */
type Next = (before: TabsState, rest: TabsState, was: TabId) => TabsState;

/** The tab after `was` among `ids`, else the one before it, of those that are left. */
function neighbour(
  before: TabsState,
  rest: TabsState,
  was: TabId,
  ids: readonly TabId[] = before.order,
): TabId | undefined {
  const left = (id: TabId) => rest.tabs[id] !== undefined;
  const at = ids.indexOf(was);
  return ids.slice(at + 1).find(left) ?? ids.slice(0, at).reverse().find(left);
}

/** The neighbour in the strip, whichever connection it is of; none in an empty strip. */
const nextInStrip: Next = (before, rest, was) => {
  const id = neighbour(before, rest, was);
  return id === undefined ? rest : show(rest, id);
};

/**
 * What a person sees who closes the page on screen: never one of another connection. The next tab of its area, else the one before it. With the last one of a connection closed the window stays there, with no page (`TabsState.left`). The last page of
 * an app outside its connections, or of the window's own, leads Home, which opens where it is not (`Contributions.afterLast`); Home itself to the tab used last, and to the empty window where there is none: no page opens by itself then (decision A17).
 */
const nextInArea =
  (ctx: Context): Next =>
  (before, rest, was) => {
    const tab = before.tabs[was];
    const { route } = tab.location;
    const home = ctx.plugins.afterLast(route);
    if (home && sameRoute(home, route)) {
      const [last] = rest.recent;
      return last === undefined ? nextInStrip(before, rest, was) : show(rest, last);
    }

    const near = neighbour(before, rest, was, inArea(before, ctx.plugins, was));
    if (near !== undefined) {
      return show(rest, near);
    }

    const placed = areaOfTab(ctx.plugins, tab) !== undefined;
    if (!home) {
      return placed ? patch(rest, { left: route }) : nextInStrip(before, rest, was);
    }

    // A page of no area leads Home only so that none of a connection comes to the front by itself.
    if (!placed && rest.order.length === 0) {
      return rest;
    }

    const open = rest.order.find((id) => sameRoute(rest.tabs[id].location.route, home));
    return open === undefined ? openHome(rest, ctx, home) : show(rest, open);
  };

/** The unsaved tabs among `ids`, in strip order: what a batch asks about once. */
const unsavedAmong = (state: TabsState, ids: readonly TabId[]): TabId[] =>
  ids.filter((id) => state.tabs[id]?.flags.unsaved);

function closeGuarded(
  state: TabsState,
  ids: readonly TabId[],
  next: Next,
  guard: Guard,
  record = true,
): Step<CloseResult> {
  const dirty = unsavedAmong(state, ids);
  return dirty.length > 0 && guard.confirmed !== true
    ? { state, result: { status: 'confirm', action: 'close', tabs: dirty } }
    : closeTabs(state, ids, next, record);
}

export function close(
  state: TabsState,
  ctx: Context,
  id: TabId | null,
  guard: Guard = {},
): Step<CloseResult> {
  if (id === null || !state.tabs[id]) {
    return refuse(state, 'missing', `There is no tab ${id ?? ''} to close.`);
  }

  return closeGuarded(state, [id], nextInArea(ctx), guard);
}

/** A tab that now lives in another window: gone from this strip, and not offered under Recently closed here (it would be in two windows). */
export function detach(
  state: TabsState,
  ctx: Context,
  id: TabId,
  guard: Guard = {},
): Step<CloseResult> {
  return closeGuarded(state, [id], nextInArea(ctx), guard, false);
}

/** The tabs of the area of `id` that a close others, to the right, to the left, all but pinned or all would close (ch16 S42): pinned tabs are skipped but for all. */
export function closeSet(
  state: TabsState,
  ctx: Context,
  scope: CloseScope,
  id: TabId,
): readonly TabId[] {
  const area = inArea(state, ctx.plugins, id);
  const at = area.indexOf(id);
  const free = (other: TabId) => !state.tabs[other]?.flags.pinned;
  switch (scope) {
    case 'area':
      return area;
    case 'others':
      return area.filter((other) => other !== id && free(other));
    case 'right':
      return area.slice(at + 1).filter(free);
    case 'left':
      return area.slice(0, at).filter(free);
    case 'unpinned':
      return area.filter(free);
  }
}

/** Close others, to the right, to the left, all but pinned, or all, of the area of a tab (ch16 S42): unsaved tabs ask once for the batch. */
export function closeMany(
  state: TabsState,
  ctx: Context,
  scope: CloseScope,
  id: TabId | null,
  guard: Guard = {},
): Step<CloseResult> {
  if (id === null || !state.order.includes(id)) {
    return refuse(state, 'missing', 'There is no tab to close the others of.');
  }

  const ids = closeSet(state, ctx, scope, id);
  return ids.length === 0 ? unchanged(state) : closeGuarded(state, ids, nextInArea(ctx), guard);
}

/** Uninstall closes ordinary pages of a plugin. Mounted locations remain addressable even after their owner or peer disappears. */
export function closePlugin(
  state: TabsState,
  plugin: string,
  guard: Guard = {},
): Step<CloseResult> {
  const ids = state.order.filter((id) => {
    const route = state.tabs[id]?.location.route;
    return route?.plugin === plugin && route.kind === undefined;
  });
  return ids.length === 0 ? unchanged(state) : closeGuarded(state, ids, nextInStrip, guard);
}

const why = (
  entry: ClosedTab,
  availability: Extract<Availability, { readonly state: 'unavailable' }>,
): string =>
  availability.reason.startsWith(entry.face.title)
    ? availability.reason
    : `${entry.face.title}: ${availability.reason}`;

/** The closed tabs a request can name: the one it names, else all, of the area it names. */
const candidatesOf = (
  state: TabsState,
  ctx: Context,
  { id, area }: ReopenOptions,
): readonly ClosedTab[] =>
  state.closed.filter(
    (entry) =>
      (id === undefined || entry.id === id) &&
      (area === undefined || areaOfTab(ctx.plugins, entry) === area),
  );

/** Whether a closed tab can come back, and if not why: no tab was closed, or its plugin cannot serve the one that was (ch16 CR3). */
export function canReopen(
  state: TabsState,
  ctx: Context,
  options: ReopenOptions = {},
): ReopenCheck {
  const candidates = candidatesOf(state, ctx, options);
  if (candidates.length === 0) {
    return { ok: false, reason: 'nothing-closed', message: 'There are no recently closed tabs' };
  }

  let first: string | undefined;
  for (const entry of candidates) {
    const availability = ctx.plugins.availability(entry.location.route);
    if (availability.state !== 'unavailable') {
      return { ok: true };
    }

    first ??= why(entry, availability);
  }

  return { ok: false, reason: 'unavailable', message: first ?? '' };
}

function bringBack(
  state: TabsState,
  ctx: Context,
  entry: ClosedTab,
  route: ClosedTab['location']['route'],
): Step<TabResult> {
  const looked = ctx.plugins.look(route);
  const same = sameRoute(route, entry.location.route);
  const face = !same
    ? looked.face
    : looked.described
      ? keepSaid(looked.face, entry.face)
      : entry.face;
  const key = looked.described || !same ? looked.key : entry.location.key;
  const base = patch(state, {
    closed: Object.freeze(state.closed.filter((other) => other !== entry)),
  });
  if (face.singleton) {
    const hit = findByKey(base, key, route.kind);
    if (hit) {
      return { state: show(base, hit.id), result: { status: 'done', id: hit.id } };
    }
  }

  const id = base.tabs[entry.id] === undefined ? entry.id : freshId(base, ctx.newId);
  const history = withinArea(
    ctx.plugins,
    repairHistory(entry.history, route, (other) => ctx.plugins.restore(other)),
  );
  const tab = makeTab({
    id,
    route,
    key,
    face,
    history,
    pageState: same ? entry.pageState : null,
    flags: { pinned: entry.pinned },
  });
  const pinned = pinnedCount(base);
  const index = entry.pinned
    ? clamp(entry.index, 0, pinned)
    : clamp(entry.index, pinned, base.order.length);
  const order = [...base.order.slice(0, index), id, ...base.order.slice(index)];
  const next = show(patch(withTab(base, tab), { order: Object.freeze(order) }), id);
  return { state: next, result: { status: 'done', id } };
}

/**
 * Brings back the newest closed tab, or the one named, at the index it had (clamped, and inside the pinned zone for a pinned tab); a singleton that is open again is shown instead
 * (ch16 S43). A tab whose plugin cannot serve it now stays in the list: without a name the newest one that can open is used; a named one is refused with the reason. A tab its
 * plugin drops when asked to restore it is removed from the list.
 */
export function reopen(
  state: TabsState,
  ctx: Context,
  options: ReopenOptions = {},
): Step<TabResult> {
  const candidates = candidatesOf(state, ctx, options);
  if (candidates.length === 0) {
    return refuse(
      state,
      options.id === undefined ? 'nothing-closed' : 'missing',
      'There are no recently closed tabs.',
    );
  }

  let remaining = state;
  let refusal: string | undefined;
  for (const entry of candidates) {
    const availability = ctx.plugins.availability(entry.location.route);
    if (availability.state === 'unavailable') {
      refusal ??= why(entry, availability);
      continue;
    }

    const route = ctx.plugins.restore(entry.location.route);
    if (route !== false) {
      return bringBack(remaining, ctx, entry, route);
    }

    remaining = patch(remaining, {
      closed: Object.freeze(remaining.closed.filter((other) => other !== entry)),
    });
    if (options.id !== undefined) {
      return {
        state: remaining,
        result: {
          status: 'refused',
          reason: 'dropped',
          message: `${entry.face.title} cannot be restored.`,
        },
      };
    }
  }

  const result: TabResult =
    refusal === undefined
      ? {
          status: 'refused',
          reason: 'nothing-closed',
          message: 'There are no recently closed tabs.',
        }
      : { status: 'refused', reason: 'unavailable', message: refusal };
  return { state: remaining, result };
}

/** A tab that arrives from another window, as it was saved there (`serialise`): shown with its id, route, history and pin, by the way a closed tab comes back (a singleton that is open is shown instead; an id taken here is made fresh). */
export function adopt(state: TabsState, ctx: Context, saved: unknown): Step<TabResult> {
  const tab = readTab(saved, ctx.plugins, () => undefined);
  return tab === undefined
    ? refuse(state, 'invalid', 'That is not a tab.')
    : bringBack(state, ctx, closedEntry(tab, state.order.length), tab.location.route);
}

/** A new tab on the route of `id`, right of it, in the foreground, with a history of its own that starts there and no page state (ch16 S37). A singleton cannot be duplicated. */
export function duplicate(state: TabsState, ctx: Context, id: TabId | null): Step<TabResult> {
  const tab: Tab | undefined = id === null ? undefined : state.tabs[id];
  if (!tab) {
    return refuse(state, 'missing', 'There is no tab to duplicate.');
  }

  if (tab.face.singleton) {
    return refuse(state, 'singleton', `Only one ${tab.face.title} tab can exist`);
  }

  const looked = ctx.plugins.look(tab.location.route, tab.said);
  const route = tab.location.route;
  const copy = makeTab({
    id: freshId(state, ctx.newId),
    route,
    key: looked.described ? looked.key : tab.location.key,
    face: looked.described ? keepSaid(looked.face, tab.face) : tab.face,
    said: tab.said,
    history: historyOf([route], 0),
  });
  const index = Math.max(state.order.indexOf(tab.id) + 1, pinnedCount(state));
  const order = [...state.order.slice(0, index), copy.id, ...state.order.slice(index)];
  return {
    state: show(patch(withTab(state, copy), { order: Object.freeze(order) }), copy.id),
    result: { status: 'done', id: copy.id },
  };
}
