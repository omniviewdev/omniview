import type { RunAnswer } from '../../activity/run/types';
import type { MutedPlugins, Unseen } from '../../activity/unseen';
import type {
  ActivityFeed,
  ActivityRecordLike,
  ActivitySeverity,
  SourceResolver,
  TaskState,
} from '../activity';
import type { ToolBadge } from '../badge';
import type { ReactNode } from 'react';
import type { FindingRef } from '../problems/types';
import type { Subject } from '../subject';

// What the Operations tool says of the host's tasks (ch16 S122: "an `H.dataView` over the record store"). The model turns the feed's records (`../activity`) into rows that already hold every word and every
// decision a table needs, so the body (`OperationsBody.tsx`) only draws them. Plain data: no function, no DOM, no framework.

/** The states a task is in, as the host's activity service names them (`backend/pkg/activity`): the three that have not finished are `starting`, `running` and `paused`. */
export type OperationState = TaskState;

/**
 * What the producer said of how far the work is (S122: "the record's own: '6 of 14 files', steps '2 of 5', a 4 px bar is only its picture, never a derived percentage"): its words, and the part of the 4 px bar that is done.
 * `fraction` is 0 to 1; it is `undefined` when the numbers do not say a part of a whole (a whole of zero, a count that is not a number), and the text is then still what the producer said.
 */
export type ProgressFace = {
  readonly text: string;
  readonly fraction: number | undefined;
  /** What the producer calls the step it is at. */ readonly step?: string;
};

export type BatchParent = {
  readonly kind: 'parent';
  readonly total: number;
  readonly observed: number;
  readonly states: Readonly<Record<OperationState | 'skipped', number>>;
  /** How many of its members are stalled, where any is. The batch does not wait for them. */
  readonly stalled?: number;
  /** How many of its members are only watched no longer, where any is: `cancelled` counts them too, and their work goes on. */
  readonly unfollowed?: number;
};

/** Draws the sheet of a finding: mounting it is opening it, and `close` takes it away. */
export type DrawFinding = (finding: FindingRef, close: () => void) => ReactNode;

