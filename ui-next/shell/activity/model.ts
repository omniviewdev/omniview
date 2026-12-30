import { formatUnit, type ActivityTrackPart, type IconName } from '@omniviewdev/kit';
import { failureText } from '../core/failure';
import { capped } from '../core/notices';
import {
  activity,
  type RecentActivity,
  type RunningActivity,
  type WindowActivity,
} from '../activity';
import { HOST_SOURCE } from '../panel/activity';
import type { BatchParent, Operation, OperationsSnapshot } from '../panel/operations/types';
import type { Seeable } from './useSeen';
import { isUnseen } from './unseen';
import {
  ASKS_FACE,
  BATCH_WORDS,
  DECLINED_FACE,
  PARTIAL_FACE,
  STATE_FACES,
  TOLD_FACES,
  UNANSWERED_FACE,
  UNFOLLOWED_FACE,
  type StateFace,
} from '../panel/operations/words';
import { rankOf } from './order';

// The one place that counts and words the activities of the status bar: the operations of the host's activity service and this window's own short work, as rows of one kind. Each is in exactly one class.

/**
 * What an activity asks of a person. `asks`: it waits for an answer; `failed` and `unknown` until they are dealt with; `look`: it runs, but a part of it failed; `lost`: it was running when the window last heard of it; `plugin`: a plugin's own work, which
 * never counts as running; `ended`: nothing is left to do.
 */
export type ActivityClass =
  | 'asks'
  | 'failed'
  | 'unknown'
  | 'look'
  | 'lost'
  | 'running'
  | 'plugin'
  | 'ended';

const WORST_FIRST = [
  'asks',
  'failed',
  'unknown',
  'look',
  'lost',
  'running',
  'plugin',
] as const satisfies readonly ActivityClass[];

export const CLASS_GLYPHS: Readonly<Record<ActivityClass, IconName>> = {
  asks: 'status-warning',
  failed: 'status-error',
  unknown: 'circle-help',
  look: 'status-warning',
  lost: 'cloud-off',
  running: 'loader-circle',
  plugin: 'plug',
  ended: 'status-success',
};

/** How long the run that ended last stays in the bar when nothing else is there. */
export const SUCCESS_SHOWN_MS = 10 * 60_000;

/** An id of this window's own work, which the activity service does not know. */
const WINDOW_ID = 'window:';
export const windowWorkOf = (row: Operation): number | undefined =>
  row.id.startsWith(WINDOW_ID) ? Number(row.id.slice(WINDOW_ID.length)) : undefined;

/** What failed of this window's own work and nobody has seen. */
export const OWN_WORK: Seeable = {
  getSnapshot: () => {
    const ids = activity
      .getSnapshot()
      .recent.filter((work) => work.outcome === 'failed' && !work.dealt && !work.seen)
      .map((work) => `${WINDOW_ID}${String(work.id)}`);
    return { rows: ids.map((id) => ({ id })), unread: { ids } };
  },
  markRead: (ids) => {
    activity.see(new Set(ids.map((id) => Number(id.slice(WINDOW_ID.length)))));
  },
};

function stepOf({ stage, completed, total }: RunningActivity): string {
  const count =
    completed === undefined
      ? ''
      : total === undefined
        ? `${formatUnit(completed, 'count')} completed`
        : `${formatUnit(completed, 'count')} of ${formatUnit(total, 'count')}`;
  return [stage, count].filter((part) => part !== '').join(' · ');
}

const OUTCOMES = { done: 'succeeded', failed: 'failed', cancelled: 'cancelled' } as const;

/** A piece of work keeps its row while it says the same. */
const workRows = new WeakMap<RunningActivity, Operation>();

function kept<T extends RunningActivity>(work: T, make: (work: T) => Operation): Operation {
  const row = workRows.get(work) ?? make(work);
  workRows.set(work, row);
  return row;
}

function rowOfWork(work: RunningActivity): Operation {
  const text = stepOf(work);
  return {
    id: `${WINDOW_ID}${String(work.id)}`,
    title: work.title,
    actorLabel: undefined,
    own: false,
    state: 'running',
    active: true,
    source: { id: HOST_SOURCE, name: '', isHost: true },
    target: undefined,
    startedAt: work.startedAt,
    endedAt: undefined,
    dealt: false,
    cancel: 'none',
    unread: undefined,
    subject: undefined,
    message: undefined,
    ...(work.reads ? { reads: true } : {}),
    progress:
      text === ''
        ? undefined
        : {
            text,
            fraction:
              work.completed === undefined || work.total === undefined
                ? undefined
                : work.completed / work.total,
          },
  };
}

