import { useCallback, useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';
import type { AccessRoute, TypeActionTarget, Value } from '../resource/v2/domain';
import type { HostRecord } from '../resource/v2/host';
import { addListener } from '../listen';
import type { ActionOutcome, runAction } from './runAction';

/** The caller's nouns in the sentences of an outcome. */
export type ActionRunWords = {
  /** What the person wanted, after "You may not": `change the records of this zone`. */
  readonly doing: string;
  /** What to do when the page may not show what is so: `Read the records again.` */
  readonly again: string;
};

/**
 * What an outcome means for the page.
 *
 * - `succeeded`: the action ran. With `activityId` a streaming action has only started.
 * - `declined`: the person said no, or did not answer. A form says so, and a menu need not.
 * - `refused`: nothing was changed. `stale` when the reason may be that the page shows what is no longer so.
 * - `unknown`: it may have been done. It is not a failure, and is not sent again before the thing was read again.
 */
export type ActionRunResult =
  | { readonly state: 'succeeded'; readonly value: Value; readonly activityId?: string }
  | { readonly state: 'declined'; readonly message: string }
  | {
      readonly state: 'refused';
      readonly message: string;
      readonly stale: boolean;
      /** What the plugin says of the action's own input, by JSON Pointer. */
      readonly fields?: Readonly<Record<string, string>>;
    }
  | { readonly state: 'unknown'; readonly message: string };

/** How the last run of an action on one thing stands. The answer of one that succeeded is with the caller of `run` alone: it may hold a secret. */
export type ActionRunState =
  | { readonly state: 'running' }
  | { readonly state: 'succeeded'; readonly activityId?: string }
  | Exclude<ActionRunResult, { readonly state: 'succeeded' }>;

/** The classes that the host raises only before it sends. */
const UNSENT: ReadonlySet<string> = new Set(['ENDING', 'CONFIRMATION_UNAVAILABLE']);

const untold = (again: string): string => `Nobody knows whether it was done. ${again}`;

/** What it means that an action was not sent. */
function deniedOf(
  { withdrawn, code, retryAfterSeconds }: Extract<ActionOutcome, { readonly status: 'denied' }>,
  { doing }: ActionRunWords,
): ActionRunResult {
  if (withdrawn !== true && code === undefined) {
    return { state: 'declined', message: 'Not approved. Nothing was changed.' };
  }

  const reason =
    code === 'FORBIDDEN'
      ? `You may not ${doing}.`
      : code === 'UNAUTHORIZED'
        ? 'Sign in to the connection again.'
        : code === 'PAUSED'
          ? `Paused after several refusals.${retryAfterSeconds === undefined ? '' : ` Try again in ${String(retryAfterSeconds)} s.`}`
          : 'The page changed while this waited.';
  return { state: 'refused', message: `${reason} Nothing was changed.`, stale: false };
}

/** What an outcome of `runAction` means, in words a person can go by. */
export function actionRunResultOf(outcome: ActionOutcome, words: ActionRunWords): ActionRunResult {
  switch (outcome.status) {
    case 'ok':
      return {
        state: 'succeeded',
        value: outcome.value,
        ...(outcome.activityId === undefined ? {} : { activityId: outcome.activityId }),
      };
    case 'cancelled':
      return outcome.unchanged === true
        ? { state: 'refused', message: 'It was stopped. Nothing was changed.', stale: false }
        : { state: 'unknown', message: `It was stopped, and may have been done. ${words.again}` };
    case 'denied':
      return deniedOf(outcome, words);
    case 'error':
      return outcome.unchanged === true || UNSENT.has(outcome.code)
        ? {
            state: 'refused',
            message: outcome.message === '' ? 'It was not done.' : outcome.message,
            stale: !UNSENT.has(outcome.code),
            ...(outcome.fields === undefined ? {} : { fields: outcome.fields }),
          }
        : {
            state: 'unknown',
            message: outcome.message === '' ? untold(words.again) : outcome.message,
          };
  }
}

/**
 * What the window holds of an action on one thing or one type: a run that goes on, or one after which no other is sent yet. `at` is when it was answered. `started` is a streaming action that ends the thing and goes on after its answer, `ended` one that
 * did end it: the two are of the thing as it was (`incarnation`), and say nothing of another that has its name later.
 */
type Entry =
  | { readonly state: 'running' }
  | {
      readonly state: 'unknown';
      readonly message: string;
      readonly at: number;
      readonly seen?: true;
    }
  | {
      readonly state: 'started';
      readonly activityId: string;
      readonly incarnation: unknown;
      readonly at: number;
      readonly seen?: true;
    }
  | {
      readonly state: 'ended';
      readonly incarnation: unknown;
      readonly at: number;
      readonly seen?: true;
    };

/** It is the window's and not the page's: a person who leaves and comes back finds a run that goes on, or one whose end nobody knows, as it was. It ends with the window: after a reload or a restart nothing is held, and only the Activity still says so. It holds nothing that an action answered. */
const entries = new Map<string, Entry>();
const listeners = new Set<() => void>();

/** What is held of this thing: nothing of an earlier one of its name. */
function heldOf(key: string | undefined, record: HostRecord | undefined): Entry | undefined {
  const entry = key === undefined ? undefined : entries.get(key);
  return entry !== undefined &&
    'incarnation' in entry &&
    entry.incarnation !== record?.record.reference.incarnation
    ? undefined
    : entry;
}

function put(key: string, entry: Entry | undefined): void {
  if (entry === undefined) {
    entries.delete(key);
  } else {
    entries.set(key, entry);
  }

  for (const listener of listeners) {
    listener();
  }
}

const subscribe = (listener: () => void): (() => void) => addListener(listeners, listener);

type ActionRunOptions = {
  /** The `runAction` of the entry the page imports: the host gives each plugin its own, which runs only for that plugin. */
  readonly runAction: typeof runAction;
  readonly pluginID: string;
  /** The action's name in the plugin's catalog. */
  readonly action: string;
  /**
   * When what the action changes was last read whole, in Unix milliseconds, `undefined` while it was not, or `live` for a list that the host keeps current. A hold ends with the second read that ends after the run, since the first may have
   * begun before it: read the thing again after the run, and let the person read it once more. With `live` it ends when the person puts the message away. For an action of a `type` it is that of the list.
   */
  readonly readAt: number | 'live' | undefined;
  readonly words: ActionRunWords;
  /** As `runAction` has it: the person pressed the button of the page's own review. */
  readonly reviewed?: boolean | undefined;
};

/** What the action runs on: exactly one of `record` and `type`. */
export type UseActionRunOptions = ActionRunOptions &
  (
    | {
        /** The thing it runs on, as the page holds it. `undefined` while it is not read: nothing can be sent. */
        readonly record: HostRecord | undefined;
        /** The action ends the thing it runs on, as a deletion does: a run that succeeded holds too, until the next read. */
        readonly ends?: boolean | undefined;
        readonly type?: never;
      }
    | {
        /**
         * For an action of a type, which has no object (a create): the connection it runs in and the type (`runAction`'s `typeTarget`, as `target`). `undefined` while they are not known: nothing can be sent. A run whose end is unknown holds
         * this action of this type in this connection, whatever the scope of the target: what it was asked to make may have been made.
         */
        readonly type:
          | { readonly route: AccessRoute; readonly target: TypeActionTarget }
          | undefined;
        readonly record?: never;
        readonly ends?: never;
      }
  );

export type ActionRun = {
  /** Sends it, and answers what came of it. While a run goes on, or is held, nothing is sent and the answer is `undefined`. */
  readonly run: (input: Value) => Promise<ActionRunResult | undefined>;
  readonly running: boolean;
  /** What to show of the last run of this page, or of one before it that goes on or is held. One that succeeded with an `activityId` has only started. Gone once it was put away. */
  readonly last: ActionRunState | undefined;
  /** Why no other run is sent until the thing is read again: the last may have been done (`unknown`), it goes on and will end the thing (`started`), or it ended it (`ended`). Offer none, and say why. */
  readonly held: 'unknown' | 'started' | 'ended' | undefined;
  /** Puts away what is shown of the last run. A hold stays, but for one of a `live` list. */
  readonly putAway: () => void;
};

/** What a page shows of a run of its own. The key tells it from that of another thing. */
type Shown = { readonly key: string; readonly now: ActionRunState };

/**
 * One action of the page's own plugin on one thing or one type, sent once: no second run while one goes on, an outcome in words, and an outcome that nobody knows kept apart from a failure. A run whose end is unknown is
 * `held` until the thing was read after it, also when the person leaves the page and comes back, but not after a reload of the window or a restart. Read the thing again after any answer but `declined`.
 *
 * It asks nothing itself: the host asks the person where it must (see `runAction`).
 */
export function useActionRun({
  runAction: send,
  pluginID,
  action,
  record,
  type,
  readAt,
  words,
  reviewed,
  ends = false,
}: UseActionRunOptions): ActionRun {
  // Of a type, the key has one member more than of a thing, so the two never meet.
  const key =
    record !== undefined
      ? JSON.stringify([pluginID, action, record.addressKey])
      : type === undefined
        ? undefined
        : JSON.stringify([
            pluginID,
            action,
            type.route.connection,
            type.target.provider,
            type.target.authority,
            type.target.type,
          ]);
  const entry = useSyncExternalStore(subscribe, () => heldOf(key, record));
  const [shown, setShown] = useState<Shown>();
  // The first read that ended after the run, as this page saw it: that one may have begun before it.
  const first = useRef<{ readonly of: Entry; readonly readAt: number }>(undefined);
  const { doing, again } = words;
  // What was said of a run is said no more once another goes on, whichever page sent it.
  if (entry?.state === 'running' && shown !== undefined) {
    setShown(undefined);
  }

  useEffect(() => {
    if (key === undefined || entry === undefined || entry.state === 'running') {
      return;
    }

    if (readAt === 'live') {
      if (entry.seen === true) {
        put(key, undefined);
      }

      return;
    }

    if (readAt === undefined || readAt <= entry.at) {
      return;
    }

    // Putting it away makes another entry of the same run.
    const before = first.current;
    if (before === undefined || !('at' in before.of) || before.of.at !== entry.at) {
      first.current = { of: entry, readAt };
    } else if (readAt > before.readAt) {
      put(key, undefined);
    }
  }, [key, entry, readAt]);

  const run = useCallback(
    async (input: Value) => {
      // Asked of the window's own state, which is newer than the last draw.
      if (key === undefined || heldOf(key, record) !== undefined) {
        return undefined;
      }

      const on =
        record !== undefined
          ? { route: record.route, reference: record.record.reference }
          : type === undefined
            ? undefined
            : { route: type.route, typeTarget: type.target };
      if (on === undefined) {
        return undefined;
      }

      put(key, { state: 'running' });
      let result: ActionRunResult;
      try {
        result = actionRunResultOf(
          await send({
            pluginID,
            request: { ...on, action, input },
            ...(reviewed === undefined ? {} : { reviewed }),
          }),
          { doing, again },
        );
      } catch {
        // It answers outcomes and does not reject. If it does, nobody knows either.
        result = { state: 'unknown', message: untold(again) };
      }

      const at = Date.now();
      const { state } = result;
      const activityId = state === 'succeeded' ? result.activityId : undefined;
      setShown({
        key,
        now:
          state === 'succeeded'
            ? { state, ...(activityId === undefined ? {} : { activityId }) }
            : result,
      });
      const incarnation = record?.record.reference.incarnation;
      put(
        key,
        state === 'unknown'
          ? { state, message: result.message, at }
          : !ends || state !== 'succeeded'
            ? undefined
            : activityId === undefined
              ? { state: 'ended', incarnation, at }
              : { state: 'started', activityId, incarnation, at },
      );
      return result;
    },
    [key, record, type, send, pluginID, action, reviewed, ends, doing, again],
  );
  const putAway = useCallback(() => {
    setShown(undefined);
    const kept = key === undefined ? undefined : entries.get(key);
    if (key !== undefined && kept !== undefined && kept.state !== 'running') {
      put(key, readAt === 'live' ? undefined : { ...kept, seen: true });
    }
  }, [key, readAt]);
  return useMemo(() => {
    const own = shown?.key === key ? shown?.now : undefined;
    return {
      run,
      running: entry?.state === 'running',
      last: shownOf(entry, own),
      held: entry === undefined || entry.state === 'running' ? undefined : entry.state,
      putAway,
    };
  }, [run, entry, shown, key, putAway]);
}

/** What is shown: what the window holds, and else what the page's own last run came to. An unknown end that a later read settled is said no more. */
function shownOf(
  entry: Entry | undefined,
  own: ActionRunState | undefined,
): ActionRunState | undefined {
  if (entry === undefined) {
    return own?.state === 'unknown' ? undefined : own;
  }

  if (entry.state === 'running') {
    return { state: 'running' };
  }

  if (entry.seen === true) {
    return undefined;
  }

  return entry.state === 'unknown'
    ? { state: 'unknown', message: entry.message }
    : {
        state: 'succeeded',
        ...(entry.state === 'started' ? { activityId: entry.activityId } : {}),
      };
}

/** Forgets every run, for a test. */
export function resetActionRunsForTests(): void {
  entries.clear();
}
