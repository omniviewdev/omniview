import { limitsOf, MIN_HEIGHT } from './height';
import { SIDEBAR_MIN, sidebarLimits } from './sidebar';
import {
  DEFAULT_SIDEBAR,
  effectiveTool,
  own,
  patch,
  refuse,
  sessionVisible,
  settle,
  toolVisible,
  unchanged,
  visibleSessions,
  type Step,
  groupOf,
  onTool,
} from './state';
import { paneKey } from './sidebarPanes';
import {
  LIMITS,
  type PanelResult,
  type PanelState,
  type Resize,
  type SessionId,
  type SidebarLayout,
  type SidebarPaneDefault,
  type SidebarPaneLayout,
  type ToolId,
} from './types';

// What the user does to the panel itself: show and hide it, size it, choose a tool, choose a session. Each is a function from a state to a state; one that changes nothing returns the
// same state.

const DONE: PanelResult = Object.freeze({ status: 'done' });

export function toggleMaximized(state: PanelState): Step<PanelResult> {
  return { state: settle(patch(state, { open: true, maximized: !state.maximized })), result: DONE };
}

/** The most a remembered height is: a sanity bound, not a limit of any window (the window clamps where the height is drawn). */
const MAX_REMEMBERED = 10_000;

export type ShowOptions = {
  /** Puts this tool on screen as well. A tool that is not visible is ignored: the panel opens on the tool it had. */
  readonly tool?: ToolId | undefined;
};

/** Opens the panel, on a tool when one is named (the chord, the toggle and the command that shows a tool). */
export function show(state: PanelState, options: ShowOptions = {}): Step<PanelResult> {
  const named = options.tool === undefined ? undefined : own(state.tools, options.tool);
  // Opening makes the tool on screen the user's: a tool that a plugin registers afterwards, and that sorts before it, must not take the panel from under them.
  const tool =
    named !== undefined && toolVisible(state, named)
      ? named.id
      : state.open
        ? state.tool
        : (state.tool ?? effectiveTool(state));
  const on = tool === null ? { tool, pair: state.pair } : onTool(state, tool);
  if (state.open && tool === state.tool && (named === undefined || on.pair === state.pair)) {
    return unchanged(state);
  }

  return {
    state: settle(patch(state, { open: true, ...(named === undefined ? { tool } : on) })),
    result: DONE,
  };
}

export function hide(state: PanelState): Step<PanelResult> {
  return state.open
    ? { state: settle(patch(state, { open: false, maximized: false })), result: DONE }
    : unchanged(state);
}

/** Sets the remembered height, `null` for the default. */
export function setHeight(state: PanelState, height: number | null): Step<PanelResult> {
  if (height !== null && !Number.isFinite(height)) {
    return refuse(state, 'invalid', 'A height is a number of pixels.');
  }

  const next =
    height === null ? null : Math.min(MAX_REMEMBERED, Math.max(MIN_HEIGHT, Math.round(height)));
  return next === state.height
    ? unchanged(state)
    : { state: patch(state, { height: next }), result: DONE };
}

/** What the splitter's release or key says: a size, or hide (a release below two thirds of the minimum). Hiding keeps the height the panel had (S101: one remembered size). */
export function resize(state: PanelState, change: Resize): Step<PanelResult> {
  return 'collapse' in change ? hide(state) : setHeight(state, change.size);
}

/**
 * The window changed height, or the panel was read in one: a remembered size that does not fit it is brought within the window's limits, and the size that fits is what is remembered. The mock
 * does the same, on load and on every resize (shell-core.js `panelClamp` of `layout.<window>.panel`, S103), so a window made smaller and larger again keeps the smaller panel. The default
 * (`null`) follows the window by itself and has nothing to fit. Nothing to do for a window that says nothing (`viewport` not a number, or no height).
 */
export function fitHeight(state: PanelState, viewport: number): Step<PanelResult> {
  if (state.height === null || !(viewport > 0)) {
    return unchanged(state);
  }

  const { min, max } = limitsOf(viewport);
  const fitted = Math.min(max, Math.max(min, state.height));
  return fitted === state.height
    ? unchanged(state)
    : { state: patch(state, { height: fitted }), result: DONE };
}

