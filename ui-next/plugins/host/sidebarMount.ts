import type { TabsItem } from '@omniviewdev/kit';
import { useCallback, useLayoutEffect, useMemo, useState, useSyncExternalStore } from 'react';
import type { Description, TabsStore } from '../../shell';
import type { ExtensionViewRoute, TabRoute } from '../../shell/core/tabs';
import type { ContributionV1, ShellTreeNode, SidebarNodeV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { ConnectionsState, ConnectionsStore } from './connections/store';
import { connectionOf, readsNoConnection } from './contributions';
import type { ExtensionAuthority, ExtensionBinding, ExtensionPlacement } from './extensionAuthority';
import { pluginOf } from './extensionDeclarations';
import { contributorSignature, ownMark } from './notices';
import type { PluginEntry } from './pluginStore';

type Ready = Extract<PluginEntry, { phase: 'ready' }>;
type Nodes = readonly SidebarNodeV1[] | null | undefined;
const EMPTY: readonly ExtensionBinding[] = Object.freeze([]);
/** What an owner has said of its point when it has said nothing: no fact, so no condition holds. */
const NO_FACTS = Object.freeze({});
type SidebarSnapshot = {
  readonly bindings: readonly ExtensionBinding[];
  readonly placement?: ExtensionPlacement | undefined;
  /** The owner's hook for the point's facts has not answered yet: whether an entry with a condition is available is not known, which is not the same as it not being so. */
  readonly pending: boolean;
};
const UNMOUNTED: SidebarSnapshot = { bindings: EMPTY, pending: false };
const idle = () => undefined;
const INACTIVE_SIDEBAR = { snapshot: () => UNMOUNTED, subscribe: () => idle, attach: idle, provide: idle, clear: idle };
export const VIEW_NODE_PREFIX = '~view/';

/** An all-plugin-scope workspace names no connection. A mixed owner's unscoped landing is a picker, not its ordinary tree. */
const unscoped = (owner: ContributionV1): boolean =>
  owner.landing === undefined && readsNoConnection(owner.pages[owner.home]) && Object.values(owner.pages).every(readsNoConnection);

/** `null` proves an unscoped workspace; `undefined` is no proof. A restored locator never acquires an implicit connection. */
export function sidebarScope(entry: Ready, route: TabRoute, known: ConnectionsState | undefined): string | null | undefined {
  if (route.plugin !== entry.id) {
    return undefined;
  }

  const key = connectionOf(route);
  if (unscoped(entry.contribution)) {
    return key === undefined ? null : undefined;
  }

  if (!known?.loaded || known.failed || (route.kind !== 'extension-view' && readsNoConnection(entry.contribution.pages[route.contribution]))) {
    return undefined;
  }

  if (key === undefined && route.kind === 'extension-view') {
    return undefined;
  }

  let verified: string | undefined;
  let found = false;
  for (const row of known.connections) {
    if (row.plugin !== entry.id || (key !== undefined && row.key !== key)) {
      continue;
    }

    if (found) {
      return undefined;
    }

    found = true;
    if (row.state === 'connected' && row.busy === undefined) {
      verified = row.key;
    }
  }

  return verified;
}

/**
 * How often each connection of a window stopped being one that a view is read in (`sidebarScope`): what a view that rested compares when it is seen, as the view of a tab behind another hears nothing meanwhile. It follows the store from the call on.
 */
export function countLosses(store: ConnectionsStore): (plugin: string, key: string) => number {
  const lost = new Map<string, number>();
  let verified = new Set<string>();
  const look = () => {
    const now = new Set(store.getSnapshot().connections.filter(row => row.state === 'connected' && row.busy === undefined).map(row => JSON.stringify([row.plugin, row.key])));
    for (const connection of verified) {
      if (!now.has(connection)) {
        lost.set(connection, (lost.get(connection) ?? 0) + 1);
      }
    }

    verified = now;
  };

  store.subscribe(look);
  look();
  return (plugin, key) => lost.get(JSON.stringify([plugin, key])) ?? 0;
}

/** Whether the window has yet to hear of the connection a view is in: its list is on its way, or the connection is being started or asked. */
export function connectionComing(route: ExtensionViewRoute, known: ConnectionsState | undefined): boolean {
  if (route.connection === undefined || known === undefined || known.failed) {
    return false;
  }

  const row = known.connections.find(c => c.plugin === route.plugin && c.key === route.connection);
  return row ? row.state === 'connecting' || (row.state === 'connected' && row.busy !== undefined) : !known.loaded;
}

export type SidebarLeaf = { readonly node: ShellTreeNode; readonly binding: ExtensionBinding };
export type SidebarGroup = {
  readonly node: ShellTreeNode;
  readonly leaves: readonly SidebarLeaf[];
  /** Whose the entries are that other plugins added, by the entry's node id: who, and the plugin's mark where it has one. */
  readonly theirs: ReadonlyMap<string, { readonly note: string; readonly mark?: TabsItem['mark'] }>;
};
export type SidebarMount = {
  /** The rows there are to open. */
  readonly group: SidebarGroup | undefined;
  /** The rows the sidebar lists: those, and in their places the rows of a plugin that is on its way. */
  readonly listed: SidebarGroup | undefined;
  readonly scope: string | null | undefined;
  readonly placement: ExtensionPlacement | undefined;
  /** The owner has a hook for the facts of its point that has not answered yet: an entry with a condition is neither listed nor refused until it does. */
  readonly pending: boolean;
  /** What the owner's `useOutletContext` told the mount. An object is the facts its conditions are tested against; `undefined` is not known yet and changes nothing, so nothing already known is lost. */
  readonly provide: (facts: unknown) => void;
  /** The hook failed (it threw, or suspended): there are no facts, and every condition fails. */
  readonly clear: () => void;
};

const pointOf = (entry: Ready): string | undefined => entry.contribution.sidebar.outlet === undefined ? undefined : `${entry.id}/${entry.contribution.sidebar.outlet}`;

function declared(authority: ExtensionAuthority, entry: Ready, point: string) {
  const info = authority.declaredPoint(point);
  return info?.declaration.placement === 'sidebar' && info.declaration.kind === 'view' && info.sourceGeneration === entry.generation ? info : undefined;
}

/**
 * The group of the rows given, in their order: for a placement, those `eligible` allows it (the limits of a contributor and of the surface are the authority's, and there is no second count here); without one, those the point declares. Discovery is metadata only.
 * Reserve IDs even in a collapsed group or in an owner skeleton supplanted by dynamic rows.
 */
export function sidebarGroup(authority: ExtensionAuthority | null, entry: Ready, dynamic: Nodes, bindings: readonly ExtensionBinding[]): SidebarGroup | undefined {
  const point = pointOf(entry);
  if (!authority || !point || !bindings.length) {
    return undefined;
  }

  const info = declared(authority, entry, point);
  if (!info) {
    return undefined;
  }

  const groupId = `${VIEW_NODE_PREFIX}${point}`;
  const reserved = new Set<string>();
  function reserve(nodes: readonly SidebarNodeV1[]): void {
    for (const node of nodes) {
      reserved.add(node.id);
      if (node.children) {
        reserve(node.children);
      }
    }
  }

  reserve(entry.contribution.sidebar.nodes);
  if (dynamic && dynamic !== entry.contribution.sidebar.nodes) {
    reserve(dynamic);
  }

  if (reserved.has(groupId)) {
    return undefined;
  }

  const rows = bindings.filter(row => !reserved.has(`${groupId}/${row.offer}`));
  if (!rows.length) {
    return undefined;
  }

  const labels = new Set<string>();
  const duplicates = new Set<string>();
  for (const { declaration: { label } } of rows) {
    if (labels.has(label)) {
      duplicates.add(label);
    }

    labels.add(label);
  }

  const leaves = rows.map((binding): SidebarLeaf => ({ binding, node: {
    id: `${groupId}/${binding.offer}`, icon: 'box',
    label: duplicates.has(binding.declaration.label) ? `${binding.declaration.label} (${binding.offer})` : binding.declaration.label,
  } }));
  const theirs = new Map<string, { note: string; mark?: TabsItem['mark'] }>();
  for (const { binding, node } of leaves) {
    const contributor = pluginOf(binding.offer);
    if (contributor !== entry.id) {
      // The inventory's name, as the contributor's tabs and cards say it: nothing of one plugin signs itself as another.
      theirs.set(node.id, { note: `From ${contributorSignature([], authority, contributor)}`, mark: ownMark(authority, contributor, node.icon) });
    }
  }

  return { leaves, theirs, node: { id: groupId, label: info.declaration.label, icon: 'layers', children: leaves.map(leaf => leaf.node) } };
}

/** The group as the sidebar lists it: the one there is, and in their places the rows of a plugin that is on its way (`staying`, their ids a line each), as they were listed. */
function standingGroup(group: SidebarGroup | undefined, drawn: SidebarGroup | undefined, staying: string): SidebarGroup | undefined {
  const ids = staying === '' ? [] : staying.split('\n');
  const kept = drawn?.leaves.flatMap((leaf, at) => (ids.includes(leaf.node.id) && !group?.leaves.some(one => one.node.id === leaf.node.id) ? [[leaf, at] as const] : [])) ?? [];
  if (!drawn || kept.length === 0) {
    return group;
  }

  const leaves = [...group?.leaves ?? []];
  const theirs = new Map(group?.theirs);
  for (const [leaf, at] of kept) {
    leaves.splice(at, 0, leaf);
    const of = drawn.theirs.get(leaf.node.id);
    if (of) {
      theirs.set(leaf.node.id, of);
    }
  }

  return { leaves, theirs, node: { ...(group ?? drawn).node, children: leaves.map(leaf => leaf.node) } };
}

const rowsOf = (group: SidebarGroup | undefined) => group?.leaves.map(leaf => `${leaf.node.id}\t${leaf.node.label}`).join('\n') ?? '';

export function leafRoute(entry: Ready, leaf: SidebarLeaf, scope: string | null): ExtensionViewRoute {
  return { kind: 'extension-view', plugin: entry.id, point: entry.contribution.sidebar.outlet!, offer: leaf.binding.offer,
    ...(scope === null ? {} : { connection: scope }) };
}

export function viewLeaf(authority: ExtensionAuthority | null, entry: PluginEntry | undefined, route: ExtensionViewRoute, dynamic: Nodes, bindings?: readonly ExtensionBinding[]): SidebarLeaf | undefined {
  if (entry?.phase !== 'ready' || entry.id !== route.plugin || entry.contribution.sidebar.outlet !== route.point) {
    return undefined;
  }

  // Given the bindings eligible at a placement, the leaf is one of those the sidebar draws. Without them (a tab's face, a switch of connection) there is no placement to test a condition with: the leaf is any the point declares, so an entry declared past the
  // limits is not called unavailable in its own tab while it is listed.
  const point = pointOf(entry);
  const group = sidebarGroup(authority, entry, dynamic, bindings ?? (authority && point ? authority.point(point) : EMPTY));
  return group?.leaves.find(leaf => leaf.binding.offer === route.offer);
}

export function viewFace(authority: ExtensionAuthority | null, entry: PluginEntry | undefined, route: ExtensionViewRoute, known: ConnectionsState | undefined, dynamic: Nodes): Description {
  const ownerName = entry?.phase === 'ready' ? entry.contribution.plugin.name : entry?.name ?? route.plugin;
  // A view of a connection that the window lists, or has yet to hear of, is called by its entry's name: what keeps it from showing is said in its place.
  const listed = known?.connections.some(row => row.plugin === route.plugin && row.key === route.connection) === true;
  const leaf = entry?.phase === 'ready' && (listed || connectionComing(route, known) || sidebarScope(entry, route, known) !== undefined) ? viewLeaf(authority, entry, route, dynamic) : undefined;
  const connectionName = known?.connections.find(row => row.plugin === route.plugin && row.key === route.connection)?.name;
  const title = leaf?.node.label ?? 'View unavailable';
  // The tab of another plugin's view says whose it is and carries that plugin's mark, as its entry does.
  const contributor = leaf && pluginOf(route.offer);
  const theirs = authority && contributor !== undefined && contributor !== route.plugin ? authority : undefined;
  const mark = theirs?.sourceMark(contributor!);
  return { title, icon: 'box', ...(mark === undefined ? {} : { mark: { image: mark.image, brand: mark.brand } }), ...(theirs === undefined ? {} : { note: `From ${contributorSignature([], theirs, contributor!)}` }),
    pluginName: ownerName, path: [ownerName, ...(connectionName ? [connectionName] : []), title],
    scope: route.connection === undefined ? undefined : { id: route.connection, label: connectionName ?? '' }, facets: connectionName ? [connectionName] : [] };
}

/**
 * Track the eligible bindings and the lease in the same snapshot, for one owner in one scope. The lease is released synchronously when its visit leaves layout; the bindings stay for the next visit, which gets a fresh lease before a press or Body
 * can use it, so a navigation does not draw the group away and back. A mount that is not attached lists nothing: a condition cannot be tested without the lease that holds the owner's facts.
 *
 * What the owner's hook has said is one of three things, and none is taken for another. An object is KNOWN: every condition is tested against it. `undefined`, or nothing yet, is NOT KNOWN YET: what was known stays (a transient `undefined` withdraws no view and
 * lists no entry again), no entry with a condition is listed before the first answer, and the mount is `pending` until it comes. A hook that failed (`clear`), and a sidebar with no hook, are NO FACTS: every condition fails and the entries with none are
 * listed all the same. Unknown is never true.
 */
function observeSidebar(authority: ExtensionAuthority | null, owner: Ready | undefined, scope: string | null | undefined) {
  const point = owner && pointOf(owner);
  if (!authority || !owner || !point || scope === undefined) {
    return INACTIVE_SIDEBAR;
  }

  const holder = {};
  let facts: unknown = NO_FACTS;
  // A sidebar with no hook has nothing to wait for.
  let answered = owner.contribution.sidebar.useOutletContext === undefined;
  let value: SidebarSnapshot = { bindings: EMPTY, pending: !answered };
  let listener: (() => void) | undefined;
  let again: (() => void) | undefined;
  return {
    snapshot: () => value,
    subscribe(notify: () => void) {
      listener = notify;
      return () => {
        listener = undefined;
      };
    },
    /** The owner's answer is read by the authority alone, one declared field at a time; it is never enumerated here, so an answer is told apart from the last one by identity. */
    provide(next: unknown) {
      if (next === undefined || (answered && Object.is(next, facts))) {
        return;
      }

      answered = true;
      facts = next;
      again?.();
    },
    clear() {
      if (answered && facts === NO_FACTS) {
        return;
      }

      answered = true;
      facts = NO_FACTS;
      again?.();
    },
    attach(visit: Record<string, unknown>) {
      let attached = true;
      let latest = 0;
      const refresh = () => {
        if (!attached) {
          return;
        }

        const turn = ++latest;
        const available = authority.point(point).length > 0 && declared(authority, owner, point) !== undefined;
        const placement = authority.setPlacement(holder, available ? {
          owner: owner.id, point, placement: 'sidebar' as const, visible: true, ready: true,
          subject: owner.id, ...(scope === null ? {} : { connection: scope }), context: facts, visit,
        } : undefined);
        const bindings = placement ? authority.eligible(placement) : EMPTY;
        const pending = !answered;
        // A descriptor trap in the owner's facts can reenter an observer: only the last turn publishes.
        if (attached && turn === latest && (placement !== value.placement || pending !== value.pending || bindings.length !== value.bindings.length || bindings.some((binding, i) => binding !== value.bindings[i]))) {
          value = { bindings, placement, pending };
          listener?.();
        }
      };

      again = refresh;
      const stop = authority.subscribePoint(point, refresh);
      refresh();
      return () => {
        attached = false;
        again = undefined;
        stop();
        authority.setPlacement(holder, undefined);
      };
    },
  };
}

/** Subscribe only to the displayed outlet's point. A new visit gets a fresh lease before a press or Body can use it; a new owner or scope, a new observation. */
export function useSidebarMount(authority: ExtensionAuthority | null, entry: PluginEntry | undefined, route: TabRoute | undefined, known: ConnectionsState | undefined, dynamic: Nodes, visit: Record<string, unknown>): SidebarMount {
  const owner = entry?.phase === 'ready' && entry.contribution.sidebar.outlet !== undefined ? entry : undefined;
  const scope = owner && route ? sidebarScope(owner, route, known) : undefined;
  const observation = useMemo(() => observeSidebar(authority, owner, scope), [authority, owner, scope]);
  useLayoutEffect(() => observation.attach(visit), [observation, visit]);
  const { bindings, placement, pending } = useSyncExternalStore(observation.subscribe, observation.snapshot);
  const eligible = useMemo(() => owner && bindings.length ? sidebarGroup(authority, owner, dynamic, bindings) : undefined, [authority, owner, bindings, dynamic]);
  // A plugin that is updated or started again keeps its rows where they were until its new build lists them: the list is not drawn without them and then with them.
  const [drawn, setDrawn] = useState<{ readonly of: unknown; readonly group: SidebarGroup | undefined }>();
  const before = drawn?.of === observation ? drawn.group : undefined;
  const subscribe = useCallback((notify: () => void) => authority?.subscribeCatalogue(notify) ?? (() => undefined), [authority]);
  const staying = useSyncExternalStore(subscribe, () => before?.leaves.filter(leaf => authority?.standing(pluginOf(leaf.binding.offer)) === 'starting').map(leaf => leaf.node.id).join('\n') ?? '');
  const group = standingGroup(eligible, before, staying);
  if (drawn?.of !== observation || rowsOf(group) !== rowsOf(before)) {
    setDrawn({ of: observation, group });
  }

  // Metadata may survive a visit change; dispatch still needs the lease for this exact visit.
  return { group: eligible, listed: group, scope, placement, pending, provide: observation.provide, clear: observation.clear };
}

/** The strip shows faces for background tabs, but subscribes only to the points it actually names. Never create a background placement. */
export function watchViewFaces(tabs: TabsStore, authority: ExtensionAuthority, sources: ReadonlyArray<{ subscribe(listener: () => void): () => void } | undefined>): () => void {
  const stops = new Map<string, () => void>();
  let previous = tabs.getSnapshot();
  function sync(): void {
    const state = tabs.getSnapshot();
    previous = state;
    const points = new Set<string>();
    for (const id of state.order) {
      const route = state.tabs[id]?.location.route;
      if (route?.kind !== 'extension-view') {
        continue;
      }

      const point = `${route.plugin}/${route.point}`;
      points.add(point);
      if (!stops.has(point)) {
        stops.set(point, authority.subscribePoint(point, () => {
          tabs.refresh(route.plugin);
        }));
      }
    }

    for (const [point, stop] of stops) {
      if (!points.has(point)) {
        stop(); stops.delete(point);
      }
    }
  }

  sync();
  const stop = tabs.subscribe(() => {
    const state = tabs.getSnapshot();
    if (previous.tabs !== state.tabs && (previous.order !== state.order || state.order.some(id => {
      const from = previous.tabs[id]?.location.route;
      const to = state.tabs[id]?.location.route;
      return from !== to && (from?.kind === 'extension-view' || to?.kind === 'extension-view');
    }))) {
      sync();
    } else {
      previous = state;
    }
  });
  const refresh = () => {
    if (!stops.size) {
      return;
    }

    const owners = new Set<string>();
    for (const key of stops.keys()) {
      owners.add(key.slice(0, key.indexOf('/')));
    }

    for (const owner of owners) {
      tabs.refresh(owner);
    }
  };

  const unsubscribe = sources.map(source => source?.subscribe(refresh));
  refresh();
  return () => {
    stop();
    for (const done of unsubscribe) {
      done?.();
    }

    for (const done of stops.values()) {
      done();
    }
  };
}
