import type { LogStreams, LogTarget } from '../../../shell';
import type { LogSessionV1, LogTargetV1, PanelHostV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { PageLife } from '../pages/pageLife';
import type { PluginEntry } from '../../loader/pluginStore';
import { routeInputOf } from './panel';
import {
  MAX_FORWARDS_PER_CONNECTION,
  MAX_FORWARDS_PER_WINDOW,
  portsOf,
  type PortForwarding,
} from './portForward';
import { createForwardLedger } from './portLedger';
import type { ResourceShells } from './resourceShells';
import type { ContextOf } from '../pages/tabContext';

// The plugin's side of the panel handle (contract/v1.ts, `ContextV1.panel`): what a plugin asks of the window's bottom panel, bound to the plugin that asks. The Logs registry (ui-next/shell/panel/logs) is
// the host's; this only writes the plugin's words in the host's: a target with no plugin id (the handle knows whose it is, so a plugin cannot open a session in another's name) and a `RouteV1` for the
// resource, which becomes a route of the tab model in the plugin's own name. `LogStreams.open` is the one entry point; who supplies a target is not decided here (decision A20). The ports member (PF1) is bound to the
// plugin as well, and to the connection the page is read in (the one its route names): the host fills both in when a page forwards a port (`portForward.ts`), so a page forwards
// in its own connection and in no other. A handle made for no connection has no ports member at all: a member that is there and can only refuse is worse than one that is absent. Every handle is shared by the pages of its plugin (and connection), so each is frozen with the members it holds: a page cannot
// replace what the others call.

/** The host's descriptor for a plugin's target. A member the plugin did not write well is passed on as it is, for the registry to refuse by name. */
function descriptorOf(plugin: string, given: unknown, contextOf: ContextOf | undefined): LogTarget {
  const target: Partial<LogTargetV1> = typeof given === 'object' && given !== null ? given : {};
  const { resource } = target;
  const place = typeof resource === 'object' && resource !== null ? resource : undefined;
  return {
    plugin,
    id: target.id ?? '',
    title: target.title ?? '',
    scope: target.scope,
    context: contextOf?.(
      plugin,
      place?.route?.connection,
      place === undefined ? undefined : { kind: place.kind ?? '', name: place.label },
    ),
    resource:
      typeof resource === 'object' && resource !== null
        ? {
            label: resource.label,
            kind: resource.kind,
            icon: resource.icon,
            route: resource.route === undefined ? undefined : routeInputOf(plugin, resource.route),
            addressKey: resource.addressKey,
            type: resource.type,
          }
        : undefined,
    open:
      target.open ??
      (() => {
        throw new Error('the target has no way to open a stream');
      }),
  };
}

/** What `ctx.panel.logs` is for one plugin. */
function logsOf(
  plugin: string,
  streams: LogStreams,
  contextOf: ContextOf | undefined,
): PanelHostV1['logs'] {
  return Object.freeze({
    open: (target: LogTargetV1): LogSessionV1 | undefined => {
      const opened = streams.open(descriptorOf(plugin, target, contextOf));
      return opened === undefined ? undefined : { id: opened.id, close: opened.close };
    },
  });
}

/** What the host holds for a plugin: its Logs member, and its handle for each connection a page of it is read in (`''` for none). */
type PluginHandles = {
  readonly logs: PanelHostV1['logs'];
  readonly byConnection: Map<string, PanelHostV1>;
};

/** The handle of a plugin in a connection, shared by all that ask for it. `entry` is the load of the plugin that runs, which the terminal member is of: with none there is no such member. `forPage` makes a page's own of it: what the page waits for goes with the page. */
export type PanelHosts = {
  (plugin: string, connection?: string, entry?: PluginEntry): PanelHostV1;
  readonly forPage: (
    shared: PanelHostV1,
    plugin: string,
    connection: string | undefined,
    life: PageLife,
  ) => PanelHostV1;
};

/**
 * The handle of each plugin in each connection, made once and given again as it was, so a context that holds it, and a hook that lists it among its dependencies, stay what they were from one render to the next. A plugin's Logs
 * member is one object whatever the connection, so a hook that depends on it alone is not told of a page that moves to another connection. A page that is read in no connection, and a palette command, ask for none (or an empty
 * one) and share a handle with no ports member. With no `forwarding` the window has no port-forward service and no handle has one, as on a host that predates it. Every handle and every member is frozen. The count of the forwards the
 * window has started (`portLedger.ts`) is made once here and shared by every handle, whatever its plugin and connection: the caps on a plugin's forwards in a connection and on the window's are what that one count says.
 */
export function panelHostsOf(
  streams: LogStreams,
  forwarding?: PortForwarding,
  shells?: ResourceShells,
  contextOf?: ContextOf,
): PanelHosts {
  const plugins = new Map<string, PluginHandles>();
  const counted =
    forwarding === undefined
      ? undefined
      : {
          forwarding,
          ledger: createForwardLedger(forwarding, {
            connection: MAX_FORWARDS_PER_CONNECTION,
            window: MAX_FORWARDS_PER_WINDOW,
          }),
        };
  const hostOf = (plugin: string, connection?: string, entry?: PluginEntry): PanelHostV1 => {
    let handles = plugins.get(plugin);
    if (handles === undefined) {
      handles = { logs: logsOf(plugin, streams, contextOf), byConnection: new Map() };
      plugins.set(plugin, handles);
    }

    const scope = connection ?? '';
    let host = handles.byConnection.get(scope);
    const terminal = scope === '' ? undefined : shells?.handle(entry, scope);
    if (host === undefined || host.terminal !== terminal) {
      host = Object.freeze({
        logs: handles.logs,
        ...(counted === undefined || scope === ''
          ? {}
          : { ports: portsOf(counted.forwarding, counted.ledger, plugin, scope) }),
        ...(terminal ? { terminal } : {}),
      });
      handles.byConnection.set(scope, host);
    }

    return host;
  };

  return Object.assign(hostOf, {
    forPage: (
      shared: PanelHostV1,
      plugin: string,
      connection: string | undefined,
      life: PageLife,
    ): PanelHostV1 =>
      counted === undefined || connection === undefined || connection === ''
        ? shared
        : Object.freeze({
            ...shared,
            ports: portsOf(counted.forwarding, counted.ledger, plugin, connection, life),
          }),
  });
}
