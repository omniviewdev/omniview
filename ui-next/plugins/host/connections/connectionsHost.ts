import type { KindTileTone } from '@omniviewdev/kit';
import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import type {
  ConnectionOpenOptionsV1,
  ConnectionOpenResultV1,
  ConnectionV1,
  ConnectionsHostV1,
  ConnectionsViewV1,
} from '@omniviewdev/runtime/ui/pages/v1';
import { dispositionOf, platformOf } from '../../../shell';
import type { OpenHow } from '../../../shell/core/tabs';
import { PAGE_SOURCE, type ConnectionVerbs } from '.';
import { type ConnectionsStore, type HostConnections } from '../../../shell/connections/contracts';
import { faceOf, isCredentialRefusal } from '../../../shell/connections/words';
import { type HostConnection } from '../../../shell/connections/types';
import { type ConnectionsState } from '../../../shell/connections/types';
import { isReading } from '../../../shell/connections/words';

// What a custom page asks of the window about its plugin's connections (KL2, KL4; `ConnectionsHostV1`): the window's own store, words and actions (`connections/`), for ONE plugin, handed over as one external store and the functions that open, start, check, stop, remove and rename (LH3b) a connection and read
// the list again. There is no second store: the view is the window's list of connections cut to the plugin, so what a landing draws is what Home and the scope lane draw, in the same words, at the same moment. `ctx.panel` is made
// the same way (`panelHost.ts`): one handle for each plugin, made once and given again as it was, so a context that holds it stays the same object.

/** The words a plugin's page gets when the window has no connection data (a test of another part): no connection, none that can be opened or changed. */
const NO_CONNECTIONS = 'This window has no connections.';

/** The labels of a connection whose plugin put none on it: one object for all of them. */
const NO_LABELS: Readonly<Record<string, string>> = Object.freeze({});

/**
 * Where an open puts the page: a window of its own wins over a tab, and a tab over the keys held on the press (`newWindow` and `newTab` of `ConnectionOpenOptionsV1`). A page hands on no event with its `open`, which it
 * calls from the press itself, so the keys are read off the event under way; no event, no key.
 */
const howOf = (options: ConnectionOpenOptionsV1 | undefined): OpenHow => {
  if (options?.newWindow === true) {
    return 'window';
  }

  return options?.newTab === true
    ? 'new'
    : dispositionOf(window.event, { platform: platformOf(navigator) });
};

/**
 * The connection a plugin's page is told of, made once for each `HostConnection`. The store keeps the same object for a connection that did not change (`store.ts`, `reuse`), so a connection that did not change is the same object here, and a page that
 * draws it is not drawn again. Frozen, because the pages of a plugin share one view.
 */
const told = new WeakMap<HostConnection, ConnectionV1>();

function toldOf(connection: HostConnection): ConnectionV1 {
  const known = told.get(connection);
  if (known !== undefined) {
    return known;
  }

  const { role, word } = faceOf(connection);
  // A start that waits for a login connects, also over the failure of the one before. A page draws `busy` over the word, which says more.
  const waits = connection.loggingIn === true && connection.state !== 'connected';
  const busy = waits && connection.busy === 'connecting' ? undefined : connection.busy;
  const made: ConnectionV1 = Object.freeze({
    identity: Object.freeze(connectionIdentity(connection)),
    key: connection.key,
    name: connection.name,
    sourceName: connection.sourceName,
    description: connection.detail,
    labels: connection.labels ?? NO_LABELS,
    state: waits ? 'connecting' : connection.state,
    word,
    role,
    reason: waits ? undefined : connection.reason,
    ...(!waits && isCredentialRefusal(connection.code) ? { credentialRefused: true as const } : {}),
    busy,
  });
  told.set(connection, made);
  return made;
}

/** Whether two lists hold the very same connections, in the same order. */
const sameConnections = (a: readonly ConnectionV1[], b: readonly ConnectionV1[]): boolean =>
  a.length === b.length && a.every((entry, index) => entry === b[index]);

/**
 * The view of one plugin's connections, as a `getSnapshot`: the window's list cut to the plugin, with each connection the object it was and the whole view the object it was while nothing of the plugin's changed. A change of another plugin's connection
 * makes the window's state another object and this view the same one, which is what lets a page that reads it through `useSyncExternalStore` draw nothing.
 */
