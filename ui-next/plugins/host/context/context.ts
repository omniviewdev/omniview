import {
  createContext,
  useCallback,
  useContext,
  useMemo,
  useRef,
  useSyncExternalStore,
} from 'react';
import type { PageV1, ScopeSelectionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import {
  addressKey,
  addressOfKey,
} from '../../../../packages/omniviewdev-runtime/src/resource/v2/addressKey';
import type { SubjectV1 } from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { GRAPH_PAGE, requestOf, type GraphRequest } from '../../../graph/route';
import { useDrawnPage, type Location, type TabId, type TabsStore } from '../../../shell';
import {
  activePageIn,
  derivePageContext,
  type ActivePage,
  type PageContextV1,
  type PageInput,
  type PageInstance,
  type PageKindV1,
  type PanelToolV1,
  type SelectionV1,
  type TabContextStore,
  type TabParts,
} from '../../../shell/core/context';
import type { PanelState, PanelStore } from '../../../shell/core/panel';
import type { TabContext, TabRoute, TabsState } from '../../../shell/core/tabs';
import type { ActionEvidence, ActionHost } from '../actions/host';
import type { ConnectionsStore } from '../../../shell/connections/contracts';
import type { ConnectionsState } from '../../../shell/connections/types';
import { pageConnection, samePageConnection, type PageConnection } from './connection';
import { pageOf, readsNoConnection } from './contributions';
import { type PluginSource } from '../../loader/pluginSource';
import { hostPageOf } from '../../../shell/hostPages';
import { isSchemaPage, SCHEMA_OBJECT_PAGE } from '../schemaPages/routes';
import type { PluginEntry } from '../../loader/pluginStore';
import type { ScopeSelectionStore } from '../scopes';

// The window's page context: what the person is looking at, worked out once for the window. Two values stand on the pure parts (`shell/core/context`, README.md there):
//
//  - `PageFacts`: the page on screen as the host's own readers want it (its tab, route, plugin, kind, connection facts and chosen scope), unbounded and never sent anywhere. The same object until one of its members changes, so a reader that holds it is told
//    nothing by a scroll, a sort, typing in a filter or a change of another tab.
//  - `PageContextV1`: the bounded record, derived from the facts, the action host's evidence for the page, the page's own focus and selection (the per-tab store) and the bottom panel. The same object until a member changes.
//
// Both are pulled: they compute on read from the snapshots of their inputs and keep the last answer while those are the same objects. The window listens to its input stores only while something listens to the record, and a change of an input
// never schedules work: no timer, no poll. The record is a hint (the plugin's pages share the window's JavaScript realm and one of its members is written by a page); nothing here is a target.

export type PageFacts = {
  /** The tab on screen as it was when the facts last changed: `tabId`, `visit` and `location` are live, and `tab` is the tab then (a change of the tab's own page state does not make new facts). */
  readonly active: ActivePage;
  readonly route: TabRoute;
  /** The plugin the route names, as the window holds it; `undefined` for a page the host has registered (`hostPageOf`) and for a plugin the window does not hold. */
  readonly entry: PluginEntry | undefined;
  /** The page of the plugin's contribution the route names, when the plugin is ready. */
  readonly page: PageV1 | undefined;
  readonly kind: PageKindV1;
  readonly connection: PageConnection;
  /** The scope the page is read in: every dimension a detail page's identity names, else (a page whose identity names none) the window's choice for the page's connection. */
  readonly scope: readonly ScopeSelectionV1[] | undefined;
};

export type PageContextSource = {
  /** The page on screen, the same object until an input changes. `undefined` while no tab is on screen. */
  readonly facts: () => PageFacts | undefined;
  /** The record of the page on screen, the same object until a member changes. */
  readonly get: () => PageContextV1 | undefined;
  /** Tells `listener` after the record changed, and after nothing else. The window listens to its input stores only while at least one listener is here. */
  readonly subscribe: (listener: () => void) => () => void;
  /**
   * The page instance of the place a page was drawn for: the page asks it with the `Location` object it was drawn for, never with the tab's current one. It answers only while the tab is at that very object. A tab that went to another page and came back,
   * or was closed and opened again, is at a place with the same `key` and `generation` and another object, and the page drawn for the first is not the page.
   */
  readonly instanceOf: (tab: TabId, location: Location) => PageInstance | undefined;
  /** Writes the focus of a page's own tab and keeps the selection it holds: a page the tab left writes nothing. */
  readonly setFocus: (page: PageInstance, focus: SubjectV1 | undefined) => void;
  /** Writes what is selected in a page's own tab and keeps the focus it holds: a page the tab left writes nothing. `scope` is what the selection was read in (`readInOf`): the record names the selection only while the page is read in that. */
  readonly setSelection: (
    page: PageInstance,
    selection: SelectionV1 | undefined,
    scope: string | undefined,
  ) => void;
};

/**
 * What a page is read in, as one text (`TabParts.selectionScope`): the connection and the scope choice of the window for it. A list writes it beside its selection, and the record names the selection only while the page on screen is read in the same: a change of the connection or the
 * choice of scope retires what was selected before the list has been drawn again to say so, and a list of a tab that is not shown, which is not drawn, cannot hold it over.
 */
export function readInOf(
  readIn: string | undefined,
  scope: readonly ScopeSelectionV1[] | undefined,
): string {
  return JSON.stringify([
    readIn ?? null,
    scope === undefined
      ? null
      : scope.map((entry) =>
          entry.match === 'any'
            ? [entry.dimension, 'any']
            : [entry.dimension, 'oneOf', ...entry.values],
        ),
  ]);
}

export type PageContextDeps = {
  readonly tabs: Pick<TabsStore, 'getSnapshot' | 'subscribe'>;
  readonly plugins: PluginSource;
  readonly connections: Pick<ConnectionsStore, 'getSnapshot' | 'subscribe'> | undefined;
  readonly scopes: Pick<ScopeSelectionStore, 'get' | 'subscribe'> | undefined;
  readonly parts: TabContextStore;
  readonly panel: Pick<PanelStore, 'getSnapshot' | 'subscribe' | 'selectors'>;
  /** The window's action host, which is made after this and read through a getter. Only its evidence and its change counter are read. */
  readonly actions: () => Pick<ActionHost, 'evidence' | 'snapshot' | 'subscribe'> | undefined;
};

/** A page of the host is a page the host has registered, as the window draws it (`HostPage`): a route of a plugin whose id is the host's, at a page the host has not registered, is that plugin's. */
function kindOf(route: TabRoute, page: PageV1 | undefined): PageKindV1 {
  if (route.kind === 'extension-view') {
    return 'extension-view';
  }

  if (hostPageOf(route) !== undefined) {
    return route.contribution === GRAPH_PAGE ? 'graph' : 'host';
  }

  if (isSchemaPage(route.contribution)) {
    return route.contribution === SCHEMA_OBJECT_PAGE ? 'detail' : 'list';
  }

  return page?.kind ?? 'host';
}

/**
 * The scope a page is read in. A detail page's identity may name dimensions of the object (`identity.facets`, with a value in the route): those are the object's own scope, every one of them, and the window's choice is not the object's. The search's
 * ranking takes one dimension only, so it ranks a page whose identity names two by none (`rankingOf`). A page whose identity names none is read in the choice the person made for the page's connection. A page read in no connection, and a plugin with
 * no scope dimension, have none. An extension view is read in the connection its route names, and in none when it names none: it never takes the plugin's only connection.
 */
function scopeOf(
  entry: PluginEntry | undefined,
  route: TabRoute,
  page: PageV1 | undefined,
  connection: PageConnection,
  scopes: PageContextDeps['scopes'],
): readonly ScopeSelectionV1[] | undefined {
  const { readIn } = connection;
  if (entry?.phase !== 'ready' || readIn === undefined || readsNoConnection(page)) {
    return undefined;
  }

  const dimensions = entry.contribution.scopes;
  if (dimensions === undefined || dimensions.length === 0) {
    return undefined;
  }

  if (page?.kind === 'detail' && route.kind !== 'extension-view') {
    const named = dimensions.flatMap(({ dimension }) => {
      const value = route.params[dimension];
      return page.definition.identity.facets?.includes(dimension) === true &&
        typeof value === 'string' &&
        value.trim() !== ''
        ? [{ dimension, match: 'oneOf', values: [value] } as const]
        : [];
    });
    if (named.length > 0) {
      return named;
    }
  }

  return scopes?.get(entry.id, readIn, dimensions);
}

const sameScopes = (
  a: readonly ScopeSelectionV1[] | undefined,
  b: readonly ScopeSelectionV1[] | undefined,
): boolean =>
  a === b ||
  (a !== undefined &&
    b !== undefined &&
    a.length === b.length &&
    a.every((entry, at) => {
      const other = b[at];
      return (
        entry.dimension === other?.dimension &&
        entry.match === other.match &&
        (entry.match === 'any' ||
          (other.match === 'oneOf' &&
            entry.values.length === other.values.length &&
            entry.values.every((value, index) => value === other.values[index])))
      );
    }));

function gather(
  active: ActivePage,
  entries: readonly PluginEntry[],
  known: ConnectionsState | undefined,
  scopes: PageContextDeps['scopes'],
): PageFacts {
  const { route } = active.location;
  const entry =
    route.kind !== 'extension-view' && hostPageOf(route) !== undefined
      ? undefined
      : entries.find((one) => one.id === route.plugin);
  const page: PageV1 | undefined =
    entry?.phase === 'ready' && route.kind !== 'extension-view'
      ? entry.contribution.pages[pageOf(entry.contribution, route)]
      : undefined;
  const connection = pageConnection(entry, route, known);
  return {
    active,
    route,
    entry,
    page,
    kind: kindOf(route, page),
    connection,
    scope: scopeOf(entry, route, page, connection, scopes),
  };
}

/** Whether new facts say what the last said: the tab, its visit and place, the face and unsaved flag the record reads, and what was worked out of them. A change of the tab's page state alone is not one. */
const sameFacts = (a: PageFacts, b: PageFacts): boolean =>
  a.active.tabId === b.active.tabId &&
  a.active.visit === b.active.visit &&
  a.active.location === b.active.location &&
  a.active.tab.face === b.active.tab.face &&
  a.active.tab.flags.unsaved === b.active.tab.flags.unsaved &&
  a.entry === b.entry &&
  a.page === b.page &&
  a.kind === b.kind &&
  samePageConnection(a.connection, b.connection) &&
  sameScopes(a.scope, b.scope);

const labelled = (label: string | undefined): { readonly label?: string } =>
  label === undefined ? {} : { label };

/** Where the record says the page is: the plugin, the page, and the connection it is read in. A Graph page is its request's, and a page the host draws for a plugin that is not ready or a page of its own is read in none. */
type Place = {
  readonly plugin: string;
  readonly contribution: string;
  readonly connection: string | undefined;
  readonly request?: GraphRequest;
};

function placeOf({ route, entry, page, kind, connection }: PageFacts): Place {
  if (kind === 'graph' && route.kind !== 'extension-view') {
    const { request } = requestOf(route.params);
    return {
      plugin: request.plugin,
      contribution: GRAPH_PAGE,
      connection:
        request.plugin !== '' && request.connection !== '' ? request.connection : undefined,
      request,
    };
  }

  if (route.kind === 'extension-view') {
    // A mounted view is read in the connection its route names: `sidebarScope` forbids an implicit one, and the plugin's only connection is not the view's.
    return { plugin: route.plugin, contribution: route.point, connection: connection.readIn };
  }

  if (kind === 'host' || entry?.phase !== 'ready') {
    return { plugin: route.plugin, contribution: route.contribution, connection: undefined };
  }

  return {
    plugin: route.plugin,
    contribution: pageOf(entry.contribution, route),
    connection: readsNoConnection(page) ? undefined : connection.readIn,
  };
}

/**
 * What a detail page is about: the resource the action host's instance names when it is the one the page says (it carries the incarnation the page displays), else the one the page's key names. The key is in the tab's context.
 *
 * The action host has no instance for a moment on every new version of the object: the view ends the record it had before the page draws the next one. While it has none, the reference that this visit's page already named for the key stands.
 */
function detailSubject(
  facts: PageFacts,
  connection: string,
  evidence: ActionEvidence | undefined,
  before: PageContextV1 | undefined,
): SubjectV1 | undefined {
  const context = facts.active.tab.face.context;
  const key = context?.resourceKey;
  if (key === undefined || key === '') {
    return undefined;
  }

  const held = evidence?.instance;
  const named =
    before?.visit === facts.active.visit &&
    before.connection === connection &&
    before.subject?.kind === 'resource'
      ? before.subject
      : undefined;
  const said = held === undefined ? named : held.kind === 'resource' ? held : undefined;
  const reference =
    said?.route.connection === connection && addressKey(said.reference.address) === key
      ? said.reference
      : undefined;
  const found = reference === undefined ? addressOfKey(key) : undefined;
  const name = context?.resource?.name;
  const label = typeof name === 'string' && name !== '' ? name : undefined;
  if (reference !== undefined) {
    return { kind: 'resource', route: { connection }, reference, ...labelled(label) };
  }

  return found === undefined
    ? undefined
    : {
        kind: 'resource',
        route: { connection },
        reference: { address: found },
        ...labelled(label),
      };
}

function subjectOf(
  facts: PageFacts,
  place: Place,
  evidence: ActionEvidence | undefined,
  before: PageContextV1 | undefined,
): SubjectV1 | undefined {
  const { connection } = place;
  switch (facts.kind) {
    case 'list':
    case 'filter-list': {
      const target = evidence?.type;
      return target?.kind === 'type' && target.plugin === place.plugin ? target : undefined;
    }

    case 'detail':
      return connection === undefined
        ? undefined
        : detailSubject(facts, connection, evidence, before);
    case 'overview':
      return connection === undefined ? undefined : { kind: 'connection', route: { connection } };
    case 'graph': {
      const resource = place.request?.resource;
      return resource === undefined || connection === undefined
        ? undefined
        : { kind: 'resource', route: { connection }, reference: { address: resource } };
    }

    case 'extension-view':
      return typeof facts.connection.verified === 'string'
        ? { kind: 'connection', route: { connection: facts.connection.verified } }
        : undefined;
    case 'custom':
    case 'host':
      return undefined;
  }
}

/** The row the person focused or pressed in a list, as the action host saw it. */
function instanceFocus(evidence: ActionEvidence | undefined): SubjectV1 | undefined {
  return evidence?.instance;
}

/** The shown session of the bottom panel as the record says it: its tool, and its connection or resource from the context the host made for it. Never its title, which a program in a terminal can set. */
function panelOf(tool: string | undefined, context: TabContext | undefined): PageInput['panel'] {
  if (tool === undefined) {
    return undefined;
  }

  // A tool that is not one of `PanelToolV1` is refused by the deriver, with the whole member.
  const named = tool as PanelToolV1;
  const connection = context?.connection?.id;
  if (connection === undefined || connection === '') {
    return { tool: named };
  }

  const key = context?.resourceKey;
  const address = key === undefined || key === '' ? undefined : addressOfKey(key);
  const name = context?.resource?.name;
  const subject: SubjectV1 =
    address === undefined
      ? { kind: 'connection', route: { connection } }
      : {
          kind: 'resource',
          route: { connection },
          reference: { address },
          ...labelled(typeof name === 'string' && name !== '' ? name : undefined),
        };
  return { tool: named, subject };
}

function inputOf(
  facts: PageFacts,
  evidence: ActionEvidence | undefined,
  parts: TabParts | undefined,
  panel: PageInput['panel'],
  before: PageContextV1 | undefined,
): PageInput {
  const { active, kind } = facts;
  const { tab } = active;
  const live =
    evidence !== undefined && evidence.tabId === active.tabId && evidence.visit === active.visit
      ? evidence
      : undefined;
  const place = placeOf(facts);
  const subject = subjectOf(facts, place, live, before);
  const focus =
    parts?.focus ?? (kind === 'list' || kind === 'filter-list' ? instanceFocus(live) : undefined);
  const scope = facts.scope?.flatMap((entry) =>
    entry.match === 'oneOf' ? [{ dimension: entry.dimension, values: entry.values }] : [],
  );
  return {
    visit: active.visit,
    page: {
      plugin: place.plugin,
      contribution: place.contribution,
      kind,
      title: tab.face.title,
      crumbs: tab.face.path.map((crumb) => crumb.label),
    },
    ...(place.connection === undefined ? {} : { connection: place.connection }),
    ...(subject === undefined ? {} : { subject }),
    ...(focus === undefined ? {} : { focus }),
    ...(parts?.selection === undefined ||
    (parts.selectionScope !== undefined &&
      parts.selectionScope !== readInOf(facts.connection.readIn, facts.scope))
      ? {}
      : { selection: parts.selection }),
    ...(scope === undefined || scope.length === 0 ? {} : { scope }),
    ...(panel === undefined ? {} : { panel }),
    unsaved: tab.flags.unsaved,
  };
}

/** What the last record was made from: when none of these is a new object, the record is the same. */
type Made = {
  readonly facts: PageFacts;
  readonly parts: TabParts | undefined;
  readonly version: number | undefined;
  readonly tool: string | undefined;
  readonly context: TabContext | undefined;
  readonly evidence: ActionEvidence | undefined;
  panelState: PanelState;
  readonly record: PageContextV1 | undefined;
};

/** Makes the window's page context. No module state: each window makes its own, from its own stores. */
export function createPageContext({
  tabs,
  plugins,
  connections,
  scopes,
  parts,
  panel,
  actions,
}: PageContextDeps): PageContextSource {
  let seen:
    | {
        readonly state: TabsState;
        readonly entries: readonly PluginEntry[];
        readonly known: ConnectionsState | undefined;
        readonly facts: PageFacts | undefined;
      }
    | undefined;
  let made: Made | undefined;
  let announced: PageContextV1 | undefined;
  let stops: ReadonlyArray<() => void> | undefined;
  const listeners = new Set<() => void>();

  const facts = (): PageFacts | undefined => {
    const state = tabs.getSnapshot();
    const entries = plugins.getSnapshot();
    const known = connections?.getSnapshot();
    const before = seen?.facts;
    if (seen?.state === state && seen.entries === entries && seen.known === known) {
      // Only the person's choice of scope can have moved: it is a store of its own.
      if (
        before === undefined ||
        sameScopes(
          scopeOf(before.entry, before.route, before.page, before.connection, scopes),
          before.scope,
        )
      ) {
        return before;
      }
    }

    // The page on screen is the window's, worked out once for this state for every reader that asks the store (`activePageIn`).
    const active = activePageIn(tabs, state);
    const next = active === undefined ? undefined : gather(active, entries, known, scopes);
    const kept =
      next !== undefined && before !== undefined && sameFacts(before, next) ? before : next;
    seen = { state, entries, known, facts: kept };
    return kept;
  };

  const get = (): PageContextV1 | undefined => {
    const now = facts();
    if (now === undefined) {
      made = undefined;
      return undefined;
    }

    const held = parts.get(now.active.tabId);
    const panelState = panel.getSnapshot();
    const host = actions();
    const version = host?.snapshot();
    const before = made;
    if (
      before?.facts === now &&
      before.parts === held &&
      before.version === version &&
      before.panelState === panelState
    ) {
      return before.record;
    }

    const shown = panel.selectors.shown(panelState);
    const sessionId = shown?.session ?? undefined;
    const context =
      sessionId === undefined ? undefined : panel.selectors.session(panelState, sessionId)?.context;
    const tool = shown?.tool;
    const evidence = host?.evidence();
    if (
      before?.facts === now &&
      before.parts === held &&
      before.tool === tool &&
      before.context === context &&
      before.evidence === evidence
    ) {
      before.panelState = panelState;
      return before.record;
    }

    const record = derivePageContext(
      inputOf(now, evidence, held, panelOf(tool, context), before?.record),
      before?.record,
    );
    made = { facts: now, parts: held, version, tool, context, evidence, panelState, record };
    return record;
  };

  const react = (): void => {
    const next = get();
    if (next === announced) {
      return;
    }

    announced = next;
    for (const listener of [...listeners]) {
      if (listeners.has(listener)) {
        listener();
      }
    }
  };

  return {
    facts,
    get,
    subscribe: (listener) => {
      listeners.add(listener);
      if (stops === undefined) {
        announced = get();
        const inputs = [
          tabs.subscribe(react),
          plugins.subscribe(react),
          connections?.subscribe(react),
          scopes?.subscribe(react),
          parts.subscribe(react),
          panel.subscribe(react),
          actions()?.subscribe(react),
        ];
        stops = inputs.filter((stop): stop is () => void => stop !== undefined);
      }

      return () => {
        listeners.delete(listener);
        if (listeners.size === 0 && stops !== undefined) {
          for (const stop of stops) {
            stop();
          }

          stops = undefined;
        }
      };
    },
    instanceOf: (tab, location) =>
      Object.hasOwn(tabs.getSnapshot().tabs, tab) &&
      tabs.getSnapshot().tabs[tab]?.location === location
        ? parts.instance(tab, location)
        : undefined,
    setFocus: (page, focus) => {
      const kept = parts.get(page.tab);
      parts.set(page, {
        ...(focus === undefined ? {} : { focus }),
        ...(kept?.selection === undefined ? {} : { selection: kept.selection }),
        ...(kept?.selectionScope === undefined ? {} : { selectionScope: kept.selectionScope }),
      });
    },
    setSelection: (page, selection, scope) => {
      const kept = parts.get(page.tab)?.focus;
      parts.set(page, {
        ...(kept === undefined ? {} : { focus: kept }),
        ...(selection === undefined ? {} : { selection }),
        ...(selection === undefined || scope === undefined ? {} : { selectionScope: scope }),
      });
    },
  };
}

/** The window's page context, provided beside the action host's. Absent outside the plugin host. */
export const PageContextSourceContext = createContext<PageContextSource | undefined>(undefined);

const quiet = (): (() => void) => () => undefined;
const nothing = (): undefined => undefined;

/** What the hook gives. */
export type UsePageContext = {
  /** The record of the page on screen, which is a hint and never authority. */
  readonly context: PageContextV1 | undefined;
  /** Sets what the page that calls it says it is focused on, for its own tab (never the tab on screen): a page of a background tab writes that tab's entry, and a page the tab has left writes nothing. */
  readonly setFocus: (focus: SubjectV1 | undefined) => void;
};

/**
 * The record of the page on screen, and the way for a page to say what it is focused on. The page's instance is the one of the `Location` it was drawn for (`DrawnPage`), asked for the first time the page writes and held for as long as the page is drawn for that
 * place: a page that the tab has left (the page host keeps it on screen while the next loads) is told no instance, and its late write is refused, while the page the tab moved to writes.
 */
export function usePageContext(): UsePageContext {
  const source = useContext(PageContextSourceContext);
  const context = useSyncExternalStore(source?.subscribe ?? quiet, source?.get ?? nothing);
  const write = usePageWriter();
  const setFocus = useCallback(
    (focus: SubjectV1 | undefined) => {
      write?.((page) => source?.setFocus(page, focus));
    },
    [source, write],
  );
  return useMemo(() => ({ context, setFocus }), [context, setFocus]);
}

/**
 * Says what is selected in the list this component is drawn in, for its own tab: the same page instance as the focus, never the tab on screen. It does not listen to the record, so a list that writes its selection is not drawn again by it. A list a tab has
 * left writes nothing, and `undefined` clears the selection.
 */
export function useSelectionWriter(): (
  selection: SelectionV1 | undefined,
  scope: string | undefined,
) => void {
  const source = useContext(PageContextSourceContext);
  const write = usePageWriter();
  return useCallback(
    (selection, scope) => {
      write?.((page) => source?.setSelection(page, selection, scope));
    },
    [source, write],
  );
}

/** Runs a write on the page instance of the `Location` this component was drawn for, asked the first time and held for as long as the page is drawn for that place. `undefined` outside a page host and a window with no page context. */
function usePageWriter(): ((write: (page: PageInstance) => void) => void) | undefined {
  const source = useContext(PageContextSourceContext);
  const drawn = useDrawnPage();
  const held = useRef<{ readonly location: Location; page: PageInstance | undefined } | undefined>(
    undefined,
  );
  return useMemo(
    () =>
      source === undefined || drawn === null
        ? undefined
        : (write) => {
            if (held.current?.location !== drawn.location) {
              held.current = { location: drawn.location, page: undefined };
            }

            held.current.page ??= source.instanceOf(drawn.id, drawn.location);
            if (held.current.page !== undefined) {
              write(held.current.page);
            }
          },
    [source, drawn],
  );
}
