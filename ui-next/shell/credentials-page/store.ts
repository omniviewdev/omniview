import { parseAppError } from '@omniviewdev/runtime/ui/v2';
import type { ConnectionsRead } from '../../plugins/host/connections/types';
import type { ConnectionsState } from '../../plugins/host/connections/types';
import { faceOf } from '../../plugins/host/connections/words';
import { declaredOf, plainOf, savedOutcome, type Declared } from './core/entry';
import { failureOf } from './core/errors';
import { bodyOf, type Body } from './core/body';
import { outcomeOf, type Replaced, type Verb } from './core/bindings';
import { panelOf, rowsOfAll } from './core/model';
import {
  askedOutcome,
  candidatesOf,
  createdOutcome,
  issuersOf,
  refusedAskOutcome,
  type CandidateFacts,
  type IssuerFacts,
} from './core/issuers';
import {
  deletedAfterRead,
  endedLeases,
  holdingIssued,
  isNothing,
  nextLeaseEnd,
  NOTHING,
  undecidedIssuers,
  wantsAfter,
  type Occurrence,
  type Wants,
} from './core/plan';
import { NO_WORDS, presentationOf, type Presentation } from './core/presentation';
import {
  bindAnswerOf,
  bindingsOf,
  credentialsOf,
  pluginsOf,
  resetLossOf,
  revocationsOf,
  statusOf,
} from './core/read';
import { canReset, type ResetOutcome } from './core/reset';
import type { RevocationFacts } from './core/revocations';
import { BOUNDS, keyOf, plain } from './core/text';
import type {
  ApplyMode,
  ChangeOutcome,
  ConnectionChoice,
  ConnectionName,
  ConnectionNames,
  CredentialEvent,
  CredentialPlugin,
  CredentialsClient,
  Failure,
  PluginFacts,
  PluginProblem,
  ResetLoss,
  Row,
  StorePanel,
  StoreStatus,
  WireBindingResult,
  WireIssuedRequest,
} from './core/types';

// What the Credentials page holds: what the host said of the store and of every credential-capable plugin's credentials and bindings, what the person chose to see, and what is being read. A framework-free store over the credential service's seam
// (`CredentialsClient`) and the window's connections, so that the page costs nothing while it is not on screen.
//
// IT LISTENS ONLY WHILE SOMEBODY LISTENS TO IT (a page that is hidden holds no subscription: React releases its effects). The first listener subscribes to the host's events, the inventory and the connections, and reads everything; the last one removes them all, cancels
// what is pending and clears its timers, and what was read stays, so a page shown again has its rows at once while it reads again. There is no poll and no read on focus: the page reads when it is shown, when a person asks (`refresh`, `retry`), when the host
// says something changed (the events, 100 ms after the first of a burst, as the connection store reads) and when a lease it shows ends (`watchEnd`: one timer, for the nearest end).
//
// READS ARE SERIAL AND CAN BE GIVEN UP. A read of the credentials may raise the keychain's prompt, which holds the store's lock for as long as the person takes: the status, every other plugin's reads and the start of a connection wait behind it. So one call is pending at a time, a
// call that is pending for `WAIT_MS` says so (`waiting`, and the page offers to stop waiting: `cancel`), and nothing retries by itself. The lists are read only while the store is usable, or when a person asks and the store says that trying again can help (it is the list that
// raises the prompt that unlocks a store that is locked).

/** The window's connections, as far as the page reads them: what they are called and where they stand. The window keeps them current from the host's events; the page asks for a read when it is shown and when a person refreshes, so that what a hidden page missed is not shown. */
export type ConnectionSource = ConnectionsRead;

/** Runs `run` after `ms` milliseconds; answers the function that cancels it. */
export type Schedule = (run: () => void, ms: number) => () => void;

const timeout: Schedule = (run, ms) => {
  const handle = setTimeout(run, ms);
  return () => {
    clearTimeout(handle);
  };
};

/** Hears that the window was shown again: calls the listener each time it is, and answers the function that stops. */
export type Shown = (listener: () => void) => () => void;

/** The document's `visibilitychange`, when it says visible: the window was hidden (minimised, occluded, suspended) and is on the screen again. The focus is no part of it. */
const documentShown: Shown = (listener) => {
  const hear = (): void => {
    if (document.visibilityState === 'visible') {
      listener();
    }
  };

  document.addEventListener('visibilitychange', hear);
  return () => {
    document.removeEventListener('visibilitychange', hear);
  };
};

/** How long a burst of events is gathered before the one read it asks for, as the connection store does. */
export const COALESCE_MS = 100;

/** How long a read may be pending before the page says it is waiting (a keychain's prompt takes as long as the person takes; a read that is quick never says it). */
export const WAIT_MS = 750;

/** How long after the end of a lease the page asks the host again: a lease the host made again, or one it ended, at that very instant has been told by then, and the instant the host counts is not the page's to the millisecond. */
export const END_SLACK_MS = 1000;

/** What the page holds of the leases of the issuers that revoke: the list as it was read (newest first), whether a read ended well, whether the last one failed (what is held is then what the page had, which may be out of date, or nothing), and the window's clock, which a dialog counts what can still be valid against. */
export type Revocations = {
  readonly entries: readonly RevocationFacts[];
  readonly read: boolean;
  readonly failed: boolean;
  readonly now: () => number;
};

