import type {
  LogFeedBatch,
  LogFeedLevel,
  LogFeedLine,
  LogFeedSourceState,
  LogFeedStats,
} from '@omniviewdev/kit';
import type {
  LogFacetV1,
  LogFacetValuePageV1,
  LogFeedDimensionV1,
  LogFeedOptionsV1,
  LogFeedSnapshotV1,
  LogFeedSourcesV1,
  LogFeedSourceV1,
  LogFeedSummaryV1,
  LogSelectionResultV1,
  LogSourceFilterV1,
  LogSourcePageV1,
  LogSourceQueryV1,
  LogSourceRowV1,
  LogSourceRuleV1,
  LogSourceSelectionV1,
} from '@omniviewdev/runtime/ui/pages/v1';
// oxlint-disable-next-line no-restricted-imports -- the feed's buffer, wake-ups and pause are the kit's synthetic feed's, which no entry of the kit exports (it is development and documentation only); build.mjs lets this one file into the bundle (docs/ui-next/status/P1b-3a.md, "Fixture plugin")
import { SyntheticFeed } from '../../../../packages/kit/src/components/LogView/syntheticFeed';

// A fake feed of a SET of sources: the fixture's stand-in for a plugin that streams the logs of a controller-owned set (LOGS-MS). It implements the widened contract of a log feed (plugins/contract/v1.ts) the way a plugin on the SDK's
// v2 scheduler does, over a catalog that is the product of two dimensions, `unit` and `part`, with nothing in it that names what the sources are:
//
//   - the selection (rules, names, exclusions) and the limit decide which sources hold a slot, in the scheduler's order (named sources first, then rank, then id); the others wait for one, and a source that cannot be opened fails, ends,
//     or is not openable yet, whatever the slots say. The states and the counts follow every change, and a change of the selection, the limit or the catalog is a new revision;
//   - the status lists the sources that are selected (the limit and 100 more), or every source while the catalog holds 50 or fewer, each with its state and the words behind it;
//   - the calls of the catalog page it with keyset cursors over (label, id), match a text and filter by dimension and state as the SDK's `ListSources` does, count the values of each dimension with the first page and page through them all;
//   - it writes lines from the sources that stream, with the clocks and the delays of several writers (so a line may arrive before an older one of another source), a replay for each source that starts, flagged as one, and a line of its own
//     (`origin: 'system'`) when a source that streamed fails, is removed or comes back after it was turned off.
//
// A check changes what it does through `SourcesControl` and the members of the feed that `logs.ts` hands to its hooks: it can make a selection reject, a source fail, a source be removed, every source stall, a page be late and a line be written
// at a time of its own. Time is the page's: every clock here is a timer, and `close` and `stop` leave none.

/** What a set is made of: its catalog is `units` x `parts`, and the sources that do not open as any other. */
export type SourcesSpec = {
  readonly units: readonly string[];
  readonly parts: readonly string[];
  /** The parts that are outside the default rule: in the catalog, and not selected by a rule that takes the defaults. */
  readonly optional: readonly string[];
  /** Ids of the sources that fail when they are opened, that end as soon as they have written what they held, and that are not openable yet. */
  readonly failed: readonly string[];
  readonly ended: readonly string[];
  readonly pending: readonly string[];
  /** How many sources may stream at once to begin with, and the most that may. */
  readonly limit: number;
  readonly ceiling: number;
  /** How many sources a page of the catalog holds when the query names no number. */
  readonly page: number;
  /** Makes the same lines every run. */
  readonly seed: number;
  /**
   * What the set's resource supports, with the words a view shows for each. Left unset the feed declares nothing, and a view draws neither Since nor Previous. A set that declares them is one a check reads again: its lines carry the
   * number of the read that made them, and it takes the options of an open (`previous`).
   */
  readonly options?: LogFeedOptionsV1 | undefined;
  /** Ids of the sources that have no previous instance: with the previous reading on they end at once, with the words of it, and write nothing. */
  readonly withoutPrevious?: readonly string[] | undefined;
};

/** One call of the catalog, as plain data: what a check reads of what the host asked, whether it was answered, and whether the host cut it short before that (a signal that aborts after the answer is no cut). */
export type FixtureCatalogCall = {
  readonly call: 'list' | 'facetValues' | 'select';
  readonly asked: Readonly<Record<string, unknown>>;
  answered: boolean;
  aborted: boolean;
};