const rowOfEnd = (work: RecentActivity): Operation => {
  const { text, raw } = failureText(work.detail);
  return {
    ...rowOfWork(work),
    state: OUTCOMES[work.outcome],
    active: false,
    progress: undefined,
    endedAt: work.startedAt + work.elapsed,
    dealt: work.dealt,
    unread: work.outcome === 'failed' && !work.dealt && !work.seen ? 'error' : undefined,
    message: [stepOf(work), text].filter((part) => part !== '').join(' · ') || undefined,
    ...(raw === undefined ? {} : { raw }),
  };
};

/** This window's own work as rows, the running first. */
const rowsOfWork = ({ running, recent }: WindowActivity): readonly Operation[] => [
  ...running.map((work) => kept(work, rowOfWork)),
  ...recent.map((work) => kept(work, rowOfEnd)),
];

const isParent = (batch: Operation['batch']): batch is BatchParent => batch?.kind === 'parent';

/** What is wrong in a run that goes on, by its producer's own word of it. */
export function troubleOf({
  active,
  run,
}: Operation): 'failing' | 'outcome unknown' | 'stalled' | 'blocked' | undefined {
  return !active || run === undefined
    ? undefined
    : (run.failed ?? 0) > 0
      ? 'failing'
      : run.unknown
        ? 'outcome unknown'
        : run.stalled
          ? 'stalled'
          : run.blocked
            ? 'blocked'
            : undefined;
}

function classOf(row: Operation, lost: boolean): ActivityClass {
  if (!row.active) {
    return row.dealt || (row.state !== 'failed' && row.state !== 'unknown') ? 'ended' : row.state;
  }

  if (lost && windowWorkOf(row) === undefined) {
    return 'lost';
  }

  if (row.asks) {
    return 'asks';
  }

  if (
    (isParent(row.batch) &&
      row.batch.states.failed + row.batch.states.unknown + (row.batch.stalled ?? 0) > 0) ||
    troubleOf(row) !== undefined
  ) {
    return 'look';
  }

  return row.own ? 'plugin' : 'running';
}

export type Tally = Readonly<Record<ActivityClass, readonly Operation[]>> & {
  /** This window's own work that runs beyond the rows it keeps. It counts as running. */
  readonly unlisted: number;
  /** The plugins that are not heard. */
  readonly muted?: ReadonlySet<string> | undefined;
};

/** Every activity in its class, newest first. A member of a listed batch is not an activity of its own, but for one that went on after it: the batch counts it. */
export function tally(
  {
    rows,
    unavailable,
    muted,
  }: Pick<OperationsSnapshot, 'rows' | 'unavailable'> & Partial<Pick<OperationsSnapshot, 'muted'>>,
  work: WindowActivity,
): Tally {
  const made: Record<ActivityClass, Operation[]> = {
    asks: [],
    failed: [],
    unknown: [],
    look: [],
    lost: [],
    running: [],
    plugin: [],
    ended: [],
  };
  const batches = new Set<string>();
  for (const row of rows) {
    if (isParent(row.batch)) {
      batches.add(row.id);
    }
  }

  for (const row of [...rowsOfWork(work), ...rows]) {
    if (
      row.batch?.kind !== 'child' ||
      row.batch.outlived === true ||
      !batches.has(row.batch.parentId)
    ) {
      made[classOf(row, unavailable !== undefined)].push(row);
    }
  }

  made.ended.sort((a, b) => (b.endedAt ?? b.startedAt) - (a.endedAt ?? a.startedAt));
  return { ...made, unlisted: work.count - work.running.length, muted };
}

const timeOf = (row: Operation): number =>
  row.active ? row.startedAt : (row.endedAt ?? row.startedAt);

