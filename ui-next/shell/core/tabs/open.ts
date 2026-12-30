import { areaOfRoute, areaOfTab, sameArea } from './area';
import { lenientJson } from './json';
import {
  normaliseExtensionView,
  normaliseRoute,
  routeSays,
  sameMount,
  sameRoute,
  sameView,
} from './route';
import {
  holdsPage,
  losesDraft,
  movedFlags,
  pushed,
  replaced,
  resolveDestination,
  type Context,
  type Moved,
  type Resolved,
} from './resolve';
import {
  activeTab,
  applyKeepAlive,
  changeTab,
  freshId,
  makeTab,
  movedOn,
  patch,
  pinnedCount,
  refuse,
  show,
  staleOrigin,
  stayed,
  unchanged,
  withTab,
  type Step,
} from './state';
import type {
  ExtensionViewRoute,
  Json,
  NavigateOptions,
  OpenChange,
  OpenHow,
  OpenOptions,
  OpenResult,
  Reveal,
  Route,
  RouteInput,
  Tab,
  TabDestination,
  TabId,
  TabResult,
  TabRoute,
  TabsState,
} from './types';

// The open model (ch16 S26, S28, S63 to S65): where a destination lands. What a person opens goes where they are, as in a browser: in the tab on screen, which Back takes back. Three things go elsewhere: a page of another area (`area.ts`), a page there is one of, and what is opened from a tab that holds its page.
//
// A tab HOLDS its page while it is pinned or has an unsaved edit (`holdsPage`): it is never moved, asked about or drawn again. What is opened from it goes to the tab beside it (`Tab.beside`): one for all the pins of an area, first after the pins, and one for each edited tab, right of it. That tab is
// used again while it holds no page itself. A filter of the very page is no other page, so a pin goes on over one (`goesOn`).

/** What a request that names more than a page asks of the page that shows it (ch16 K1). */
type Ask = { readonly payload: Json | undefined; readonly source: string; readonly how: OpenHow };

type Plan = {
  readonly ctx: Context;
  readonly resolved: Resolved;
  readonly how: OpenHow;
  readonly ask: Ask | undefined;
  /** What the page kept that is opened: an entry that Back leads to in another tab. */
  readonly pageState?: Json | undefined;
};

const LEAVES = 'A page never takes its tab to another connection.';

/** The tab that shows a key: the one on screen, else the first in the strip. */
export function findByKey(state: TabsState, key: string, kind: TabRoute['kind']): Tab | undefined {
  const active = activeTab(state);
  if (active?.location.key === key && active.location.route.kind === kind) {
    return active;
  }

  for (const id of state.order) {
    const tab = state.tabs[id];
    if (tab?.location.key === key && tab.location.route.kind === kind) {
      return tab;
    }
  }

  return undefined;
}

/** Where a new tab goes: directly after `after`, else after the last tab of the area of its page, else at the end; never into the pinned zone (ch16 S28, S38). */
function insertIndex(
  state: TabsState,
  ctx: Context,
  route: TabRoute,
  after: TabId | undefined,
): number {
  const area = areaOfRoute(ctx.plugins, route);
  const last =
    after !== undefined && state.tabs[after]
      ? after
      : state.order.findLast((id) => {
          const tab = state.tabs[id];
          return (
            areaOfTab(ctx.plugins, tab) === area &&
            (area !== undefined || tab.location.route.plugin === route.plugin)
          );
        });
  return Math.max(
    last === undefined ? state.order.length : state.order.indexOf(last) + 1,
    pinnedCount(state),
  );
}

/** A request asks something of the page when it names more than the page, or carries a payload; a plain open of a page asks nothing. */
const asked = (
  destination: TabDestination,
  resolved: Resolved,
  how: OpenHow,
  source: string,
): Ask | undefined =>
  resolved.route.kind === undefined &&
  (destination.reveal !== undefined || Object.keys(resolved.route.params).length > 0)
    ? { payload: lenientJson(destination.reveal), source, how }
    : undefined;

