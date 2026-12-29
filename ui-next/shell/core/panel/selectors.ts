import { connectionGroup, NO_CONTEXT, sameContext } from '../tabs/context';
import { sameItems } from '../tabs/json';
import { sameSubject } from '../tabs/subject';
import type { TabContext } from '../tabs/types';
import { cutNames, cutPlaces, drawnText, SESSION_RULE, splitTitle, type Place } from '../title';
import { heardAs, sameWords } from './names';
import {
  effectiveSession,
  effectiveTool,
  isLive,
  own,
  sessionVisible,
  shownOf,
  visibleSessions,
  visibleTools,
  paneGroupOf,
} from './state';
import type {
  PaneLayout,
  PanelState,
  Selectors,
  Session,
  SessionId,
  SessionItem,
  Shown,
  Tool,
  ToolId,
  ToolItem,
} from './types';

// What the toggle, the tool strip, a session tab and a tool body each subscribe to. Every selector is a function of the snapshot. One that only reads a part of the state returns that
// part, which is the same object while it did not change (the state is updated by structural sharing); one that derives a list or an object keeps its last answer and hands it back while
// its content is the same. So a session changing state changes what reads that session and nothing that reads another (docs/ui-next/optimisations.md HLT-33: a tab-list update renders
// no mounted viewer; MNR-T16's rule for rows, applied to tabs).

type Derived = {
  readonly tools: PanelState['tools'];
  readonly live: PanelState['live'];
  readonly sessions: PanelState['sessions'];
  readonly order: PanelState['order'];
  readonly toolIds: readonly ToolId[];
  readonly toolItems: ReadonlyMap<ToolId, ToolItem>;
  readonly strips: ReadonlyMap<ToolId, readonly SessionId[]>;
};

/** The tabs of every strip as they read under one page: `here` is the connection it is read in (`connectionGroup`), none for a page of no connection and for a reader that knows no page. */
type Items = {
  readonly of: Derived;
  readonly here: string | undefined;
  readonly items: ReadonlyMap<SessionId, SessionItem>;
};

const toolItemOf = (tool: Tool): ToolItem =>
  Object.freeze({ id: tool.id, label: tool.label, icon: tool.icon });

const sameToolItem = (item: ToolItem, tool: Tool): boolean =>
  item.label === tool.label && item.icon === tool.icon;

/** What a tab draws of its session besides the title: the ordinal of a twin (` (2)`, or none) and where the session is, its connection and the scope its plugin gave it, which is empty unless the tab draws it. */
type Face = {
  readonly ordinal: string;
  readonly scope: string;
  readonly qualifier: string;
  /** The connection that the scope names, by its key. */ readonly connection?: Place['connection'];
};

/** The longest place and the longest title a tab draws whole: together they are the greatest width of a tab. */
const PLACE_MAX = 24;
export const TITLE_MAX = 16;
/** The longest part of a place of several, a connection and what stands beside it. */
const PART_MAX = 14;

const placeLimit = (count: number): number => (count === 1 ? PLACE_MAX : PART_MAX);

/** The most of the end of a title that a tab has room for beside a beginning, and how much of the beginning there is at least then. */
const END_MAX = 12;
const BEGINNING = 5;

/** What the layout surely draws of a title: its first letters and its end. */
function endsOf(title: string): string {
  const [head, end] = splitTitle(title, SESSION_RULE);
  return `${head.slice(0, BEGINNING)}\u0000${end}`;
}

type Cuts = {
  readonly short: ReadonlyMap<string, readonly string[]>;
  readonly place: ReadonlyMap<string, readonly string[]>;
};

const NO_CUTS: Cuts['short'] = new Map();

/**
 * How the long names and places of a strip are cut (`cutNames`), by `title + ordinal` and by place, so that two tabs that differ in either are drawn differently. A long title that is the only one, in a strip that says no place, is left to the
 * layout, which cuts it for the room there is: nothing in the strip can be taken for it.
 */