export type Operation = {
  /** Stable row key: the first attempt ID for a linked run, even when history no longer holds it. */
  readonly id: string;
  readonly attempt?: { readonly id: string; readonly number: number };
  readonly batch?:
    | BatchParent
    | {
        readonly kind: 'child';
        readonly parentId: string;
        readonly skipped: boolean;
        /** It went on after its batch had ended, so it is an operation of its own. */ readonly outlived?: boolean;
      };
  /** The id of the one object the work is on: an action's title alone does not say of what. */
  readonly object?: string;
  /** Where that object is within its connection: the values of its scope, without what each is called. */
  readonly scope?: string;
  /** Nobody answered the question before the run in time, so it never began. Its state is `denied`. */
  readonly unanswered?: boolean;
  /** The person who started it said no to its question. */
  readonly declined?: boolean;
  /** A run of an action that a page or a menu offered, on one object or on many: what started it is gone by the time it ends. */
  readonly ofAction?: boolean;
  /** Where the yes of a run that did not succeed came from, as the host kept it: a fact beside its cause, never the cause. */
  readonly note?: string;
  /** A person stopped watching it, and its work goes on. */
  readonly unfollowed?: boolean;
  /** The person's stop is not known to have reached the plugin. */
  readonly stopPending?: boolean;
  /** A stop ends only the watching of what it has begun, which goes on. */
  readonly leavesWork?: boolean;
  /** It is what a plugin, or Omniview, told, and not a run: how bad it says it is, and how often it was told. Its `state` is `failed` for an error and `unknown` for a warning, as what needs a look. */
  readonly told?: {
    readonly severity: ActivitySeverity;
    readonly times: number;
    /** Nobody has seen it, whether or not that counts. */ readonly isNew: boolean;
    /** What it may share a line with (`foldsOf`): whoever told it, how bad it is, and by which way, for what a page says proves nothing. */ readonly pile?: string;
  };
  /** It stands for so many messages of one kind, and says the newest. */
  readonly pile?: { readonly count: number; readonly isOpen: boolean };
  /** A plugin's own work: neither a person nor an agent started it. */
  readonly own: boolean;
  /** It only reads, no person started it by a press on it or answered a question for it, and its record warns of nothing. */
  readonly reads?: boolean;
  /** The connection of the work, when the window knows it. */
  readonly connection?: Extract<Subject, { readonly kind: 'connection' }> | undefined;
  /** The connection that it changes, also one of another plugin that it borrowed or one that the window has no name of. Absent: nobody says which. */
  readonly on?:
    | { readonly plugin: string; readonly key: string; readonly name: string }
    | undefined;
  /** Its question is open: a person has to answer before it begins. */
  readonly asks?: boolean;
  /** The place of its question in the host's line, the lowest first. */
  readonly turn?: number;
  /** Its producer says how it stands (`Operations.readRun`): the phase it is in, and what is wrong in it. */
  readonly run?: ActivityRecordLike['run'];
  /** Another attempt can be started explicitly. This never describes a request to cancel work. */
  readonly retry?: 'available' | 'requested';
  readonly title: string;
  readonly actorLabel: string | undefined;
  readonly state: OperationState;
  /** `starting`, `running` or `paused`: the work has not finished. */
  readonly active: boolean;
  /** How far the work is, or was when it ended before its end; `undefined` for none, for work that cannot be measured (`indeterminate`) and for a task that succeeded. */
  readonly progress: ProgressFace | undefined;
  /** Who started it: the plugin as a person reads it (its name when the window knows it), or the host's own work (`{ id: HOST_SOURCE, name: 'Omniview' }`). */
  readonly source: {
    readonly id: string;
    readonly name: string;
    /** It is the app's own, by the word of the host and not by an id. */ readonly isHost?: true;
  };
  /** The connection's name, when the record names one the window knows. */
  readonly target: string | undefined;
  /** When the host first had the record (`Date.parse(createdAt)`). */
  readonly startedAt: number;
  /** When its question was answered, which its work began with; absent for a run that asked nothing, or where the host does not know it any more. */
  readonly answeredAt?: number | undefined;
  /** When it ended; `undefined` while it is active, and for a record that does not say. */
  readonly endedAt: number | undefined;
  /** Nothing is left to do about how it ended: a person cleared it, or a later run of the same work on the same object succeeded. */
  readonly dealt: boolean;
  /**
   * What Cancel may say (S84: only when the producer says `cancellation: available`, never over-promising): `available` for a task that has not finished and says so, with no request pending; `requested` while
   * a request is pending (the host's own, `requested` or `acknowledged`, or ours that is still in flight); else `none`.
   */
  readonly cancel:
    | 'none'
    | 'available'
    | /** A window of the host's asks whether to stop it. */ 'asking'
    | 'requested';
  /**
   * A task that finished and needs a look that nobody has had (S81: an active task is never unread, it becomes unread when it finishes): `error` for a failure, `warning` for an unknown outcome, and either one
   * for a task whose record says so (S74: the severity of a finished task is raised by its record, never lowered). `undefined` for a task that is read, one that is still active and one that finished well.
   */
  readonly unread: 'error' | 'warning' | undefined;
  /** Where the row goes (the object when a page shows it, else the connection when the window knows it, else the plugin); `undefined` for the host's own work, which has no page. */
  readonly subject: Subject | undefined;
  /** Of a run that a fix of a finding made, or one that undoes it: the finding, which its sheet opens by. */
  readonly origin?: { readonly kind: 'fix' | 'rollback'; readonly finding: FindingRef };
  /** What the producer says of the state (a failure's cause), else why the host says it ended so. */
  readonly message: string | undefined;
  /** The text it came in, where `message` says it in other words. */
  readonly raw?: string | undefined;
};

export type OperationsSnapshot = {
  /** Active work first, each group newest first. */
  readonly rows: readonly Operation[];
  /** What was told, the newest first. Whoever counts runs does not count these. */
  readonly messages: readonly Operation[];
  /** How many operations have not finished. Children of a listed batch do not count again. */
  readonly active: number;
  /** `ids` is every record that is not marked read; the numbers are what counts (`unseenOf`). */
  readonly unread: Unseen & { readonly ids: readonly string[] };
  /** The plugins that are not heard. */
  readonly muted: ReadonlySet<string>;
  /** S114: a dot while a failure (else a warning) is unread, never a count: the running work is counted by the status bar. */
  readonly badge: ToolBadge | undefined;
  /**
   * The feed's error (`ActivityFeed.getError`): the sentence for a failed observation of the activity service, or `undefined` while it can be observed. The rows are what the window held when the observation failed and stay listed; the
   * body draws the failure only when it holds none, in place of "No operations", which a read that failed does not mean. A notice beside rows is the kit's state family for a failure with rows (1a.8), which is not built.
   */
  readonly unavailable: string | undefined;
};

