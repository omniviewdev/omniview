import { GRAPH_PAGE, requestOf } from '../../../graph/route';
import type { PanelStore, TabsStore } from '../../../shell';
import type { TabRoute } from '../../../shell/core/tabs';
import { connectionOf } from '../contributions';
import { HOST_PLUGIN } from '../hostPages';

/** What a disconnect would reach, as far as the window knows it: the tabs open on the connection, and the sessions of the bottom panel that are live and belong to it. */
export type Reach = { readonly tabs: number; readonly sessions: number };

/**
 * Whether the page a route names is read in the connection `key` of `plugin`. A plugin's page names the connection in its parameters. The Graph page is the host's, so its route's plugin is the host and the plugin whose connection it reads is a parameter of
 * its own, which goes with the connection (`graph/route.ts`); a Graph tab that names no connection reads none.
 */
function readsIn(route: TabRoute, plugin: string, key: string): boolean {
  if (route.plugin !== HOST_PLUGIN) {
    return route.plugin === plugin && connectionOf(route) === key;
  }

  if (route.kind !== undefined || route.contribution !== GRAPH_PAGE) {
    return false;
  }

  const { request } = requestOf(route.params);
  return request.plugin === plugin && request.connection === key;
}

/**
 * What a connection's disconnect reaches, counted from what the window already holds and no more (KL4): the tabs whose route names the connection (a plugin's page, and the Graph page of the connection), and the sessions of the bottom panel that are starting or running and whose
 * resource (their route) is in it. A session that ended is not reached, and nothing is asked of the plugin for it, so the count is exact only for what a route can say: a session that names no resource is not counted. The tabs of another window are that window's, and are not counted.
 */
export function reachOf(tabs: TabsStore, panel: PanelStore): (plugin: string, key: string) => Reach {
  return (plugin, key) => ({
    tabs: Object.values(tabs.getSnapshot().tabs).filter(({ location }) => readsIn(location.route, plugin, key)).length,
    sessions: Object.values(panel.getSnapshot().sessions).filter(
      (session) => session.plugin === plugin && (session.state === 'starting' || session.state === 'running') && session.route !== undefined && connectionOf(session.route) === key,
    ).length,
  });
}