function cutsOf(titles: ReadonlyMap<SessionId, string>, faces: ReadonlyMap<SessionId, Face>): Cuts {
  const place = cutPlaces(
    Array.from(faces.values(), ({ scope, connection }) => ({ text: scope, connection })),
    placeLimit,
  );
  const names = new Map(
    Array.from(faces, ([id, { ordinal }]) => [
      `${titles.get(id) ?? ''}${ordinal}`,
      { title: titles.get(id) ?? '', ordinal },
    ]),
  );
  const cut = new Map(
    cutNames(new Map(Array.from(titles.values(), (title) => [title, title])), TITLE_MAX),
  );
  // The beginning and the end say more than the part that differs. A title that no other is like in both is left to the layout, which cuts it before its end.
  const like = new Map<string, number>();
  for (const title of new Set(titles.values())) {
    const ends = endsOf(title);
    like.set(ends, (like.get(ends) ?? 0) + 1);
  }

  for (const title of cut.keys()) {
    if (like.get(endsOf(title)) === 1 && splitTitle(title, SESSION_RULE)[1].length <= END_MAX) {
      cut.delete(title);
    }
  }

  if (
    cut.size === 0 ||
    (cut.size === 1 && Array.from(faces.values()).every((face) => face.scope === ''))
  ) {
    return { short: NO_CUTS, place };
  }

  const short = new Map<string, readonly string[]>();
  const drawn = new Set<string>();
  for (const [name, { title, ordinal }] of names) {
    const parts = cut.get(title);
    if (parts !== undefined) {
      short.set(name, [...parts.slice(0, -1), `${parts[parts.length - 1]}${ordinal}`]);
    }

    drawn.add(drawnText(short.get(name) ?? [name]));
  }

  // What is left of a title may end as another's ordinal does: the ordinals are then cut with their titles.
  return {
    short:
      drawn.size === names.size
        ? short
        : cutNames(new Map(Array.from(names.keys(), (name) => [name, name])), TITLE_MAX),
    place,
  };
}

/** The ordinal a twin is told apart by: the first of its title and scope has none, the second is (2). */
const ordinalOf = (number: number): string => (number === 1 ? '' : ` (${String(number)})`);

/** The name a tab has: its title, its ordinal and, when it draws one, its scope. The same words the tab draws, in the order it draws them. */
const nameOf = (title: string, ordinal: string, scope: string): string =>
  `${title}${ordinal}${scope === '' ? '' : ` · ${scope}`}`;

const placeOf = (session: Session): string | undefined =>
  connectionGroup(session.context ?? NO_CONTEXT);

/** What a person knows a connection by: the host's name for it, else what the plugin called it, else a word that says there is no name. Never its key. */
const calledOf = (context: TabContext | undefined, scope: string): string =>
  [context?.connection?.name, scope].find((name) => name !== undefined && name !== '') ??
  'Unnamed connection';

const groupOf = (session: Session): string =>
  `${session.title}\u0000${session.scope}\u0000${placeOf(session) ?? ''}`;

const add = (sets: Map<string, Set<string>>, key: string, value: string): void => {
  sets.set(key, (sets.get(key) ?? new Set<string>()).add(value));
};

/**
 * What the tabs of one tool draw of their sessions, from the sessions that are listed, oldest first (the mock's `labelParts`, shell-panel.js:207-221; SCT1, TI1), and the connection of the page on screen (`here`). Three rules, and a
 * name that is always its own:
 *
 *   - the CONNECTION is named wherever it could be mistaken: the page is in another or in none, or the listed sessions span two. The panel is the window's and the page is one tab's, so a shell that says nothing is read as the page's own. A
 *     session the host knows no connection of (a local shell) says none. The host's name for a connection tells it from every other (`TabContext`);
 *   - the plugin's SCOPE is drawn only to tell twins apart: on a session whose title is shared with another listed session that has another scope, and on that one too; under a connection that is named, only among its own;
 *   - the ORDINAL tells apart the sessions of one title, one scope and one connection: the first has none, the second is (2).
 *
 * A tab is HEARD as its name and, when its session is not steady, its state (`task, ended`: names.ts), and a person who cannot see the strip has nothing else to tell two tabs by; the name is also what the tab DRAWS
 * (`SessionItem.name` is its own). So no two tabs of a strip may be drawn alike or heard alike, runs of white space counting as one space (names.ts, `sameWords`): a number whose drawn name or whose sound is already
 * another tab's (a title that looks like `a (2)` beside two sessions of `a`, or like another session's name and state, an ended `task` beside a running `task, ended`) is skipped, the later session being the one that is
 * told another number. Grouped once, so a strip of n tabs costs n and not n squared.
 */
