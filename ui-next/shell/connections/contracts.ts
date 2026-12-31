import type { ConnectionsState, ConnectOutcome, ConnectionBusy, HostConnection } from './types';
import type { PluginEntry } from '../../plugins/loader/pluginStore';
import type { TabRoute } from '../core/tabs';
import type { ReactElement } from 'react';
import type { ConnectionVerbResultV1 } from '@omniviewdev/runtime/ui/pages/v1';
import type { TabsStore, TabId } from '..';
import type { PluginSource } from '../../plugins/loader/pluginSource';
import type { PanelStore } from '../core/panel';
import type { IconName, ButtonTone, ConfirmSubject, MenuItem } from '@omniviewdev/kit';
import type { RailBadgeSource } from '../hostPages';
import type { NamedKey } from '../organization/environment';
import type {
  OrganizationStore,
  EnvironmentSource,
  Cards,
  Folders,
} from '../organization/contracts';

export type ConnectionsStore = {
  /** The state. The same object until something in it changes. */
  readonly getSnapshot: () => ConnectionsState;
  /** Called after every change of the state, and never for a read or a start that changed nothing. Answers the function that stops it. */
  readonly subscribe: (listener: () => void) => () => void;
  /** What is open changed (`ConnectionsStoreOptions.named`): the labels follow. */
  readonly relabel: () => void;
  /** Reads the host's list now. Calls that overlap share one read, unless the host changed after it began. Never rejects: a read that failed is `failed: true`. */
  readonly refresh: () => Promise<void>;
  /**
   * Starts a connection of a plugin by its key. A connection that is listed and connected is not started: the answer is `connected`. Otherwise it is `connecting` at once, and the answer comes after the host ended the
   * start AND the list was read again, so whoever routes on it finds the state current. The answer is what the start came to (a failure carries its class and one line that is safe to show); what the connection is afterwards is what
   * the list says, and the store keeps nothing of a failed start of its own. Calls for the same connection that overlap share one start. A connection that a verb holds is not started: the answer is a failure that says so. Never rejects.
   */
  readonly connect: (plugin: string, key: string) => Promise<ConnectOutcome>;
  /**
   * `connect` for a start that no person pressed for: the plain start, which the host refuses while a person's disconnect holds, and no sign-in after it, so that nothing opens by itself. A press that comes while it runs starts after it.
   */
  readonly startUnasked: (plugin: string, key: string) => Promise<ConnectOutcome>;
  /** `connect`, for a press that says so: a connection whose login is not done yet is started anew too. The host ends that login first. */
  readonly startOver: (plugin: string, key: string) => Promise<ConnectOutcome>;
  /** Takes back a start under way. The host ends one that runs, in every window, and holds the connection as a disconnect does. One that goes on says why as its `reason`. */
  readonly cancel: (plugin: string, key: string) => Promise<void>;
  /** What this window keeps of the connections that moved: none until the host says one has (`moves.ts`, loaded then). */
  readonly moves: () => Moves | undefined;
  /** Calls `run` with it when it is made, before the window is told of the first move. */
  readonly onMoves: (run: (moves: Moves) => void) => void;
  /**
   * Holds a connection for a verb (`busy`): it is listed with what the verb is doing and nothing else runs on it, until `release`, which reads the list again and only then lets go. Not held, and told why in a sentence: the connection
   * is not listed, another verb holds it, or it is connecting.
   */
  readonly hold: (plugin: string, key: string, busy: Exclude<ConnectionBusy, 'connecting'>) => Hold;
  /**
   * Asks the plugin's backend to load its connections again (`LoadConnections`) and then reads the host's list. Calls for the same plugin that overlap share one. Never rejects: a load that failed is `failed: true` (the host clears the
   * plugin's list for one that the plugin failed, and a list with nothing in it must not pass for a plugin with no connections; it keeps the list where it gave up waiting), until the next read that lands.
   */
  readonly reload: (plugin: string) => Promise<void>;
  /** Reads the host's list again after a change of this window's own that is none of a start, a hold or a load (a rename, `verbs.ts`): a read that began before it is not shared, so the list the call waits for saw it. Never rejects. */
  readonly changed: () => Promise<void>;
  /**
   * Keeps the window in step with the host while it lives: reads once, follows `connection/status` and the sync of each plugin `plugins` lists, and reads again 100 ms after the first event of a burst; a plugin that comes after the attach is followed when `onPlugins` says
   * so, and the list is read once more for it. Answers the function that undoes it: nothing is followed or scheduled afterwards and a read in flight changes nothing. Attached twice, one set of events stays until both are undone.
   */
  readonly attach: () => () => void;
};