export type CredentialsSnapshot = {
  /** The first read has ended, whatever it came to. Until then there is nothing to say of the credentials, and the page says it is loading. */
  readonly loaded: boolean;
  /** The list of credential-capable plugins: not read yet, read, or its last read failed. */
  readonly inventory: 'loading' | 'ready' | 'failed';
  /** What the host said of the store: undefined until it has said it. */
  readonly status: StoreStatus | undefined;
  /** The store's state when it cannot be used: none while it is usable or not known. */
  readonly panel: StorePanel | undefined;
  /** What the main area is: the skeleton, the list, or one centred panel. */
  readonly body: Body;
  /** A reset a person confirmed is running now. */
  readonly resetting: boolean;
  /** How the last reset a person confirmed ended: it stays until a person asks for a read, or the page is shown again. */
  readonly reset: ResetOutcome | undefined;
  /** A person may reset now: the status is one that only a reset ends, or the reset they confirmed failed (it may be owed still). */
  readonly canReset: boolean;
  /** The last read of the status failed. */
  readonly statusFailed: boolean;
  /** A read is pending now. */
  readonly reading: boolean;
  /** A read has been pending for `WAIT_MS`: the keychain may be asking, and the person may stop waiting. */
  readonly waiting: boolean;
  /** A person stopped the read, so what is shown may be incomplete. */
  readonly cancelled: boolean;
  /** The events connection dropped and came back: what was told meanwhile is lost, and what is shown may be out of date. */
  readonly stale: boolean;
  /** The plugins whose lists could not be read, in the host's words, and a person's Retry for each. */
  readonly problems: readonly PluginProblem[];
  /** How many plugins declare the credential capability. */
  readonly plugins: number;
  /** What each credential-capable plugin's manifest says of its mark, for the plugins the window's plugin store does not list (a backend with no interface). */
  readonly declaredMarks: ReadonlyArray<{
    readonly id: string;
    readonly icon: string | undefined;
    readonly iconUrl: string | undefined;
  }>;
  /** The plugins that can be asked to keep a credential: running, and read without a problem. */
  readonly offering: ReadonlyArray<{ readonly id: string; readonly name: string }>;
  /** The connections the window lists for a plugin, by name, with whether each runs: what a person chooses among to bind a slot. */
  readonly connectionsOf: (plugin: string) => readonly ConnectionChoice[];
  /** What a plugin that runs declares, as the page read it with the inventory (and again for a plugin that is new): its types with their fields, and its slots with their words. None for a plugin that was not read, which did not answer or does not run. */
  readonly declared: (plugin: string) => Declared | undefined;
  /** Every plugin that runs has answered what it declares, so that one that has no slots is known to have none. A plugin that could not say is not one that declares nothing: it is asked again by the next read, and by `declareMissing`. */
  readonly declaredAll: boolean;
  /** The issuers the plugins declare, as the page read them (none until it has): the cards of the gallery that make an issued credential. */
  readonly issuers: readonly IssuerFacts[];
  /** What a type, a slot, an issuer and an input are called to a person: the words a plugin declares first, the page's own after. */
  readonly words: Presentation;
  /** The leases of the issuers that revoke, as the host's journal said at the last read. */
  readonly revocations: Revocations;
  /** Every row, in the order the list opens in: filtering and sorting are the list's. */
  readonly rows: readonly Row[];
  /** The row the detail shows: the one the person chose while it is there, else the first row, and none once the person closed the detail. */
  readonly selected: Row | undefined;
};

export type CredentialsStore = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => CredentialsSnapshot;
  /** A person asks to read everything again (Refresh): the status, then each plugin's credentials and bindings. A locked store is tried, which may raise the keychain's prompt. Resolves when the read is over, and never rejects. */
  readonly refresh: () => Promise<void>;
  /** The sheet that makes an issued credential needs what every plugin declares: a plugin that could not say when it was asked is asked once more as the sheet opens, by the read of the inventory and no more. Resolves when that read is over (at once when nothing is missing), and never rejects. */
  readonly declareMissing: () => Promise<void>;
  /** A person asks to read one plugin's credentials and bindings again (Retry). */
  readonly retry: (plugin: string) => void;
  /** A person stops waiting for what is pending, and what is wanted after it. Nothing is read again until somebody asks. */
  readonly cancel: () => void;
  /** A person confirmed the reset of the credential store (the page asks only through its dialog, and never for a store whose state a reset does not end, unless the reset a person confirmed failed). Erases every stored credential and binding, and reads everything again once it ended. Resolves when the reset ended, and never rejects: how it ended is `reset` of the snapshot. */
  readonly reset: () => Promise<void>;
  /** A person confirmed the deletion of a credential (the page asks only through its dialog). Resolves with `undefined` once the host removed it (the window says so in a short confirmation), and with one line of why not otherwise; never rejects. The plugin's credentials and bindings are read again at once. */
  readonly remove: (plugin: string, id: string) => Promise<string | undefined>;
  /** What the plugin lets a person enter: its types, with their fields. `undefined` when the host could not say; it never rejects. */
  readonly declared: (plugin: string) => Promise<Declared | undefined>;
  /** The values of the fields of a stored credential that its type declares no secret, as the host holds them now: what the form that replaces its material starts from. `undefined` when the host could not say (the form starts empty, as it does for a secret); it never rejects. */
  readonly plain: (plugin: string, id: string) => Promise<ReadonlyMap<string, string> | undefined>;
  /** A person confirmed a new credential (the page asks only through its form). Resolves with `undefined` once the host kept it (the window says so in a short confirmation), and with one line of why not otherwise; never rejects. What was sent is kept nowhere. */
  readonly create: (
    plugin: string,
    type: string,
    label: string,
    material: Readonly<Record<string, string>>,
  ) => Promise<string | undefined>;
  /** A person confirmed the replacement of everything a stored credential holds: the same answer as `create`. */
  readonly replace: (
    plugin: string,
    id: string,
    material: Readonly<Record<string, string>>,
  ) => Promise<string | undefined>;
  /** A person gave a credential another label: the same answer as `create`. */
  readonly rename: (plugin: string, id: string, label: string) => Promise<string | undefined>;
  /**
   * A person confirmed the binding of a slot of a connection to a credential of the plugin (the page asks only through its sheet). `expected` is the id of the credential the sheet showed the slot bound to (empty: none): the host is asked what the slot is bound to as the
   * person confirms, and a slot that is bound to another credential is NOT changed (another window changed it, and what the sheet said is stale): the answer is `moved`, with what it is bound to now. Otherwise the host's answer is the window's short confirmation (a bind
   * that took the slot off another credential names both), and the host's refusal is the answer `refused`, in the host's own words, for the sheet that asked. The plugin's credentials and bindings are read again either way. Resolves when the host has answered; never rejects. What was sent is kept nowhere.
   */
  readonly bind: (
    plugin: string,
    connection: string,
    slot: string,
    credential: string | Making,
    apply: ApplyMode,
    expected: string,
    signal?: AbortSignal,
  ) => Promise<Bound>;
  /** A person confirmed that a slot of a connection is bound to nothing: the same answers as `bind`. A damaged record of a connection's bindings is removed by it, whatever slot is given: `expected` is `undefined` for it, which has no slot to check. */
  readonly unbind: (
    plugin: string,
    connection: string,
    slot: string,
    apply: ApplyMode,
    expected: string | undefined,
  ) => Promise<Bound>;
  /** The host's suggestions for the unbound slots of a connection, as it answers them (`core/suggestions.ts` reads them). */
  readonly suggestions: CredentialsClient['suggestions'];
  /** The issuers the plugins that run declare, and whether the host serves each. `undefined` when the host could not say; it never rejects. */
  readonly issuers: () => Promise<readonly IssuerFacts[] | undefined>;
  /** What an issuer offers to make a credential of. It asks the issuer, which may take as long as the host's deadline of ten seconds: the signal gives the ask up. Never rejects; a failure is one line, the host's own words. */
  readonly candidates: (issuer: IssuerFacts, signal: AbortSignal) => Promise<CandidateAnswer>;
  /** A person confirmed the recipe of an issued credential for a plugin (the page asks only through its sheet). Resolves with `undefined` once the host kept it, and with one line of why not otherwise; never rejects. Once kept, the window says in a short confirmation that nothing is issued yet, the credential is the one on screen, and the plugin is read again. */
  readonly createIssued: (
    plugin: string,
    request: WireIssuedRequest,
  ) => Promise<string | undefined>;
  /** A person asked the host to ask the issuer again for a credential it stopped asking for. How it ended is the window's short confirmation: what the host answered, or its refusal, which the detail says where it was asked (there is no sheet) and the window says in a toast as well. Resolves when the host has answered, with `undefined` once it did and with the host's line of why not otherwise; never rejects. */
  readonly askAgain: (plugin: string, id: string) => Promise<string | undefined>;
  /** The person chose a credential to see. */
  readonly select: (key: string) => void;
  /** The person closed the detail: nothing is shown until another credential is chosen. */
  readonly dismiss: () => void;
};

