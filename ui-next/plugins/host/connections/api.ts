import { GraphHistoryClient, ResourceClient } from '@omniviewdev/runtime/api';
import { Events } from '@omniviewdev/runtime/runtime';
import { parseAppError, type AppError } from '@omniviewdev/runtime/ui/v2';
// The credential service's binding is the host's own, not exported from the runtime that plugins import: it is imported by its path, as the Credentials page imports it (`shell/credentials-page/service.ts`).
import * as CredentialService from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/credentialservice';
import { openExternal } from '../openExternal';
import { clearOffered } from './history';
import { SIGN_IN_EVENTS, signInNoticeOf, type SignInSource } from './signIn';

// What the connection store (`store.ts`) and the verbs (`verbs.ts`) ask of the host, as far as they ask it: the state of every plugin's connections, a start, a check, a stop, a removal, a load of a plugin's connections, and the two events that say a state may have changed. The store is written over this
// type and its tests over a table of promises; `productionApi` is the one binding to the runtime, and it adapts and decides nothing.

/** One connection as the host lists it: the plugin's id for it, its name, and where its client stands. Not a probe of the network: the host says what it holds. */
export type StateRecord = {
  readonly connection: { readonly id: string; readonly name?: string | undefined; readonly description?: string | undefined; readonly labels?: unknown };
  /** The name the connection's source gave it, present only while a person's name is `connection.name` (`ConnectionState.sourceName`). */
  readonly sourceName?: string | undefined;
  /** `UNKNOWN`, `DISCONNECTED`, `PENDING`, `CONNECTED` or `FAILED`. */
  readonly readiness: string;
  /** Why the last start failed, as the host classified it. Meaningful only when the readiness is `FAILED`. */
  readonly readinessError?: AppError | undefined;
  /** When the host found a started connection no longer answering (an RFC 3339 time), present only with a `readinessError` that is that loss. */
  readonly readinessSince?: string | undefined;
};

/** What a start or a check answered, when it answered. A call that could not run rejects instead, with the host's error. */
export type StartStatus = { readonly status: string; readonly error?: string | undefined; readonly details?: string | undefined };

/** What a sign-in came to (`ConnectionsApi.signIn`): the person approved it; the connection has none that the host can run; a person cancelled it; or it ended otherwise, with the host's error. */
export type SignInResult =
  | { readonly status: 'signed-in' }
  | { readonly status: 'unavailable' }
  | { readonly status: 'cancelled' }
  | { readonly status: 'ended'; readonly error: unknown };

/** What a removal asks of the host about the history of the connection it removes (`verbs.ts`): whether to offer to clear it, and the clearing. */
export type ConnectionHistoryApi = {
  /** Whether the removal offers to clear the history the connection recorded into: the host knows one, that no other connection has, and it is not being cleared already. Rejects when the host cannot say; the removal is then asked without the offer. */
  readonly offer: (plugin: string, key: string) => Promise<boolean>;
  /** Clears it, for good: resolves when the host has taken the choice (it deletes a little at a time), rejects with its error. */
  readonly clear: (plugin: string, key: string) => Promise<unknown>;
};