/** The state with a request left on a tab for its page to answer. */
function request(
  state: TabsState,
  id: TabId,
  ask: Ask,
  resolved: Resolved,
  kind: { readonly fresh: boolean; readonly navigated: boolean },
): TabsState {
  const tab = state.tabs[id];
  if (!tab || resolved.route.kind !== undefined) {
    return state;
  }

  const seq = state.serial + 1;
  const reveal: Reveal = Object.freeze({
    seq,
    route: resolved.route,
    ...(ask.payload === undefined ? {} : { payload: ask.payload }),
    source: ask.source,
    how: ask.how,
    ...kind,
  });
  return patch(withTab(state, changeTab(tab, { reveal })), { serial: seq });
}

type Opened = Extract<OpenResult, { readonly status: 'done' }>;

const done = (state: TabsState, id: TabId, change: OpenChange, focused: boolean): Step<Opened> => ({
  state,
  result: { status: 'done', id, change, focused },
});

/**
 * The tab moved to the route of `plan`. A push is a new entry in its history: the entry it leaves keeps what its page kept, and the page starts clean, but for a place the tab has been
 * at, which opens as it was left (`pushed`). A replace puts the route in the current entry: the page is another one, and starts clean (H7).
 */
function moveTab(
  state: TabsState,
  plan: Plan,
  tab: Tab,
  mode: 'push' | 'replace',
  byPage = false,
): TabsState {
  const { route, face, key } = plan.resolved;
  const arrived: Moved =
    mode === 'push'
      ? pushed(tab.history, route, tab.pageState, byPage)
      : { history: replaced(tab.history, route, byPage), pageState: null };
  // What a view said of itself stands while only its parameters change: it is still drawn, and says nothing again of words that did not change.
  const inPlace = sameMount(tab.location.route, route);
  const said = inPlace ? tab.said : undefined;
  const here = Object.freeze({ route, key, generation: tab.location.generation });
  if (byPage && inPlace) {
    // The view pushed what it shows, as `replace` puts it: nobody moved.
    stayed(tab.location, here);
  }

  const moved = changeTab(tab, {
    location: here,
    face: said === undefined ? face : plan.ctx.plugins.look(route, said).face,
    history: arrived.history,
    pageState: plan.pageState ?? arrived.pageState,
    moves: byPage ? tab.moves : tab.moves + 1,
    flags: movedFlags(plan.ctx, tab, plan.resolved),
    reveal: undefined,
  });
  const next = applyKeepAlive(withTab(state, moved));
  return plan.ask
    ? request(next, tab.id, plan.ask, plan.resolved, { fresh: false, navigated: true })
    : next;
}

/** Whether a person's move takes the tab itself to `to`, or the tab beside it: it holds no page, or `to` is that very page, over which an edit stays drawn. */
export const goesOn = (ctx: Context, tab: Tab, to: Resolved): boolean =>
  !holdsPage(ctx, tab) ||
  (ctx.samePage?.(tab.location.route, to.route) === true &&
    (!losesDraft(ctx, tab, false) || ctx.keepsPage?.(tab, to) === true));

/** Takes a tab to the page of `plan`, in place. A route the tab already shows pushes nothing, and an empty tab leaves no entry behind. */
function navigateTab(state: TabsState, plan: Plan, tab: Tab): Step<Opened> {
  if (sameRoute(tab.location.route, plan.resolved.route)) {
    const next = plan.ask
      ? request(state, tab.id, plan.ask, plan.resolved, { fresh: false, navigated: false })
      : state;
    return done(next, tab.id, 'activated', next.active === tab.id);
  }

  const next = moveTab(state, plan, tab, tab.face.empty ? 'replace' : 'push');
  return done(next, tab.id, 'navigated', next.active === tab.id);
}

/** Opens the page of `plan` from `tab`: in it, or in the tab beside it where it holds its page. `shown`: the person is there, so what opens is shown. */
export function openFrom(state: TabsState, plan: Plan, tab: Tab, shown: boolean): Step<Opened> {
  const { ctx } = plan;
  if (goesOn(ctx, tab, plan.resolved)) {
    return navigateTab(state, plan, tab);
  }

  const beside = tab.flags.pinned ? 'pins' : tab.id;
  // An empty tab that is pinned may lead to another connection: the one tab is that connection's.
  const area = areaOfRoute(ctx.plugins, plan.resolved.route) ?? areaOfTab(ctx.plugins, tab);
  const used = state.order.find((id) => {
    const other = state.tabs[id];
    return other.beside === beside && (beside !== 'pins' || areaOfTab(ctx.plugins, other) === area);
  });
  const old = used === undefined ? undefined : state.tabs[used];
  if (
    old !== undefined &&
    sameArea(ctx.plugins, old, plan.resolved.route) &&
    goesOn(ctx, old, plan.resolved)
  ) {
    return navigateTab(shown ? show(state, old.id) : state, plan, old);
  }

  return createTab(
    old === undefined ? state : withTab(state, changeTab(old, { beside: undefined })),
    plan,
    {
      background: !shown,
      index: tab.flags.pinned ? pinnedCount(state) : state.order.indexOf(tab.id) + 1,
      beside,
    },
  );
}