/** What a change of a binding came to for the sheet that asked for it: `done` (the host answered: how it ended is the window's confirmation), `refused` (the host refused it, with its own sentence, which the sheet says) or `moved` (the slot is bound to another credential than the sheet showed, so nothing was changed; `now` is what it is bound to, undefined for nothing). */
export type Bound =
  | { readonly kind: 'done' }
  | { readonly kind: 'refused'; readonly text: string }
  | { readonly kind: 'moved'; readonly now: string | undefined };

const DONE: Bound = { kind: 'done' };

/** What `settle` is given back where the slot had moved: not an outcome, because nothing was changed. */
type Moved = { readonly moved: true; readonly now: string | undefined };

/** A credential that is still to be made: it makes it and answers its id, and makes none for a slot that is bound already. */
export type Making = (client: CredentialsClient) => Promise<string>;

/** What asking an issuer for its candidates came to. */
export type CandidateAnswer =
  | { readonly kind: 'ok'; readonly candidates: readonly CandidateFacts[] }
  | { readonly kind: 'failed'; readonly text: string }
  | { readonly kind: 'cancelled' };

export type CredentialsStoreDeps = {
  readonly client: CredentialsClient;
  readonly connections: ConnectionSource;
  /** Default: the platform's timers. */
  readonly schedule?: Schedule | undefined;
  /** Where the page hears that its window was shown again. Default: the document's visibility. */
  readonly shown?: Shown | undefined;
  /** The window's clock, in milliseconds since the epoch: what the page counts the end of a lease against. Default: `Date.now`. */
  readonly now?: (() => number) | undefined;
  /** Where the short confirmation of a change the host made goes: told once for each, with what it came to. Default: nowhere (a window with no toasts). */
  readonly announce?: ((outcome: ChangeOutcome) => void) | undefined;
};

const raw = (a: string, b: string): number => (a < b ? -1 : a > b ? 1 : 0);

/** By name as plain text (a machine's locale moves no row), then id. */
const byName = (
  a: { readonly name: string; readonly id: string },
  b: { readonly name: string; readonly id: string },
): number =>
  raw(a.name.toLowerCase(), b.name.toLowerCase()) || raw(a.name, b.name) || raw(a.id, b.id);

/** No connection of a plugin: the one empty list, so that a plugin with none is the same value each time. */
const NO_CHOICES: readonly ConnectionChoice[] = [];

/**
 * The window's connections as the page asks for them: by plugin and key, with the name a person reads (a connection's name is what a person or a plugin wrote, so it is cleaned like any other text), the word of where it stands and whether it runs (a change that
 * applies now restarts one that does), and by plugin, for a person to choose among. The key is what a binding is made by and what the two lists are matched by: it is never drawn.
 */
function namesOf(state: ConnectionsState): ConnectionNames {
  const byKey = new Map<string, ConnectionName>();
  const byPlugin = new Map<string, ConnectionChoice[]>();
  for (const connection of state.connections) {
    const name = plain(connection.name, BOUNDS.label);
    const connected = connection.state === 'connected';
    byKey.set(JSON.stringify([connection.plugin, connection.key]), {
      name,
      face: faceOf(connection),
      connected,
      code: connection.code,
    });
    byPlugin.set(connection.plugin, [
      ...(byPlugin.get(connection.plugin) ?? []),
      { key: connection.key, name, connected },
    ]);
  }

  return {
    loaded: state.loaded,
    find: (plugin, key) => byKey.get(JSON.stringify([plugin, key])),
    of: (plugin) => byPlugin.get(plugin) ?? NO_CHOICES,
  };
}

/** What one step of a read is: the list of plugins, the status and every plugin, the status alone, the leases that are revoked, or the lists of one plugin. */
type Step =
  | 'inventory'
  | 'all'
  | 'status'
  | 'revocations'
  | { readonly plugin: string; readonly credentials: boolean; readonly bindings: boolean };

const NO_IDS: ReadonlySet<string> = new Set<string>();

const NO_REVOCATIONS: readonly RevocationFacts[] = [];