/** A line a check writes: from which source, when (milliseconds from now: negative is older), the text, and what the line says of itself. */
export type FixtureLine = {
  readonly source: string;
  readonly at?: number | undefined;
  readonly text: string;
  readonly level?: LogFeedLevel | undefined;
  readonly replay?: boolean | undefined;
};

/** What the page holds for every set it has opened: the calls it was asked, and what a check set that applies to the next call and to the sets opened later. */
export type SourcesControl = {
  readonly calls: FixtureCatalogCall[];
  /** The words a selection is refused with, while a check wants it refused. */
  readonly refusal: () => string | undefined;
  /** Whether every source that is selected fails. */
  readonly stalled: () => boolean;
  /** How long the next page of the catalog takes, in ms, and whether the feed looks at its signal while it takes it (`deaf`: it does not, and answers whatever the host did meanwhile); it is taken once. */
  readonly takeSlow: () => { readonly ms: number; readonly deaf: boolean };
  /** Whether no source has a previous instance, for the sets opened with the previous reading on. */
  readonly noPrevious: () => boolean;
};

/** What `list` and `facetValues` filter by: the first dimension is the one that decides the hue, as the snapshot says. */
const DIMENSIONS: readonly LogFeedDimensionV1[] = [
  { key: 'unit', label: 'Unit' },
  { key: 'part', label: 'Part' },
];

const FAILURE = { code: 'FORBIDDEN', message: 'Forbidden: reading this source is not allowed' };
const ENDED_MESSAGE = 'The source finished';
const PENDING_MESSAGE = 'No instance to read yet';
const CLOSED_MESSAGE = 'The session was closed';
const NO_PREVIOUS_MESSAGE = 'No previous instance';

/** The clock of the writers, in ms. */
const TICK_MS = 50;
/** The chance that a source that streams writes a line in a tick: about 1.6 lines a second each. */
const RATE = 0.08;
/** How many lines a source that starts writes as its replay, and how far apart they are (the newest is the last 200 ms old). */
const REPLAY_LINES = 6;
const REPLAY_GAP_MS = 200;
/** The levels of the replay of a set that is read again, in the order of its lines: a level filter keeps some of them and hides the others. */
const READ_LEVELS: readonly LogFeedLevel[] = ['info', 'warn', 'info', 'error', 'info', 'debug'];
/** The replay of a source that starts is over this long after it started, and the sources that start together finish one after another. */
const REPLAY_MS = 100;
const REPLAY_STEP_MS = 15;
/** A catalog this big or smaller is listed whole in the status; a bigger one lists the sources that are selected, up to the limit and this many more. */
const WHOLE = 50;
const EXTRA = 100;
const FACET_VALUES = 20;
const MAX_PAGE = 200;
const NAMED_MAX = 5_000;

const NOUNS = ['request', 'job', 'batch', 'snapshot', 'task', 'sync'];
const VERBS = ['handled', 'queued', 'retried', 'flushed', 'compacted', 'committed'];