function viewOf(store: ConnectionsStore, plugin: string): () => ConnectionsViewV1 {
  let read: ConnectionsState | undefined;
  let held: ConnectionsViewV1 | undefined;
  return () => {
    const state = store.getSnapshot();
    if (state === read && held !== undefined) {
      return held;
    }

    read = state;
    const own = state.connections.flatMap((connection) =>
      connection.plugin === plugin ? [toldOf(connection)] : [],
    );
    const connections =
      held !== undefined && sameConnections(held.connections, own)
        ? held.connections
        : Object.freeze(own);
    // To the pages of a plugin whose list the host does not have yet, the window has not read it: they say that they are reading, and not that there is none.
    const loaded = state.loaded && !isReading(state, plugin);
    if (
      held?.loaded !== loaded ||
      held.failed !== state.failed ||
      held.connections !== connections
    ) {
      held = Object.freeze({ loaded, failed: state.failed, connections });
    }

    return held;
  };
}

function handleOf(
  { store, actions, identity }: HostConnections,
  verbs: ConnectionVerbs,
  openCredentials: (() => void) | undefined,
  plugin: string,
): ConnectionsHostV1 {
  const view = viewOf(store, plugin);
  return Object.freeze({
    // Called for a change of the window's list, whoever's it is; the listener hears of this plugin's alone.
    subscribe: (listener: () => void) => {
      let last = view();
      return store.subscribe(() => {
        const next = view();
        if (next !== last) {
          last = next;
          listener();
        }
      });
    },
    getSnapshot: view,
    // The plugin is the handle's, whatever the key: a page opens a connection of its own plugin and of no other.
    open: async (key: string, options?: ConnectionOpenOptionsV1): Promise<ConnectionOpenResultV1> =>
      actions.go(plugin, key, { how: howOf(options), source: PAGE_SOURCE }),
    connect: async (key: string) => verbs.connect(plugin, key),
    cancel: async (key: string) => store.cancel(plugin, key),
    check: async (key: string) => verbs.check(plugin, key),
    disconnect: async (key: string) => verbs.disconnect(plugin, key),
    remove: async (key: string) => verbs.remove(plugin, key),
    rename: async (key: string, name: string) => verbs.rename(plugin, key, name),
    ...(identity === undefined
      ? {}
      : {
          editIdentity: (key: string) => {
            identity.open(plugin, key);
          },
          offerTone: async (key: string, tone: KindTileTone) => verbs.offerTone(plugin, key, tone),
        }),
    ...(openCredentials === undefined ? {} : { openCredentials }),
    refresh: async () => verbs.refresh(plugin),
  });
}

const NONE_VIEW: ConnectionsViewV1 = Object.freeze({
  loaded: true,
  failed: false,
  connections: Object.freeze([]),
});

/** What a window with no connection data gives a page: it reads no connection, and opening one or doing anything to one is refused in words. */
const NONE: ConnectionsHostV1 = Object.freeze({
  subscribe: () => () => undefined,
  getSnapshot: () => NONE_VIEW,
  open: async () => Promise.resolve({ ok: false, reason: NO_CONNECTIONS }),
  connect: async () => Promise.resolve({ ok: false, reason: NO_CONNECTIONS }),
  check: async () => Promise.resolve({ ok: false, reason: NO_CONNECTIONS }),
  disconnect: async () => Promise.resolve({ ok: false, reason: NO_CONNECTIONS }),
  remove: async () => Promise.resolve({ ok: false, reason: NO_CONNECTIONS }),
  rename: async () => Promise.resolve({ ok: false, reason: NO_CONNECTIONS }),
  refresh: async () => Promise.resolve(),
});

/**
 * What `context.connections` is for each plugin: one handle for each plugin, made on the first ask and given again as it was. `undefined` connections (a window with no connection API) give every plugin the handle that reads none. `openCredentials` is what the handle's member of that name does; a window that has no Credentials page leaves it out, and no handle has the member.
 */
export function connectionsHostsOf(
  connections: HostConnections | undefined,
  verbs: ConnectionVerbs | undefined,
  openCredentials?: () => void,
): (plugin: string) => ConnectionsHostV1 {
  const made = new Map<string, ConnectionsHostV1>();
  return (plugin) => {
    const known = made.get(plugin);
    if (known !== undefined) {
      return known;
    }

    const handle =
      connections === undefined || verbs === undefined
        ? NONE
        : handleOf(connections, verbs, openCredentials, plugin);
    made.set(plugin, handle);
    return handle;
  };
}