/** The rows of a glance: what needs an answer in the host's order, what runs, then what ended, both the newest first. */
export const listed = (all: Tally, messages: readonly Operation[] = []): readonly Operation[] =>
  [...WORST_FIRST.flatMap((kind) => all[kind]), ...all.ended, ...messages].sort(
    (a, b) =>
      Number(b.active) - Number(a.active) ||
      Number(b.asks === true) - Number(a.asks === true) ||
      (a.asks === true && b.asks === true ? rankOf(a) - rankOf(b) : 0) ||
      timeOf(b) - timeOf(a),
  );

/** It ended badly, and nobody has dealt with it. */
export const isOpenFailure = (row: Operation): boolean =>
  (row.state === 'failed' || row.state === 'unknown') && !row.dealt;

/** It only read, nobody asked for it, and it went well, or the window left what it read for: no news to anyone. */
export const isQuietRead = (row: Operation): boolean =>
  row.reads === true &&
  (row.state === 'succeeded' || (row.state === 'cancelled' && windowWorkOf(row) !== undefined));

/** How many rows a list opens with, and how many of what begins later come into it. */
const SHOWN = 8;
/** How many later failures come into it. */
const LATER_FAILURES = 24;

/** The rows of a list that is open. They keep their order while it is: what becomes of one is said in its place, and what is new comes at the end. */
export type Held = {
  readonly rows: readonly Operation[];
  /** How many it opened with. */
  readonly opened: number;
  readonly known: ReadonlySet<string>;
  readonly failed: ReadonlySet<string>;
};

/** A row whose record the window no longer has: as it was last seen, with nothing left to do. */
const gone = (row: Operation): Operation =>
  row.active
    ? { ...row, active: false, state: 'unknown', dealt: true }
    : isOpenFailure(row)
      ? { ...row, dealt: true }
      : row;

const goneRows = new WeakSet<Operation>();
/** The same for a list that holds its rows: nothing can be done with it, and it keeps its object. */
export function goneRow(row: Operation): Operation {
  if (goneRows.has(row)) {
    return row;
  }

  const { retry: _retry, asks: _asks, ...rest } = gone(row);
  const made: Operation = {
    ...rest,
    cancel: 'none',
    unread: undefined,
    subject: undefined,
    connection: undefined,
  };
  goneRows.add(made);
  return made;
}

/** Every failure of the window's own work is listed, because no other place has them. `wanted` are rows to list whatever their class. */
export function hold(all: Tally, before?: Held, wanted: ReadonlySet<string> = new Set()): Held {
  const every = listed(all);
  const now = every.filter((row) => !isQuietRead(row));
  if (before === undefined) {
    const rows = now.filter(
      (row, index) =>
        index < SHOWN ||
        wanted.has(row.id) ||
        (windowWorkOf(row) !== undefined && isOpenFailure(row)),
    );
    return {
      rows,
      opened: rows.length,
      known: new Set(now.map((row) => row.id)),
      failed: new Set(now.filter(isOpenFailure).map((row) => row.id)),
    };
  }

  const current = new Map(every.map((row) => [row.id, row]));
  const rows = before.rows.map((row) => current.get(row.id) ?? gone(row));
  const there = new Set(rows.map((row) => row.id));
  for (const row of now) {
    const failure = isOpenFailure(row);
    const added = rows.length - before.opened;
    if (
      !there.has(row.id) &&
      !(failure ? before.failed : before.known).has(row.id) &&
      ((failure && windowWorkOf(row) !== undefined) || added < (failure ? LATER_FAILURES : SHOWN))
    ) {
      rows.push(row);
    }
  }

  return rows.length === before.rows.length &&
    rows.every((row, index) => row === before.rows[index])
    ? before
    : { ...before, rows };
}

/** The rows of a class that the bar counts: a failure is counted until a person has seen it, and stays in the list until it is dealt with. */
export const counted = (all: Tally, kind: ActivityClass): readonly Operation[] =>
  kind === 'failed' || kind === 'unknown' || kind === 'asks'
    ? all[kind].filter((row) => isUnseen(row, all.muted))
    : all[kind];

export const countOf = (all: Tally, kind: ActivityClass): number =>
  counted(all, kind).length + (kind === 'running' ? all.unlisted : 0);

/** Whether nothing failed of any that the bar counts as failed: a part of each was done, and the rest was not tried or was left out. */
const isCutShort = (all: Tally): boolean =>
  counted(all, 'failed').every((row) => faceOf(row).role === 'attention');