export type ConnectionsApi = SignInSource & {
  /**
   * Signs a connection in through its plugin's issuer that signs in its connections (`CredentialService.SignInConnection`): the host opens the sign-in page in the browser and tells every window the code (`signIn.ts`). Resolves when the sign-in
   * is over, and never rejects. Absent: the host offers no sign-in.
   */
  readonly signIn?: ((plugin: string, key: string) => Promise<SignInResult>) | undefined;
  /** The connections of every plugin that has any, by plugin id. Rejects when the host cannot answer. */
  readonly states: () => Promise<Readonly<Record<string, readonly StateRecord[]>>>;
  /** Starts a connection. Resolves with the status the host gave, rejects with its error. */
  readonly start: (plugin: string, key: string) => Promise<StartStatus>;
  /** Asks the plugin whether a connection is healthy (`CheckConnection`). Resolves with the status the plugin gave (a connection that is not started says DISCONNECTED), rejects with the host's error. The host's list does not change for it. */
  readonly check: (plugin: string, key: string) => Promise<StartStatus>;
  /** Stops a connection (`StopConnection`): resolves when the host has, rejects with its error. A connection that is not started is stopped all the same, and a start that failed is forgotten. */
  readonly stop: (plugin: string, key: string) => Promise<unknown>;
  /** Removes a connection from the plugin's list (`RemoveConnection`): resolves when the host has, rejects with its error (a plugin that cannot, a connection that is not its own). */
  readonly remove: (plugin: string, key: string) => Promise<void>;
  /** Gives a connection the name a person typed, or the source's own name back when `name` is empty (`RenameConnection`): resolves when the host has kept it, rejects with its error (a name it does not accept, a plugin that is restarting, a name it could not save). The host tells every window by the plugin's sync event. */
  readonly rename: (plugin: string, key: string, name: string) => Promise<void>;
  /** Asks the plugin's backend to load its connections again (`LoadConnections`): it may find new ones and lose others, and the host's list says so afterwards. Rejects with the host's error. */
  readonly load: (plugin: string) => Promise<unknown>;
  /** Calls `listener` whenever the host says the status of a connection changed, in any plugin. Answers the function that stops it. */
  readonly onStatus: (listener: () => void) => () => void;
  /** Calls `listener` whenever the host says the connections of `plugin` were synced (one added, one removed, one renamed). Answers the function that stops it. */
  readonly onSync: (plugin: string, listener: () => void) => () => void;
  /** The history of a connection that a removal may clear. Absent: a removal offers nothing of it. */
  readonly history?: ConnectionHistoryApi | undefined;
};

/** The runtime's own calls (`ResourceClient`) and events (`Events`: `connection/status`, and `<plugin>/connection/sync` for each plugin). Needs the Wails runtime, so nothing tests it: the store's tests use a fake. */
export const productionApi: ConnectionsApi = {
  states: async () => ResourceClient.GetAllConnectionStates(),
  start: async (plugin, key) => ResourceClient.StartConnection(plugin, key),
  check: async (plugin, key) => ResourceClient.CheckConnection(plugin, key),
  stop: async (plugin, key) => ResourceClient.StopConnection(plugin, key),
  remove: async (plugin, key) => ResourceClient.RemoveConnection(plugin, key),
  rename: async (plugin, key, name) => ResourceClient.RenameConnection(plugin, key, name),
  load: async (plugin) => ResourceClient.LoadConnections(plugin),
  onStatus: (listener) =>
    Events.On('connection/status', () => {
      listener();
    }),
  onSync: (plugin, listener) =>
    Events.On(`${plugin}/connection/sync`, () => {
      listener();
    }),
  history: {
    offer: async (plugin, key) => clearOffered(await GraphHistoryClient.ListClearable(), plugin, key),
    clear: async (plugin, key) => GraphHistoryClient.ClearHistory({ target: { pluginID: plugin, route: { connection: key } }, also: [] }),
  },
  signIn: async (plugin, key) => {
    try {
      await CredentialService.SignInConnection(plugin, key);
      return { status: 'signed-in' };
    } catch (error) {
      const envelope = parseAppError(error);
      if (envelope.code === 'CREDENTIAL_SIGN_IN_UNAVAILABLE') {
        return { status: 'unavailable' };
      }

      return envelope.type === 'omniview:cancelled' ? { status: 'cancelled' } : { status: 'ended', error };
    }
  },
  onSignIn: (listener) => {
    const stops = Object.values(SIGN_IN_EVENTS).map((name) =>
      Events.On(name, ({ data }) => {
        const notice = signInNoticeOf(name, data);
        if (notice !== undefined) {
          listener(notice);
        }
      }),
    );
    return () => {
      for (const stop of stops) {
        stop();
      }
    };
  },
  cancelSignIn: async (id) => CredentialService.CancelSignIn(id),
  openAddress: openExternal,
};