// What the window knows of the connections of every plugin (HM1), and what it does to learn more: one list, read from the host, with a start of this window that is running shown as connecting. Framework-free, like `pluginStore.ts`:
// React reads it through `useSyncExternalStore` (`getSnapshot` is the same object until something in it changes), and the host is injected (`ConnectionsApi`), so the rules here are tests with no runtime and no host.
//
// THE LIST is what the last read that worked said (`GetAllConnectionStates`: a readiness word and the host's error for each connection of each plugin), sorted by plugin, then by name, then by key. A window that
// has never read has an empty list and `loaded: false`, so an empty window is never mistaken for a plugin with no connections; a read that failed keeps the list and says `failed: true`.
//
// READS. A read that is asked for while another is in flight shares it, unless the host has changed since that one began (an event was heard, or a start of this window ended): a read that began before the change may
// not have seen it, so the next is a new one. Two reads can then be in flight, and the one that began first never overwrites what the one that began last has already said (the generation counter).
//
// STARTS. `connect` marks the connection `connecting` at once and keeps the mark until the read that follows the start has landed, whether the start worked or failed, so a list never goes back to the state it had before the
// start in between. The store keeps no memory of a failed start: the host does (its list says FAILED, with its own `readinessError`, the public form of why, and `connection/status` tells every window that something changed),
// so a connection is what the last list said, whichever window made the start, and a list that says something else the next time is believed. The one thing that comes from the start itself is the answer of `connect`: its
// rejection (or the status it answered) is worded for the caller, given to it and not stored.
//
// HOLDS. A verb that is not a start (a check, a stop, a removal: `verbs.ts`) holds the connection while it runs: the list says what it is doing (`busy`) and every other verb on the connection, a start included, is refused with a
// sentence until it is over, so a connection is never started while it is stopped, nor stopped while it is removed. A hold is let go like a start's mark, after the read that follows the verb has landed. A connection that is connecting, here
// or in another window, is never held: the verbs are refused for it, and `cancel` ends its start.
//
// EVENTS. `attach` keeps the window in step with the host while it lives: the host says that something changed (`connection/status`, and `<plugin>/connection/sync` for each plugin), not what, so every event
// asks for a read, and a burst of them asks for one, 100 ms after the first.

/** What `hold` answers: the connection is held until `release`, or the sentence of why it is not. */
export type Hold =
  | { readonly ok: true; readonly release: () => Promise<void> }
  | { readonly ok: false; readonly reason: string };

