import { GraphHistoryAdminClient, ResourceClient } from '@omniviewdev/runtime/api';
import { Events } from '@omniviewdev/runtime/runtime';
import { parseAppError, type AppError } from '@omniviewdev/runtime/ui/v2';
// The credential service's binding is the host's own, not exported from the runtime that plugins import: it is imported by its path, as the Credentials page imports it (`shell/credentials-page/service.ts`).
import * as CredentialService from '../../../../packages/omniviewdev-runtime/src/bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/credentialservice';
import { openExternal } from '../../../shell/openExternal';
import { organizationHost } from '../organization/api';
import { togetherHost } from '../together/api';
import type { TogetherApi } from '../together/list';
import type { OrganizationApi } from '../../../shell/organization/contracts';
import type { ConnectionLooksApi } from '../../../shell/connections/contracts';
import { productionLooks } from './looksApi';
import { clearOffered } from './history';
import {
  SIGN_IN_EVENTS,
  signInNoticeOf,
  signInThrough,
  type SignInNotice,
  type SignInResult,
  type SignInSource,
} from './signIn';
import { failureOf } from '../../../shell/connections/words';

// What the connection store (`store.ts`) and the verbs (`verbs.ts`) ask of the host, as far as they ask it: the state of every plugin's connections, a start, a check, a stop, a removal, a load of a plugin's connections, and the two events that say a state may have changed. The store is written over this
// type and its tests over a table of promises; `productionApi` is the one binding to the runtime, and it adapts and decides nothing.

/** One connection as the host lists it: the plugin's id for it, its name, and where its client stands. Not a probe of the network: the host says what it holds. */
export type StateRecord = {
  readonly connection: {
    readonly id: string;
    readonly name?: string | undefined;
    readonly description?: string | undefined;
    readonly labels?: unknown;
  };
  /** The name the connection's source gave it, present only while a person's name is `connection.name` (`ConnectionState.sourceName`). */
  readonly sourceName?: string | undefined;
  /** `UNKNOWN`, `DISCONNECTED`, `PENDING`, `CONNECTED` or `FAILED`. */
  readonly readiness: string;
  /** Why the last start failed, as the host classified it. Meaningful only when the readiness is `FAILED`. */
  readonly readinessError?: AppError | undefined;
  /** When the host found a started connection no longer answering (an RFC 3339 time), present only with a `readinessError` that is that loss. */
  readonly readinessSince?: string | undefined;
  /** The plugin did not say the state now (it was silent, or answered an error): `readinessError` says why, and the next read may have an answer (`ConnectionState.unanswered`). */
  readonly unanswered?: boolean | undefined;
  /** What the start that runs, or the last check of a connection that is started, waits for: `login`, else `connecting` (`ConnectionState.pending`). */
  readonly pending?: string | undefined;
  /** A person disconnected it: the host starts it for no one until they connect it (`ConnectConnection`). */
  readonly held?: boolean | undefined;
  /** The connection now reaches another system than the one a person last had it connected to (`ConnectionState.moved`). */
  readonly moved?: boolean | undefined;
  /** Names the last move of the connection since the application started (`ConnectionState.moveID`): it stays once a person has answered it. */
  readonly moveID?: string | undefined;
  /** What the host knows of a move that waits (`ConnectionState.moveCause`): `replaced` or `unchecked`; none where only what the connection reaches differs. */
  readonly moveCause?: string | undefined;
  /** What the connection reaches, in the host's word: `cluster`, `account` or `system` (`ConnectionState.reaches`). */
  readonly reaches?: string | undefined;
  /** The host could not read the plugin's list (`ConnectionState.listUnread`): the plugin's records are only those the host knows, and there may be more. */
  readonly listUnread?: boolean | undefined;
};

/** What a start or a check answered, when it answered. A call that could not run rejects instead, with the host's error. */
export type StartStatus = {
  readonly status: string;
  readonly error?: string | undefined;
  readonly details?: string | undefined;
};

/** What a removal asks of the host about the history of the connection it removes (`verbs.ts`): whether to offer to clear it, and the clearing. */
export type ConnectionHistoryApi = {
  /** Whether the removal offers to clear the history the connection recorded into: the host knows one, that no other connection has, and it is not being cleared already. Rejects when the host cannot say; the removal is then asked without the offer. */
  readonly offer: (plugin: string, key: string) => Promise<boolean>;
  /** Clears it, for good: resolves when the host has taken the choice (it deletes a little at a time), rejects with its error. */
  readonly clear: (plugin: string, key: string) => Promise<unknown>;
};

