import { mayStep } from './area';
import { keepSaid } from './face';
import { equalJson, lenientJson } from './json';
import { normaliseKeepAlive } from './keepAlive';
import { ensureHome, findByKey, goesOn, openFrom } from './open';
import { losesDraft, movedFlags, replaced, stepped, type Context, type Resolved } from './resolve';
import { sameMount, sameRoute, sameView } from './route';
import {
  applyKeepAlive,
  changeTab,
  fits,
  flagsOf,
  patch,
  pinnedCount,
  refuse,
  show,
  staleOrigin,
  unchanged,
  withTab,
  type Step,
} from './state';
import {
  LIMITS,
  type Attention,
  type HistoryDirection,
  type HistoryItem,
  type KeepAlive,
  type ExtensionViewRoute,
  type NavigationGuard,
  type Tab,
  type TabId,
  type TabResult,
  type TabsState,
  type ViewWords,
} from './types';

// Showing a tab, pinning, reordering, and the small facts a page reports about its tab: its state, its draft, its attention (ch16 S22, S29, S38, S45, S47, S48).
// And a tab's history (S50, S60), and the model describing its tabs again when the plugins changed.

const done = (state: TabsState, id: TabId): Step<TabResult> => ({
  state,
  result: { status: 'done', id },
});
const missing = (state: TabsState, id: TabId | null): Step<TabResult> =>
  refuse(state, 'missing', `There is no tab ${id ?? ''}.`);

/** Shows a tab: it leads the mounted pages, and its attention is read (ch16 S22). The tab on screen is already shown. */
export function activate(state: TabsState, id: TabId | null): Step<TabResult> {
  if (id === null || !state.tabs[id]) {
    return missing(state, id);
  }

  const next = show(state, id);
  return next === state ? unchanged(state) : done(next, id);
}

/** Positional, wrapping, in the strip (ch16 S48). */
export function activateOffset(state: TabsState, delta: number): Step<TabResult> {
  const { order, active } = state;
  if (order.length === 0) {
    return missing(state, null);
  }

  if (active === null) {
    return activate(state, (delta < 0 ? order.at(-1) : order[0]) ?? null);
  }

  const at = order.indexOf(active);
  return activate(
    state,
    order[(((at + delta) % order.length) + order.length) % order.length] ?? null,
  );
}

/** The Nth tab, counting from 1 (ch16 S47); `goto(0)` and past the end are refused. */
export function goto(state: TabsState, n: number): Step<TabResult> {
  const id = Number.isInteger(n) && n >= 1 ? state.order[n - 1] : undefined;
  return id === undefined ? missing(state, null) : activate(state, id);
}

export const last = (state: TabsState): Step<TabResult> =>
  activate(state, state.order.at(-1) ?? null);

/** Pins or unpins: the tab moves across the pinned boundary (ch16 S38). A pinned tab keeps its page (`open.ts`). */
export function pin(state: TabsState, id: TabId | null, pinned?: boolean): Step<TabResult> {
  const tab = id === null ? undefined : state.tabs[id];
  if (!tab || id === null) {
    return missing(state, id);
  }

  const want = pinned ?? !tab.flags.pinned;
  if (want === tab.flags.pinned) {
    return unchanged(state);
  }

  return reorder(
    state,
    id,
    pinnedCount(
      state,
      state.order.filter((other) => other !== id),
    ),
    { pinned: want },
  );
}

/**
 * Moves a tab to a final index in the strip, which crosses the pinned boundary only by pinning or unpinning it (ch16 S45): a tab dropped inside the pinned zone is pinned, one dropped
 * after it is not, and `pinned` says what the flag is after the move (a pinned tab dropped past the zone lands at its end). A tab that a person puts somewhere is theirs, and no more the one beside another (`Tab.beside`).
 */
