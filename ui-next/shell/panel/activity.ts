import type { ActionOrigin } from '../../../packages/omniviewdev-runtime/src/action/types';
import type {
  AccessRoute,
  ActionEffect,
  ActionScope,
  ResourceReference,
  TypeActionTarget,
} from '@omniviewdev/runtime/ui/v2';
import type { RunAnswer } from '../activity/run/types';
import type { Subject } from './subject';
import { addListener, tellAll } from '../../listen';

// What the Problems and Operations tools read of the host's activity service (`backend/pkg/activity`, observed in the window by the runtime's `ActivityProvider`): its records, the two calls the tools make (cancel a task, mark a
// record read) and how a record's source names the thing a row is about. The records are the runtime's `ActivityRecord`, read structurally (only the members the tools use), without a runtime client in the shell.
// One feed serves both tools: the window's one subscription to the activity service (each is a producer lease) is the runtime provider's, and the feed is how the host hands its records over, and
// what it says when it could not read them: a failed observation and an observation of no activity both hold no record, and the tools must not draw them alike.

export type ActivitySeverity = 'info' | 'success' | 'warning' | 'error';

export type TaskState =
  | 'starting'
  | 'running'
  | 'paused'
  | 'succeeded'
  | 'failed'
  | 'denied'
  | 'cancelled'
  | 'unknown';

/** The producer's own progress: a count the producer says (strings: canonical decimals, which never pass through a double), or steps, or no measure at all. */
export type ActivityProgress =
  | { readonly kind: 'indeterminate'; readonly message?: string | undefined }
  | {
      readonly kind: 'units';
      readonly current: string;
      readonly total: string;
      readonly unit: string;
    }
  | {
      readonly kind: 'steps';
      readonly current: string;
      readonly total: string;
      readonly label: string;
    };

export type ActivityRecordLike = {
  readonly id: string;
  readonly kind: 'task' | 'alert' | 'message';
  readonly severity: ActivitySeverity;
  /** RFC 3339: when the host first had the record. */
  readonly createdAt: string;
  /** RFC 3339: when a task ended. */
  readonly finishedAt?: string | undefined;
  readonly source: {
    readonly pluginID?: string | undefined;
    readonly connectionID?: string | undefined;
    readonly resource?:
      | { readonly route: AccessRoute; readonly reference: ResourceReference }
      | undefined;
  };
  /** Immutable attribution from the host, not presentation supplied by a producer. */
  readonly actor?:
    | { readonly kind: 'you' }
    | { readonly kind: 'agent' | 'automation'; readonly sessionLabel?: string | undefined }
    | undefined;
  /** Of a run that the host made for a fix of a finding, or to undo one: which finding it is of. */
  readonly origin?: ActionOrigin | undefined;
  /** Linked attempts share only a root, not an operation ID or a bulk parent. */
  readonly retryRootId?: string | undefined;
  readonly attempt?: number | undefined;
  readonly retryEligible?: boolean | undefined;
  /** The successor can expire first; this attempt may no longer stand for the operation. */
  readonly retrySuperseded?: boolean | undefined;
  readonly action?:
    | {
        readonly id: string;
        readonly label: string;
        readonly scope: ActionScope;
        readonly effect: ActionEffect;
        readonly streaming?: boolean | undefined;
        readonly digest: string;
      }
    | undefined;
  readonly typeTarget?: TypeActionTarget | undefined;
  readonly parentId?: string | undefined;
  readonly batchSize?: number | undefined;
  readonly batchChild?: boolean | undefined;
  /** This child never dispatched; a generic cancelled state cannot prove that. */
  readonly batchSkipped?: boolean | undefined;
  /** The run never began: nobody answered its question in time. */
  readonly unanswered?: boolean | undefined;
  /** The run never began: the person who started it said no to its question. */
  readonly declined?: boolean | undefined;
  /** A person stopped following it, and its work goes on. */
  readonly unfollowed?: boolean | undefined;
  /** The person's stop is not known to have reached the plugin: the host gives it again while the run lives. */
  readonly stopPending?: boolean | undefined;
  /** The provider answered that it did not make the write, before anything of the run was reported: it can be asked again. */
  readonly refused?: boolean | undefined;
  /** The run waits for the answer to its question. */
  readonly asking?: boolean | undefined;
  /** The place of that question in the host's line, the lowest first. */
  readonly turn?: number | undefined;
  /** RFC 3339: when that question was answered. The work began then. */
  readonly answeredAt?: string | undefined;
  /** There is a run to read (`ActivityFeed.readRun`), and what a list shows of it. */
  readonly run?:
    | {
        readonly revision: number;
        readonly phase?: string | undefined;
        readonly failed?: number | undefined;
        readonly blocked?: boolean | undefined;
        readonly stalled?: boolean | undefined;
        readonly unknown?: boolean | undefined;
      }
    | undefined;
  /** How often a message was told, where that is more than once. */
  readonly count?: number | undefined;
  /** RFC 3339: when it was told last, where that is more than once. */
  readonly repeatedAt?: string | undefined;
  /** Where a message comes from. */
  readonly via?: 'host' | 'process' | 'page' | undefined;
  /** The plugin that the page of a message says it is of, which proves nothing. */
  readonly page?: string | undefined;
  /** The connection of another plugin that it borrowed: `source` names none then. */
  readonly lender?:
    | { readonly pluginID?: string | undefined; readonly connectionID?: string | undefined }
    | undefined;
  readonly presentation: {
    readonly title: string;
    readonly message?: string | undefined;
    /** Why it ended as it did, in the host's public words. */
    readonly details?: string | undefined;
    readonly progress?: ActivityProgress | undefined;
    readonly actions?: readonly unknown[] | undefined;
  };
  readonly task?:
    | {
        readonly state: TaskState;
        /** The host's offer for this window, not a grant inferred from the actor or task state. */
        readonly cancellation: 'unsupported' | 'available' | 'requested' | 'acknowledged';
        /** `detach`: a stop ends only the following of the work. */
        readonly cancelEffect?: 'stop' | 'detach' | undefined;
        readonly unknownReason?: string | undefined;
      }
    | undefined;
  readonly alert?:
    | {
        readonly key: string;
        readonly state: 'firing' | 'resolved' | 'unknown';
        readonly occurrences: number;
      }
    | undefined;
  readonly visibility: { readonly read: boolean; readonly toastDismissed?: boolean | undefined };
};