/** A small seeded generator (mulberry32): a number in [0, 1). */
function seeded(seed: number): () => number {
  let state = seed >>> 0;
  return () => {
    state = (state + 0x6d2b79f5) >>> 0;
    let t = state;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

type Fate = 'open' | 'pending' | 'failed' | 'ended' | 'none';

/** A source of the catalog: what it is, and what it is doing now. */
type Entry = {
  readonly id: string;
  readonly labels: Readonly<Record<string, string>>;
  readonly rank: number;
  readonly default: boolean;
  /** How far behind the page's clock its writer's clock is, in ms. */
  readonly lag: number;
  readonly fate: Fate;
  state: LogFeedSourceState;
  message: string | undefined;
  code: string | undefined;
  waitingReason: string | undefined;
  replay: 'replaying' | 'live' | undefined;
  pinned: boolean;
  /** The source has written (or replayed) what it held: a later start of it is a resume, and a failure or a removal of it is a line the log keeps. */
  started: boolean;
  /** The order the sources failed in, from 1; 0 for one that has not failed. */
  failedAt: number;
};

type Failure = { readonly code: string; readonly message: string };

const same = (a: LogSourceSelectionV1, b: LogSourceSelectionV1): boolean =>
  JSON.stringify(a) === JSON.stringify(b);
const clean = <T>(value: T): T => JSON.parse(JSON.stringify(value)) as T;

const hasText = (entry: Entry, text: string): boolean => {
  const wanted = text.trim().toLowerCase();
  return (
    wanted === '' ||
    [entry.id, ...Object.values(entry.labels)].join('\n').toLowerCase().includes(wanted)
  );
};

const hasValue = (entry: Entry, filter: LogSourceFilterV1): boolean => {
  const value = entry.labels[filter.key];
  const has = value !== undefined && filter.values.includes(value);
  return filter.not === true ? !has : has;
};

const covers = (rule: LogSourceRuleV1, entry: Entry): boolean =>
  (rule.defaultsOnly !== true || entry.default) &&
  hasText(entry, rule.text ?? '') &&
  (rule.where ?? []).every((filter) => hasValue(entry, filter));

const compare = (a: string, b: string): number => (a < b ? -1 : a > b ? 1 : 0);

/** Whether a signal is already aborted: the call is not made. */
function checked(signal: AbortSignal | undefined): void {
  if (signal?.aborted === true) {
    throw signal.reason as Error;
  }
}

export class SourcesFeed {
  readonly sources: LogFeedSourcesV1;
  /** The kit's feed that holds the lines and tells the listeners: the status the host reads is this one's, with the members of a set of sources added. */
  readonly base: SyntheticFeed;
  private readonly entries: readonly Entry[];
  private readonly byId = new Map<string, Entry>();
  /** The same entries in the order the catalog's pages have: by label, then id. */
  private readonly sorted: readonly Entry[];
  private readonly random: () => number;
  private selection: LogSourceSelectionV1;
  private limit: number;
  private revision = 1;
  private readonly removed = new Set<string>();
  private readonly failures = new Map<string, Failure>();
  private failureCount = 0;
  private endMessage: string | undefined;
  private summary: LogFeedSummaryV1;
  private stalled:
    | { readonly failureClass: string; readonly failed: number; readonly message: string }
    | undefined;
  private listed: readonly LogFeedSourceV1[] = [];
  /** Counts the changes of what the status says beyond the kit's own: the snapshot is the same object until it changes. */
  private version = 0;
  private snapshot:
    | { readonly base: unknown; readonly version: number; readonly value: LogFeedSnapshotV1 }
    | undefined;
  private timer: ReturnType<typeof setInterval> | undefined;
  private readonly flips = new Set<ReturnType<typeof setTimeout>>();
  private closed = false;
  /** What the lines of a set that is read again begin with: the number of the read, so that a check tells the lines of two reads apart. Unset for the sets that are not. */
  private readonly tag: string | undefined;

  constructor(
    private readonly spec: SourcesSpec,
    private readonly control: SourcesControl,
    opened: {
      readonly selection?: LogSourceSelectionV1 | undefined;
      readonly limit?: number | undefined;
      readonly previous?: boolean | undefined;
      readonly read?: number | undefined;
      readonly starting?: boolean | undefined;
    } = {},
  ) {
    this.random = seeded(spec.seed);
    this.tag = opened.read === undefined ? undefined : `[read ${String(opened.read)}]`;
    const lacking = new Set(
      opened.previous === true
        ? control.noPrevious()
          ? spec.units.flatMap((unit) => spec.parts.map((part) => `${unit}/${part}`))
          : (spec.withoutPrevious ?? [])
        : [],
    );
    const failed = new Set(spec.failed);
    const ended = new Set(spec.ended);
    const pending = new Set(spec.pending);
    this.entries = spec.units.flatMap((unit, unitIndex) =>
      spec.parts.map((part, partIndex): Entry => {
        const id = `${unit}/${part}`;
        const rank = unitIndex * spec.parts.length + partIndex;
        return {
          id,
          labels: { unit, part },
          rank,
          default: !spec.optional.includes(part),
          lag: (rank * 37) % 90,
          fate: lacking.has(id)
            ? 'none'
            : failed.has(id)
              ? 'failed'
              : ended.has(id)
                ? 'ended'
                : pending.has(id)
                  ? 'pending'
                  : 'open',
          state: 'available',
          message: undefined,
          code: undefined,
          waitingReason: undefined,
          replay: undefined,
          pinned: false,
          started: false,
          failedAt: 0,
        };
      }),
    );
    for (const entry of this.entries) {
      this.byId.set(entry.id, entry);
    }

    this.sorted = [...this.entries].sort((a, b) => compare(a.id, b.id));
    this.selection = clean(
      opened.selection ?? { rules: [{ defaultsOnly: true }], include: [], exclude: [] },
    );
    this.limit = this.clamp(opened.limit ?? spec.limit);
    this.base = new SyntheticFeed({
      rate: 0,
      seed: spec.seed,
      dimensions: DIMENSIONS,
      marked: false,
      ...(opened.starting === true ? { state: 'starting' as const } : {}),
    });
    this.summary = this.count();
    this.sources = {
      list: async (query, cursor, signal) => this.list(query, cursor, signal),
      facetValues: async (key, text, cursor, signal) => this.facetValues(key, text, cursor, signal),
      select: async (selection, limit) => this.select(selection, limit),
    };
  }

  // ---- the feed the host reads ----

  readonly subscribe = (listener: () => void): (() => void) => this.base.subscribe(listener);
  readonly read = (maxLines: number): LogFeedBatch => this.base.read(maxLines);
  readonly stats = (): LogFeedStats => this.base.stats();
  readonly pause = (): void => {
    this.base.pause();
  };

  readonly resume = (): void => {
    this.base.resume();
  };

  readonly getSnapshot = (): LogFeedSnapshotV1 => {
    const base = this.base.getSnapshot();
    if (this.snapshot?.base === base && this.snapshot.version === this.version) {
      return this.snapshot.value;
    }

    const value: LogFeedSnapshotV1 = {
      ...base,
      sources: this.listed,
      summary: this.summary,
      ...(this.spec.options === undefined ? {} : { options: this.spec.options }),
      ...(this.stalled === undefined ? {} : { stalled: this.stalled }),
      ...(this.endMessage === undefined ? {} : { endMessage: this.endMessage }),
    };
    this.snapshot = { base, version: this.version, value };
    return value;
  };

  /** The counts as the feed last said them. */
  current(): LogFeedSummaryV1 {
    return this.summary;
  }

  // ---- driving it ----

  /** Begins: the sources that hold a slot start (each with its replay), and the writers' clock runs. */
  start(): void {
    this.apply();
    this.timer = setInterval(this.tick, TICK_MS);
  }

  /** Every writer goes quiet; the status and the catalog stay. */
  stop(): void {
    if (this.timer !== undefined) {
      clearInterval(this.timer);
      this.timer = undefined;
    }

    this.base.stop();
  }

  /** The session is over: nothing more is written, no clock is left, and the status says so. */
  end(message: string = CLOSED_MESSAGE): void {
    this.closed = true;
    this.stop();
    for (const timer of this.flips) {
      clearTimeout(timer);
    }

    this.flips.clear();
    this.endMessage = message;
    this.version += 1;
    this.base.setState('ended');
  }

  /** The feed could not be made after all, and says so while it was still starting (a check's): it fails with these words as its cause, and nothing is written. */
  fail(message: string): void {
    if (this.closed) {
      return;
    }

    this.stop();
    this.version += 1;
    this.base.setState('failed', { stage: 'source', message });
  }

  /** Makes a source fail with a class and words of its own (a check's). Nothing for a source the catalog does not have or has lost. */
  failSource(id: string, failure: Partial<Failure> = {}): void {
    const entry = this.byId.get(id);
    if (entry === undefined || this.removed.has(id)) {
      return;
    }

    this.failures.set(id, {
      code: failure.code ?? FAILURE.code,
      message: failure.message ?? FAILURE.message,
    });
    this.apply();
  }

  /** Takes a source out of the catalog (a check's): a new revision. Nothing for a source the catalog does not have or has lost already. */
  removeSource(id: string): void {
    if (!this.byId.has(id) || this.removed.has(id)) {
      return;
    }

    this.removed.add(id);
    this.revision += 1;
    this.apply();
  }

  /** The stall of the page changed (a check made every selected source fail, or let them): the states are worked out again. */
  refresh(): void {
    this.apply();
  }

  /** Writes lines a check chose, at once and in the order it gave. */
  write(lines: readonly FixtureLine[]): void {
    const now = Date.now();
    this.base.push(
      lines.map((line) =>
        this.make(line.source, now + (line.at ?? 0), line.text, {
          level: line.level,
          replay: line.replay,
        }),
      ),
    );
  }

  // ---- the scheduler ----

  private clamp(limit: number): number {
    return Math.min(
      this.spec.ceiling,
      Math.max(1, Math.floor(Number.isFinite(limit) ? limit : this.spec.limit)),
    );
  }

  private isSelected(entry: Entry): boolean {
    return (
      !this.removed.has(entry.id) &&
      !this.selection.exclude.includes(entry.id) &&
      (this.selection.include.includes(entry.id) ||
        this.selection.rules.some((rule) => covers(rule, entry)))
    );
  }

  /**
   * Works out the state of every source and tells what changed. The sources that are selected are taken in the order of the scheduler (named first, then rank, then id): one that cannot be opened fails (a check's failure, the
   * stall, or its own), one that is not openable yet is pending, one that ends as it is opened is ended, and the others take a slot while there are any and wait for one when there are none. A source that was not streaming and is now
   * starts: its replay, or a line that says it resumed.
   */
  private apply(): void {
    const before = new Map(this.entries.map((entry) => [entry.id, entry.state]));
    const named = new Set(this.selection.include);
    const picked = this.entries.filter((entry) => this.isSelected(entry));
    picked.sort((a, b) => Number(named.has(b.id)) - Number(named.has(a.id)) || a.rank - b.rank);
    for (const entry of this.entries) {
      entry.state = this.removed.has(entry.id) ? 'removed' : 'available';
      entry.message = undefined;
      entry.code = undefined;
      entry.waitingReason = undefined;
      entry.pinned = false;
    }

    let slots = this.limit;
    for (const entry of picked) {
      entry.pinned = named.has(entry.id);
      const failure =
        entry.fate === 'none'
          ? undefined
          : this.control.stalled()
            ? FAILURE
            : (this.failures.get(entry.id) ?? (entry.fate === 'failed' ? FAILURE : undefined));
      if (entry.fate === 'none') {
        entry.state = 'ended';
        entry.message = NO_PREVIOUS_MESSAGE;
      } else if (failure !== undefined) {
        entry.state = 'failed';
        entry.code = failure.code;
        entry.message = failure.message;
      } else if (entry.fate === 'pending') {
        entry.state = 'pending';
        entry.message = PENDING_MESSAGE;
      } else if (entry.fate === 'ended') {
        entry.state = 'ended';
        entry.message = ENDED_MESSAGE;
      } else if (slots > 0) {
        slots -= 1;
        entry.state = 'streaming';
      } else {
        entry.state = 'waiting';
        entry.waitingReason = 'limit';
      }
    }

    const now = Date.now();
    const lines: LogFeedLine[] = [];
    let starts = 0;
    for (const entry of this.entries) {
      const was = before.get(entry.id);
      if (entry.state === was) {
        continue;
      }

      if (entry.state === 'streaming') {
        starts += 1;
        lines.push(...this.begin(entry, now, starts));
      } else if (entry.state === 'ended' && !entry.started) {
        entry.started = true;
        entry.replay = 'live';
        if (entry.fate !== 'none') {
          lines.push(...this.replayOf(entry, now));
        }
      } else if (entry.state === 'failed') {
        this.failureCount += 1;
        entry.failedAt = this.failureCount;
        if (entry.started) {
          lines.push(
            this.make(entry.id, now, `failed: ${entry.message ?? FAILURE.message}`, {
              level: 'error',
              origin: 'system',
            }),
          );
        }
      } else if (entry.state === 'removed' && entry.started) {
        lines.push(
          this.make(entry.id, now, 'removed from the catalog', { level: 'info', origin: 'system' }),
        );
      }

      if (entry.state !== 'streaming') {
        entry.replay = entry.state === 'ended' ? 'live' : undefined;
      }
    }

    if (lines.length > 0) {
      this.base.push(lines);
    }

    this.changed();
  }

  /** A source starts streaming: its replay while it has not been here, and a line that says it resumed when it has. */
  private begin(entry: Entry, now: number, order: number): readonly LogFeedLine[] {
    const resumed = entry.started;
    entry.started = true;
    if (resumed) {
      entry.replay = 'live';
      return [this.make(entry.id, now, 'resumed', { level: 'info', origin: 'system' })];
    }

    entry.replay = 'replaying';
    const timer = setTimeout(
      () => {
        this.flips.delete(timer);
        if (entry.state === 'streaming' && entry.replay === 'replaying') {
          entry.replay = 'live';
          this.changed();
        }
      },
      REPLAY_MS + REPLAY_STEP_MS * order,
    );
    this.flips.add(timer);
    return this.replayOf(entry, now);
  }

  /** The lines a source held when it was opened: older than any it writes after, flagged as a replay. */
  private replayOf(entry: Entry, now: number): readonly LogFeedLine[] {
    return Array.from({ length: REPLAY_LINES }, (_, index) =>
      this.make(
        entry.id,
        now - (REPLAY_LINES - index) * REPLAY_GAP_MS,
        this.tagged(`earlier ${this.pick(NOUNS)} ${this.hex()} ${this.pick(VERBS)}`),
        {
          level:
            this.tag === undefined ? 'info' : (READ_LEVELS[index % READ_LEVELS.length] ?? 'info'),
          replay: true,
        },
      ),
    );
  }

  /** A tick of the writers: each source that streams may write a line, stamped with its own clock, which is behind the page's by its lag. */
  private readonly tick = (): void => {
    const now = Date.now();
    const lines: LogFeedLine[] = [];
    for (const entry of this.entries) {
      if (entry.state === 'streaming' && entry.replay === 'live' && this.random() < RATE) {
        const roll = this.random();
        const level: LogFeedLevel =
          roll < 0.7 ? 'info' : roll < 0.85 ? 'warn' : roll < 0.92 ? 'error' : 'debug';
        lines.push(
          this.make(
            entry.id,
            now - entry.lag,
            this.tagged(
              `${this.pick(NOUNS)} ${this.hex()} ${this.pick(VERBS)} in ${String(Math.floor(this.random() * 90) + 2)}ms`,
            ),
            { level },
          ),
        );
      }
    }

    if (lines.length > 0) {
      this.base.push(lines);
    }
  };

  private tagged(text: string): string {
    return this.tag === undefined ? text : `${this.tag} ${text}`;
  }

  private pick(list: readonly string[]): string {
    return list[Math.floor(this.random() * list.length)] ?? '';
  }

  private hex(): string {
    return Math.floor(this.random() * 0xffffff)
      .toString(16)
      .padStart(6, '0');
  }

  /** A line of a source: numbered by the feed, stamped at `at`. */
  private make(
    source: string,
    at: number,
    text: string,
    extra: {
      readonly level?: LogFeedLevel | undefined;
      readonly replay?: boolean | undefined;
      readonly origin?: 'system' | undefined;
    } = {},
  ): LogFeedLine {
    const made = this.base.line(text, extra.level, source);
    return {
      ...made,
      timestamp: new Date(at).toISOString(),
      ...(extra.replay === true ? { replay: true } : {}),
      ...(extra.origin === undefined ? {} : { origin: extra.origin }),
    };
  }

  // ---- what the status says ----

  /** The counts of the sources as they stand, and what makes the session stall: every selected source failed and none waits or is not openable yet. */
  private count(): LogFeedSummaryV1 {
    const tally: Record<string, number> = {
      streaming: 0,
      waiting: 0,
      pending: 0,
      failed: 0,
      ended: 0,
    };
    let failed: Entry | undefined;
    let latest: Entry | undefined;
    for (const entry of this.entries) {
      const found = tally[entry.state];
      if (found !== undefined) {
        tally[entry.state] = found + 1;
      }

      if (entry.state === 'failed') {
        failed = failed === undefined || entry.failedAt < failed.failedAt ? entry : failed;
        latest = latest === undefined || entry.failedAt > latest.failedAt ? entry : latest;
      }
    }

    const selected =
      (tally.streaming ?? 0) +
      (tally.waiting ?? 0) +
      (tally.pending ?? 0) +
      (tally.failed ?? 0) +
      (tally.ended ?? 0);
    const failureClass = latest?.code ?? '';
    this.stalled =
      failed !== undefined &&
      (tally.streaming ?? 0) === 0 &&
      (tally.waiting ?? 0) === 0 &&
      (tally.pending ?? 0) === 0
        ? { failureClass, failed: tally.failed ?? 0, message: failed.message ?? FAILURE.message }
        : undefined;
    return {
      total: this.entries.length - this.removed.size,
      selected,
      streaming: tally.streaming ?? 0,
      waiting: tally.waiting ?? 0,
      pending: tally.pending ?? 0,
      failed: tally.failed ?? 0,
      failureClass,
      limit: this.limit,
      ceiling: this.spec.ceiling,
      revision: this.revision,
      catalogStopped: false,
    };
  }

  private listing(): readonly LogFeedSourceV1[] {
    const of = (entry: Entry): LogFeedSourceV1 => ({
      id: entry.id,
      label: entry.id,
      labels: entry.labels,
      state: entry.state,
      ...(entry.message === undefined ? {} : { message: entry.message }),
      ...(entry.replay === undefined ? {} : { replay: entry.replay }),
      selected: entry.state !== 'available' && entry.state !== 'removed',
      pinned: entry.pinned,
      ...(entry.waitingReason === undefined ? {} : { waitingReason: entry.waitingReason }),
      ...(entry.code === undefined ? {} : { code: entry.code }),
    });
    const live = this.entries.filter((entry) => entry.state !== 'removed');
    const whole = live.length <= WHOLE;
    const shown = whole ? live : live.filter((entry) => entry.state !== 'available');
    // Named sources come first, so that the limit and the 100 more that the status lists never leave one out.
    shown.sort((a, b) => Number(b.pinned) - Number(a.pinned) || a.rank - b.rank);
    const listed = whole ? shown : shown.slice(0, this.limit + EXTRA);
    // A source that is gone from the catalog stays listed, as removed, while the log may hold its lines.
    return [
      ...listed,
      ...this.entries.filter((entry) => entry.state === 'removed' && entry.started),
    ].map(of);
  }

  /** A change of the states, the counts or the listing: the status is new, and the listeners are told. */
  private changed(): void {
    this.summary = this.count();
    this.listed = this.listing();
    this.version += 1;
    // The kit's feed tells its listeners when the listing is set: that is the one way into it, and it makes the status new.
    this.base.setSources(this.listed);
  }

  // ---- the calls of the catalog ----

  private record(
    call: FixtureCatalogCall['call'],
    asked: Readonly<Record<string, unknown>>,
    signal: AbortSignal | undefined,
  ): FixtureCatalogCall {
    const entry: FixtureCatalogCall = {
      call,
      asked: clean(asked),
      answered: false,
      aborted: false,
    };
    this.control.calls.push(entry);
    signal?.addEventListener(
      'abort',
      () => {
        entry.aborted = !entry.answered;
      },
      { once: true },
    );
    return entry;
  }

  /** Waits `ms` (a timer, which the signal cuts short unless the feed is `deaf` to it), or only for the next turn. */
  private async wait(ms: number, signal: AbortSignal | undefined, deaf = false): Promise<void> {
    if (deaf && ms > 0) {
      await new Promise<void>((resolve) => {
        setTimeout(resolve, ms);
      });
      return;
    }

    checked(signal);
    if (ms <= 0) {
      await Promise.resolve();
      checked(signal);
      return;
    }

    await new Promise<void>((resolve, reject) => {
      const cut = (): void => {
        clearTimeout(timer);
        reject(signal?.reason as Error);
      };

      const timer = setTimeout(() => {
        signal?.removeEventListener('abort', cut);
        resolve();
      }, ms);
      signal?.addEventListener('abort', cut, { once: true });
    });
  }

  private matches(entry: Entry, query: LogSourceQueryV1, except: string | undefined): boolean {
    if (
      !hasText(entry, query.text ?? '') ||
      !(query.where ?? []).every((filter) => filter.key === except || hasValue(entry, filter))
    ) {
      return false;
    }

    const states = query.states ?? [];
    return states.length === 0 ? entry.state !== 'removed' : states.includes(entry.state);
  }

  private row(entry: Entry): LogSourceRowV1 {
    return {
      id: entry.id,
      label: entry.id,
      labels: entry.labels,
      state: entry.state,
      ...(entry.message === undefined ? {} : { message: entry.message }),
      ...(entry.code === undefined ? {} : { code: entry.code }),
      ...(entry.waitingReason === undefined ? {} : { waitingReason: entry.waitingReason }),
      selected: entry.state !== 'available' && entry.state !== 'removed',
      pinned: entry.pinned,
      kind: 'log',
      default: entry.default,
    };
  }

  /** The values of a dimension among the sources that match everything but that dimension's own filter: at most 20, the most frequent first. */
  private facetOf(key: string, query: LogSourceQueryV1): LogFacetV1 {
    const counts = new Map<string, number>();
    for (const entry of this.entries) {
      const value = entry.labels[key];
      if (value !== undefined && this.matches(entry, query, key)) {
        counts.set(value, (counts.get(value) ?? 0) + 1);
      }
    }

    const values = [...counts].sort((a, b) => b[1] - a[1] || compare(a[0], b[0]));
    return {
      key,
      values: values.slice(0, FACET_VALUES).map(([value, count]) => ({ value, count })),
      more: values.length > FACET_VALUES,
    };
  }

  private async list(
    query: LogSourceQueryV1,
    cursor: string | undefined,
    signal: AbortSignal | undefined,
  ): Promise<LogSourcePageV1> {
    const made = this.record('list', { query, cursor }, signal);
    const slow = this.control.takeSlow();
    await this.wait(slow.ms, signal, slow.deaf);
    made.answered = true;
    const found = this.sorted.filter((entry) => this.matches(entry, query, undefined));
    const asked = query.limit ?? this.spec.page;
    const size = Math.min(
      MAX_PAGE,
      Math.max(1, Math.floor(Number.isFinite(asked) ? asked : this.spec.page)),
    );
    let from = 0;
    if (cursor !== undefined) {
      const after = this.keyOf(cursor);
      from = found.findIndex((entry) => compare(entry.id, after) > 0);
      from = from < 0 ? found.length : from;
    }

    const rows = found.slice(from, from + size);
    const last = rows.at(-1);
    const next =
      last !== undefined && from + size < found.length
        ? JSON.stringify([last.id, last.id])
        : undefined;
    const page: LogSourcePageV1 = {
      sources: rows.map((entry) => this.row(entry)),
      next,
      revision: this.revision,
    };
    return cursor === undefined
      ? {
          ...page,
          total: this.entries.length - this.removed.size,
          matching: found.length,
          facets: DIMENSIONS.map((dimension) => this.facetOf(dimension.key, query)),
        }
      : page;
  }

  /** The id a cursor leads on from: the cursor is the (label, id) of the last row of a page, and a label is an id here. */
  private keyOf(cursor: string): string {
    try {
      const key: unknown = JSON.parse(cursor);
      if (Array.isArray(key) && typeof key[1] === 'string') {
        return key[1];
      }
    } catch {
      // Not a cursor this feed gave: the error below says so.
    }

    throw new Error('The cursor is not one this feed gave.');
  }

  private async facetValues(
    key: string,
    text: string,
    cursor: string | undefined,
    signal: AbortSignal | undefined,
  ): Promise<LogFacetValuePageV1> {
    const made = this.record('facetValues', { key, text, cursor }, signal);
    await this.wait(0, signal);
    made.answered = true;
    const counts = new Map<string, number>();
    for (const entry of this.entries) {
      const value = entry.labels[key];
      if (
        value !== undefined &&
        !this.removed.has(entry.id) &&
        value.toLowerCase().includes(text.trim().toLowerCase())
      ) {
        counts.set(value, (counts.get(value) ?? 0) + 1);
      }
    }

    const values = [...counts].sort((a, b) => compare(a[0], b[0]));
    const after = cursor === undefined ? undefined : this.keyOf(cursor);
    const from = after === undefined ? 0 : values.findIndex(([value]) => compare(value, after) > 0);
    const rest = from < 0 ? [] : values.slice(from);
    const page = rest.slice(0, FACET_VALUES);
    const last = page.at(-1);
    return {
      values: page.map(([value, count]) => ({ value, count })),
      next:
        last !== undefined && rest.length > FACET_VALUES
          ? JSON.stringify([last[0], last[0]])
          : undefined,
    };
  }

  private async select(
    selection: LogSourceSelectionV1,
    limit: number | undefined,
  ): Promise<LogSelectionResultV1> {
    const made = this.record('select', { selection, limit }, undefined);
    await this.wait(0, undefined);
    made.answered = true;
    if (this.closed) {
      throw new Error('The log session has ended.');
    }

    const refusal = this.control.refusal();
    if (refusal !== undefined) {
      throw new Error(refusal);
    }

    if (selection.include.length + selection.exclude.length > NAMED_MAX) {
      throw new Error('A selection names at most 5,000 sources one by one.');
    }

    const next = clean(selection);
    const taken = limit === undefined ? this.limit : this.clamp(limit);
    if (!same(next, this.selection) || taken !== this.limit) {
      this.selection = next;
      this.limit = taken;
      this.revision += 1;
      this.apply();
    }

    return { revision: this.revision, limit: this.limit };
  }
}