function withSidebar(state: PanelState, change: Partial<SidebarLayout>): Step<PanelResult> {
  const { width, collapsed, panes } = { ...state.sidebar, ...change };
  if (
    width === state.sidebar.width &&
    collapsed === state.sidebar.collapsed &&
    panes === state.sidebar.panes
  ) {
    return unchanged(state);
  }

  const next =
    width === null && !collapsed && panes === undefined
      ? DEFAULT_SIDEBAR
      : Object.freeze({ width, collapsed, ...(panes === undefined ? {} : { panes }) });
  return { state: patch(state, { sidebar: next }), result: DONE };
}

/**
 * What the sidebar's separator says on release or by a key: a width (the sidebar is expanded at it), or collapse (it keeps the width it had, for when it is expanded again). A width is kept at the minimum
 * at least and within the sanity bound; the window's own limit is the drawing's and `fitSidebar`'s.
 */
export function resizeSidebar(state: PanelState, change: Resize): Step<PanelResult> {
  if ('collapse' in change) {
    return withSidebar(state, { collapsed: true });
  }

  if (!Number.isFinite(change.size)) {
    return refuse(state, 'invalid', 'A width is a number of pixels.');
  }

  return withSidebar(state, {
    width: Math.min(MAX_REMEMBERED, Math.max(SIDEBAR_MIN, Math.round(change.size))),
    collapsed: false,
  });
}

/** Collapses an expanded sidebar, or expands a collapsed one at the width it had (the toggle, its chord and its command). */
export function toggleSidebar(state: PanelState): Step<PanelResult> {
  return withSidebar(state, { collapsed: !state.sidebar.collapsed });
}

/** The default width, expanded (a double click on the separator, Enter on it, the palette's reset). */
export function resetSidebar(state: PanelState): Step<PanelResult> {
  return withSidebar(state, { width: null, collapsed: false });
}

/** What a stack of panes says after a release, a key, a press or a reset: each pane's share and whether it is closed. One that is not sized and is closed or open as it starts is not kept, and the window keeps the ones that were changed last. */
export function setPanes(
  state: PanelState,
  owner: string,
  defaults: readonly SidebarPaneDefault[],
  next: Readonly<Record<string, SidebarPaneLayout>>,
): Step<PanelResult> {
  const kept = new Map(Object.entries(state.sidebar.panes ?? {}));
  let changed = false;
  for (const { id, collapsed } of defaults) {
    const pane = own(next, id);
    const key = paneKey(owner, id);
    const before = kept.get(key) ?? { collapsed: collapsed === true };
    if (
      pane === undefined ||
      (pane.weight === before.weight && pane.collapsed === before.collapsed)
    ) {
      continue;
    }

    changed = true;
    kept.delete(key);
    if (pane.weight !== undefined || pane.collapsed !== (collapsed === true)) {
      kept.set(
        key,
        Object.freeze({
          ...(pane.weight === undefined ? {} : { weight: pane.weight }),
          collapsed: pane.collapsed,
        }),
      );
    }
  }

  return changed
    ? withSidebar(state, {
        panes:
          kept.size === 0
            ? undefined
            : Object.freeze(Object.fromEntries([...kept].slice(-LIMITS.sidebarPanes))),
      })
    : unchanged(state);
}

/** The window changed width, or the sidebar was read in one: a remembered width that does not fit it is brought within its limits and kept so, as `fitHeight` does for the panel. */
export function fitSidebar(state: PanelState, viewport: number): Step<PanelResult> {
  const { width } = state.sidebar;
  if (width === null || !(viewport > 0)) {
    return unchanged(state);
  }

  const { min, max } = sidebarLimits(viewport);
  return withSidebar(state, { width: Math.min(max, Math.max(min, width)) });
}