/** Only a known terminal outcome on a native user attempt can be offered for explicit retry. */
export function retryableActivity(record: ActivityRecordLike): boolean {
  const state = record.task?.state;
  return (
    record.retryEligible === true &&
    !record.retrySuperseded &&
    record.actor?.kind === 'you' &&
    !record.batchChild &&
    record.batchSize === undefined &&
    (state === 'failed' || state === 'denied' || state === 'cancelled')
  );
}

/** What became of the wish to see a question. `another`: the one that is open is not of this run; `other` is the run it is of, where it is of one. */
export type QuestionShown = {
  readonly shown: boolean;
  readonly another: boolean;
  readonly other?: string | undefined;
};

/** `mine`: this window tells of them. `later`: another one may first, and this one asks again. */
export type NoticeTurns = { readonly mine: readonly string[]; readonly later: readonly string[] };

/** What the host asks before a task is stopped. */
export type StopAsked = { readonly id: string; readonly apart?: boolean; readonly none?: boolean };

/** The records as the window holds them, what a failed observation of the service says, and the two things a tool asks of the service. `getSnapshot` answers the same array until the records change. */
export type ActivityFeed = {
  readonly getSnapshot: () => readonly ActivityRecordLike[];
  /**
   * The sentence for a failed observation of the activity service (the provider could not read it), or `undefined` while it can be observed: the runtime provider's `unavailable`, never its wider `error`, which a notice that could not be
   * published sets too. Records held beside a sentence are what the window saw last, and stay: a tool lists them, and for none it says the service could not be read, never "no activity", which a read that failed does not mean.
   */
  readonly getError: () => string | undefined;
  /** Told when the records or the error change, once for each push. */
  readonly subscribe: (listener: () => void) => () => void;
  /** The host's question before a task is stopped. `apart`: a window of the host's asks it. `undefined`: it asks nothing. */
  readonly askStop: (id: string) => Promise<StopAsked | undefined>;
  /** Asks the host to stop a task (`StopRun`), with the question the person said yes to: resolves with the run as the host has it then, or with nothing where the person said no in a window of the host's, and rejects with its error. */
  readonly cancel: (id: string, question?: string) => Promise<ActivityRecordLike | undefined>;
  /** Marks records read (`MarkRead`), all with one write: the host keeps it, so every window and the next run agree. */
  readonly markRead: (ids: readonly string[]) => Promise<unknown>;
  /** Keeps that a person has dealt with a record (`SetPresentation { toastDismissed: true }`): no window asks for a look at it again. */
  readonly clear: (id: string) => Promise<unknown>;
  /** Takes `clear` back. */
  readonly restore: (id: string) => Promise<unknown>;
  /** Brings the question a run waits for to the front. False: there is none to bring. */
  readonly showQuestion: (id: string) => Promise<QuestionShown>;
  /** Asks which of these runs this window tells of (`TakeNotices`): that they ended or stalled, or that they wait for an answer. Absent: the window tells of none. */
  readonly takeNotices?:
    | ((
        ids: readonly string[],
        question: boolean,
        isVisible: boolean,
        isFocused: boolean,
      ) => Promise<NoticeTurns>)
    | undefined;
  /** Asks again for the texts of messages where some are missing. */
  readonly readTexts?: (() => void) | undefined;
  /** How a run stands, for this window only. Absent: the window reads none. */
  readonly readRun?: ((id: string) => Promise<RunAnswer>) | undefined;
};