/** A cancel the host refused or never answered: what the host needs to tell the person, and the way to ask again. */
export type CancelFailure = {
  readonly id: string;
  readonly title: string;
  /** The id of the plugin that owns the task; `undefined` for the host's own work. */
  readonly plugin: string | undefined;
  readonly error: unknown;
  /**
   * Whether the task was still active (`starting`, `running` or `paused`) when the failure is reported, which the model reads after it has made the row again from the feed's latest record: `true` is work that is still going on and
   * can be asked for again; `false` is work that ended while the request was on its way (or that the host dropped from its history), which has an outcome and nothing left to cancel.
   */
  readonly running: boolean;
  readonly retry: () => void;
};

/** The host resolves current evidence and presents fresh arguments; the shell does not execute actions. */
export type OperationRetry = {
  readonly subscribe: (listener: () => void) => () => void;
  readonly available: (record: ActivityRecordLike) => boolean;
  /** True on admission. Recheck `retryCurrent` before dispatch, not after native admission supersedes the attempt. */
  readonly run: (
    record: ActivityRecordLike,
    retryCurrent: () => boolean,
    watchActivity: ActivityFeed['subscribe'],
  ) => Promise<boolean>;
};

/** The question that is open while another one was asked for: the operation it is of and the way to it, where it is of one. */
export type AnotherQuestion =
  | { readonly title: string; readonly answer: () => void }
  | { readonly title?: undefined; readonly answer?: undefined };

export type OperationsDeps = {
  readonly feed: ActivityFeed;
  readonly resolve: SourceResolver;
  /** Absent: none is muted. */
  readonly muted?: MutedPlugins | undefined;
  readonly retry?: OperationRetry | undefined;
  /** Told once for each cancel that failed. */
  readonly fail?: ((failure: CancelFailure) => void) | undefined;
  /** Told when the question of an operation that still waits could not be brought to the front. */
  readonly unanswerable?: ((title: string, another?: AnotherQuestion) => void) | undefined;
};

/** The run as the host has it after a stop, or why there is none: the person said no in a window of the host's, or it could not be asked. */
export type StopOutcome = ActivityRecordLike | 'declined' | 'failed';

export type Operations = {
  /** The same object until a row, the counts or the badge change. */
  readonly getSnapshot: () => OperationsSnapshot;
  readonly subscribe: (listener: () => void) => () => void;
  /** Listens to the feed until the returned function is called, and reads it at once. */
  readonly attach: () => () => void;
  /** The names or connections the window knows changed: every row is made again from the records; a row that comes out the same keeps its object. */
  readonly refresh: () => void;
  /** Has the host ready its question for a stop, whose yes is `cancel`. `true`: nothing is drawn here, as a window of the host's asks it or there is nothing to ask. Never rejects. */
  readonly askStop: (id: string, attemptId?: string) => Promise<boolean>;
  /** Asks the host to stop this attempt. Never rejects: a failure goes to `fail`, with a way to ask again. */
  readonly cancel: (id: string, attemptId?: string) => Promise<StopOutcome>;
  /** Brings the question the operation waits for to the front. Never rejects: what could not be shown goes to `unanswerable`. */
  readonly answer: (id: string) => Promise<void>;
  /** Opens a fresh launch for the specified attempt, only while it remains the latest eligible attempt. */
  readonly retry: (id: string, attemptId: string) => Promise<void>;
  /** Marks records read, each one on its own. Never rejects: a failure is logged and the row stays unread. */
  readonly markRead: (ids: readonly string[]) => Promise<void>;
  /** Keeps that a person has dealt with these records. Never rejects: resolves with the ids the host did not keep, which stay as they were. */
  readonly clear: (ids: readonly string[]) => Promise<readonly string[]>;
  /** Takes `clear` back, in the same way. */
  readonly restore: (ids: readonly string[]) => Promise<readonly string[]>;
  /** How a run stands now. Never rejects: a failure is logged, and answers `undefined`. */
  readonly readRun: (id: string) => Promise<RunAnswer | undefined>;
  /** Whether the window has a page that shows a resource. */
  readonly shows: NonNullable<SourceResolver['shows']>;
};