/** A tab that already shows the key: shown, and asked to reveal what the destination names. */
function activateExisting(state: TabsState, plan: Plan, tab: Tab): Step<OpenResult> {
  const shown = show(state, tab.id);
  const next = plan.ask
    ? request(shown, tab.id, plan.ask, plan.resolved, { fresh: false, navigated: false })
    : shown;
  return done(next, tab.id, 'activated', true);
}

/**
 * A singleton that is open (ch16 S26) is where every disposition lands, and the request is applied to it (K1): it is shown (Background leaves the focus where it is), pointed
 * at the route the request names when that says more than the tab shows, and its page asked. A tab with unsaved changes stays at its route: its page is asked alone.
 */
function openExisting(state: TabsState, plan: Plan, tab: Tab): Step<OpenResult> {
  if (plan.how === 'window') {
    return { state, result: { status: 'window', route: plan.resolved.route, existing: tab.id } };
  }

  const background = plan.how === 'background';
  const moves =
    plan.resolved.route.kind === undefined &&
    tab.location.route.kind === undefined &&
    routeSays(plan.resolved.route, tab.location.route) &&
    !losesDraft(plan.ctx, tab, false);
  const shown = background ? state : show(state, tab.id);
  if (moves) {
    return done(moveTab(shown, plan, tab, 'push'), tab.id, 'navigated', !background);
  }

  const next = plan.ask
    ? request(shown, tab.id, plan.ask, plan.resolved, { fresh: false, navigated: false })
    : shown;
  return done(next, tab.id, 'activated', !background);
}

type NewTab = {
  readonly background?: boolean | undefined;
  readonly after?: TabId | undefined;
  /** Where it stands, for a tab beside another. */
  readonly index?: number | undefined;
  readonly beside?: Tab['beside'];
};

function createTab(
  state: TabsState,
  plan: Plan,
  { background: asked, after, index: place, beside }: NewTab,
): Step<Opened> {
  const id = freshId(state, plan.ctx.newId);
  const { route, face, key } = plan.resolved;
  const index = place ?? insertIndex(state, plan.ctx, route, after);
  const tab = makeTab({ id, route, key, face, beside, pageState: plan.pageState ?? null });
  let next = patch(state, {
    tabs: Object.freeze({ ...state.tabs, [id]: tab }),
    order: Object.freeze([...state.order.slice(0, index), id, ...state.order.slice(index)]),
    started: true,
  });
  // Behind a page of another connection that has none open, too; there itself, the first page is shown.
  const behind =
    next.active !== null ||
    route.kind === 'extension-view' ||
    (next.left !== undefined && plan.ctx.plugins.area(next.left) !== plan.ctx.plugins.area(route));
  const background = asked === true && behind;
  if (!background) {
    next = show(next, id);
  }

  return done(
    plan.ask ? request(next, id, plan.ask, plan.resolved, { fresh: true, navigated: false }) : next,
    id,
    'created',
    !background,
  );
}

/**
 * Opens a destination (ch16 S64). `smart` (a plain press) opens it in the tab on screen, or in the one beside it where that tab holds its page (`openFrom`); a page of another area is shown in the tab there that has it, else in a new one. A singleton is shown where it is, and a page that is a fresh view each time opens a tab each
 * time. `new` opens a tab whatever is open, `background` opens it behind and leaves the focus, and `window` is handed back: the model has no windows. Nothing here loses an edit, so nothing asks.
 */