/** What a window has of the connections that moved. */
export type Moves = {
  /** A read of the host's list, with what this window has to tell of each connection laid on it. */
  readonly note: (
    answer: readonly HostConnection[],
    previous: readonly HostConnection[],
  ) => readonly HostConnection[];
  /** This window's person dismisses the notice of a move that was answered. Nothing happens while the host still waits. */
  readonly dismiss: (plugin: string, key: string) => void;
  /** A person's Reconnect: the answer about the move they were shown, then this window's notice of that move goes and it connects. Rejects when the host refuses the answer. */
  readonly reconnect: (plugin: string, key: string, move: string) => Promise<ConnectOutcome>;
  /** Why a start of `entry` is not asked of the host: nothing unless it waits for a person. */
  readonly refusal: (entry: HostConnection | undefined) => ConnectOutcome | undefined;
  /** What stands in the place of the page at `route`; nothing for a page that is drawn. The very same element while its connection does not change. */
  readonly page: (
    entries: readonly PluginEntry[],
    known: ConnectionsState,
    route: TabRoute,
  ) => ReactElement | undefined;
  /** The question a plugin's Connect of a connection that waits asks, of `entry` as the store has it; nothing for another. */
  readonly ask: (
    questions: Questions,
    entry: HostConnection | undefined,
  ) => Promise<ConnectionVerbResultV1> | undefined;
  /**
   * Takes the window's tabs off the objects of a connection that moved: when this window first hears of it, and then whatever is opened while the notice stands, so that no tab, history or saved session of it names one when the notice is
   * dismissed.
   */
  readonly watch: (
    store: ConnectionsStore,
    tabs: TabsStore,
    plugins: PluginSource,
    panel?: Pick<PanelStore, 'sayMoved'>,
  ) => void;
};

export type Questions = {
  /** The question on screen, or none. The same object until something in it changes. */
  readonly getSnapshot: () => OpenQuestion | null;
  readonly subscribe: (listener: () => void) => () => void;
  /**
   * Puts the question on screen and answers when the person is done with it: `{ ok: true }` when the operation they confirmed worked, its failure when it did not and they left, `cancelled` when they said no, and a refusal when a
   * question is already open. `run` is the operation; it never rejects.
   */
  readonly ask: (
    question: Question,
    run: (checked: boolean) => Promise<ConnectionVerbResultV1>,
  ) => Promise<ConnectionVerbResultV1>;
  /** The person checked or unchecked the option of the question that is open. Nothing happens when no question is open or the operation is running. */
  readonly setChecked: (checked: boolean) => void;
  /** The person said yes: the operation runs, with the dialog busy and what the option says. Nothing happens when no question is open or the operation is running already. */
  readonly confirm: () => void;
  /** The person said no, or left (Cancel, Close, Escape). */
  readonly cancel: () => void;
};

/** The question on screen: what it says, whether the operation the person confirmed is running, whether its option is checked, and why the last try failed. `id` is new for each question, so a dialog that is shown again starts clean. */
export type OpenQuestion = Question & {
  readonly id: number;
  readonly busy: boolean;
  readonly checked: boolean;
  readonly error: string | undefined;
};

/** What the dialog says: the verb phrase, who it is about, what happens in one line, and the verb. */
export type Question = {
  readonly title: string;
  readonly icon: IconName;
  readonly tone: ButtonTone;
  readonly subject: ConfirmSubject;
  /** The connection that it is about, whose environment the dialog says. */
  readonly of: NamedKey;
  readonly message: string;
  /** How many of the tabs it reaches hold unsaved changes: drawn as a mark under the message. */
  readonly unsaved?: number | undefined;
  readonly confirmLabel: string;
  readonly option?: QuestionOption | undefined;
};

// The question a verb on a connection asks the person before it runs (KL4): a disconnect, which stops what is open on the connection, and a removal. The HOST asks it, in its own dialog (`ConnectionQuestion.tsx`, the kit's
// `ConfirmDialog`), and never the plugin: a verb of `context.connections` that needs an answer opens this question and does nothing until the person says yes, so no plugin can run it without. Framework-free, like the rest of this
// directory: React reads the one question that is open through `useSyncExternalStore`, and every rule here is a test with no React.
//
// ONE QUESTION AT A TIME: the dialog is modal, so a second one asked while it is open is refused in words. THE ANSWER of `ask` is what the person's choice came to: a no is `cancelled`; a yes runs the operation INSIDE the dialog (the
// kit's `busy`), and when it fails the dialog stays open with the reason (the kit's `error`) for the person to try again or leave. A person who leaves after a failure answers with that failure, since the operation was tried; one who
// leaves while it runs leaves it running, and the answer is what it comes to.