export function reorder(
  state: TabsState,
  id: TabId | null,
  to: number,
  options: { readonly pinned?: boolean | undefined } = {},
): Step<TabResult> {
  const tab = id === null ? undefined : state.tabs[id];
  if (!tab || id === null) {
    return missing(state, id);
  }

  if (!Number.isFinite(to)) {
    return refuse(state, 'invalid', 'The index is not a number.');
  }

  const others = state.order.filter((other) => other !== id);
  const zone = pinnedCount(state, others);
  const wanted = Math.min(Math.max(Math.trunc(to), 0), others.length);
  const pinned =
    options.pinned ?? (wanted < zone ? true : wanted > zone ? false : tab.flags.pinned);
  const target = pinned ? Math.min(wanted, zone) : Math.max(wanted, zone);
  const index = state.order.indexOf(id);
  if (target === index && pinned === tab.flags.pinned) {
    return unchanged(state);
  }

  const order = [...others.slice(0, target), id, ...others.slice(target)];
  const moved = changeTab(tab, { flags: flagsOf({ ...tab.flags, pinned }), beside: undefined });
  return done(
    patch(withTab(state, moved), {
      order: order.every((other, i) => other === state.order[i])
        ? state.order
        : Object.freeze(order),
    }),
    id,
  );
}

/**
 * What the page on screen keeps, as plain data (`Tab.pageState`): it stays with the tab through a switch, a reload and a reopen, and the history entry the tab leaves keeps it. `true` when it changed. A state
 * over `LIMITS.pageStateBytes` is refused (`false`) and the page keeps the state it had: a tab holds at most 51 of them, so a page cannot grow a tab without a bound.
 */
export function setPageState(state: TabsState, id: TabId, value: unknown): Step<boolean> {
  const tab = state.tabs[id];
  const pageState = lenientJson(value) ?? null;
  if (!tab || equalJson(tab.pageState, pageState) || !fits(pageState)) {
    return { state, result: false };
  }

  return { state: withTab(state, changeTab(tab, { pageState })), result: true };
}

/** Clearing the draft may let the cap evict its page. `part`: who says it, the page or the forms in it. */
export function setDraft(
  state: TabsState,
  id: TabId,
  part: 'reported' | 'holding' | 'keeping',
  value: boolean,
): Step<boolean> {
  const tab = state.tabs[id];
  if (!tab || tab.flags[part] === value) {
    return { state, result: false };
  }

  return {
    state: applyKeepAlive(
      withTab(state, changeTab(tab, { flags: flagsOf({ ...tab.flags, [part]: value }) })),
    ),
    result: true,
  };
}

/** An operation started here ended badly while the tab was not on screen (ch16 S22). An outcome that ends while the tab is on screen sets nothing. */
export function markAttention(state: TabsState, id: TabId, attention: Attention): Step<boolean> {
  const tab = state.tabs[id];
  if (!tab || id === state.active || tab.flags.attention === attention) {
    return { state, result: false };
  }

  return {
    state: withTab(state, changeTab(tab, { flags: flagsOf({ ...tab.flags, attention }) })),
    result: true,
  };
}

/** The page answered a reveal request. `true` when there was one with that number. */
export function consumeReveal(state: TabsState, id: TabId, seq: number): Step<boolean> {
  const tab = state.tabs[id];
  if (tab?.reveal?.seq !== seq) {
    return { state, result: false };
  }

  return { state: withTab(state, changeTab(tab, { reveal: undefined })), result: true };
}

/** Draws the page again without changing where it is (ch16 S44): the generation rises. A tab with unsaved changes asks first. */
export function reload(
  state: TabsState,
  id: TabId | null,
  guard: NavigationGuard = {},
): Step<TabResult> {
  if (staleOrigin(state, guard.origin, id)) {
    return refuse(state, 'stale', 'The tab or its location changed.');
  }

  const tab = id === null ? undefined : state.tabs[id];
  if (!tab || id === null) {
    return missing(state, id);
  }

  if ((tab.flags.reported || tab.flags.holding) && guard.confirmed !== true) {
    return { state, result: { status: 'confirm', action: 'reload', tabs: [id] } };
  }

  const reloaded = Object.freeze({ ...tab.location, generation: tab.location.generation + 1 });
  return done(
    applyKeepAlive(
      withTab(
        state,
        changeTab(tab, {
          location: reloaded,
          flags: flagsOf({ ...tab.flags, reported: false, holding: false }),
        }),
      ),
    ),
    id,
  );
}