function countWord(all: Tally, kind: (typeof WORST_FIRST)[number]): string {
  const count = countOf(all, kind);
  switch (kind) {
    case 'asks':
      return `${capped(count)} ${count === 1 ? 'needs' : 'need'} an answer`;
    case 'look': {
      const [only] = all.look;
      // Of one operation the word may count its parts; of several it would count the operations.
      return count > 1 || only === undefined
        ? `${String(count)} ${all.look.every((row) => troubleOf(row) === 'stalled') ? 'stalled' : 'need a look'}`
        : `${String(count)} ${troubleOf(only) ?? 'failing'}`;
    }

    case 'lost':
      return `${String(count)} no contact`;
    case 'plugin': {
      const name = all.plugin[0]?.source.name ?? '';
      return `${String(count)} ${all.plugin.every((row) => row.source.name === name) ? name : 'by plugins'}`;
    }

    case 'failed':
      return `${capped(count)} ${isCutShort(all) ? PARTIAL_FACE.word.toLowerCase() : kind}`;
    case 'unknown':
    case 'running':
      return `${kind === 'running' ? String(count) : capped(count)} ${kind}`;
  }
}

/** Since when a run has worked: the time that its question waited is not its own. */
export const workedSince = (row: Pick<Operation, 'startedAt' | 'answeredAt'>): number =>
  row.answeredAt ?? row.startedAt;

/** What an activity is called where there is one line for it: what is done to what. */
export const nameOf = ({ title, object }: Operation): string =>
  object === undefined || title.split(' ').includes(object) ? title : `${title} ${object}`;

/** A long name gives up its middle: both ends tell it apart. */
export function middle(text: string, most: number): string {
  const half = Math.floor((most - 1) / 2);
  return text.length <= most ? text : `${text.slice(0, half)}…${text.slice(-half)}`;
}

/** One part of the bar: a count, or the one activity of its class by its name. */
export type Segment = {
  readonly class: ActivityClass;
  readonly text: string;
  readonly sub?: string | undefined;
  /** It ended, and not well: a person stopped or refused it. */
  readonly isQuiet?: boolean | undefined;
  /** It is of the failed, and nothing of them failed: it needs a look. */
  readonly isCutShort?: boolean | undefined;
  /** When it ended, for one that did. */
  readonly at?: number | undefined;
};

const placed = (row: Operation): string =>
  [middle(nameOf(row), 40), row.target === undefined ? '' : middle(row.target, 24)]
    .filter((part) => part !== '')
    .join(' ');

/** Where work that goes on is, in its producer's words: a run with parts says its phase, else what it says of itself; the name of a step is for work that says no more, and a count for work that has no steps. */
function standsAt({ progress, message, run }: Operation): string | undefined {
  return progress === undefined
    ? (message ?? run?.phase)
    : (run?.phase ??
        (run === undefined && progress.step === undefined ? undefined : message) ??
        progress.step ??
        progress.text);
}

function leftOf(row: Operation): string | undefined {
  if (!isParent(row.batch)) {
    return standsAt(row);
  }

  const { total, states } = row.batch;
  return `${String(states.running + states.starting + states.paused + Math.max(0, total - row.batch.observed))} of ${String(total)} left`;
}

/**
 * The run that ended last, however it ended: an older success in its place would say what is not so. A failure that was seen or cleared is not named again, and neither is anything before it. A run that the person said no to never began, and is left out. So is a read that nobody asked for, and this window's own work: no
 * other window has it, nor this one after a restart.
 */
function lastOf(all: Tally): Operation | undefined {
  let last: Operation | undefined;
  for (const row of [...all.failed, ...all.unknown, ...all.ended]) {
    if (
      !row.own &&
      row.declined !== true &&
      !isQuietRead(row) &&
      windowWorkOf(row) === undefined &&
      (last === undefined || timeOf(row) > timeOf(last))
    ) {
      last = row;
    }
  }

  return last === undefined || last.dealt || isOpenFailure(last) ? undefined : last;
}

const NONE_TOLD: ReadonlySet<string> = new Set();