/** An option of a question that changes what a yes does: the history a removal may clear too. It is a checkbox of the dialog, unchecked until the person checks it (a removal alone is the default, and a deletion that cannot be undone is a choice), and what it does is a line under it. It is not a consent: the verb runs either way. */
export type QuestionOption = { readonly label: string; readonly detail: string };

export type ConnectionActions = {
  /**
   * The tab goes to another connection of its plugin. Resolves when it has, or when it could not. A later choice for the same tab supersedes this one: the earlier answers `ok` and changes nothing.
   * `seen` answers whether the list the choice was made in is still open to say why the start failed: where it is not, a notice does, and a notice says every other refusal, which that list knows nothing of. Without it the caller says what this answers.
   */
  readonly switchTab: (tab: TabId, key: string, seen?: () => boolean) => Promise<ActionResult>;
  /** The change of connection that a tab waits for: the key it goes to, while the person has not left the page it was asked on. */
  readonly pending: {
    readonly of: (tab: TabId) => string | undefined;
    readonly subscribe: (listener: () => void) => () => void;
  };
  /** The plugin's first page in the connection, opened in a tab by the open model. */
  readonly go: (plugin: string, key: string, options: OpenOptions) => Promise<ActionResult>;
  /** The palette's row: the tab on screen goes there when it is the plugin's, else a tab opens. */
  readonly goOrSwitch: (plugin: string, key: string) => Promise<ActionResult>;
};

/** What an action came to: done, or why not, in a sentence a person reads (the palette says it, the picker's row already says what the store knows). */
export type ActionResult =
  | { readonly ok: true }
  | {
      readonly ok: false;
      readonly reason: string;
      readonly cancelled?: true;
      /** A notice said it. */ readonly told?: true;
    };

export type OpenOptions = NonNullable<Parameters<TabsStore['open']>[1]>;

export type SignInsStore = {
  /** The sign-in the dialog shows (the first that is under way), or none. The same object until it changes. */
  readonly getSnapshot: () => SignInPrompt | null;
  readonly subscribe: (listener: () => void) => () => void;
  /** Follows what the host says of sign-ins while the window lives; answers the function that stops, which forgets them. */
  readonly attach: () => () => void;
  /** Opens the page of the sign-in on screen again, through the host's opener. */
  readonly open: () => void;
  /** Ends the sign-in on screen: the host cancels it, in every window, and the dialog goes at once. */
  readonly cancel: () => void;
};

/** A sign-in as the host told it: what the dialog draws. */
export type SignInPrompt = {
  /** The host's id of the sign-in, which cancels it. */
  readonly id: string;
  readonly plugin: string;
  /** The connection's key. */
  readonly key: string;
  /** The page the person approves the sign-in at: always `https:`. */
  readonly address: string;
  /** The code that the page shows, or asks for. */
  readonly code: string;
  /** The page already carries the code: the person compares it with the page. Otherwise they type it there. */
  readonly codeInAddress: boolean;
  /** The host opened the page in the system's browser. */
  readonly opened: boolean;
};

export type IdentityEdits = {
  readonly looks: ConnectionLooksApi;
  readonly open: (plugin: string, key: string) => void;
  /** Closes the editor of this connection; one that is open for another stays. */
  readonly close: (plugin: string, key: string) => void;
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => EditedConnection | null;
};

/** The host's calls about looks. They are the host's own and are given to no plugin. */
export type ConnectionLooksApi = {
  /** `name` is the name the default is asked for; empty asks for the one the connection's source gave it. */
  readonly read: (plugin: string, key: string, name: string) => Promise<ConnectionLookState>;
  /** Saves all of a change, or nothing of it. Answers `null` once it is saved, and the name and the look as they are now where another window changed it meanwhile: nothing is saved then. */
  readonly save: (
    plugin: string,
    key: string,
    change: IdentityChange,
  ) => Promise<ConnectionLookState | null>;
  /** Takes a colour that a plugin kept for a connection, where the person chose none (`ConnectionsHostV1.offerTone`). */
  readonly offerTone: (plugin: string, key: string, tone: LookTone) => Promise<unknown>;
  /** Stores an image (base64) and answers its id and address. The host decodes and draws it anew. */
  readonly put: (
    name: string,
    base64: string,
  ) => Promise<{ readonly id: string; readonly src: string }>;
};