/** What a window had told its person of one connection's moves: the move it had seen (none of one still to tell), and the address it last knew as that connection's, or the account (`account`). */
export type SeenMove = {
  readonly seen: string;
  readonly at?: string | undefined;
  readonly account?: true | undefined;
};

/** What a window's record holds, and whether another window made this one: what it lists first then counts as seen. */
export type SeenRecord = {
  readonly seen: Readonly<Record<string, SeenMove>>;
  readonly made: boolean;
};

/** The record of those, kept with the window. `read` answers nothing where the record cannot be read. */
export type SeenMoves = {
  readonly read: () => Promise<SeenRecord | undefined>;
  readonly write: (seen: Readonly<Record<string, SeenMove>>) => void;
};

export type ConnectionsApi = SignInSource & {
  /** What the host says of the connections as a person organized them. Absent: it says nothing. */
  readonly organization?: OrganizationApi | undefined;
  readonly seenMoves?: SeenMoves | undefined;
  /** Opens one list over several connections. Absent: the window offers none. */
  readonly together?: TogetherApi | undefined;
  /**
   * Signs a connection in through its plugin's issuer that signs in its connections (`CredentialService.SignInConnection`): the host opens the sign-in page in the browser and tells every window the code (`signIn.ts`). Resolves when the host tells
   * that the sign-in is over (`signInThrough`), and never rejects. Absent: the host offers no sign-in.
   */
  readonly signIn?: ((plugin: string, key: string) => Promise<SignInResult>) | undefined;
  /** The connections of every plugin that has any, by plugin id. Rejects when the host cannot answer. */
  readonly states: () => Promise<Readonly<Record<string, readonly StateRecord[]>>>;
  /** The plugins whose first list the host does not have yet (`ReadingConnections`). A host that lists before a plugin runs has none. */
  readonly reading?: () => Promise<readonly string[] | null | undefined>;
  /** Calls `listener` as soon as the host holds a connection for a person's disconnect, or lets it go because the disconnect failed (`connection/held`): before its list says so. Absent: the list says it. */
  readonly onHeld?:
    | ((listener: (plugin: string, key: string, held: boolean) => void) => () => void)
    | undefined;
  /** What else a disconnect of the connection ends in every window, in the host's words (`ConnectionAlsoEnds`), empty where that is nothing. Absent: the host says none. */
  readonly ends?: ((plugin: string, key: string) => Promise<string>) | undefined;
  /** Starts a connection for a person, ending the hold of their disconnect (`ConnectConnection`). Resolves with the status the host gave, rejects with its error. */
  readonly start: (plugin: string, key: string) => Promise<StartStatus>;
  /** Starts a connection that no person pressed for (`StartConnection`, the plain start of a plugin's pages): refused while a person's disconnect holds it. Absent: the window starts none of its own. */
  readonly startUnasked?: ((plugin: string, key: string) => Promise<StartStatus>) | undefined;
  /** Starts a connection whose login is not done, and ends that login first (`StartOverConnection`). Absent: it is started as any other. */
  readonly startOver?: ((plugin: string, key: string) => Promise<StartStatus>) | undefined;
  /** Takes back a start under way (`CancelConnection`): the host ends only one that runs, and asks where more ends with it. Rejects where the person says no. Absent: nothing here can. */
  readonly cancel?: ((plugin: string, key: string) => Promise<unknown>) | undefined;
  /** Asks the plugin whether a connection is healthy (`CheckConnection`). Resolves with the status the plugin gave (a connection that is not started says DISCONNECTED), rejects with the host's error. The host's list does not change for it. */
  readonly check: (plugin: string, key: string) => Promise<StartStatus>;
  /** Disconnects a connection for a person (`DisconnectConnection`): resolves when the host has, rejects with its error. A connection that is not started is stopped all the same, and a start that failed is forgotten. */
  readonly stop: (plugin: string, key: string) => Promise<unknown>;
  /** A person's answer to the notice of a moved connection: accepts the move it named, and no later one (`AcceptConnectionTarget`). */
  readonly accept: (plugin: string, key: string, move: string) => Promise<unknown>;
  /** Disconnects a connection that operations run on (`DisconnectConnection`, in use only): the host asks about them in its own window, and that is the only question. False: none run, and the host asked and did nothing. Absent: the host has no such question. */
  readonly stopInUse?: ((plugin: string, key: string) => Promise<boolean>) | undefined;
  /** Removes a connection from the plugin's list (`RemoveConnection`): resolves when the host has, rejects with its error (a plugin that cannot, a connection that is not its own). */
  readonly remove: (plugin: string, key: string) => Promise<void>;
  /** Removes a connection that operations run on (`RemoveConnectionInUse`), as `stopInUse` stops one. Its history is kept. */
  readonly removeInUse?: ((plugin: string, key: string) => Promise<boolean>) | undefined;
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
  /** How each connection looks (`identityEdits.ts`). Absent: the host keeps no looks. */
  readonly looks?: ConnectionLooksApi | undefined;
};