/** The entry a step leads to, never one of another area, and whether the tab itself goes there: a tab that holds its page goes between the entries of that page alone. */
function stepOf(ctx: Context, tab: Tab, index: number) {
  const { entries, own, index: from } = tab.history;
  const route = entries[index];
  if (route === undefined || index === from || !mayStep(ctx.plugins, tab, route)) {
    return undefined;
  }

  // What a view said of itself stands over a step between its own parameters: it is still drawn, and says nothing again of words that did not change.
  const { face, key } = ctx.plugins.look(
    route,
    sameMount(tab.location.route, route) ? tab.said : undefined,
  );
  const to: Resolved = { route, face, key };
  // The links between the two entries: the later one of each says who made it.
  const links = own?.slice(Math.min(index, from) + 1, Math.max(index, from) + 1);
  const linked = links?.every(Boolean) === true && !losesDraft(ctx, tab, true);
  if (linked || goesOn(ctx, tab, to)) {
    return { index, to, inPlace: true };
  }

  // A page there is one of has no other tab to open in: a pin steps in place, and an edit stays where it is.
  const only = face.singleton && key === tab.location.key;
  return only && losesDraft(ctx, tab, false) ? undefined : { index, to, inPlace: only };
}

/** Whether a step leads anywhere. Back from a page that its tab holds opens beside it; Forward does not. */
export const canGo = (ctx: Context, tab: Tab | undefined, direction: HistoryDirection): boolean => {
  const step = tab && stepOf(ctx, tab, tab.history.index + (direction === 'back' ? -1 : 1));
  return step !== undefined && (direction === 'back' || step.inPlace);
};

/** A step in a tab's history (ch16 S50), to the page before or after or to the entry at an index: the page of that entry, given what that page kept when the tab left it, and nothing asked of the page. The page it leaves keeps its state with its entry (H7). Back from a page that the tab holds opens the entry beside it, as it was left, and leaves the tab its history. */
export function step(
  state: TabsState,
  ctx: Context,
  id: TabId | null,
  where: HistoryDirection | number,
  guard: NavigationGuard = {},
): Step<TabResult> {
  if (staleOrigin(state, guard.origin, id)) {
    return refuse(state, 'stale', 'The tab or its location changed.');
  }

  const tab = id === null ? undefined : state.tabs[id];
  if (!tab || id === null) {
    return missing(state, id);
  }

  const from = tab.history.index;
  const step = stepOf(
    ctx,
    tab,
    typeof where === 'number' ? where : from + (where === 'back' ? -1 : 1),
  );
  if (step === undefined || (step.index > from && !step.inPlace)) {
    return unchanged(state);
  }

  const { index, to } = step;
  const { route } = to;
  // A singleton page is one tab in the whole app (ch16 S26): the entry that is that page shows the tab that holds it, and this tab stays where it is.
  const elsewhere = to.face.singleton ? findByKey(state, to.key, route.kind) : undefined;
  if (elsewhere && elsewhere.id !== id) {
    return done(show(state, elsewhere.id), elsewhere.id);
  }

  if (!step.inPlace) {
    const pageState = tab.history.states?.[index] ?? undefined;
    const opened = openFrom(
      state,
      { ctx, resolved: to, how: 'smart', ask: undefined, pageState },
      tab,
      state.active === id,
    );
    return done(opened.state, opened.result.id);
  }

  const arrived = stepped(tab.history, index, tab.pageState);
  const moved = changeTab(tab, {
    location: Object.freeze({ route, key: to.key, generation: tab.location.generation }),
    face: to.face,
    history: arrived.history,
    pageState: arrived.pageState,
    moves: tab.moves + 1,
    flags: movedFlags(ctx, tab, to),
    reveal: undefined,
  });
  return done(applyKeepAlive(withTab(state, moved)), id);
}

/** The titles in a direction, nearest first, at most 10 (ch16 S50): what a long press on Back lists. Forward from a page that its tab holds lists what the tab itself can go to. */
export function historyList(
  state: TabsState,
  ctx: Context,
  id: TabId | null,
  direction: HistoryDirection,
): readonly HistoryItem[] {
  const tab = id === null ? undefined : state.tabs[id];
  if (!tab) {
    return [];
  }

  const items: HistoryItem[] = [];
  const delta = direction === 'forward' ? 1 : -1;
  for (
    let i = tab.history.index + delta;
    i >= 0 && i < tab.history.entries.length && items.length < LIMITS.historyList;
    i += delta
  ) {
    const step = stepOf(ctx, tab, i);
    if (step === undefined || (direction === 'forward' && !step.inPlace)) {
      break;
    }

    items.push({ index: i, route: step.to.route, title: step.to.face.title });
  }

  return items;
}