export function open(
  state: TabsState,
  ctx: Context,
  destination: TabDestination,
  options: OpenOptions = {},
): Step<OpenResult> {
  if (staleOrigin(state, options.origin)) {
    return refuse(state, 'stale', 'The tab or its location changed.');
  }

  const source = options.source ?? 'api';
  const current = activeTab(state);
  // In a connection with no page open, a page is opened from where the last one was.
  const resolution = resolveDestination(
    ctx,
    destination.route,
    source,
    current?.location.route ?? state.left,
  );
  if (!resolution.ok) {
    return refuse(state, resolution.reason, resolution.message);
  }

  const { resolved } = resolution;
  const asks = options.how ?? 'smart';
  // The place it was asked for on is no longer on screen: what the person looks at stays, whatever opens.
  const late = options.follow !== undefined && asks !== 'window' && movedOn(state, options.follow);
  const how = late ? 'background' : asks;
  const plan: Plan = { ctx, resolved, how, ask: asked(destination, resolved, how, source) };
  if (resolved.face.singleton) {
    const hit = findByKey(state, resolved.key, resolved.route.kind);
    if (hit) {
      return openExisting(state, plan, hit);
    }
  }

  if (how === 'window') {
    return { state, result: { status: 'window', route: resolved.route } };
  }

  const fresh = resolved.face.identity === 'none';
  if (asks === 'smart' && !fresh) {
    if (!late && current !== undefined && sameArea(ctx.plugins, current, resolved.route)) {
      return openFrom(state, plan, current, true);
    }

    const hit = findByKey(state, resolved.key, resolved.route.kind);
    if (hit) {
      return late ? done(state, hit.id, 'activated', false) : activateExisting(state, plan, hit);
    }
  }

  return createTab(state, plan, { background: how === 'background', after: options.after });
}

/**
 * Takes a tab to a destination, within its area: in the tab, or in the one beside it where the tab holds its page (`openFrom`). A page moves its own tab whatever it holds (`byPage`), and a page that waits for a choice is replaced by it where no edit is lost. A place that another tab already shows is shown, and this tab stays where it is, when the page is a singleton (ch16 S26) and when the request
 * says `reuse` (`NavigateOptions`). A page of another area is never this tab's: the tab that shows it is shown, else one is made for it, behind the screen where this tab is not on it, and a page cannot ask for one (`byPage`). A tab that is not on screen shows no other one: the person is elsewhere, so nothing changes and the answer says why.
 */
export function navigate(
  state: TabsState,
  ctx: Context,
  id: TabId,
  destination: TabDestination,
  options: NavigateOptions = {},
): Step<TabResult> {
  if (staleOrigin(state, options.origin, id)) {
    return refuse(state, 'stale', 'The tab or its location changed.');
  }

  const tab = state.tabs[id];
  if (!tab) {
    return refuse(state, 'missing', `There is no tab ${id}.`);
  }

  const resolution = resolveDestination(
    ctx,
    destination.route,
    options.source ?? 'api',
    tab.location.route,
  );
  if (!resolution.ok) {
    return refuse(state, resolution.reason, resolution.message);
  }

  const { resolved } = resolution;
  if (sameRoute(tab.location.route, resolved.route)) {
    return unchanged(state);
  }

  const leaves = !sameArea(ctx.plugins, tab, resolved.route);
  if (leaves && options.byPage === true) {
    return refuse(state, 'invalid', LEAVES);
  }

  // A singleton page is one tab in the whole app (ch16 S26): going to it shows the tab that holds it, and this tab stays where it is. A request that says `reuse` asks the same of any place another tab already shows (N4 of the review of HM3b); with no other tab on it, the tab
  // moves, as it was told to.
  const elsewhere =
    resolved.face.singleton || options.reuse === true || leaves
      ? findByKey(state, resolved.key, resolved.route.kind)
      : undefined;
  if (elsewhere && elsewhere.id !== id) {
    return state.active === id
      ? { state: show(state, elsewhere.id), result: { status: 'done', id: elsewhere.id } }
      : refuse(state, 'stale', 'Another tab shows this page.');
  }

  const plan: Plan = { ctx, resolved, how: 'smart', ask: undefined };
  const shown = state.active === id;
  if (leaves) {
    const made = createTab(state, plan, { background: !shown });
    return { state: made.state, result: { status: 'done', id: made.result.id } };
  }

  // Only a page that waits for a choice is replaced by what is chosen: any other is a page to go Back to, or one that its tab holds.
  const waits = options.history === 'replace' && areaOfTab(ctx.plugins, tab) === undefined;
  if (options.byPage === true || (waits && !losesDraft(ctx, tab, false))) {
    return {
      state: moveTab(state, plan, tab, options.history ?? 'push', options.byPage),
      result: { status: 'done', id },
    };
  }

  if (resolved.face.singleton && resolved.key === tab.location.key) {
    const there = openExisting(state, { ...plan, how: shown ? 'smart' : 'background' }, tab);
    return { state: there.state, result: { status: 'done', id } };
  }

  const opened = openFrom(state, plan, tab, shown);
  return { state: opened.state, result: { status: 'done', id: opened.result.id } };
}

