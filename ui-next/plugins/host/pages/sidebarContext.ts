import { useMemo, useSyncExternalStore } from 'react';
import type {
  ConnectionsHostV1,
  ContributionV1,
  PanelHostV1,
  ScopeDimensionV1,
  SidebarContextV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import type { GraphHostV1 } from '@omniviewdev/runtime/ui/v2';
import type { Route } from '../../../shell';
import { textParamsOf } from '../context/contributions';
import type { Published } from '../context/published';
import { useScope } from '../scopes/scopeHooks';
import type { ScopeSelectionStore } from '../scopes';

// What the hooks of a plugin's sidebar are told, and what is said to the plugin's author of their answers.

const NO_PARAMS: Readonly<Record<string, string>> = Object.freeze({});

/** What the plugin's sidebar hooks are called with, and the one place they are called: `NodesSource` for the tree and `OutletContextSource` for the facts of its extension point. */
export type SidebarHookProps = {
  readonly plugin: string;
  readonly route: Route;
  /** The groups of each plugin's sidebar that are open on screen: the plugin's own are what its hook is told. */
  readonly open: Published<readonly string[]>;
  /** What the plugin asks of the bottom panel: `ctx.panel`. */
  readonly panelHost: PanelHostV1;
  /** What the plugin reads of the graph of its connections: `ctx.graph`. */
  readonly graph: GraphHostV1;
  /** What the plugin asks of the window about its connections: `context.connections`, as a custom page is given it (KL5). */
  readonly connections: ConnectionsHostV1;
  /** What the person chose in each connection, and the dimensions the plugin declared to narrow one by (SC1): the hook is told what was chosen in the connection of the route it is called for (`SidebarContextV1.scope`). Absent: the window keeps no choice. */
  readonly selection: ScopeSelectionStore | undefined;
  /** The connection the sidebar is read in (its route's), none for a page that is read in no connection. The hook is told it, and what is chosen is read for it. */
  readonly readIn: string | undefined;
  readonly dimensions: readonly ScopeDimensionV1[] | undefined;
  /** Which tree the hook is of, by the key its open groups and its answer are held under: a pane's `paneKey`. Absent: the main tree, held under the plugin. */
  readonly tree?: string | undefined;
};

/** The groups open on screen while the tree has told the host none, and before it has: no group is open, and the entries of no group are on screen. One list, so that nothing that reads it sees a change. */
const NONE_OPEN: readonly string[] = [];

/**
 * The context the plugin's sidebar hooks are told: the context every hook of the plugin gets and, as well, which groups of its tree are open on screen (the entries of a group that is closed are not on screen, and the hook has no reason to ask for what they count) and the plugin's connections (KL5).
 * Its route is the route of the page it is called for, with that route's own parameters as text (KL7: they were none, so a navigator could not tell which of the places of a page was on screen, nor carry what the page keeps in its route to the place an entry opens). The context is the same
 * object for as long as the plugin, the page, the connection, the parameters (by their text), the connections handle, the open groups and what is chosen in the connection (SC1) are the same, and the open groups are the same list until the set of them changes, so a hook may use either as a dependency.
 */
export function useSidebarContext(
  plugin: string,
  route: Route,
  open: Published<readonly string[]>,
  panelHost: PanelHostV1,
  graph: GraphHostV1,
  connections: ConnectionsHostV1,
  selection: ScopeSelectionStore | undefined,
  dimensions: readonly ScopeDimensionV1[] | undefined,
  readIn: string | undefined,
  tree = plugin,
): SidebarContextV1 {
  const page = route.contribution;
  // The route a hook is called for is the tab's, or, beside an extension view, a first page made anew on every render: the parameters are the same object while their text is, so none of them runs the hook again.
  const paramsText = JSON.stringify(textParamsOf(route));
  const params = useMemo(
    () =>
      paramsText === '{}'
        ? NO_PARAMS
        : (JSON.parse(paramsText) as Readonly<Record<string, string>>),
    [paramsText],
  );
  const expanded = useSyncExternalStore(open.subscribe, () => open.get(tree) ?? NONE_OPEN);
  const chosen = useScope(selection, plugin, readIn, dimensions);
  return useMemo<SidebarContextV1>(
    () => ({
      plugin,
      graph,
      route: { page, connection: readIn, params },
      panel: panelHost,
      open: expanded,
      connections,
      ...(chosen === undefined ? {} : { scope: chosen }),
    }),
    [plugin, graph, page, readIn, params, panelHost, expanded, connections, chosen],
  );
}

/** What was said of each load of a plugin's sidebar, by its pages, which another load makes anew: a hook answers again and again, and each sentence is for its author once. */
const saidOfSidebar = new WeakMap<ContributionV1['pages'], Set<string>>();
/** The most distinct sentences said of one load: a hook that is wrong in a new way each time is not said for ever. */
const MAX_SAID_OF_SIDEBAR = 20;

/** Says to a plugin's author what is wrong with its sidebar. `where` begins with the plugin's id. */
export function tellAuthor(
  where: string,
  problems: readonly string[],
  pages: ContributionV1['pages'],
): void {
  const said = saidOfSidebar.get(pages) ?? new Set<string>();
  saidOfSidebar.set(pages, said);
  for (const problem of problems) {
    if (said.size < MAX_SAID_OF_SIDEBAR && !said.has(problem)) {
      said.add(problem);
      console.warn(`[plugins] ${where}: ${problem}`);
    }
  }
}