/** What the bar says: each class that has any, worst first, with a name where one stands alone; with none, the run that ended last. A run in `told` is named by a notice right above the bar, which only counts it. */
export function segmentsOf(all: Tally, told: ReadonlySet<string> = NONE_TOLD): readonly Segment[] {
  const kinds = WORST_FIRST.filter((kind) => countOf(all, kind) > 0);
  if (kinds.length === 0) {
    const last = lastOf(all);
    return last === undefined || told.has(last.id)
      ? []
      : [
          {
            class: 'ended',
            isQuiet: last.state !== 'succeeded',
            text: placed(last),
            sub: faceOf(last).word.toLowerCase(),
            at: last.endedAt ?? last.startedAt,
          },
        ];
  }

  return kinds.map((kind, index): Segment => {
    const [only, second] = counted(all, kind);
    if (
      only === undefined ||
      second !== undefined ||
      index > 0 ||
      countOf(all, kind) > 1 ||
      kind === 'plugin' ||
      kind === 'asks' ||
      told.has(only.id)
    ) {
      return {
        class: kind,
        text: countWord(all, kind),
        ...(kind === 'failed' && isCutShort(all) ? { isCutShort: true } : {}),
      };
    }

    switch (kind) {
      case 'running':
        return { class: kind, text: placed(only), sub: leftOf(only) };
      case 'look':
        return { class: kind, text: placed(only), sub: faceOf(only).word.toLowerCase() };
      case 'lost':
        return { class: kind, text: placed(only), sub: 'no contact' };
      case 'failed':
        return {
          class: kind,
          text: placed(only),
          sub: isCutShort(all) ? faceOf(only).word.toLowerCase() : kind,
          at: only.endedAt ?? only.startedAt,
          ...(isCutShort(all) ? { isCutShort: true } : {}),
        };
      case 'unknown':
        return { class: kind, text: placed(only), sub: kind, at: only.endedAt ?? only.startedAt };
    }
  });
}

/** Whether what it was not seen to finish goes on by itself: of a batch, every member that is not done. */
const isUnfollowed = ({ unfollowed = false, state, batch }: Operation): boolean =>
  unfollowed ||
  (state === 'cancelled' &&
    isParent(batch) &&
    batch.unfollowed !== undefined &&
    batch.states.succeeded + batch.unfollowed === batch.total);

/** Whether a batch that did not reach its end did a part of its work. Its state says failed also where no member failed, as where the rest was not tried or was left out: its count says what became of them. */
export const isPartial = ({ state, batch }: Operation): boolean =>
  state === 'failed' && isParent(batch) && batch.states.succeeded > 0;

/** Nothing of it failed where no member did: it needs a look all the same. */
const partialFace = ({ batch }: Operation): StateFace =>
  isParent(batch) && batch.states.failed === 0
    ? { role: 'attention', word: PARTIAL_FACE.word }
    : PARTIAL_FACE;

/** The state of an activity: the tool's own words, and how many of a batch failed. A failure that was dealt with keeps its word without its colour. */
export function faceOf(row: Operation): StateFace {
  if (row.told !== undefined) {
    return TOLD_FACES[row.told.severity];
  }

  if (row.asks) {
    return ASKS_FACE;
  }

  const trouble = troubleOf(row);
  if (trouble !== undefined) {
    return {
      role: 'attention',
      word:
        trouble === 'failing'
          ? `${(row.run?.failed ?? 0).toLocaleString('en-US')} failing`
          : `${trouble.charAt(0).toUpperCase()}${trouble.slice(1)}`,
    };
  }

  if (row.unanswered) {
    return UNANSWERED_FACE;
  }

  if (row.declined) {
    return DECLINED_FACE;
  }

  if (isUnfollowed(row)) {
    return UNFOLLOWED_FACE;
  }

  if (row.dealt) {
    return {
      role: 'stopped',
      word: (isPartial(row) ? partialFace(row) : STATE_FACES[row.state]).word,
    };
  }

  if (isPartial(row)) {
    return partialFace(row);
  }

  if (isParent(row.batch) && row.batch.states.failed > 0) {
    return row.active
      ? { role: 'attention', word: `${String(row.batch.states.failed)} failed` }
      : STATE_FACES[row.state];
  }

  if (isParent(row.batch) && row.batch.stalled !== undefined) {
    return { role: 'attention', word: `${String(row.batch.stalled)} stalled` };
  }

  if (
    isParent(row.batch) &&
    row.state === 'succeeded' &&
    row.batch.states.running + row.batch.states.starting > 0
  ) {
    return {
      role: 'progress',
      queued: false,
      word: `${String(row.batch.states.running + row.batch.states.starting)} running`,
    };
  }

  return STATE_FACES[row.state];
}