/**
 * A change inside the page that is part of its route (a sub-tab, a filter): the current entry of the tab's history is replaced and nothing is pushed. The page state and the
 * unsaved flag are kept: the page is the same page. Of a mounted view it is its parameters alone that change: another view or another connection is a move (`navigate`).
 */
export function replace(
  state: TabsState,
  ctx: Context,
  id: TabId,
  input: RouteInput | ExtensionViewRoute,
): Step<TabResult> {
  const tab = state.tabs[id];
  if (!tab) {
    return refuse(state, 'missing', `There is no tab ${id}.`);
  }

  const now = tab.location.route;
  if (now.kind === 'extension-view') {
    const next = normaliseExtensionView(input);
    if (!next || !sameView(now, next)) {
      return refuse(
        state,
        'invalid',
        'A mounted view takes other parameters, never another place.',
      );
    }

    if (sameRoute(now, next)) {
      return unchanged(state);
    }

    const same = Object.freeze({
      route: next,
      key: tab.location.key,
      generation: tab.location.generation,
    });
    // The view replaced what it shows and nobody moved: what a person started from here (a connection switch, a question about typed text) still holds.
    stayed(tab.location, same);
    const changed = changeTab(tab, { location: same, history: replaced(tab.history, next, true) });
    return { state: withTab(state, changed), result: { status: 'done', id } };
  }

  const asked = normaliseRoute(input);
  const route = asked ? ctx.plugins.complete(asked, tab.location.route, 'page') : undefined;
  if (!route) {
    return refuse(state, 'invalid', 'The route is not valid, or its plugin refused it.');
  }

  if (sameRoute(tab.location.route, route)) {
    return unchanged(state);
  }

  if (!sameArea(ctx.plugins, tab, route)) {
    return refuse(state, 'invalid', LEAVES);
  }

  const { face, key } = ctx.plugins.look(route);
  const elsewhere = face.singleton ? findByKey(state, key, route.kind) : undefined;
  if (elsewhere && elsewhere.id !== id) {
    return refuse(state, 'singleton', `Only one ${face.title} tab can exist`);
  }

  const moved = changeTab(tab, {
    location: Object.freeze({ route, key, generation: tab.location.generation }),
    face,
    history: replaced(tab.history, route, true),
  });
  return { state: withTab(state, moved), result: { status: 'done', id } };
}

/**
 * The window opens with something to show when it can: at its start, with no tab, the home page opens (ch16 S30). It does nothing when a tab is open, when no home page is offered, and when
 * the plugin that offers it cannot serve it now (a later change of the plugins tries again). It does nothing once the window has opened any tab, even one in the background: a strip
 * the user emptied stays empty (decision A17, which amends ch16 S8 and S30: "closing the last tab opens Home"), because a page that comes back by itself is a trap, and the window
 * has its empty state and a way out.
 */
export function ensureHome(state: TabsState, ctx: Context): TabsState {
  if (state.order.length > 0 || state.started) {
    return state;
  }

  const home = ctx.plugins.home();
  return home ? openHome(state, ctx, home) : state;
}

/** The window's Home, as a tab of its own; the same state where it cannot be opened. */
export function openHome(state: TabsState, ctx: Context, home: Route): TabsState {
  const resolution = resolveDestination(ctx, home, 'home', undefined);
  if (!resolution.ok) {
    return state;
  }

  return createTab(state, { ctx, resolved: resolution.resolved, how: 'new', ask: undefined }, {})
    .state;
}