export function createCredentialsStore({
  client,
  connections,
  schedule = timeout,
  shown = documentShown,
  now = Date.now,
  announce,
}: CredentialsStoreDeps): CredentialsStore {
  const listeners = new Set<() => void>();
  let status: StoreStatus | undefined;
  let statusFailed = false;
  let inventory: CredentialsSnapshot['inventory'] = 'loading';
  let plugins: readonly PluginFacts[] = [];
  /** The credential the person chose; `undefined`: none chosen yet (the first shows); `null`: the person closed the detail. */
  let selectedKey: string | null | undefined;
  /** Callers of `refresh` that wait for the read to end. */
  let waiters: Array<() => void> = [];
  let loaded = false;
  let reading = false;
  let waiting = false;
  let cancelled = false;
  let stale = false;
  // What each plugin that runs declares, the plugins asked by the read that is running, the plugins seen stopped since they were read, and the issuers the plugins declare: kept across reads, so that a plugin that stops keeps its words, and the words made of them (`presentation.ts`). A plugin that could not say is asked again by the next read, and so is one that runs again after it was stopped: a plugin that is loaded again may declare other things.
  let declaredBy: ReadonlyMap<string, Declared> = new Map();
  let declaredNow = new Set<string>();
  const restarted = new Set<string>();
  // The issuers that were read, by key: the host lists the issuers of the plugins that run, so a read that omits one (its plugin stopped) does not take its words away, and a recipe of it is still told by its titles.
  let issuerWords: ReadonlyMap<string, IssuerFacts> = new Map();
  // The issuers of the plugins that run, as the last read listed them: what can be chosen (the gallery's cards of issuers). Apart from the words above, which outlive them.
  let issuerList: readonly IssuerFacts[] = [];
  let issuersRead = false;
  let presentation: Presentation = NO_WORDS;
  let resetting = false;
  let reset: ResetOutcome | undefined;
  /** What that reset could not revoke, where the host said so. */
  let resetLoss: ResetLoss | undefined;
  /** A change of a binding is with the host now: one at a time. */
  let binding = false;
  let wants: Wants = NOTHING;
  let person = false;
  let listening = false;
  /** One for each time the store starts and stops listening: a read that began in another is no longer anyone's, and changes nothing. */
  let epoch = 0;
  let running = -1;
  let controller: AbortController | undefined;
  let stops: Array<() => void> = [];
  let stopTimer: (() => void) | undefined;
  let stopWaiting: (() => void) | undefined;
  /** The timer that asks the host again when the nearest lease the page shows ends, and the instant it was set for (`watchEnd`). */
  let stopEnd: (() => void) | undefined;
  let endAt: number | undefined;
  /** The instant the end timer last fired: the lease ends up to it were read for. */
  let handled: number | undefined;
  /** The credentials the page knows were deleted, as `keyOf(plugin, id)` (`deletedAfterRead`): an id is never made again, so they stay deleted until a reset. */
  let gone: ReadonlySet<string> = NO_IDS;
  /** The leases of the issuers that revoke, as the host's journal listed them: read with the credentials, and again when the host says an entry moved. */
  let revocations: readonly RevocationFacts[] = NO_REVOCATIONS;
  let revocationsRead = false;
  let revocationsFailed = false;
  let revision = 0;
  let cached: { readonly revision: number; readonly value: CredentialsSnapshot } | undefined;
  let named: { readonly state: ConnectionsState; readonly names: ConnectionNames } | undefined;

  const changed = (): void => {
    revision += 1;
    for (const listener of [...listeners]) {
      listener();
    }
  };

  /** Lets the callers of `refresh` go: the read they asked for is over, or nobody listens any more. */
  const release = (): void => {
    const held = waiters;
    waiters = [];
    for (const resolve of held) {
      resolve();
    }
  };

  const patch = (id: string, change: Partial<PluginFacts>): void => {
    plugins = plugins.map((plugin) => (plugin.id === id ? { ...plugin, ...change } : plugin));
  };

  const setPlugins = (list: readonly CredentialPlugin[]): void => {
    const held = new Map(plugins.map((plugin) => [plugin.id, plugin]));
    plugins = [...list].sort(byName).map((plugin) => {
      const before = held.get(plugin.id);
      return {
        id: plugin.id,
        name: plugin.name,
        running: plugin.running,
        builtin: plugin.builtin,
        icon: plugin.icon,
        iconUrl: plugin.iconUrl,
        credentials: before?.credentials,
        bindings: before?.bindings,
        damaged: before?.damaged ?? [],
        problem: before?.problem,
      };
    });
  };

  const unwatchEnd = (): void => {
    stopEnd?.();
    stopEnd = undefined;
    endAt = undefined;
  };

  /**
   * Asks the host again when the nearest lease the page shows ends. What the page holds of a lease is true until the instant the host said it is served until: at that instant the host has made another or ended it, and the page has heard so from its event, unless
   * that event did not reach it. One timer is held, for the nearest end after the instant the last timer fired (the instant the page first looked, before the first), and it is set again after each read, a failed one too: a lease that ended while another plugin was read is read for
   * as well, and an end that was read for is not set for again, so a lease the host still says is served after its end is read once, and not in a loop. A person who gave up waiting (`cancel`) stops it until the next read.
   */
  const watchEnd = (): void => {
    handled ??= now();
    const at = listening ? nextLeaseEnd(plugins, handled) : undefined;
    if (at === endAt) {
      return;
    }

    unwatchEnd();
    endAt = at;
    if (at === undefined) {
      return;
    }

    stopEnd = schedule(
      () => {
        stopEnd = undefined;
        endAt = undefined;
        const ended = endedLeases(plugins, now(), handled);
        handled = now();
        if (ended.length === 0) {
          watchEnd();
          return;
        }

        wants = { ...wants, credentials: new Set([...wants.credentials, ...ended]) };
        gather();
      },
      Math.max(at - now(), 0) + END_SLACK_MS,
    );
  };

  /** Waits for a call, and says that the page is waiting when the call has been pending for `WAIT_MS`. */
  const awaiting = async <T>(call: Promise<T>): Promise<T> => {
    stopWaiting = schedule(() => {
      waiting = true;
      changed();
    }, WAIT_MS);
    try {
      return await call;
    } finally {
      stopWaiting?.();
      stopWaiting = undefined;
      if (waiting) {
        waiting = false;
        changed();
      }
    }
  };

  /** What a rejection came to. A read that was cancelled leaves the page as it is, incomplete and saying so; a refusal of the store means its state may have changed, so the status is read again. */
  const refused = (error: unknown, run: number): Failure | undefined => {
    if (run !== epoch) {
      return undefined;
    }

    const failure = failureOf(parseAppError(error));
    if (failure.kind === 'cancelled') {
      cancelled = true;
      wants = NOTHING;
      changed();
    }

    return failure;
  };

  const readStatus = async (run: number, signal: AbortSignal): Promise<StoreStatus | undefined> => {
    try {
      const next = statusOf(await awaiting(client.status(signal)));
      if (run !== epoch) {
        return undefined;
      }

      status = next;

      statusFailed = false;
      changed();
      return next;
    } catch (error) {
      const failure = refused(error, run);
      if (failure !== undefined && failure.kind !== 'cancelled') {
        statusFailed = true;
        changed();
      }

      return undefined;
    }
  };

  /** The connections of a plugin whose record of bindings fails authentication: the list of every connection cannot name one, so each connection the window lists for the plugin is asked. */
  const damagedOf = async (
    plugin: string,
    run: number,
    signal: AbortSignal,
  ): Promise<readonly string[]> => {
    const found: string[] = [];
    for (const connection of connections
      .getSnapshot()
      .connections.filter((candidate) => candidate.plugin === plugin)) {
      try {
        const own = bindingsOf(await awaiting(client.bindings(plugin, connection.key, signal)));
        if (run !== epoch) {
          return found;
        }

        if (own.some((binding) => binding.damaged)) {
          found.push(connection.key);
        }
      } catch (error) {
        // A connection that could not be asked leaves its record unnamed. Only a person's stop ends the read.
        if (refused(error, run)?.kind === 'cancelled') {
          return found;
        }
      }
    }

    return found;
  };

  /**
   * The leases of the issuers that revoke, from the host's journal: one list for the whole store, read where the store can be read and never to raise the keychain's prompt. A read that failed leaves what the page held and says so (a card that drew nothing would say there is
   * nothing to revoke), and a refusal of the store reads its status, as the lists of a plugin do.
   */
  const readRevocations = async (run: number, signal: AbortSignal): Promise<void> => {
    try {
      const entries = revocationsOf(await awaiting(client.revocations(signal)));
      if (run !== epoch) {
        return;
      }

      revocations = entries;
      revocationsRead = true;
      revocationsFailed = false;
      changed();
    } catch (error) {
      const failure = refused(error, run);
      if (failure !== undefined && failure.kind !== 'cancelled') {
        revocationsFailed = true;
        if (failure.kind === 'store') {
          wants = { ...wants, status: true };
        }

        changed();
      }
    }
  };

  /** One plugin's credentials, then its bindings. A refusal of the credentials leaves the bindings (the same cause would refuse them); the plugins after it are read all the same. */
  const readPlugin = async (
    plugin: string,
    want: { readonly credentials: boolean; readonly bindings: boolean },
    run: number,
    signal: AbortSignal,
  ): Promise<void> => {
    if (want.credentials) {
      try {
        const credentials = credentialsOf(await awaiting(client.credentials(plugin, signal)));
        if (run !== epoch) {
          return;
        }

        patch(plugin, { credentials, problem: undefined });
        gone = deletedAfterRead(plugins, plugin, gone);
        watchEnd();
        changed();
      } catch (error) {
        const failure = refused(error, run);
        if (failure !== undefined && failure.kind !== 'cancelled') {
          patch(plugin, { problem: { kind: failure.kind, text: failure.text } });
          if (failure.kind === 'store') {
            wants = { ...wants, status: true };
          }

          watchEnd();
          changed();
        }

        return;
      }
    }

    if (want.bindings) {
      try {
        const bindings = bindingsOf(await awaiting(client.bindings(plugin, '', signal)));
        if (run !== epoch) {
          return;
        }

        const damaged = bindings.some((binding) => binding.damaged)
          ? await damagedOf(plugin, run, signal)
          : [];
        if (run !== epoch) {
          return;
        }

        patch(plugin, { bindings, damaged, problem: undefined });
        changed();
      } catch (error) {
        const failure = refused(error, run);
        if (failure !== undefined && failure.kind !== 'cancelled') {
          patch(plugin, { problem: { kind: failure.kind, text: failure.text } });
          if (failure.kind === 'store') {
            wants = { ...wants, status: true };
          }

          changed();
        }
      }
    }
  };

  /**
   * What the plugins that run declare, for each that has not answered, and the issuers the plugins declare: the words of the page (`presentation.ts`). What a plugin declares does not change while it runs, so a read that comes again (the window shown again, a reset) asks
   * for what is missing and no more: a plugin that could not say, and a plugin that runs again after it was seen stopped. What could not be read leaves what the page had, and a person is told nothing of it: the words are not what a person came for, and a title the page does not have is its own word or the id.
   */
  const readDeclared = async (run: number, signal: AbortSignal): Promise<void> => {
    for (const plugin of plugins) {
      if (!plugin.running && declaredBy.has(plugin.id)) {
        restarted.add(plugin.id);
      }
    }

    const missing = plugins
      .filter(
        (plugin) =>
          plugin.running &&
          (!declaredBy.has(plugin.id) || restarted.has(plugin.id)) &&
          !declaredNow.has(plugin.id),
      )
      .map(({ id }) => id);
    if (missing.length === 0 && issuersRead) {
      return;
    }

    declaredNow = new Set([...declaredNow, ...missing]);

    // One wait for every call (they are concurrent, and one wait is one timer): a plugin that does not answer is a page that is waiting, with the way to stop it.
    const [read, issued] = await awaiting(
      Promise.all([
        Promise.all(
          missing.map(async (id): Promise<readonly [string, Declared | undefined]> => {
            try {
              return [id, declaredOf(await client.declarations(id, signal))];
            } catch {
              return [id, undefined];
            }
          }),
        ),
        client.issuers(signal).then(issuersOf, () => undefined),
      ]),
    );
    if (run !== epoch) {
      return;
    }

    if (signal.aborted) {
      // A person stopped waiting while it was asked: the calls that ended with the stop are no failure to be silent about, and the read is stopped as any other is.
      cancelled = true;
      changed();
      return;
    }

    const next = new Map(declaredBy);
    for (const [id, found] of read) {
      if (found !== undefined) {
        next.set(id, found);
        restarted.delete(id);
      }
    }

    declaredBy = next;
    issuersRead = issuersRead || issued !== undefined;
    issuerList = issued ?? issuerList;
    issuerWords = new Map([
      ...issuerWords,
      ...(issued ?? []).map((issuer): [string, IssuerFacts] => [issuer.key, issuer]),
    ]);
    presentation = presentationOf(declaredBy, [...issuerWords.values()]);
    changed();
  };

  /** The status, then each plugin's lists when the store can be read: usable, or locked and a person asked (the list is what raises the prompt that unlocks it). */
  const readAll = async (run: number, signal: AbortSignal): Promise<void> => {
    const now = await readStatus(run, signal);
    if (now === undefined) {
      return;
    }

    if (now.usable || (person && now.recovery === 'retry')) {
      await readDeclared(run, signal);
      for (const plugin of plugins.map(({ id }) => id)) {
        if (run !== epoch || signal.aborted) {
          return;
        }

        await readPlugin(plugin, { credentials: true, bindings: true }, run, signal);
      }

      if (run === epoch && !signal.aborted && status?.usable === true) {
        await readRevocations(run, signal);
      }

      if (run === epoch && !signal.aborted) {
        // Every list was asked for again and answered, so what a person stopped waiting for is no longer missing, and the notice of the stop goes. A read nobody asked for never raises the keychain's prompt (`person` is false): a locked store is read for its status alone.
        cancelled = false;
      }

      if (!now.usable && run === epoch && !signal.aborted) {
        // The lists may have unlocked it, and the host told the window when its state moved: the status is the one thing read to be sure.
        await readStatus(run, signal);
      }
    }

    if (run === epoch && !signal.aborted) {
      stale = false;
      changed();
    }
  };

  /** The list of plugins that declare the capability. A plugin that is new is read, when the store can be, and so is one that holds an issued credential: where such a credential stands depends on whether the plugin that issues it runs, which no credential event says. */
  const readInventory = async (run: number, signal: AbortSignal): Promise<void> => {
    try {
      const list = pluginsOf(await awaiting(client.plugins(signal)));
      if (run !== epoch) {
        return;
      }

      const known = new Set(plugins.map(({ id }) => id));
      setPlugins(list);
      inventory = 'ready';
      const fresh = plugins.filter(({ id }) => !known.has(id)).map(({ id }) => id);
      if (status?.usable === true) {
        wants = {
          ...wants,
          credentials: new Set([...wants.credentials, ...fresh, ...holdingIssued(plugins)]),
          bindings: new Set([...wants.bindings, ...fresh]),
        };
      }

      changed();
      if (status?.usable === true) {
        await readDeclared(run, signal);
      }
    } catch (error) {
      const failure = refused(error, run);
      if (failure !== undefined && failure.kind !== 'cancelled') {
        inventory = 'failed';
        changed();
      }
    }
  };

  /** The next thing wanted, and it is no longer wanted. */
  const next = (): Step | undefined => {
    if (wants.reset) {
      wants = { ...wants, reset: false, all: true };
      plugins = plugins.map((plugin) => ({
        ...plugin,
        credentials: undefined,
        bindings: undefined,
        damaged: [],
        problem: undefined,
      }));
      gone = NO_IDS;
      revocations = NO_REVOCATIONS;
      revocationsRead = false;
      revocationsFailed = false;
      watchEnd();
      selectedKey = undefined;
      changed();
    }

    if (wants.inventory) {
      wants = { ...wants, inventory: false };
      return 'inventory';
    }

    if (wants.all) {
      wants = {
        ...wants,
        all: false,
        status: false,
        revocations: false,
        credentials: NO_IDS,
        bindings: NO_IDS,
      };
      return 'all';
    }

    if (wants.status) {
      wants = { ...wants, status: false };
      return 'status';
    }

    if (wants.revocations) {
      wants = { ...wants, revocations: false };
      return 'revocations';
    }

    let at = plugins.find(({ id }) => wants.credentials.has(id) || wants.bindings.has(id));
    if (at === undefined && (status?.usable === true || person)) {
      // Nothing is wanted: the plugin of an issuer that was read before the recipes that read what its list does not hold is read once more, and so says whether that is deleted (`undecidedIssuers`). Never for a store that is not read (the prompt) or a plugin that refused.
      const undecided = undecidedIssuers(plugins, gone);
      wants = { ...wants, credentials: undecided };
      at = plugins.find(({ id }) => undecided.has(id));
    }

    if (at === undefined) {
      wants = { ...wants, credentials: NO_IDS, bindings: NO_IDS };
      return undefined;
    }

    const step: Step = {
      plugin: at.id,
      credentials: wants.credentials.has(at.id),
      bindings: wants.bindings.has(at.id),
    };
    wants = {
      ...wants,
      credentials: new Set([...wants.credentials].filter((id) => id !== at.id)),
      bindings: new Set([...wants.bindings].filter((id) => id !== at.id)),
    };
    return step;
  };

  const perform = async (step: Step, run: number, signal: AbortSignal): Promise<void> => {
    if (step === 'inventory') {
      await readInventory(run, signal);
    } else if (step === 'all') {
      await readAll(run, signal);
    } else if (step === 'status') {
      const before = status;
      const now = await readStatus(run, signal);
      if (run === epoch && now?.usable === true && before !== undefined && !before.usable) {
        wants = { ...wants, all: true };
      }
    } else if (step === 'revocations') {
      // The journal is sealed with the store's key: a store that is not usable is not asked, and a read nobody asked for never raises the keychain's prompt.
      if (status?.usable === true) {
        await readRevocations(run, signal);
      }
    } else if (status?.usable === true || person) {
      // The lists of a store that is not usable are read only for a person: a read that nobody asked for must not raise the keychain's prompt.
      await readPlugin(step.plugin, step, run, signal);
    }
  };

  /** Reads what is wanted, one call at a time, until nothing is. */
  const drain = async (): Promise<void> => {
    if (!listening || running === epoch) {
      return;
    }

    const run = epoch;
    running = run;
    declaredNow = new Set();
    const own = new AbortController();
    controller = own;
    reading = true;
    changed();
    try {
      for (let step = next(); step !== undefined; step = next()) {
        if (run !== epoch || own.signal.aborted) {
          break;
        }

        await perform(step, run, own.signal);
      }
    } finally {
      if (run === epoch) {
        running = -1;
        controller = undefined;
        reading = false;
        waiting = false;
        person = false;
        loaded = true;
        changed();
        release();
      }
    }
  };

  /** Events are gathered for `COALESCE_MS` after the first of a burst, and read once. */
  const gather = (): void => {
    if (!listening || stopTimer !== undefined) {
      return;
    }

    stopTimer = schedule(() => {
      stopTimer = undefined;
      void drain();
    }, COALESCE_MS);
  };

  const want = (event: Occurrence): void => {
    wants = wantsAfter(wants, event);
    if (!isNothing(wants)) {
      gather();
    }
  };

  const hear = (event: CredentialEvent): void => {
    if (event.kind !== 'status') {
      want(event);
      return;
    }

    // The new state is in the event: it is the banner at once, and a store that became usable is read.
    const before = status;
    status = statusOf(event.status);

    statusFailed = false;
    if (status.usable && before !== undefined && !before.usable) {
      wants = { ...wants, all: true };
      gather();
    }

    changed();
  };

  const start = (): void => {
    listening = true;
    epoch += 1;
    cancelled = false;
    reset = undefined;
    resetLoss = undefined;
    person = false;
    stops = [
      client.onEvent(hear),
      client.onInventoryChanged(() => {
        want({ kind: 'inventory' });
      }),
      connections.subscribe(changed),
      shown(() => {
        want({ kind: 'shown' });
      }),
    ];
    if (client.onReconnect !== undefined) {
      stops.push(
        client.onReconnect(() => {
          // Nothing told while the connection was down is replayed: what is shown may be out of date, and the status (which never prompts) is read to say whether the store is still what it was.
          stale = true;
          want({ kind: 'reconnect' });
          changed();
        }),
      );
    }

    wants = { ...wants, inventory: true, all: true };
    changed();
    void connections.refresh();
    void drain();
  };

  const stop = (): void => {
    listening = false;
    epoch += 1;
    for (const undo of stops) {
      undo();
    }

    stops = [];
    stopTimer?.();
    stopTimer = undefined;
    stopWaiting?.();
    stopWaiting = undefined;
    unwatchEnd();
    handled = undefined;
    controller?.abort();
    controller = undefined;
    running = -1;
    wants = NOTHING;
    reading = false;
    waiting = false;
    person = false;
    release();
  };

  const build = (): CredentialsSnapshot => {
    const state = connections.getSnapshot();
    if (named?.state !== state) {
      named = { state, names: namesOf(state) };
    }

    const rows = rowsOfAll(plugins, named.names, gone, presentation);
    const panel = status === undefined ? undefined : panelOf(status);
    return {
      loaded,
      inventory,
      status,
      panel,
      body: bodyOf({
        loaded,
        inventory,
        plugins: plugins.length,
        store: panel,
        statusFailed,
        waiting,
        cancelled,
        reset,
        resetLoss,
        rows,
      }),
      resetting,
      reset,
      canReset: canReset(status, reset),
      statusFailed,
      reading,
      waiting,
      cancelled,
      stale,
      problems: plugins.flatMap((plugin) =>
        plugin.problem === undefined
          ? []
          : [{ plugin: plugin.id, pluginName: plugin.name, problem: plugin.problem }],
      ),
      plugins: plugins.length,
      declaredMarks: plugins.map(({ id, icon, iconUrl }) => ({ id, icon, iconUrl })),
      offering: plugins
        .filter((plugin) => plugin.running && plugin.problem === undefined)
        .map((plugin) => ({ id: plugin.id, name: plugin.name })),
      connectionsOf: named.names.of,
      declared: (plugin) => declaredBy.get(plugin),
      declaredAll: plugins.every((plugin) => !plugin.running || declaredBy.has(plugin.id)),
      issuers: issuerList,
      words: presentation,
      revocations: { entries: revocations, read: revocationsRead, failed: revocationsFailed, now },
      rows,
      selected:
        selectedKey === null ? undefined : (rows.find((row) => row.key === selectedKey) ?? rows[0]),
    };
  };

  /** The snapshot: the same object until something in it changes. */
  const current = (): CredentialsSnapshot => {
    if (cached?.revision !== revision) {
      cached = { revision, value: build() };
    }

    return cached.value;
  };

  /** Asks for one plugin's credentials and bindings to be read again, as a person's own request (Retry, and what follows a deletion). */
  const readAgain = (plugin: string): void => {
    if (!listening) {
      return;
    }

    cancelled = false;
    reset = undefined;
    resetLoss = undefined;
    person = true;
    wants = {
      ...wants,
      credentials: new Set([...wants.credentials, plugin]),
      bindings: new Set([...wants.bindings, plugin]),
    };
    void drain();
  };

  /** A change a person confirmed: `undefined` once the host made it (the window says so in a short confirmation, and the plugin is read again), else one line of why not. It never rejects, and keeps nothing of what it sent. */
  const written = async (
    send: () => Promise<void>,
    plugin: string,
    done: ChangeOutcome,
  ): Promise<string | undefined> => {
    try {
      await send();
    } catch (error) {
      const failure = failureOf(parseAppError(error));
      return failure.kind === 'cancelled' ? undefined : failure.text;
    }

    announce?.(done);
    readAgain(plugin);
    return undefined;
  };

  /**
   * A change of a binding a person confirmed. The host's answer says what became of the connection, and the window says it in a short confirmation: the list and the header stay as they were. Its refusal says why not, in its own words, for the sheet that asked (a store that
   * refused is the main area's as well: the status is read, and a list of a store that cannot be used is no read to make for a person who did not ask for it). The binding moved, so the plugin's credentials and bindings are read again. A slot that was found bound to another
   * credential than the sheet showed is not changed: `moved` is what the sheet is given, nothing is said, and the plugin is read again so that the page shows what the slot holds. One change at a time. It never rejects, and keeps nothing of what it sent.
   */
  const settle = async (
    plugin: string,
    send: () => Promise<ChangeOutcome | Moved>,
  ): Promise<Bound> => {
    if (!listening || binding) {
      return DONE;
    }

    const run = epoch;
    let storeRefused = false;
    let answer: Bound = DONE;
    binding = true;
    try {
      const sent = await send();
      if ('moved' in sent) {
        answer = { kind: 'moved', now: sent.now };
      } else {
        announce?.(sent);
      }
    } catch (error) {
      const failure = failureOf(parseAppError(error));
      if (run === epoch && failure.kind !== 'cancelled') {
        answer = { kind: 'refused', text: failure.text };
        storeRefused = failure.kind === 'store';
      }
    } finally {
      binding = false;
    }

    if (run === epoch) {
      if (storeRefused) {
        wants = { ...wants, status: true };
        void drain();
      } else {
        readAgain(plugin);
      }

      changed();
    }

    return answer;
  };

  /** The id of the credential the host says a slot of a connection is bound to now, or empty when it is bound to none: asked as a person confirms, so that what the sheet showed is checked against the host and not against what this window last heard. A read that fails is a refusal like any other. */
  const heldNow = async (plugin: string, connection: string, slot: string): Promise<string> => {
    const listed = bindingsOf(
      await client.bindings(plugin, connection, new AbortController().signal),
    );
    return listed.find((entry) => !entry.damaged && entry.slot === slot)?.credential ?? '';
  };

  /** A credential of the plugin as the page names it: its label, for one it can read; nothing for an id it does not list, a binding whose credential is gone and a record that cannot be read. */
  const nameOf = (plugin: string, id: string): string | undefined => {
    const row = current().rows.find(
      (candidate) => candidate.plugin === plugin && candidate.id === id,
    );
    return row?.form === 'credential' ? row.label : undefined;
  };

  /** What the page calls a credential of the plugin, for the line that says what was done to it: the name of its row, whatever the row is (a record the host cannot read has the page's own words), and nothing for an id the page does not list. */
  const calledBy = (plugin: string, id: string): string | undefined =>
    current().rows.find(
      (candidate) => candidate.plugin === plugin && candidate.id === id && candidate.id !== '',
    )?.label;

  const movedTo = (plugin: string, id: string): Moved => ({
    moved: true,
    now:
      id === ''
        ? undefined
        : (current().rows.find((candidate) => candidate.plugin === plugin && candidate.id === id)
            ?.label ?? id),
  });

  /** What a change that the host accepted says; a bind that took the slot off another credential names both. */
  const boundOutcome = (
    plugin: string,
    verb: Verb,
    answered: WireBindingResult,
    replaced: Replaced | undefined,
  ): ChangeOutcome => {
    const answer = bindAnswerOf(answered);
    const builtIn = plugins.find((candidate) => candidate.id === plugin)?.builtin === true;
    return outcomeOf(
      verb,
      answer.result,
      answer.stopped,
      answer.restart === undefined ? undefined : { code: parseAppError(answer.restart).code ?? '' },
      replaced,
      builtIn,
    );
  };

  /**
   * A recipe a person confirmed. The host keeps it and answers its id: nothing is issued yet, which is what the window says, and the credential is the one on screen, so that it is a press away from Bind. A refusal is one line for the sheet, which keeps what was typed. The
   * plugin is read again.
   */
  const created = async (
    plugin: string,
    request: WireIssuedRequest,
  ): Promise<string | undefined> => {
    const run = epoch;
    let id: string;
    try {
      id = await client.createIssued(plugin, request);
    } catch (error) {
      const failure = failureOf(parseAppError(error));
      return failure.kind === 'cancelled' ? undefined : failure.text;
    }

    announce?.(createdOutcome());
    if (listening && run === epoch) {
      selectedKey = keyOf(plugin, id);
      readAgain(plugin);
      changed();
    }

    return undefined;
  };

  return {
    subscribe: (listener) => {
      listeners.add(listener);
      if (listeners.size === 1) {
        start();
      }

      return () => {
        listeners.delete(listener);
        if (listeners.size === 0) {
          stop();
        }
      };
    },
    getSnapshot: current,
    refresh: async () => {
      if (!listening) {
        return;
      }

      cancelled = false;
      reset = undefined;
      resetLoss = undefined;
      person = true;
      wants = { ...wants, inventory: true, all: true };
      const over = new Promise<void>((resolve) => {
        waiters.push(resolve);
      });
      const states = connections.refresh();
      void drain();
      await Promise.all([over, states]);
    },
    declareMissing: async () => {
      if (
        !listening ||
        status?.usable !== true ||
        !plugins.some((plugin) => plugin.running && !declaredBy.has(plugin.id))
      ) {
        return;
      }

      // The read of the inventory asks for what no plugin answered, one call at a time, with the page's own wait and the way to stop it.
      wants = { ...wants, inventory: true };
      const over = new Promise<void>((resolve) => {
        waiters.push(resolve);
      });
      void drain();
      await over;
    },
    retry: (plugin) => {
      readAgain(plugin);
    },
    declared: async (plugin) => {
      try {
        return declaredOf(await client.declarations(plugin, new AbortController().signal));
      } catch {
        return undefined;
      }
    },
    plain: async (plugin, id) => {
      try {
        return plainOf(await client.plainFields(plugin, id, new AbortController().signal));
      } catch {
        return undefined;
      }
    },
    create: async (plugin, type, label, material) =>
      written(
        async () => client.create(plugin, { type, label, material }),
        plugin,
        savedOutcome('create', label),
      ),
    replace: async (plugin, id, material) =>
      written(
        async () => client.replace(plugin, id, material),
        plugin,
        savedOutcome('replace', calledBy(plugin, id)),
      ),
    rename: async (plugin, id, label) =>
      written(async () => client.rename(plugin, id, label), plugin, savedOutcome('rename', label)),
    remove: async (plugin, id) =>
      written(
        async () => client.remove(plugin, id),
        plugin,
        savedOutcome('delete', calledBy(plugin, id)),
      ),
    bind: async (plugin, connection, slot, credential, apply, expected, signal) =>
      settle(plugin, async () => {
        // Made first, so that what the slot holds is asked after an issuer's answer, which may be long in coming, and right before the bind.
        const id = typeof credential === 'string' ? credential : await credential(client);
        const before = await heldNow(plugin, connection, slot);
        if (before !== expected) {
          return movedTo(plugin, before);
        }

        const answered = await client
          .bind(plugin, connection, slot, id, apply, signal)
          .catch(async (error: unknown): Promise<WireBindingResult> => {
            // A cancel that came after the person's yes stops nothing: what the slot holds says whether the bind was made.
            if (signal?.aborted !== true || (await heldNow(plugin, connection, slot)) !== id) {
              throw error;
            }

            return {
              result: apply === 'now' ? 'restarted' : 'next-start',
              stoppedMeanwhile: false,
            };
          });
        const from = before === '' || before === id ? undefined : nameOf(plugin, before);
        const to = nameOf(plugin, id);
        return boundOutcome(
          plugin,
          'bind',
          answered,
          from === undefined || to === undefined ? undefined : { from, to },
        );
      }),
    unbind: async (plugin, connection, slot, apply, expected) =>
      settle(plugin, async () => {
        if (expected !== undefined) {
          const before = await heldNow(plugin, connection, slot);
          if (before !== expected) {
            return movedTo(plugin, before);
          }
        }

        return boundOutcome(
          plugin,
          'clear',
          await client.unbind(plugin, connection, slot, apply),
          undefined,
        );
      }),
    suggestions: client.suggestions,
    issuers: async () => {
      try {
        return issuersOf(await client.issuers(new AbortController().signal));
      } catch {
        return undefined;
      }
    },
    candidates: async (issuer, signal) => {
      try {
        return {
          kind: 'ok',
          candidates: candidatesOf(await client.candidates(issuer.plugin, issuer.issuer, signal)),
        };
      } catch (error) {
        const failure = failureOf(parseAppError(error));
        return failure.kind === 'cancelled'
          ? { kind: 'cancelled' }
          : { kind: 'failed', text: failure.text };
      }
    },
    createIssued: async (plugin, request) => created(plugin, request),
    askAgain: async (plugin, id) => {
      const answered = await settle(plugin, async () =>
        askedOutcome((await client.resetRecipe(plugin, id)).reset),
      );
      if (answered.kind !== 'refused') {
        return undefined;
      }

      announce?.(refusedAskOutcome(answered.text));
      return answered.text;
    },
    cancel: () => {
      if (!listening || !reading) {
        return;
      }

      person = false;
      wants = NOTHING;
      controller?.abort();
      unwatchEnd();
    },
    reset: async () => {
      // Only for a state that only a reset ends or a reset that failed, and one at a time.
      if (!listening || resetting || !canReset(status, reset)) {
        return;
      }

      const run = epoch;
      resetting = true;
      reset = undefined;
      resetLoss = undefined;
      changed();
      try {
        const answer = await client.reset();
        const after = statusOf(answer);
        if (run === epoch) {
          // The answer is the status afterwards, and what the host could not revoke before it erased the store. What the page holds of the lists is stale: everything is read again.
          status = after;
          statusFailed = false;
          reset = 'done';
          resetLoss = resetLossOf(answer);
          wants = { ...wantsAfter(wants, { kind: 'reset' }), inventory: true };
        }
      } catch {
        // A failed reset rejects with the error alone: the status is what says where the store stands, and the page says that it failed.
        if (run === epoch) {
          reset = 'failed';
          wants = { ...wants, status: true };
        }
      } finally {
        resetting = false;
        changed();
      }

      if (run === epoch) {
        void drain();
      }
    },
    select: (key) => {
      selectedKey = key;
      changed();
    },
    dismiss: () => {
      selectedKey = null;
      changed();
    },
  };
}