/** The connection the editor is open for. */
export type EditedConnection = { readonly plugin: string; readonly key: string };

export type ConnectionLookState = {
  /** The name a person gave the connection; empty or absent: none. */
  readonly name?: string | undefined;
  readonly look: ConnectionLook;
  /** The address of the image of `look`. */
  readonly src?: string | undefined;
  /** How the connection is drawn with nothing chosen, under the name that was asked about. */
  readonly default: LookStyle;
  /** Another for every other `look`: a change says which one it replaces. */
  readonly revision: string;
};

/** What a person changed. A member that is absent was not changed, and stays as it is now, whoever changed it. */
export type IdentityChange = {
  /** Empty: the connection has its own name back. */
  readonly name?: string | undefined;
  /** The name that `name` replaces, empty for the connection's own. */
  readonly was?: string | undefined;
  readonly look?: ConnectionLook | undefined;
  /** That of the look that `look` replaces. */
  readonly revision: string;
};

export type LookTone = 'blue' | 'purple' | 'teal' | 'pink' | 'neutral' | 'orange' | 'green' | 'red';

/** What a person chose for a connection, as the host keeps it: letters, a glyph or an image, one of them at most, and a colour. What is absent was not chosen. `mask`: the image is a glyph of the person's own. */
export type ConnectionLook = {
  readonly letters?: string | undefined;
  readonly icon?: string | undefined;
  readonly asset?: string | undefined;
  readonly mask?: boolean | undefined;
  readonly tone?: LookTone | undefined;
};

/** How something is drawn, as the kit's `Avatar` takes it. */
export type LookStyle = {
  readonly letters?: string | undefined;
  readonly icon?: string | undefined;
  readonly src?: string | undefined;
  readonly mode?: 'mask' | 'image' | undefined;
  readonly tone?: LookTone | undefined;
};

/** What the window has to know and do about the connections of its plugins: the store (what they are and where they stand), the organization (what a person said of them, and which were opened last: the host's) and the actions (what choosing one does). Absent from a window with no connection API (a test of another part). */
export type HostConnections = {
  readonly store: ConnectionsStore;
  /** Absent: the host has none (a test of another part). */
  readonly organization?: OrganizationStore | undefined;
  /** What the environment of each connection is, for whoever draws one. */
  readonly environments?: EnvironmentSource | undefined;
  /** Takes a connection that is not listed off Home, and tells the person, who can undo it. */
  readonly removeFromHome?: ((plugin: string, key: string, name: string) => void) | undefined;
  /** Asks the person, and then disconnects the connection. Absent: nothing here can. */
  readonly disconnect?: ((plugin: string, key: string) => void) | undefined;
  /** What the person says of each connection, and where it is edited. Absent: nothing can be said. */
  readonly cards?: Cards | undefined;
  /** What the person does to the folders of the host. Absent: nothing can be done. */
  readonly folders?: Folders | undefined;
  readonly actions: ConnectionActions;
  /** The items of a folder's menu that open its connections in one list. Absent: the window has no such lists. */
  readonly folderItems?: ((folder: string) => readonly MenuItem[]) | undefined;
  /** The sign-ins the host runs for the connections, which the window's dialog shows (`SignInPrompt`). */
  readonly signIns?: SignInsStore | undefined;
  /** What the Credentials page counts that needs a person, for Home. Absent: nothing counts it. */
  readonly credentials?: RailBadgeSource | undefined;
  /** The editor of how a connection looks. Absent: the host keeps no looks. */
  readonly identity?: IdentityEdits | undefined;
};