/** What the host says of sign-ins (`credential/sign_in_prompted`, `credential/sign_in_ended`), read by `signInNoticeOf`. */
const onSignIn = (listener: (notice: SignInNotice) => void): (() => void) => {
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
};

/** The runtime's own calls (`ResourceClient`) and events (`Events`: `connection/status`, and `<plugin>/connection/sync` for each plugin). Needs the Wails runtime, so nothing tests it: the store's tests use a fake. */
export const productionApi: ConnectionsApi = {
  organization: organizationHost,
  together: togetherHost,
  states: async () => ResourceClient.GetAllConnectionStates(),
  reading: async () => ResourceClient.ReadingConnections(),
  start: async (plugin, key) => ResourceClient.ConnectConnection(plugin, key),
  // The host takes a start that no check allowed for a Retry.
  startUnasked: async (plugin, key) => {
    const found: StartStatus = await ResourceClient.CheckConnection(plugin, key);
    return found.status === 'DISCONNECTED' ? ResourceClient.StartConnection(plugin, key) : found;
  },
  startOver: async (plugin, key) => ResourceClient.StartOverConnection(plugin, key),
  cancel: async (plugin, key) => ResourceClient.CancelConnection(plugin, key),
  check: async (plugin, key) => ResourceClient.CheckConnection(plugin, key),
  stop: async (plugin, key) => ResourceClient.DisconnectConnection(plugin, key, false),
  stopInUse: async (plugin, key) => ResourceClient.DisconnectConnection(plugin, key, true),
  accept: async (plugin, key, move) => ResourceClient.AcceptConnectionTarget(plugin, key, move),
  remove: async (plugin, key) => ResourceClient.RemoveConnection(plugin, key),
  removeInUse: async (plugin, key) => ResourceClient.RemoveConnectionInUse(plugin, key),
  rename: async (plugin, key, name) => ResourceClient.RenameConnection(plugin, key, name),
  load: async (plugin) => ResourceClient.LoadConnections(plugin),
  onStatus: (listener) =>
    Events.On('connection/status', () => {
      listener();
    }),
  onHeld: (listener) =>
    Events.On('connection/held', ({ data }) => {
      listener(data.pluginID, data.connectionID, data.held);
    }),
  ends: async (plugin, key) => ResourceClient.ConnectionAlsoEnds(plugin, key),
  onSync: (plugin, listener) =>
    Events.On(`${plugin}/connection/sync`, () => {
      listener();
    }),
  looks: productionLooks,
  history: {
    offer: async (plugin, key) =>
      clearOffered(await GraphHistoryAdminClient.ListClearable(), plugin, key),
    clear: async (plugin, key) =>
      GraphHistoryAdminClient.ClearHistory({
        target: { pluginID: plugin, route: { connection: key } },
        also: [],
      }),
  },
  signIn: async (plugin, key) =>
    signInThrough(
      async () => CredentialService.SignInConnection(plugin, key),
      onSignIn,
      (error): SignInResult =>
        parseAppError(error).code === 'CREDENTIAL_SIGN_IN_UNAVAILABLE'
          ? { status: 'unavailable' }
          : { status: 'ended', reason: failureOf(error).reason },
    ),
  onSignIn,
  cancelSignIn: async (id) => CredentialService.CancelSignIn(id),
  openAddress: openExternal,
};
