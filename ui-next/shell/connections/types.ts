import type { Labelled } from './labels';
import type { StatusRole } from '@omniviewdev/kit';

// What the window knows of the connections of its plugins (HM1). A plugin's connection is its own: the host reads what the SDK gives every plugin (a key, a name, a readiness) and nothing of what the connection is
// (a cluster, an account, a database). The KEY is the plugin's id for it, which routes carry and which is never drawn (`connectionName.ts`); the NAME is what a person reads.

/**
 * Where a connection stands, as the host says it: connected; being connected; not connected; or a start that failed, by the class of the failure. The class is what the person can do about it
 * (sign in, ask for access, trust the server's certificate, wait for the server), and it is read from the host's own error (`words.ts`), never from the text a plugin wrote.
 */
export type ConnectionState =
  | 'connected'
  | 'connecting'
  | 'disconnected'
  | 'unauthorized'
  | 'forbidden'
  | 'certificate'
  | 'unreachable'
  | 'failed';

/** What this window is doing to a connection: a start (`connecting`), or the verb that holds it (`checking`, `disconnecting`, `removing`; `store.ts`, `hold`). One at a time. */
export type ConnectionBusy = 'connecting' | 'checking' | 'disconnecting' | 'removing';

/** One connection of one plugin. */
export type HostConnection = {
  readonly plugin: string;
  /** The plugin's id for it: what a route carries. Never drawn. */
  readonly key: string;
  /** The plugin's secondary text for it (the SDK connection's `description`: a region, a provider), one line as the host makes it: whitespace collapsed, at most `DETAIL_MAX` characters. Absent when the plugin gives none. */
  readonly detail?: string | undefined;
  /** The labels the plugin's backend put on it (the SDK connection's `labels`), the ones whose value is text, in the order the host gave them. Absent when there are none. The same object while they do not change. */
  readonly labels?: Readonly<Record<string, string>> | undefined;
  /** What a person reads. Never empty and never the key. */
  readonly name: string;
  /** What a person reads where another connection has its name (`labels.ts`, `labelOf`). Absent: the name. */
  readonly label?: string | undefined;
  /** The host gave it no name: `name` is then a placeholder a person reads, and says nothing of what a page calls the connection. Absent when it has one. */
  readonly unnamed?: true | undefined;
  /** The name the source gave it, when a person's own name is `name`'s (LH8): what the window offers to give back. Cut as a name is. Absent when nobody named the connection. */
  readonly sourceName?: string | undefined;
  readonly state: ConnectionState;
  /** A person disconnected it, and the host starts it for no one until they connect it. Absent when it is not so. */
  readonly held?: true | undefined;
  /** Its plugin did not say the state now (`StateRecord.unanswered`): nothing is known against the connection, and the state is of no start. Absent when it did. */
  readonly unanswered?: true | undefined;
  /** Why the last start failed, in one line the host made safe to show. Absent unless the state is a failure the host saw. */
  readonly reason: string | undefined;
  /** When the host found the started connection no longer answering (milliseconds since the epoch): present only while the host's list says so (`readinessSince`), never for a failed start. */
  readonly since?: number | undefined;
  /** The host's code for the class of the failure, when it classified one (`CREDENTIAL_AUDIENCE_MISMATCH`): what a page words in its own terms where the one line above is not enough. Absent unless the state is a failure the host classified. Never drawn as it is. */
  readonly code?: string | undefined;
  /** Names the failure of the last start, or of the refused login: another one that fails has another. Absent where the host does not keep it, or does not name it. */
  readonly failure?: string | undefined;
  /** It is connected, and its login is not done yet, such as one that waits for a person in a browser. Absent when it is not so. */
  readonly loggingIn?: true | undefined;
  /** What this window is doing to it now (`connecting` while a start of this window runs, else the verb that holds it). Absent when it is doing nothing: while it is set, no other verb runs on the connection. */
  readonly busy?: ConnectionBusy | undefined;
  /** It now reaches another system than the one a person last had it connected to: the host starts it only once they have said so (`reconnect`). The id of that move. */
  readonly moved?: string | undefined;
  /** The last move of it the host knows (`StateRecord.moveID`), which a person may have answered: what a window compares. */
  readonly latest?: string | undefined;
  /** What the host knows of the move that waits (`StateRecord.moveCause`). */
  readonly cause?: string | undefined;
  /** The host's word for what it reaches (`StateRecord.reaches`), for the sentences of a move: a cluster where it says none. */
  readonly reaches?: string | undefined;
  /** A word and role in the place of the state's: of one that moved. */
  readonly face?: StateFace | undefined;
  /** What this window still has to tell of a move, until its person dismisses it: no page of the connection is drawn meanwhile. It stays when another window reconnected. */
  readonly notice?: MoveNotice | undefined;
};

/** A move of a connection, as a window tells it: the address or the account it had and the one it has, where its plugin says one (`systemOf`), and whether a draft was discarded for it. */
export type MoveNotice = {
  readonly id: string;
  readonly from?: string | undefined;
  readonly to?: string | undefined;
  readonly discarded?: true | undefined;
  /** It took the place of a notice that nobody had answered, and its names may not tell it from that one. */
  readonly again?: true | undefined;
  /** `HostConnection.cause` as it was when the move was last read waiting. */
  readonly cause?: string | undefined;
};

/** How a start ended. */
export type ConnectOutcome =
  | { readonly status: 'connected' }
  /** `moved`: nothing was asked of the host, the connection waits for a person (`HostConnection.moved`). `cancelled`: a person took the start back, and there is nothing to tell them. */
  | {
      readonly status: 'failed';
      readonly state: Exclude<ConnectionState, 'connected' | 'connecting' | 'disconnected'>;
      readonly reason: string;
      readonly moved?: true | undefined;
      readonly cancelled?: true | undefined;
    };

/** The word and the role a state is drawn with (`words.ts`). */
export type StateFace = { readonly role: StatusRole; readonly word: string };

/** The state of the window's connections. */
export type ConnectionsState = {
  /** A read has finished, whether it worked or not. Until then the list is empty because nothing was asked, not because there is nothing. */
  readonly loaded: boolean;
  /** The plugins whose connections the last read that worked said, also those that have none. What is said of no other plugin is not known: one that starts, or whose list the host could not read, is not among them. The same set until it changes. */
  readonly read: ReadonlySet<string>;
  /** The plugins whose first list the host does not have yet: they have no row, and that is no word of what they have (`isReading`). Absent: none. */
  readonly reading?: readonly string[] | undefined;
  /** The last read failed. The list is what the last read that worked said (empty before one). */
  readonly failed: boolean;
  /** Every plugin's connections as the host said them, sorted by plugin id, then name, then key, with a start of this window that is running shown as connecting. The same array until something in it changes. */
  readonly connections: readonly HostConnection[];
  /** The connections that left the list and that something open still names, with their labels. Absent: none. */
  readonly gone?: readonly Labelled[] | undefined;
};

/** What a page below the plugin host reads of the connections store (`ConnectionsStore`). */
export type ConnectionsRead = {
  /** The state. The same object until something in it changes. */
  readonly getSnapshot: () => ConnectionsState;
  /** Called after every change of the state. Answers the function that stops it. */
  readonly subscribe: (listener: () => void) => () => void;
  /** Reads the host's list now. Never rejects. */
  readonly refresh: () => Promise<void>;
};