/** Puts a tool on its tab as the one the user chose. It does not open the panel. */
export function activateTool(state: PanelState, id: ToolId): Step<PanelResult> {
  const tool = own(state.tools, id);
  if (tool === undefined || !toolVisible(state, tool)) {
    return refuse(state, 'missing', `There is no tool ${id}.`);
  }

  const on = onTool(state, id);
  if (state.tool === id && effectiveTool(state) === id && on.pair === state.pair) {
    return unchanged(state);
  }

  return { state: settle(patch(state, on)), result: DONE };
}

/** Chooses a session: its tool comes on screen and it is its tool's session. A session that is hidden, or not there, is refused. It does not open the panel. */
export function activateSession(state: PanelState, id: SessionId): Step<PanelResult> {
  const session = own(state.sessions, id);
  if (session === undefined || !sessionVisible(state, session)) {
    return refuse(state, 'missing', `There is no session ${id}.`);
  }

  const on = onTool(state, session.tool);
  if (
    state.tool === session.tool &&
    own(state.active, session.tool) === id &&
    on.pair === state.pair
  ) {
    return unchanged(state);
  }

  return {
    state: settle(
      patch(state, { ...on, active: Object.freeze({ ...state.active, [session.tool]: id }) }),
    ),
    result: DONE,
  };
}

/**
 * Shows a session: the panel opens, its tool comes on screen and the session is its tool's, in one change, with its body mounted. What a press of the command that opened a session does when that session is
 * already there (the mock's `openLogsFor`, shell-panel.js:2565: `setActive` then `Shell.panel.show('logs', { focus: false })`): it is shown as a session the user starts is (S116) and starts nothing.
 *
 * That `focus: false` is not "no keyboard for the session": in the mock it only says the panel's own stop does not take the keys, because the session asks for them itself, and gets them when its body is
 * drawn — `focusWanted` set on the open, the log table focused when the view renders (shell-panel.js:2590 with 1791). `openLogsFor` shows the tab without setting that request, so the mock leaves the keys
 * where they are on this path; the host asks, and the log view takes them (`ui-next/shell/panel/logs/LogStreams.ts` `open` → `askBodyFocus`), because a press that shows a log is a press that wants to read (S116a).
 * The model itself moves no focus, as it never does: it has none, the caller decides. A session that is hidden, or not there, is refused, as `activateSession` refuses it.
 */
export function revealSession(state: PanelState, id: SessionId): Step<PanelResult> {
  const session = own(state.sessions, id);
  if (session === undefined || !sessionVisible(state, session)) {
    return refuse(state, 'missing', `There is no session ${id}.`);
  }

  const on = onTool(state, session.tool);
  if (
    state.open &&
    state.tool === session.tool &&
    own(state.active, session.tool) === id &&
    on.pair === state.pair
  ) {
    return unchanged(state);
  }

  return {
    state: settle(
      patch(state, {
        open: true,
        ...on,
        active: Object.freeze({ ...state.active, [session.tool]: id }),
      }),
    ),
    result: DONE,
  };
}

/**
 * Moves a session to an index of its tool's strip, kept within the sessions of its connection, which stand together (`visibleSessions`). They take their own places in `order` in the new sequence, and every other session stays where it was.
 */
export function reorderSession(state: PanelState, id: SessionId, to: number): Step<PanelResult> {
  const session = own(state.sessions, id);
  if (session === undefined || !sessionVisible(state, session)) {
    return refuse(state, 'missing', `There is no session ${id}.`);
  }

  const all = visibleSessions(state, session.tool);
  const group = groupOf(session);
  const strip = all.filter((one) => groupOf(one) === group).map((one) => one.id);
  const first = all.findIndex((one) => groupOf(one) === group);
  const target = Math.min(Math.max(to - first, 0), strip.length - 1);
  if (target === strip.indexOf(id)) {
    return unchanged(state);
  }

  strip.splice(target, 0, ...strip.splice(strip.indexOf(id), 1));
  const places = new Set(strip);
  const order = state.order.map((one) => (places.has(one) ? (strip.shift() ?? one) : one));
  return { state: settle(patch(state, { order: Object.freeze(order) })), result: DONE };
}