const ROLES = {
  succeeded: 'good',
  running: 'near',
  failed: 'bad',
  denied: 'old',
  cancelled: 'old',
  skipped: 'old',
  unknown: 'old',
  paused: 'old',
  starting: undefined,
} as const;

export type TrackFace = {
  readonly total: number | undefined;
  readonly parts: readonly ActivityTrackPart[];
  readonly text: string | undefined;
};

/** How far an activity that has not ended is. A batch counts its members; other work draws the part its producer says is done, and says its message where there is no count. */
export function trackOf(row: Operation): TrackFace | undefined {
  if (!row.active) {
    return undefined;
  }

  if (isParent(row.batch)) {
    const { total, states } = row.batch;
    return {
      total,
      parts: BATCH_WORDS.flatMap(([state, label]) => {
        const role = ROLES[state];
        return role === undefined ? [] : [{ role, count: states[state], label }];
      }),
      text: undefined,
    };
  }

  const { progress } = row;
  return {
    total: progress?.fraction === undefined ? undefined : 1,
    parts: [{ role: 'good', count: progress?.fraction ?? 0, label: '' }],
    text: standsAt(row),
  };
}

/** What a run that did not reach its end came to: a batch counts what was done and what was left. Other work says how far it was, but no count that reads as complete, and none where its parts say it. */
export function reachedOf(row: Operation): string | undefined {
  if (row.active || row.state === 'succeeded' || row.unanswered) {
    return undefined;
  }

  if (!isParent(row.batch)) {
    return row.run !== undefined || (row.progress?.fraction ?? 1) >= 1
      ? undefined
      : row.progress?.text;
  }

  const { total, states, unfollowed = 0 } = row.batch;
  const goesOn =
    unfollowed === 0 ? [] : [`${String(unfollowed)} ${unfollowed === 1 ? 'goes' : 'go'} on`];
  if (row.state === 'cancelled') {
    const active = states.running + states.starting + states.paused;
    return [
      `${String(states.succeeded)} of ${String(total)} done`,
      ...(active > 0 ? [`${String(active)} running`] : []),
      ...goesOn,
    ].join(', ');
  }

  const told = (['failed', 'unknown', 'succeeded'] as const).filter((state) => states[state] > 0);
  const rest = total - unfollowed - told.reduce((sum, state) => sum + states[state], 0);
  return [
    ...told.map((state) => `${String(states[state])} ${state}`),
    ...goesOn,
    ...(rest > 0 ? [`${String(rest)} left`] : []),
  ].join(', ');
}

/** What a row says of how its run stands or ended. */
export const whyOf = (row: Operation): string | undefined =>
  row.state === 'cancelled' && isParent(row.batch) ? reachedOf(row) : row.message;

const DAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'] as const;
const two = (value: number): string => String(value).padStart(2, '0');

/** When something ended: `14:02` today, `Tue 14:02` in the last six days, else the date. A label rule for the kit's age clock. */
export function endedWhen(
  date: Date,
  now: number,
): { readonly text: string; readonly changesAt: number } {
  const today = new Date(now);
  const midnight = new Date(today.getFullYear(), today.getMonth(), today.getDate() + 1).getTime();
  const days = Math.round(
    (midnight - new Date(date.getFullYear(), date.getMonth(), date.getDate() + 1).getTime()) /
      86_400_000,
  );
  const time = `${two(date.getHours())}:${two(date.getMinutes())}`;
  return {
    text:
      days <= 0
        ? time
        : days < 7
          ? `${DAYS[date.getDay()] ?? ''} ${time}`
          : `${String(date.getFullYear())}-${two(date.getMonth() + 1)}-${two(date.getDate())}`,
    changesAt: midnight,
  };
}

/** The same for the last run in the bar, which is news for ten minutes and then says nothing. */
export function successWhen(
  date: Date,
  now: number,
): { readonly text: string; readonly changesAt: number } {
  const until = date.getTime() + SUCCESS_SHOWN_MS;
  return now < until
    ? { text: endedWhen(date, now).text, changesAt: until }
    : { text: '', changesAt: Infinity };
}