function facesOf(
  sessions: readonly Session[],
  here: string | undefined,
): ReadonlyMap<SessionId, Face> {
  const places = new Set<string>();
  // The scopes of each title in the whole strip, and in each connection.
  const scopes = new Map<string, Set<string>>();
  const sizeOfGroup = new Map<string, number>();
  for (const session of sessions) {
    const place = placeOf(session);
    add(scopes, session.title, session.scope);
    if (place !== undefined) {
      places.add(place);
      add(scopes, `${session.title}\u0000${place}`, session.scope);
    }

    sizeOfGroup.set(groupOf(session), (sizeOfGroup.get(groupOf(session)) ?? 0) + 1);
  }

  const faces = new Map<SessionId, Face>();
  const placeInGroup = new Map<string, number>();
  const takenDrawn = new Set<string>();
  const takenHeard = new Set<string>();
  for (const session of sessions) {
    const group = groupOf(session);
    const at = placeInGroup.get(group) ?? 0;
    placeInGroup.set(group, at + 1);
    const place = placeOf(session);
    const connection =
      place !== undefined && (place !== here || places.size > 1)
        ? calledOf(session.context, session.scope)
        : '';
    const twins =
      scopes.get(connection === '' ? session.title : `${session.title}\u0000${place ?? ''}`)
        ?.size ?? 0;
    const qualifier = twins > 1 && session.scope !== connection ? session.scope : '';
    const scope =
      connection === '' || qualifier === ''
        ? connection + qualifier
        : `${connection} · ${qualifier}`;
    let number = (sizeOfGroup.get(group) ?? 1) > 1 && at > 0 ? at + 1 : 1;
    const drawnWith = (n: number): string => nameOf(session.title, ordinalOf(n), scope);
    const free = (n: number): boolean =>
      !takenDrawn.has(sameWords(drawnWith(n))) &&
      !takenHeard.has(sameWords(heardAs(drawnWith(n), session.state)));
    while (!free(number)) {
      number += 1;
    }

    takenDrawn.add(sameWords(drawnWith(number)));
    takenHeard.add(sameWords(heardAs(drawnWith(number), session.state)));
    const id = session.context?.connection?.id;
    faces.set(session.id, {
      ordinal: ordinalOf(number),
      scope,
      qualifier,
      ...(id === undefined || connection === '' ? {} : { connection: { id, names: [connection] } }),
    });
  }

  return faces;
}

function itemOf(session: Session, face: Face, cuts: Cuts): SessionItem {
  const [head, end] = splitTitle(session.title, SESSION_RULE);
  const short = cuts.short.get(session.title + face.ordinal);
  const cut = cuts.place.get(face.scope);
  return Object.freeze({
    id: session.id,
    tool: session.tool,
    title: session.title,
    head,
    tail: end + face.ordinal,
    ...(short === undefined ? {} : { short }),
    scope: face.scope,
    qualifier: face.qualifier,
    name: nameOf(session.title, face.ordinal, face.scope),
    state: session.state,
    since: session.since,
    context: session.context ?? NO_CONTEXT,
    ...(cut === undefined ? {} : { cut }),
    ...(session.subject === undefined ? {} : { subject: session.subject }),
  });
}

const EMPTY: readonly SessionId[] = Object.freeze([]);

const SOLE_PANE = 'p1';

/**
 * What a tool draws: the panes of its group whose sessions are visible, with their shares in proportion (the stored shares are not touched: a pane whose plugin returns has its own back), the active one
 * being the pane of the session the tool shows. A tool with no group, or with one visible pane left, draws one pane of the whole. A tool with no visible session draws nothing.
 */
function layoutOf(state: PanelState, tool: ToolId): PaneLayout | null {
  const shown = effectiveSession(state, tool);
  if (shown === null) {
    return null;
  }

  const group = paneGroupOf(state, tool);
  if (group !== undefined && own(state.panes, tool) === undefined) {
    return group;
  }

  const visible =
    group === undefined
      ? []
      : group.panes.flatMap((pane, index) =>
          visibleSessions(state, tool).some((one) => one.id === pane.session) ? [index] : [],
        );
  if (group !== undefined && visible.length >= 2) {
    const panes = visible.map((index) => group.panes[index]);
    const whole = visible.length === group.panes.length;
    const total = visible.reduce((sum, index) => sum + group.ratios[index], 0);
    return {
      axis: group.axis,
      panes,
      ratios: whole ? group.ratios : visible.map((index) => group.ratios[index] / total),
      active: panes.find((pane) => pane.session === shown)?.id ?? panes[0].id,
    };
  }

  return {
    axis: 'row',
    panes: [
      { id: group?.panes.find((pane) => pane.session === shown)?.id ?? SOLE_PANE, session: shown },
    ],
    ratios: [1],
    active: group?.panes.find((pane) => pane.session === shown)?.id ?? SOLE_PANE,
  };
}

const sameLayout = (a: PaneLayout | null, b: PaneLayout | null): boolean =>
  a === b ||
  (a !== null &&
    b !== null &&
    a.axis === b.axis &&
    a.active === b.active &&
    a.panes.length === b.panes.length &&
    a.panes.every(
      (pane, index) => pane.id === b.panes[index].id && pane.session === b.panes[index].session,
    ) &&
    a.ratios.every((ratio, index) => ratio === b.ratios[index]));

/** Whether two items say the same: the old one is kept then, so the tab that shows it does not render. The tool is part of it: an id that is closed and opened again in another tool is another item. */
const sameItem = (a: SessionItem, b: SessionItem): boolean =>
  a.tool === b.tool &&
  a.title === b.title &&
  a.head === b.head &&
  a.tail === b.tail &&
  a.short?.join('\u0000') === b.short?.join('\u0000') &&
  a.scope === b.scope &&
  a.qualifier === b.qualifier &&
  a.cut?.join('\u0000') === b.cut?.join('\u0000') &&
  a.name === b.name &&
  a.state === b.state &&
  a.since === b.since &&
  sameSubject(a.subject, b.subject) &&
  sameContext(a.context, b.context);

