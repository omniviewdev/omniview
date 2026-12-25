import { GRAPH_PAGE, requestOf } from '../../../graph/route';
import type { PanelStore, TabsStore } from '../../../shell';
import type { TabRoute } from '../../../shell/core/tabs';
import { readSession } from '../../../shell/session/document';
import { SESSION_SLOT } from '../../../shell/session/window';
import { connectionOf } from '../contributions';
import { HOST_PLUGIN } from '../hostPages';
import { UNSAVED_SLOT, type WindowService } from '../windows';

/** What a disconnect would reach, as far as the window knows it: the tabs open on the connection, and the sessions of the bottom panel that are live and belong to it. */
export type Reach = { readonly tabs: number; /** How many of those tabs hold unsaved changes. */ readonly unsaved?: number | undefined; readonly sessions: number; /** What else ends with the connection, in the host's words ("2 terminals, 1 port forward"). */ readonly also?: string | undefined };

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

/** The tabs of a saved session that are read in the connection. What of it cannot be read counts nothing: another window of this build saved it, a moment ago. */
function savedTabs(text: string | undefined, plugin: string, key: string): number {
  const session = readSession(text);
  const list = session.kind === 'saved' ? (session.tabs as { readonly tabs?: unknown } | undefined)?.tabs : undefined;
  return Array.isArray(list)
    ? list.filter((tab: { readonly route?: TabRoute } | null) => typeof tab?.route?.plugin === 'string' && (tab.route.kind === 'extension-view' || typeof tab.route.params === 'object') && readsIn(tab.route, plugin, key)).length
    : 0;
}

/** The tabs with unsaved changes that another window says are read in the connection. */
function unsavedTabs(text: string | undefined, plugin: string, key: string): number {
  try {
    const routes: unknown = JSON.parse(text ?? '[]');
    return Array.isArray(routes) ? routes.filter((route: TabRoute | null) => typeof route?.plugin === 'string' && (route.kind === 'extension-view' || typeof route.params === 'object') && readsIn(route, plugin, key)).length : 0;
  } catch {
    return 0;
  }
}

/**
 * What a connection's disconnect reaches, counted from what the window already holds and no more (KL4): the tabs whose route names the connection (a plugin's page, and the Graph page of the connection), and the sessions of the bottom panel that are starting or running and whose
 * resource (their route) is in it. A session that ended is not reached, and nothing is asked of the plugin for it, so the count is exact only for what a route can say: a session that names no resource is not counted. A disconnect holds in every window, so the tabs of the
 * other windows count too, from the sessions they saved; the terminals and port forwards of every window as `ends` words them. A host that cannot say leaves this window's count. A chunk of its own: it is loaded when a question is made.
 */
export function reachOf(tabs: TabsStore, panel: PanelStore, windows?: Pick<WindowService, 'name' | 'states'>, ends?: (plugin: string, key: string) => Promise<string>): (plugin: string, key: string) => Reach | Promise<Reach> {
  return (plugin, key): Reach | Promise<Reach> => {
    const running = Object.values(panel.getSnapshot().sessions).filter(
      (session) => session.plugin === plugin && (session.state === 'starting' || session.state === 'running') && session.route !== undefined && connectionOf(session.route) === key,
    );
    const read = Object.values(tabs.getSnapshot().tabs).filter(({ location }) => readsIn(location.route, plugin, key));
    const drafts = read.filter(({ flags }) => flags.unsaved).length;
    const own: Reach = { tabs: read.length, ...(drafts === 0 ? {} : { unsaved: drafts }), sessions: running.length };
    if (windows?.states === undefined && ends === undefined) {
      return own;
    }

    const elsewhere = windows?.states === undefined ? Promise.resolve([0, 0] as const) : Promise.all([windows.name(), windows.states()]).then(
      ([name, saved]) => Object.entries(saved).reduce<readonly [number, number]>(([count, unsaved], [other, slots]) => (other === name ? [count, unsaved]
        : [count + savedTabs(slots?.[SESSION_SLOT], plugin, key), unsaved + unsavedTabs(slots?.[UNSAVED_SLOT], plugin, key)]), [0, 0]),
      () => [0, 0] as const,
    );
    // The host counts the terminals of every window: where it says them, this window's are not counted a second time.
    const also = ends === undefined ? Promise.resolve(undefined) : ends(plugin, key).catch(() => undefined);
    return Promise.all([elsewhere, also]).then(([[more, moreDrafts], words]) => ({
      tabs: own.tabs + more,
      ...(drafts + moreDrafts === 0 ? {} : { unsaved: drafts + moreDrafts }),
      ...(words === undefined || words === '' ? { sessions: own.sessions } : { sessions: running.filter((session) => session.tool !== 'terminal').length, also: words }),
    }));
  };
}