/**
 * Describes the tabs again, because what the plugins say changed (a plugin loaded, one left, one was updated): titles, icons, keys and facets. Only what moved is replaced, and
 * nothing at all (the same state) when nothing did. A plugin that says nothing about a tab leaves it as it is, but for what the host corrects in its face (`restoreFace`). A plugin that now answers another route for a tab moves the tab to it.
 */
export function refresh(state: TabsState, ctx: Context, plugin?: string): TabsState {
  const tabs: Record<TabId, Tab> = {};
  let changed = false;
  for (const id of state.order) {
    const tab = state.tabs[id];
    if (!tab) {
      continue;
    }

    const current = tab.location.route;
    if (
      plugin !== undefined &&
      current.plugin !== plugin &&
      !(current.kind === 'extension-view' && current.offer.startsWith(`${plugin}/`))
    ) {
      continue;
    }

    const route =
      ctx.plugins.complete(tab.location.route, undefined, 'refresh') ?? tab.location.route;
    const rerouted = !sameRoute(route, tab.location.route);
    const looked = ctx.plugins.look(route, rerouted ? undefined : tab.said);
    if (!looked.described && !rerouted) {
      // The plugin has said nothing yet, so the tab keeps its face; the host may still correct it (the name of its connection, once the host's list has it).
      const kept = route.kind === undefined ? ctx.plugins.restoreFace(tab.face, route) : tab.face;
      if (!equalFace(kept, tab.face)) {
        changed = true;
        tabs[id] = changeTab(tab, { face: kept });
      }

      continue;
    }

    const described = rerouted ? looked.face : keepSaid(looked.face, tab.face);
    const face = equalFace(described, tab.face) ? tab.face : described;
    if (!rerouted && face === tab.face && looked.key === tab.location.key) {
      continue;
    }

    changed = true;
    tabs[id] = rerouted
      ? changeTab(tab, {
          location: Object.freeze({ route, key: looked.key, generation: tab.location.generation }),
          face,
          history: replaced(tab.history, route, true),
          pageState: null,
        })
      : changeTab(tab, {
          location:
            looked.key === tab.location.key
              ? tab.location
              : Object.freeze({ ...tab.location, key: looked.key }),
          face,
        });
  }

  const next = changed ? patch(state, { tabs: Object.freeze({ ...state.tabs, ...tabs }) }) : state;
  return ensureHome(next, ctx);
}

const equalFace = (a: Tab['face'], b: Tab['face']): boolean =>
  JSON.stringify(a) === JSON.stringify(b);

/** A new policy for the mounted pages. It applies at once: the pages beyond the cap are evicted, and raising the cap brings nothing back. */
export function setKeepAlive(state: TabsState, change: Partial<KeepAlive>): Step<boolean> {
  const keepAlive = normaliseKeepAlive(change, state.keepAlive);
  if (
    keepAlive.cap === state.keepAlive.cap &&
    keepAlive.keepUnsaved === state.keepAlive.keepUnsaved
  ) {
    return { state, result: false };
  }

  return { state: applyKeepAlive(patch(state, { keepAlive })), result: true };
}

/** A view says what its tab shows, or (`undefined`) that it has nothing of its own to say. Told of a view that is no longer on screen, it changes nothing. */
export function setViewTitle(
  state: TabsState,
  ctx: Context,
  id: TabId,
  view: ExtensionViewRoute,
  words: ViewWords | undefined,
): Step<boolean> {
  const tab = state.tabs[id];
  // The view in this place, whatever parameters it has there: it says its title as it moves by them.
  if (tab?.location.route.kind !== 'extension-view' || !sameView(tab.location.route, view)) {
    return { state, result: false };
  }

  const said =
    words &&
    Object.freeze({ name: words.name, ...(words.kind === undefined ? {} : { kind: words.kind }) });
  if (tab.said?.name === said?.name && tab.said?.kind === said?.kind) {
    return { state, result: true };
  }

  const looked = ctx.plugins.look(view, said);
  // A plugin that is away says nothing of the place now: the tab keeps its face, and is described again when the plugin is back.
  return {
    state: withTab(
      state,
      changeTab(tab, {
        said,
        face: !looked.described || equalFace(looked.face, tab.face) ? tab.face : looked.face,
      }),
    ),
    result: true,
  };
}