/** The selectors of one store. Their caches belong to it: two stores share nothing. */
export function createSelectors(): Selectors {
  let derived: Derived | undefined;
  // One answer for the readers that know no page and one for the page on screen, so that neither takes the other's.
  const read: { away?: Items; here?: Items } = {};
  let mounted:
    | { readonly source: PanelState['mounted']; readonly list: readonly SessionId[] }
    | undefined;
  let shown: Shown | null = null;
  const layouts = new Map<ToolId, PaneLayout | null>();

  const derive = (state: PanelState): Derived => {
    if (
      derived?.tools === state.tools &&
      derived.live === state.live &&
      derived.sessions === state.sessions &&
      derived.order === state.order
    ) {
      return derived;
    }

    const tools = visibleTools(state);
    const toolItems = new Map<ToolId, ToolItem>();
    for (const tool of tools) {
      const before = derived?.toolItems.get(tool.id);
      toolItems.set(
        tool.id,
        before !== undefined && sameToolItem(before, tool) ? before : toolItemOf(tool),
      );
    }

    const strips = new Map<ToolId, readonly SessionId[]>();
    for (const tool of tools) {
      strips.set(
        tool.id,
        sameItems(
          derived?.strips.get(tool.id),
          Object.freeze(visibleSessions(state, tool.id).map((session) => session.id)),
        ),
      );
    }

    derived = {
      tools: state.tools,
      live: state.live,
      sessions: state.sessions,
      order: state.order,
      toolIds: sameItems(derived?.toolIds, Object.freeze(tools.map((tool) => tool.id))),
      toolItems,
      strips,
    };
    return derived;
  };

  const itemsUnder = (state: PanelState, page: TabContext | undefined): Items['items'] => {
    const of = derive(state);
    const here = page === undefined ? undefined : connectionGroup(page);
    const slot = here === undefined ? 'away' : 'here';
    const last = read[slot];
    if (last?.of === of && last.here === here) {
      return last.items;
    }

    const items = new Map<SessionId, SessionItem>();
    for (const tool of of.toolIds) {
      const sessions = visibleSessions(state, tool);
      const faces = facesOf(sessions, here);
      const cuts = cutsOf(new Map(sessions.map((session) => [session.id, session.title])), faces);
      for (const session of sessions) {
        const before = last?.items.get(session.id);
        const face = faces.get(session.id) ?? { ordinal: '', scope: '', qualifier: '' };
        const item = itemOf(session, face, cuts);
        items.set(session.id, before !== undefined && sameItem(before, item) ? before : item);
      }
    }

    read[slot] = { of, here, items };
    return items;
  };

  return {
    open: (state) => state.open,
    toolIds: (state) => derive(state).toolIds,
    toolItem: (state, id) => derive(state).toolItems.get(id),
    activeTool: effectiveTool,
    sessionIds: (state, tool) => derive(state).strips.get(tool) ?? EMPTY,
    sessionItem: (state, id, page) => itemsUnder(state, page).get(id),
    activeSession: effectiveSession,
    session: (state, id) => {
      const session = own(state.sessions, id);
      return session !== undefined && sessionVisible(state, session) ? session : undefined;
    },
    mounted: (state) => {
      if (mounted?.source === state.mounted) {
        return mounted.list;
      }

      const list = sameItems(mounted?.list, state.mounted);
      mounted = { source: state.mounted, list };
      return list;
    },
    shown: (state) => {
      const next = shownOf(state);
      if (next?.tool !== shown?.tool || next?.session !== shown?.session) {
        shown = next === null ? null : Object.freeze(next);
      }

      return shown;
    },
    paneLayout: (state, tool) => {
      const next = layoutOf(state, tool);
      const before = layouts.get(tool);
      if (before !== undefined && sameLayout(before, next)) {
        return before;
      }

      layouts.set(tool, next === null ? null : Object.freeze(next));
      return layouts.get(tool) ?? null;
    },
    isShown: (state, id) => {
      const shown = shownOf(state);
      if (shown === null) {
        return false;
      }

      if (shown.session === id) {
        return true;
      }

      // Every pane of the shown tool's group is on screen with it: one lookup in the group, not a layout built for each body.
      const session = own(state.sessions, id);
      return (
        session !== undefined &&
        paneGroupOf(state, shown.tool)?.panes.some((pane) => pane.session === id) === true &&
        sessionVisible(state, session)
      );
    },
    pluginOff: (state, id) => {
      const session = own(state.sessions, id);
      return session !== undefined && !isLive(state, session.plugin);
    },
  };
}
