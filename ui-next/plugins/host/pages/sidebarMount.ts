import type { TabsItem } from '@omniviewdev/kit';
import { useCallback, useLayoutEffect, useMemo, useState, useSyncExternalStore } from 'react';
import type { Description, TabsStore } from '../../../shell';
import type { ExtensionViewRoute, TabRoute, ViewWords } from '../../../shell/core/tabs';
import type {
  ContributionV1,
  ShellTreeNode,
  SidebarNodeV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { LIMITS } from '../../../shell/core/tabs/types';
import { line } from '../../../shell/core/notices/text';
import { isReading } from '../../../shell/connections/words';
import type { ConnectionsStore } from '../../../shell/connections/contracts';
import type { ConnectionsState } from '../../../shell/connections/types';
import { connectionOf, readsNoConnection } from '../context/contributions';
import type {
  ExtensionAuthority,
  ExtensionBinding,
  ExtensionPlacement,
} from '../extensions/extensionAuthority';
import { pluginOf } from '../extensions/extensionDeclarations';
import { contributorSignature, ownMark } from '../notices/notices';
import type { PluginEntry } from '../../loader/pluginStore';
import { labelIn } from '../../../shell/connections/labels';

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
const INACTIVE_SIDEBAR = {
  snapshot: () => UNMOUNTED,
  subscribe: () => idle,
  attach: idle,
  provide: idle,
  clear: idle,
};
export const VIEW_NODE_PREFIX = '~view/';

/** An all-plugin-scope workspace names no connection. A mixed owner's unscoped landing is a picker, not its ordinary tree. */
const unscoped = (owner: ContributionV1): boolean =>
  owner.landing === undefined &&
  readsNoConnection(owner.pages[owner.home]) &&
  Object.values(owner.pages).every(readsNoConnection);

/** `null` proves an unscoped workspace; `undefined` is no proof. A restored locator never acquires an implicit connection. */
export function sidebarScope(
  entry: Ready,
  route: TabRoute,
  known: ConnectionsState | undefined,
): string | null | undefined {
  if (route.plugin !== entry.id) {
    return undefined;
  }

  const key = connectionOf(route);
  if (unscoped(entry.contribution)) {
    return key === undefined ? null : undefined;
  }

  if (
    !known?.loaded ||
    known.failed ||
    (route.kind !== 'extension-view' &&
      readsNoConnection(entry.contribution.pages[route.contribution]))
  ) {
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
    const now = new Set(
      store
        .getSnapshot()
        .connections.filter((row) => row.state === 'connected' && row.busy === undefined)
        .map((row) => JSON.stringify([row.plugin, row.key])),
    );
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
export function connectionComing(
  route: ExtensionViewRoute,
  known: ConnectionsState | undefined,
): boolean {
  if (route.connection === undefined || known === undefined || known.failed) {
    return false;
  }

  const row = known.connections.find(
    (c) => c.plugin === route.plugin && c.key === route.connection,
  );
  return row
    ? row.state === 'connecting' || (row.state === 'connected' && row.busy !== undefined)
    : !known.loaded || isReading(known, route.plugin);
}

/** `alone`: its plugin's manifest declares this one page at the point. `by`: what its plugin is called and marked with, held with the row so that a plugin that is updated, which is away for a while, keeps both. */
export type SidebarLeaf = {
  readonly node: ShellTreeNode;
  readonly binding: ExtensionBinding;
  readonly alone: boolean;
  readonly by: { readonly name: string; readonly mark: NonNullable<TabsItem['mark']> };
};
export type SidebarGroup = {
  readonly node: ShellTreeNode;
  readonly leaves: readonly SidebarLeaf[];
};
/** The entries of one other plugin, which stand as a tree of its own under the sidebar's main one. */
export type PluginTree = {
  /** The pane's id: the window keeps the pane's size, its place and whether it is closed by it. */
  readonly id: string;
  readonly name: string;
  /** Its id, where another plugin goes by the same name. */
  readonly note?: string | undefined;
  readonly mark: NonNullable<TabsItem['mark']>;
  /** The plugin has declared one page here: it is one entry and no tree. */
  readonly single: boolean;
  readonly leaves: readonly SidebarLeaf[];
};
/** What the sidebar lists of its point: the owner's own entries, in a group under its own nodes, and a tree for each other plugin. `above` stand before the owner's other trees, by name; `below`, which came after the sidebar was first drawn, after them. */
export type SidebarTrees = {
  readonly own: SidebarGroup | undefined;
  readonly above: readonly PluginTree[];
  readonly below: readonly PluginTree[];
  /** Whether another plugin declares a page here: the sidebar is then a stack of trees from the start, so that none is drawn anew when a tree comes. */
  readonly stacked: boolean;
};

export const PLUGIN_TREE_PREFIX = '~plugin/';
export const isPluginTree = (pane: string) => pane.startsWith(PLUGIN_TREE_PREFIX);
export type SidebarMount = {
  /** The rows there are to open. */
  readonly group: SidebarGroup | undefined;
  /** The rows the sidebar lists: those, and in their places the rows of a plugin that is on its way. */
  readonly listed: SidebarGroup | undefined;
  /** `listed` as the sidebar draws it. */
  readonly trees: SidebarTrees;
  readonly scope: string | null | undefined;
  readonly placement: ExtensionPlacement | undefined;
  /** The owner has a hook for the facts of its point that has not answered yet: an entry with a condition is neither listed nor refused until it does. */
  readonly pending: boolean;
  /** What the owner's `useOutletContext` told the mount. An object is the facts its conditions are tested against; `undefined` is not known yet and changes nothing, so nothing already known is lost. */
  readonly provide: (facts: unknown) => void;
  /** The hook failed (it threw, or suspended): there are no facts, and every condition fails. */
  readonly clear: () => void;
};

const pointOf = (entry: Ready): string | undefined =>
  entry.contribution.sidebar.outlet === undefined
    ? undefined
    : `${entry.id}/${entry.contribution.sidebar.outlet}`;

function declared(authority: ExtensionAuthority, entry: Ready, point: string) {
  const info = authority.declaredPoint(point);
  return info?.declaration.placement === 'sidebar' &&
    info.declaration.kind === 'view' &&
    info.sourceGeneration === entry.generation
    ? info
    : undefined;
}

/**
 * The group of the rows given, in their order: for a placement, those `eligible` allows it (the limits of a contributor and of the surface are the authority's, and there is no second count here); without one, those the point declares. Discovery is metadata only.
 * Reserve IDs even in a collapsed group or in an owner skeleton supplanted by dynamic rows.
 */
export function sidebarGroup(
  authority: ExtensionAuthority | null,
  entry: Ready,
  dynamic: Nodes,
  bindings: readonly ExtensionBinding[],
): SidebarGroup | undefined {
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

  const rows = bindings.filter((row) => !reserved.has(`${groupId}/${row.offer}`));
  if (!rows.length) {
    return undefined;
  }

  // Two entries of one plugin with one label are told apart: each plugin's entries stand in a tree of their own.
  const labelled = (binding: ExtensionBinding) =>
    `${pluginOf(binding.offer)}\n${binding.declaration.label}`;
  const labels = new Set<string>();
  const duplicates = new Set<string>();
  for (const binding of rows) {
    if (labels.has(labelled(binding))) {
      duplicates.add(labelled(binding));
    }

    labels.add(labelled(binding));
  }

  const leaves = rows.map((binding): SidebarLeaf => {
    const plugin = pluginOf(binding.offer);
    return {
      binding,
      alone: authority.declaredAt(point, plugin) === 1,
      by: {
        name: contributorSignature([], authority, plugin),
        mark: ownMark(authority, plugin, 'box') ?? { icon: 'box' },
      },
      node: {
        id: `${groupId}/${binding.offer}`,
        icon: 'box',
        label: duplicates.has(labelled(binding))
          ? `${binding.declaration.label} (${binding.offer})`
          : binding.declaration.label,
      },
    };
  });
  return {
    leaves,
    node: {
      id: groupId,
      label: info.declaration.label,
      icon: 'layers',
      children: leaves.map((leaf) => leaf.node),
    },
  };
}

const NO_TREES: readonly PluginTree[] = [];

/** Whether a plugin that has entries at the owner's sidebar point is called what the owner or another of them is called, so that its ID has to tell them apart. `held`: rows that are drawn while their plugin is away. */
function isAlike(
  authority: ExtensionAuthority,
  entry: Ready,
  plugin: string,
  held: readonly SidebarLeaf[] = [],
): boolean {
  const point = pointOf(entry);
  const names = new Map(
    held.map((leaf) => [pluginOf(leaf.binding.offer), leaf.by.name.toLowerCase()]),
  );
  for (const { offer } of point === undefined ? [] : authority.point(point)) {
    const other = pluginOf(offer);
    if (!names.has(other)) {
      names.set(other, contributorSignature([], authority, other).toLowerCase());
    }
  }

  const name = names.get(plugin) ?? contributorSignature([], authority, plugin).toLowerCase();
  return (
    name === entry.contribution.plugin.name.toLowerCase() ||
    [...names].some(([other, its]) => other !== plugin && other !== entry.id && its === name)
  );
}

/** What `group` lists, parted by whose it is. `late` says which plugins came after the sidebar was drawn. */
export function sidebarTrees(
  authority: ExtensionAuthority | null,
  entry: Ready | undefined,
  group: SidebarGroup | undefined,
  late: ReadonlySet<string>,
): SidebarTrees {
  const point = entry && pointOf(entry);
  // A held entry counts: a plugin that is updated is away from the point while its rows stand.
  const another = ({ offer }: { readonly offer: string }) => pluginOf(offer) !== entry?.id;
  const stacked =
    (authority && point ? authority.point(point).some(another) : false) ||
    (group?.leaves.some((leaf) => another(leaf.binding)) ?? false);
  if (!authority || !entry || !group) {
    return { own: undefined, above: NO_TREES, below: NO_TREES, stacked };
  }

  const own = group.leaves.filter((leaf) => pluginOf(leaf.binding.offer) === entry.id);
  const others = new Map<string, SidebarLeaf[]>();
  for (const leaf of group.leaves) {
    const plugin = pluginOf(leaf.binding.offer);
    if (plugin !== entry.id) {
      const leaves = others.get(plugin) ?? [];
      others.set(plugin, leaves);
      leaves.push(leaf);
    }
  }

  // The inventory's name, as the contributor's tabs and cards say it: nothing of one plugin signs itself as another.
  const named = [...others]
    .map(([plugin, leaves]) => ({ plugin, leaves, name: leaves[0].by.name }))
    .sort((a, b) => a.name.localeCompare(b.name) || a.plugin.localeCompare(b.plugin));
  const trees = named.map(({ plugin, leaves, name }) => ({
    plugin,
    tree: {
      id: `${PLUGIN_TREE_PREFIX}${plugin}`,
      name,
      leaves,
      ...(isAlike(authority, entry, plugin, group.leaves) ? { note: plugin } : {}),
      mark: leaves[0].by.mark,
      single: leaves[0].alone,
    },
  }));
  return {
    own:
      own.length === 0
        ? undefined
        : { leaves: own, node: { ...group.node, children: own.map((leaf) => leaf.node) } },
    above: trees.filter(({ plugin }) => !late.has(plugin)).map(({ tree }) => tree),
    below: trees.filter(({ plugin }) => late.has(plugin)).map(({ tree }) => tree),
    stacked,
  };
}

/** The group as the sidebar lists it: the one there is, and in their places the rows of a plugin that is on its way (`staying`, their ids a line each), as they were listed. */
function standingGroup(
  group: SidebarGroup | undefined,
  drawn: SidebarGroup | undefined,
  staying: string,
): SidebarGroup | undefined {
  const ids = staying === '' ? [] : staying.split('\n');
  const kept =
    drawn?.leaves.flatMap((leaf, at) =>
      ids.includes(leaf.node.id) && !group?.leaves.some((one) => one.node.id === leaf.node.id)
        ? [[leaf, at] as const]
        : [],
    ) ?? [];
  if (!drawn || kept.length === 0) {
    return group;
  }

  const leaves = [...(group?.leaves ?? [])];
  for (const [leaf, at] of kept) {
    leaves.splice(at, 0, leaf);
  }

  return { leaves, node: { ...(group ?? drawn).node, children: leaves.map((leaf) => leaf.node) } };
}

const rowsOf = (group: SidebarGroup | undefined) =>
  group?.leaves
    .map(
      (leaf) =>
        `${leaf.node.id}\t${leaf.node.label}\t${String(leaf.alone)}\t${leaf.by.name}\t${leaf.by.mark.image ?? ''}\t${leaf.by.mark.brand ?? ''}`,
    )
    .join('\n') ?? '';

export function leafRoute(
  entry: Ready,
  leaf: SidebarLeaf,
  scope: string | null,
): ExtensionViewRoute {
  return {
    kind: 'extension-view',
    plugin: entry.id,
    point: entry.contribution.sidebar.outlet!,
    offer: leaf.binding.offer,
    ...(scope === null ? {} : { connection: scope }),
  };
}

export function viewLeaf(
  authority: ExtensionAuthority | null,
  entry: PluginEntry | undefined,
  route: ExtensionViewRoute,
  dynamic: Nodes,
  bindings?: readonly ExtensionBinding[],
): SidebarLeaf | undefined {
  if (
    entry?.phase !== 'ready' ||
    entry.id !== route.plugin ||
    entry.contribution.sidebar.outlet !== route.point
  ) {
    return undefined;
  }

  // Given the bindings eligible at a placement, the leaf is one of those the sidebar draws. Without them (a tab's face, a switch of connection) there is no placement to test a condition with: the leaf is any the point declares, so an entry declared past the
  // limits is not called unavailable in its own tab while it is listed.
  const point = pointOf(entry);
  const group = sidebarGroup(
    authority,
    entry,
    dynamic,
    bindings ?? (authority && point ? authority.point(point) : EMPTY),
  );
  return group?.leaves.find((leaf) => leaf.binding.offer === route.offer);
}

/** `said`: what the view said its tab shows (`useViewTitle`). An object stands with its kind; words of a place stand before whose view it is. */
export function viewFace(
  authority: ExtensionAuthority | null,
  entry: PluginEntry | undefined,
  route: ExtensionViewRoute,
  known: ConnectionsState | undefined,
  dynamic: Nodes,
  said?: ViewWords,
): Description {
  const ownerName =
    entry?.phase === 'ready' ? entry.contribution.plugin.name : (entry?.name ?? route.plugin);
  // A view of a connection that the window lists, or has yet to hear of, is called by its entry's name: what keeps it from showing is said in its place.
  const listed =
    known?.connections.some(
      (row) => row.plugin === route.plugin && row.key === route.connection,
    ) === true;
  const leaf =
    entry?.phase === 'ready' &&
    (listed || connectionComing(route, known) || sidebarScope(entry, route, known) !== undefined)
      ? viewLeaf(authority, entry, route, dynamic)
      : undefined;
  const connectionName =
    route.connection === undefined
      ? undefined
      : labelIn(known?.connections ?? [], route.plugin, route.connection);
  // The tab of another plugin's view says what it shows and whose it is, and carries that plugin's mark, as its tree does.
  const contributor = leaf && pluginOf(route.offer);
  const theirs =
    authority && contributor !== undefined && contributor !== route.plugin ? authority : undefined;
  const whose =
    theirs &&
    `${contributorSignature([], theirs, contributor!)}${isAlike(theirs, entry as Ready, contributor!) ? ` (${contributor!})` : ''}`;
  const label = leaf?.node.label ?? 'View unavailable';
  // The path says the place, whatever the view says of what it shows there.
  const place = whose === undefined || label === whose ? [label] : [whose, label];
  let title = place.length === 1 ? label : `${label} · ${whose}`;
  // Made one clean line here, where words said now and words read back from a saved session both become a title.
  const name = line(said?.name, LIMITS.viewTitle);
  if (leaf && name !== '') {
    const by = whose ?? ownerName;
    const kind = line(said?.kind, LIMITS.viewTitle);
    if (kind === '') {
      title = name === by ? by : `${name} · ${by}`;
    } else {
      // Nothing says that an object of this name is there: a name that reads as a sentence says whose view says it.
      title = /\s/.test(name) ? `${name} · ${kind} · ${by}` : `${name} · ${kind}`;
    }
  }

  const mark = theirs?.sourceMark(contributor!);
  // While the view's plugin or its owner is updated or started again there is no entry to say: what is said here is a stand-in, and a tab that has a face keeps it.
  const away =
    leaf === undefined &&
    (authority?.standing(pluginOf(route.offer)) === 'starting' ||
      authority?.standing(route.plugin) === 'starting');
  return {
    title,
    icon: 'box',
    ...(away ? { provisional: true } : {}),
    ...(mark === undefined ? {} : { mark: { image: mark.image, brand: mark.brand } }),
    ...(theirs === undefined
      ? {}
      : { note: `From ${contributorSignature([], theirs, contributor!)}` }),
    pluginName: ownerName,
    path: [ownerName, ...(connectionName ? [connectionName] : []), ...place],
    scope:
      route.connection === undefined
        ? undefined
        : { id: route.connection, label: connectionName ?? '' },
    facets: connectionName ? [connectionName] : [],
  };
}

/**
 * Track the eligible bindings and the lease in the same snapshot, for one owner in one scope. The lease is released synchronously when its visit leaves layout; the bindings stay for the next visit, which gets a fresh lease before a press or Body
 * can use it, so a navigation does not draw the group away and back. A mount that is not attached lists nothing: a condition cannot be tested without the lease that holds the owner's facts.
 *
 * What the owner's hook has said is one of three things, and none is taken for another. An object is KNOWN: every condition is tested against it. `undefined`, or nothing yet, is NOT KNOWN YET: what was known stays (a transient `undefined` withdraws no view and
 * lists no entry again), no entry with a condition is listed before the first answer, and the mount is `pending` until it comes. A hook that failed (`clear`), and a sidebar with no hook, are NO FACTS: every condition fails and the entries with none are
 * listed all the same. Unknown is never true.
 */
function observeSidebar(
  authority: ExtensionAuthority | null,
  owner: Ready | undefined,
  scope: string | null | undefined,
) {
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
        const available =
          authority.point(point).length > 0 && declared(authority, owner, point) !== undefined;
        const placement = authority.setPlacement(
          holder,
          available
            ? {
                owner: owner.id,
                point,
                placement: 'sidebar' as const,
                visible: true,
                ready: true,
                subject: owner.id,
                ...(scope === null ? {} : { connection: scope }),
                context: facts,
                visit,
              }
            : undefined,
        );
        const bindings = placement ? authority.eligible(placement) : EMPTY;
        const pending = !answered;
        // A descriptor trap in the owner's facts can reenter an observer: only the last turn publishes.
        if (
          attached &&
          turn === latest &&
          (placement !== value.placement ||
            pending !== value.pending ||
            bindings.length !== value.bindings.length ||
            bindings.some((binding, i) => binding !== value.bindings[i]))
        ) {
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
export function useSidebarMount(
  authority: ExtensionAuthority | null,
  entry: PluginEntry | undefined,
  route: TabRoute | undefined,
  known: ConnectionsState | undefined,
  dynamic: Nodes,
  visit: Record<string, unknown>,
): SidebarMount {
  const owner =
    entry?.phase === 'ready' && entry.contribution.sidebar.outlet !== undefined ? entry : undefined;
  const scope = owner && route ? sidebarScope(owner, route, known) : undefined;
  const observation = useMemo(
    () => observeSidebar(authority, owner, scope),
    [authority, owner, scope],
  );
  useLayoutEffect(() => observation.attach(visit), [observation, visit]);
  const { bindings, placement, pending } = useSyncExternalStore(
    observation.subscribe,
    observation.snapshot,
  );
  const eligible = useMemo(
    () =>
      owner && bindings.length ? sidebarGroup(authority, owner, dynamic, bindings) : undefined,
    [authority, owner, bindings, dynamic],
  );
  // A plugin that is updated or started again keeps its rows where they were until its new build lists them: the list is not drawn without them and then with them.
  const [drawn, setDrawn] = useState<{
    readonly of: unknown;
    readonly group: SidebarGroup | undefined;
  }>();
  const before = drawn?.of === observation ? drawn.group : undefined;
  const subscribe = useCallback(
    (notify: () => void) => authority?.subscribeCatalogue(notify) ?? (() => undefined),
    [authority],
  );
  const staying = useSyncExternalStore(
    subscribe,
    () =>
      before?.leaves
        .filter((leaf) => authority?.standing(pluginOf(leaf.binding.offer)) === 'starting')
        .map((leaf) => leaf.node.id)
        .join('\n') ?? '',
  );
  const group = standingGroup(eligible, before, staying);
  if (drawn?.of !== observation || rowsOf(group) !== rowsOf(before)) {
    setDrawn({ of: observation, group });
  }

  // The plugins that had entries when this sidebar was first answered stand in their places; one that comes later stands at the very end, so that nothing moves under the pointer. Drawn anew, it takes its place.
  const [first, setFirst] = useState<{
    readonly of: unknown;
    readonly plugins: ReadonlySet<string>;
  }>();
  const initial = first?.of === observation ? first.plugins : undefined;
  if (initial === undefined && placement !== undefined && !pending) {
    setFirst({
      of: observation,
      plugins: new Set(group?.leaves.map((leaf) => pluginOf(leaf.binding.offer))),
    });
  }

  const late = new Set(
    initial === undefined
      ? []
      : group?.leaves
          .map((leaf) => pluginOf(leaf.binding.offer))
          .filter((plugin) => !initial.has(plugin)),
  );
  const parted = sidebarTrees(authority, owner, group, late);
  // A stack stays a stack for as long as this sidebar is drawn: the main tree is never drawn anew because the last of others went.
  const [wasStacked, setWasStacked] = useState<unknown>();
  if (parted.stacked && wasStacked !== observation && observation !== INACTIVE_SIDEBAR) {
    setWasStacked(observation);
  }

  const trees =
    wasStacked === observation && !parted.stacked ? { ...parted, stacked: true } : parted;

  // Metadata may survive a visit change; dispatch still needs the lease for this exact visit.
  return {
    group: eligible,
    listed: group,
    trees,
    scope,
    placement,
    pending,
    provide: observation.provide,
    clear: observation.clear,
  };
}

/** The strip shows faces for background tabs, but subscribes only to the points it actually names. Never create a background placement. */
export function watchViewFaces(
  tabs: TabsStore,
  authority: ExtensionAuthority,
  sources: ReadonlyArray<{ subscribe(listener: () => void): () => void } | undefined>,
): () => void {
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
        stops.set(
          point,
          authority.subscribePoint(point, () => {
            tabs.refresh(route.plugin);
          }),
        );
      }
    }

    for (const [point, stop] of stops) {
      if (!points.has(point)) {
        stop();
        stops.delete(point);
      }
    }
  }

  sync();
  const stop = tabs.subscribe(() => {
    const state = tabs.getSnapshot();
    if (
      previous.tabs !== state.tabs &&
      (previous.order !== state.order ||
        state.order.some((id) => {
          const from = previous.tabs[id]?.location.route;
          const to = state.tabs[id]?.location.route;
          return from !== to && (from?.kind === 'extension-view' || to?.kind === 'extension-view');
        }))
    ) {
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

  // An update that ends with the plugin gone changes no point's rows: where the plugins stand is watched too, so that a face that was kept through it is said anew.
  const unsubscribe = [
    ...sources.map((source) => source?.subscribe(refresh)),
    authority.subscribeCatalogue(refresh),
  ];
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