/** What a person reads for a plugin and for a connection, as the host knows them now: the tools never show an id or a key. */
export type SourceResolver = {
  /** The plugin as a person reads it: its name when the window knows it, else its id; a record with no plugin is the host's own work, `Omniview`. */
  readonly plugin: (id: string | undefined) => { readonly id: string; readonly name: string };
  /** What the connection is called, or `undefined` when the window does not know it (its plugin is not loaded, or the list has not been read). */
  readonly connection: (plugin: string, key: string) => string | undefined;
  /** Whether the window can open the plugin: one that is turned off or uninstalled has nothing to open. Absent: it can. */
  readonly opens?: ((id: string) => boolean) | undefined;
  /** Whether the window has a page that shows a resource of the connection. Absent: it has none. */
  readonly shows?:
    | ((plugin: string, connection: string, address: ResourceReference['address']) => boolean)
    | undefined;
};

/** The id of the host's own work: a record that names no plugin. */
export const HOST_SOURCE = 'host';

/** What is read of an action that a producer offers with its words. */
type ProducerAction = {
  readonly kind?: string;
  readonly target?: {
    readonly pluginID: string;
    readonly route: AccessRoute;
    readonly reference: ResourceReference;
  };
};

/** The object that a producer says to go to, when it is of the record's own plugin and connection. */
function wayOf(
  actions: readonly unknown[],
  plugin: string,
  connection: string,
): ResourceReference['address'] | undefined {
  for (const action of actions as ReadonlyArray<ProducerAction | null>) {
    if (
      action?.kind === 'navigate-resource' &&
      action.target?.pluginID === plugin &&
      action.target.route.connection === connection
    ) {
      return action.target.reference.address;
    }
  }

  return undefined;
}

/** Where a record's row goes: the object it is about, else the one its producer says to go to (`actions`), when a page shows it, else the connection when the window knows it, else its plugin; a record of the host's own work has no page. */
export function subjectOf(
  source: ActivityRecordLike['source'],
  resolve: SourceResolver,
  actions: readonly unknown[] = [],
): Subject | undefined {
  const { pluginID, connectionID, resource } = source;
  if (pluginID === undefined || pluginID === '') {
    return undefined;
  }

  if (connectionID === undefined || resolve.connection(pluginID, connectionID) === undefined) {
    return resolve.opens?.(pluginID) === false ? undefined : { kind: 'plugin', plugin: pluginID };
  }

  const address =
    resource === undefined ? wayOf(actions, pluginID, connectionID) : resource.reference.address;
  if (address !== undefined && resolve.shows?.(pluginID, connectionID, address) === true) {
    const { provider, type, id, scope } = address;
    return {
      kind: 'resource',
      plugin: pluginID,
      connection: connectionID,
      address: { provider, type, id, scope },
    };
  }

  return { kind: 'connection', plugin: pluginID, connection: connectionID };
}

/** The feed the host hands both tools, and the way the window's activity provider feeds it. */
export type ActivityFeedControl = {
  readonly feed: ActivityFeed;
  /**
   * Gives the feed what the provider holds now: its records, and `unavailable`, the sentence for why it cannot observe the service right now. A push with no `unavailable` says the service can be observed, so it clears the one before.
   * Listeners hear of it only when the records are not the array the feed already has or the sentence is not the one it has, and once when both are new.
   */
  readonly push: (
    records: readonly ActivityRecordLike[],
    unavailable?: string,
    readTexts?: () => void,
  ) => void;
};

const NONE: readonly ActivityRecordLike[] = Object.freeze([]);

export function createActivityFeed(
  calls: Pick<ActivityFeed, 'cancel' | 'markRead' | 'clear' | 'restore' | 'readRun'> &
    Partial<Pick<ActivityFeed, 'askStop' | 'showQuestion' | 'takeNotices'>>,
): ActivityFeedControl {
  let records = NONE;
  let failure: string | undefined;
  let texts: (() => void) | undefined;
  const listeners = new Set<() => void>();
  return {
    feed: {
      getSnapshot: () => records,
      getError: () => failure,
      subscribe: (listener) => addListener(listeners, listener),
      askStop: async (id) => calls.askStop?.(id),
      cancel: async (id, question) =>
        question === undefined ? calls.cancel(id) : calls.cancel(id, question),
      markRead: async (ids) => calls.markRead(ids),
      clear: async (id) => calls.clear(id),
      restore: async (id) => calls.restore(id),
      showQuestion: async (id) =>
        (await calls.showQuestion?.(id)) ?? { shown: false, another: false },
      readRun: calls.readRun,
      readTexts: () => {
        texts?.();
      },
      takeNotices: calls.takeNotices,
    },
    push: (next, unavailable, readTexts) => {
      texts = readTexts;
      if (next === records && unavailable === failure) {
        return;
      }

      records = next;
      failure = unavailable;
      tellAll(listeners);
    },
  };
}
