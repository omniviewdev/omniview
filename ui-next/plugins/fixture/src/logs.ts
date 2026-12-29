import type { LogFeedCause, LogFeedSource } from '@omniviewdev/kit';
import type {
  LogFeedSummaryV1,
  LogFeedV1,
  LogOpenOptionsV1,
  LogTargetV1,
  PanelHostV1,
} from '@omniviewdev/runtime/ui/pages/v1';
// oxlint-disable-next-line no-restricted-imports -- the lines come from the kit's synthetic feed, which no entry of the kit exports (it is development and documentation only); build.mjs lets this one file into the bundle (docs/ui-next/status/P1b-3a.md, "Fixture plugin")
import { SyntheticFeed } from '../../../../packages/kit/src/components/LogView/syntheticFeed';
import {
  SourcesFeed,
  type FixtureCatalogCall,
  type FixtureLine,
  type SourcesSpec,
} from './sourcesFeed';

export type { FixtureCatalogCall, FixtureLine } from './sourcesFeed';

// The fixture's Logs sessions: the proof of `ctx.panel.logs.open` from outside the host's bundle. Eleven targets of one item, the first eight each over a synthetic feed (neutral lines, the same run every time), one for
// every state of a log the host draws: one that streams and goes on, one that ends, one that fails with a cause, one at 10,000 lines a second (what a hidden session must cost nothing for), one that follows
// TWO sources (the log's Source column, L2: its lines take the two in turn, odd lines the first), one that follows ONE until a check says its second source speaks (`speak()`: the column appears while
// the session is open), a TWIN of the first (its title, another id and another yard as its scope: two tabs of one title, which the strip tells apart by their scope, P1b-3d), and one that makes no line at all (the toolbar's Clear and Copy with nothing to act on, P1b-4a); and the last
// three over a fake feed of a SET of sources (`sourcesFeed.ts`, LOGS-MS): `many`, a catalog of 340 sources over two dimensions with a limit of 20 (the strip is its summary and the picker is the way to the rest), `few`, a catalog of six that the strip can draw as chips, and `reads`, a catalog of three whose feed declares Since and Previous and is read again when the host opens it with other options (S6). The item's detail page lists
// them as commands in its menu, so opening one is what a plugin's resource view does and no header moves. Pressing a command again is a press for the session it opened: the host shows it (P1b-3d). The two that end or fail
// by themselves (1.5 s after they open) can be held live by a check while they open (`hold` and `endHeld`, below), so that a check that presses one again does not race the frames of its page against that second and a half.

/**
 * What a check reads on `window.__fixtureLogs`: how many feeds the host opened, how many it closed, and how many listeners are on the feeds it opened right now (a listener the host or its view did
 * not let go of is a leak the feed itself can see, as a real stream's backend session is).
 */
export type FixtureLogCounters = { opened: number; closed: number; listeners: number };

/**
 * The lines of the fixture's sources, since the page loaded: `emitted` is every line a source made (the feeds that were closed included, the lines past a feed's bound included), `held` the lines the feeds that are
 * open now hold because nobody has read them, `dropped` the lines they dropped past their bound. A source's line is read, held or dropped, so `emitted` is what was read plus `held` plus `dropped`. Nothing is read
 * from a feed to tell it: a log that is hidden reads nothing, and shows as `held` and `dropped` rising by what was `emitted`.
 */
export type FixtureLogStats = {
  readonly emitted: number;
  readonly held: number;
  readonly dropped: number;
};

/**
 * What the counters offer besides the three numbers, as members that are NOT enumerable (`{ ...window.__fixtureLogs }` stays the three numbers a check compares): `stats()`, above, `stopSources()`, which makes
 * every source of a feed that is open go quiet: the feed stays open and listened to and emits nothing more (the negative control of the logs probe: a feed that is simply inactive), `speak()`, which makes
 * the second source of every open feed that has one to give (the `late` session) list itself and write its first line, once: what the runtime's stream does when a container it had not heard of starts to write,
 * `closeCalls`, how many times the host called `close()` on each feed it opened, in the order it opened them, repeats included (`closed` counts a feed once, so a stream closed twice is invisible to it), and
 * `hold(on)` and `endHeld()`: while a hold is on, a feed that opens and would end or fail by itself (`migrate` and `sync`, 1.5 s after they open) stays live instead, until `endHeld()` ends or fails it as its own timer would
 * have, or it is closed. A check that presses a command again needs the stream its second press opened to be live at its third, however slow its page, and the stream of its first press is the one that comes to its state by itself.
 *
 * What a check does to the two sets of sources (`many` and `few`, sourcesFeed.ts): `catalogCalls`, the calls the host made to their catalogs, in order, as plain data (a live list: a control of a probe may add to it and take it away),
 * `refuseSelect(message)`, which makes every selection reject with the words it is given until it is called with none (a hook of the page, so it holds for the sets opened later too), `failSource(id, failure?)`, `removeSource(id)`,
 * `stall(on?)`, which makes every source that is selected fail (also a hook of the page: a set opened while it is on has nothing that streams), `slowNext(ms, deaf?)`, which makes the next page of a catalog answer that late (the signal cuts it
 * short, unless the feed is told it is `deaf` to it: it answers whatever the host did meanwhile, as a feed that does not look at its signal does), `write(lines)`, which writes lines at once, each from a source and at a time of its own (milliseconds from now), and `summary()`, the counts of the set that was opened last and is still open.
 *
 * What a check does to the set that is read again (`reads`, the only one whose feed declares Since and Previous): `opens`, the options each open of it received, in order (a live list, the open that was refused included), `failNextOpen(reason)`, which makes the next open of it throw
 * that reason, once, and `noPrevious(on?)`, which makes every source of the sets opened with the previous reading on end at once with the words that it has no previous instance (a hook of the page, as `stall`),
 * and `failNextStart(reason)`, which makes the next open of it return a feed that is `starting` (it lists no source and writes no line) and fails, once, with that reason as its cause: 50 ms after it was opened, or when `endHeld()` says so while `hold(true)` is on.
 */
export type FixtureLogHooks = {
  readonly stats: () => FixtureLogStats;
  readonly stopSources: () => void;
  readonly speak: () => void;
  readonly hold: (on: boolean) => void;
  readonly endHeld: () => void;
  readonly closeCalls: readonly number[];
  readonly catalogCalls: FixtureCatalogCall[];
  readonly refuseSelect: (message: string | undefined) => void;
  readonly failSource: (
    id: string,
    failure?: { readonly code?: string; readonly message?: string },
  ) => void;
  readonly removeSource: (id: string) => void;
  readonly stall: (on?: boolean) => void;
  readonly slowNext: (ms: number, deaf?: boolean) => void;
  readonly write: (lines: readonly FixtureLine[]) => void;
  readonly summary: () => LogFeedSummaryV1 | undefined;
  readonly opens: LogOpenOptionsV1[];
  readonly failNextOpen: (reason: string) => void;
  readonly noPrevious: (on?: boolean) => void;
  readonly failNextStart: (reason: string) => void;
};

const KEY = '__fixtureLogs';

/** What the counters keep to tell `stats()`, on the object itself because every copy of this file on a page shares one set: the sources of the feeds that are open, and the totals of the ones that were closed. */
type Shared = FixtureLogCounters &
  Omit<FixtureLogHooks, 'closeCalls'> & {
    readonly closeCalls: number[];
    readonly sources: Set<Pick<SyntheticFeed, 'stats' | 'stop'>>;
    readonly speakers: Set<() => void>;
    readonly retired: { emitted: number; dropped: number };
    /** `on`: the feeds that open now are held; `pending`: what ends or fails each held feed that is still open, until `endHeld()` runs it or the feed is closed. */
    readonly holds: { on: boolean; readonly pending: Set<() => void> };
    /** The sets of sources that are open, in the order they were opened, and what a check set for them and for the ones opened later. */
    readonly sets: Set<SourcesFeed>;
    readonly setting: {
      refusal: string | undefined;
      stalled: boolean;
      slow: { ms: number; deaf: boolean };
      noPrevious: boolean;
      failure: string | undefined;
      startFailure: string | undefined;
      reads: number;
    };
  };

/** The counters, made on first use: the plugin and its copy share one window, and so one set. */
function counters(): Shared {
  const found: unknown = Reflect.get(window, KEY);
  if (typeof found === 'object' && found !== null) {
    return found as Shared;
  }

  const sources = new Set<Pick<SyntheticFeed, 'stats' | 'stop'>>();
  const speakers = new Set<() => void>();
  const retired = { emitted: 0, dropped: 0 };
  const holds = { on: false, pending: new Set<() => void>() };
  const closeCalls: number[] = [];
  const catalogCalls: FixtureCatalogCall[] = [];
  const sets = new Set<SourcesFeed>();
  const opens: LogOpenOptionsV1[] = [];
  const setting = {
    refusal: undefined as string | undefined,
    stalled: false,
    slow: { ms: 0, deaf: false },
    noPrevious: false,
    failure: undefined as string | undefined,
    startFailure: undefined as string | undefined,
    reads: 0,
  };
  const made: FixtureLogCounters = { opened: 0, closed: 0, listeners: 0 };
  Object.defineProperties(made, {
    sources: { value: sources },
    speakers: { value: speakers },
    retired: { value: retired },
    holds: { value: holds },
    closeCalls: { value: closeCalls },
    catalogCalls: { value: catalogCalls },
    opens: { value: opens },
    sets: { value: sets },
    setting: { value: setting },
    stats: {
      value: (): FixtureLogStats => {
        let { emitted, dropped } = retired;
        let held = 0;
        for (const feed of sources) {
          const stats = feed.stats();
          emitted += stats.received;
          dropped += stats.dropped;
          held += stats.held;
        }

        return { emitted, held, dropped };
      },
    },
    stopSources: {
      value: (): void => {
        for (const feed of sources) {
          feed.stop();
        }
      },
    },
    speak: {
      value: (): void => {
        for (const speak of [...speakers]) {
          speak();
        }
      },
    },
    hold: {
      value: (on: boolean): void => {
        holds.on = on;
      },
    },
    endHeld: {
      value: (): void => {
        for (const finish of [...holds.pending]) {
          holds.pending.delete(finish);
          finish();
        }
      },
    },
    refuseSelect: {
      value: (message: string | undefined): void => {
        setting.refusal = message;
      },
    },
    failSource: {
      value: (
        id: string,
        failure?: { readonly code?: string; readonly message?: string },
      ): void => {
        for (const set of [...sets]) {
          set.failSource(id, failure);
        }
      },
    },
    removeSource: {
      value: (id: string): void => {
        for (const set of [...sets]) {
          set.removeSource(id);
        }
      },
    },
    stall: {
      value: (on = true): void => {
        setting.stalled = on;
        for (const set of [...sets]) {
          set.refresh();
        }
      },
    },
    slowNext: {
      value: (ms: number, deaf = false): void => {
        setting.slow = { ms, deaf };
      },
    },
    write: {
      value: (lines: readonly FixtureLine[]): void => {
        for (const set of [...sets]) {
          set.write(lines);
        }
      },
    },
    summary: { value: (): LogFeedSummaryV1 | undefined => [...sets].at(-1)?.current() },
    failNextOpen: {
      value: (reason: string): void => {
        setting.failure = reason;
      },
    },
    noPrevious: {
      value: (on = true): void => {
        setting.noPrevious = on;
      },
    },
    failNextStart: {
      value: (reason: string): void => {
        setting.startFailure = reason;
      },
    },
  });
  Reflect.set(window, KEY, made);
  return made as Shared;
}

type Spec = {
  readonly source: string;
  /** The label of the command that opens it. */
  readonly command: string;
  /** Lines a second. */
  readonly rate: number;
  /** Makes the same lines every run. */
  readonly seed: number;
  /** What it does after a moment of lines: ends, or fails. Absent: it goes on. */
  readonly then?: { readonly after: number; readonly state: 'ended' | 'failed' } | undefined;
  /** The sources the lines come from, in turn, listed by the stream with the labels a view shows. Absent: one source, `source/main`. */
  readonly sources?: readonly LogFeedSource[] | undefined;
  /** A source the stream has not heard of at the start: `speak()` lists it with the others and writes its first line (once). The lines the feed makes are still the first sources'. */
  readonly later?: LogFeedSource | undefined;
  /** The yard the session says it is in, when it is not the item's own group: a target that has the title of another and another scope, which the strip tells apart by it (TI1). Absent: the item's group. */
  readonly scope?: string | undefined;
  /** What the target's id and its command's id end with, when the source's name does not tell the target apart: two targets of one title and one scope are two sessions only by their id (P1b-3d: the plugin and the id are the session). Absent: nothing. */
  readonly idSuffix?: string | undefined;
};

/** How long a feed that a check made fail while it starts (`failNextStart`) is `starting`, in ms, when nothing holds it. */
const START_FAILURE_MS = 50;
const CAUSE: LogFeedCause = { stage: 'source', message: 'The source did not answer' };

const SPECS: readonly Spec[] = [
  { source: 'app', command: 'Logs: app', rate: 20, seed: 11 },
  {
    source: 'migrate',
    command: 'Logs: migrate (ends)',
    rate: 20,
    seed: 12,
    then: { after: 1_500, state: 'ended' },
  },
  {
    source: 'sync',
    command: 'Logs: sync (fails)',
    rate: 20,
    seed: 13,
    then: { after: 1_500, state: 'failed' },
  },
  { source: 'audit', command: 'Logs: audit (10,000 lines a second)', rate: 10_000, seed: 14 },
  // The command labels of the sessions after `app` must not CONTAIN `Logs: app`: the seam check clicks the menu item named `Logs: app`, and a name matches as a substring (two matches are an error).
  {
    source: 'pair',
    command: 'Logs: two sources (app and worker)',
    rate: 20,
    seed: 15,
    sources: [
      { id: 'pair/app', label: 'app' },
      { id: 'pair/worker', label: 'worker' },
    ],
  },
  // The second source's name is a container's, as a real stream has them: 13 characters or more, so the view draws it in two halves and cuts it from its start (the full name is its tip).
  {
    source: 'late',
    command: 'Logs: a second source speaks later (init-migrations)',
    rate: 200,
    seed: 16,
    sources: [{ id: 'late/app' }],
    later: { id: 'late/orders-7d8c6f49b-f8q4m/init-migrations' },
  },
  // The same name in another yard: the title of `app`, an id of its own and the south yard as its scope, so the strip has two tabs of one title and each says which yard it is. Last, so the indexes of the others
  // (`window.__logs.open(0)` of the probes) are what they were; its label contains no `Logs: app`.
  {
    source: 'app',
    command: 'Logs: its twin in the south yard',
    rate: 20,
    seed: 17,
    scope: 'south-yard',
    idSuffix: '@south-yard',
  },
  // A session that is connected and makes no line at all (P1b-4a): the toolbar's Clear and Copy have nothing to act on, and say so; Follow and Pause are what they are. After the twin, so the indexes before it are what they were.
  { source: 'quiet', command: 'Logs: no lines yet (quiet)', rate: 0, seed: 18 },
];

/**
 * The sets of sources, after the eight above so that their indexes are what they were (`window.__logs.open(8)` and `open(9)` of the probes). Their command labels contain neither `Logs: app` nor any other label the seam presses by
 * name. `many`: a catalog of 340 sources, units 01 to 34 times parts a to j, the last two parts outside the default rule; the default rule takes 272, of which 20 stream, three fail when they are opened, two end as they are opened, two are
 * not openable yet and 245 wait for a slot. `few`: a catalog of six that is small enough to be listed whole, so that the strip draws a chip for each while they fit: a source in each state but removed (a check removes one). Neither declares Since or Previous: the host draws those controls only for a feed that does,
 * and the strip's sweeps measure a filter row with only the strip in it. `reads`: a catalog of three (one unit, u1, and parts a to c) that streams at once, declares both options, writes lines tagged with the number of the read that made them, and ends `u1/c` with no previous instance when it is opened with the previous reading on.
 */
type SetSpec = { readonly source: string; readonly command: string; readonly sources: SourcesSpec };

const SETS: readonly SetSpec[] = [
  {
    source: 'many',
    command: 'Logs: many sources (340)',
    sources: {
      units: Array.from({ length: 34 }, (_, index) => `unit-${String(index + 1).padStart(2, '0')}`),
      parts: ['a', 'b', 'c', 'd', 'e', 'f', 'g', 'h', 'i', 'j'].map((letter) => `part-${letter}`),
      optional: ['part-i', 'part-j'],
      failed: ['unit-01/part-c', 'unit-02/part-b', 'unit-03/part-d'],
      ended: ['unit-01/part-e', 'unit-02/part-f'],
      pending: ['unit-02/part-g', 'unit-04/part-a'],
      limit: 20,
      ceiling: 100,
      page: 50,
      seed: 31,
    },
  },
  {
    source: 'few',
    command: 'Logs: a few sources (six)',
    sources: {
      units: ['u1', 'u2'],
      parts: ['a', 'b', 'c'],
      optional: [],
      failed: ['u1/b'],
      ended: ['u1/c'],
      pending: ['u2/b'],
      limit: 2,
      ceiling: 10,
      page: 50,
      seed: 32,
    },
  },
  // Three sources that all stream (few enough for the strip to keep its chips beside the two controls at the narrowest window), whose feed declares Since and Previous in words that name no plugin's: the host draws the two controls and reads the log again, in the same session, when the reader changes one. One source has no previous instance.
  {
    source: 'reads',
    command: 'Logs: read again (Since and Previous)',
    sources: {
      units: ['u1'],
      parts: ['a', 'b', 'c'],
      optional: [],
      failed: [],
      ended: [],
      pending: [],
      withoutPrevious: ['u1/c'],
      options: { since: { label: 'Since' }, previous: { label: 'Previous run' } },
      limit: 3,
      ceiling: 10,
      page: 50,
      seed: 33,
    },
  },
];

/** A stream over a synthetic feed: what the host reads (`subscribe`, `read` and the rest are the feed's own) and what it closes. */
function feedOf(spec: Spec): LogFeedV1 {
  const synthetic = new SyntheticFeed({
    rate: spec.rate,
    seed: spec.seed,
    ...(spec.sources === undefined ? {} : { sources: spec.sources }),
  });
  const live = counters();
  live.opened += 1;
  // The place of this feed among the ones the host opened, where the calls to its `close` are counted.
  const place = live.closeCalls.length;
  live.closeCalls.push(0);
  live.sources.add(synthetic);
  // What stops the moment the stream ends or fails on its own, while it has not happened yet.
  let cancel: (() => void) | undefined;
  let closed = false;
  let speaker: (() => void) | undefined;
  if (spec.later !== undefined) {
    const { later } = spec;
    let spoke = false;
    speaker = () => {
      if (!spoke) {
        spoke = true;
        synthetic.setSources([...(spec.sources ?? []), later]);
        synthetic.push([synthetic.line(`${later.id} started`, 'info', later.id)]);
      }
    };

    live.speakers.add(speaker);
  }

  synthetic.start();
  if (spec.then !== undefined) {
    const { after, state } = spec.then;
    const finish = (): void => {
      cancel = undefined;
      synthetic.stop();
      synthetic.setState(state, state === 'failed' ? CAUSE : undefined);
    };

    if (live.holds.on) {
      // Held by a check (`hold`): it comes to its state when `endHeld()` says so, and not `after` ms after it opens.
      live.holds.pending.add(finish);
      cancel = () => {
        live.holds.pending.delete(finish);
      };
    } else {
      const timer = setTimeout(finish, after);
      cancel = () => {
        clearTimeout(timer);
      };
    }
  }

  return {
    subscribe: listening(live, synthetic.subscribe),
    getSnapshot: synthetic.getSnapshot,
    read: synthetic.read,
    stats: synthetic.stats,
    pause: synthetic.pause,
    resume: synthetic.resume,
    close: () => {
      // Every call is counted, the repeats too: `closed` below counts a feed once.
      live.closeCalls[place] = (live.closeCalls[place] ?? 0) + 1;
      if (closed) {
        return;
      }

      closed = true;
      if (speaker !== undefined) {
        live.speakers.delete(speaker);
      }

      cancel?.();
      synthetic.stop();
      // A real stream that is closed is over, and says so; one that had ended or failed keeps what happened to it.
      const { state } = synthetic.getSnapshot();
      if (state === 'starting' || state === 'streaming' || state === 'paused') {
        synthetic.setState('ended');
      }

      // The runtime's stream empties its buffer when it closes, paused or not: one the host keeps after closing it (A21) holds no line, and the view over it keeps the ones it had read. A pause the reader never lifted
      // keeps what a feed holds, so it is lifted first (the state, `ended` now, stays).
      synthetic.resume();
      synthetic.read(Number.MAX_SAFE_INTEGER);

      // The lines it made and dropped stay in the totals; what it still held goes with it.
      retire(live, synthetic);
      live.sources.delete(synthetic);
      live.closed += 1;
    },
  };
}

/** A subscription that counts its listener for as long as it is held: a listener the host or its view does not let go of is a leak the feed itself can see. */
function listening(live: Shared, subscribe: LogFeedV1['subscribe']): LogFeedV1['subscribe'] {
  return (listener) => {
    const stop = subscribe(listener);
    live.listeners += 1;
    let counted = true;
    return () => {
      if (counted) {
        counted = false;
        live.listeners -= 1;
        stop();
      }
    };
  };
}

/** What a feed made and dropped stays in the totals when it closes; what it still held goes with it. */
function retire(live: Shared, feed: Pick<SyntheticFeed, 'stats'>): void {
  const { received, dropped } = feed.stats();
  live.retired.emitted += received;
  live.retired.dropped += dropped;
}

/**
 * A stream over a fake feed of a set of sources: what the host reads (`subscribe`, `read`, the status and the three calls of the catalog are the feed's own) and what it closes, counted as the other streams are. The feed is
 * known to the page's counters while it is open (the hooks of a check reach it there), and reads from them what a check set for the next call and for the sets opened later.
 */
function sourcesOf(spec: SourcesSpec, options: LogOpenOptionsV1 | undefined): LogFeedV1 {
  const live = counters();
  // A set that can be read again is opened for each read: the options are listed whatever becomes of the open, and a check can make the open refuse (the plugin that cannot make the feed).
  let read: number | undefined;
  let startFailure: string | undefined;
  if (spec.options !== undefined) {
    live.opens.push({ ...options });
    live.setting.reads += 1;
    read = live.setting.reads;
    const { failure } = live.setting;
    if (failure !== undefined) {
      live.setting.failure = undefined;
      throw new Error(failure);
    }

    startFailure = live.setting.startFailure;
    live.setting.startFailure = undefined;
  }

  live.opened += 1;
  const place = live.closeCalls.length;
  live.closeCalls.push(0);
  const set = new SourcesFeed(
    spec,
    {
      calls: live.catalogCalls,
      refusal: () => live.setting.refusal,
      stalled: () => live.setting.stalled,
      noPrevious: () => live.setting.noPrevious,
      takeSlow: () => {
        const { slow } = live.setting;
        live.setting.slow = { ms: 0, deaf: false };
        return slow;
      },
    },
    {
      selection: options?.selection,
      limit: options?.limit,
      previous: options?.previous,
      read,
      starting: startFailure !== undefined,
    },
  );
  live.sources.add(set);
  live.sets.add(set);
  // What stops the moment the feed fails while it starts, when a check made it (`failNextStart`): the feed is `starting` until then and does not begin, so it lists no source and writes no line.
  let cancel: (() => void) | undefined;
  if (startFailure === undefined) {
    set.start();
  } else {
    const reason = startFailure;
    const fail = (): void => {
      cancel = undefined;
      set.fail(reason);
    };

    if (live.holds.on) {
      live.holds.pending.add(fail);
      cancel = () => {
        live.holds.pending.delete(fail);
      };
    } else {
      const timer = setTimeout(fail, START_FAILURE_MS);
      cancel = () => {
        clearTimeout(timer);
      };
    }
  }

  let closed = false;
  return {
    subscribe: listening(live, set.subscribe),
    getSnapshot: set.getSnapshot,
    read: set.read,
    stats: set.stats,
    pause: set.pause,
    resume: set.resume,
    sources: set.sources,
    close: () => {
      live.closeCalls[place] = (live.closeCalls[place] ?? 0) + 1;
      if (closed) {
        return;
      }

      closed = true;
      cancel?.();
      // A closed session is over and says so; the buffer is emptied as the runtime's stream empties its own (see `feedOf`).
      set.end();
      set.resume();
      set.read(Number.MAX_SAFE_INTEGER);
      retire(live, set);
      live.sources.delete(set);
      live.sets.delete(set);
      live.closed += 1;
    },
  };
}

/** The item a session is about: its name and its group, which are the route of its page. */
export type LogItem = { readonly name: string; readonly group: string };

/** The sessions of an item, as the targets the host opens: the tab says `<item>/<source>`, the card links to the item. */
export function logTargetsOf(item: LogItem): readonly LogTargetV1[] {
  const resource = {
    label: `Item ${item.name}`,
    kind: 'Item',
    route: { page: 'item', params: { name: item.name, group: item.group } },
  };
  return [
    ...SPECS.map((spec) => ({
      id: `item/${item.name}/${spec.source}${spec.idSuffix ?? ''}`,
      title: `${item.name}/${spec.source}`,
      scope: spec.scope ?? item.group,
      resource,
      open: () => feedOf(spec),
    })),
    ...SETS.map((set) => ({
      id: `item/${item.name}/${set.source}`,
      title: `${item.name}/${set.source}`,
      scope: item.group,
      resource,
      open: (options?: LogOpenOptionsV1) => sourcesOf(set.sources, options),
    })),
  ];
}

/** The stream a row of the connections fixture's list opens (`connection-pages.tsx`): it goes on and never ends, the same lines every run. */
const ROW_SPEC: Spec = { source: 'app', command: 'Logs', rate: 20, seed: 11 };

/**
 * The session of one item of a connection, as the connections fixture's page hands it to the host: the tab says `<item>/app`, the scope is the connection's NAME and the id holds it, so two connections that list one item name are
 * two sessions. The item has no page of its own in that plugin, so the card has no link to follow.
 */
export function connectionLogTargetOf(connection: string, name: string): LogTargetV1 {
  return {
    id: `connection/${connection}/${name}/${ROW_SPEC.source}`,
    title: `${name}/${ROW_SPEC.source}`,
    scope: connection,
    resource: { label: `Item ${name}`, kind: 'Item' },
    open: () => feedOf(ROW_SPEC),
  };
}

/**
 * The commands of an item's menu that open its sessions. A host that has no panel handle (one that predates `ctx.panel`) cannot show them: the commands say so, as a plugin's must (P1b-3b's spec).
 */
export function logCommandsOf(
  item: LogItem,
  panel: PanelHostV1 | undefined,
): ReadonlyArray<{
  readonly id: string;
  readonly label: string;
  readonly onSelect: () => void;
  readonly disabledReason: string | undefined;
}> {
  const targets = logTargetsOf(item);
  return [
    ...SPECS.map((spec) => ({
      id: `logs-${spec.source}${spec.idSuffix ?? ''}`,
      label: spec.command,
    })),
    ...SETS.map((set) => ({ id: `logs-${set.source}`, label: set.command })),
  ].map(({ id, label }, index) => ({
    id,
    label,
    onSelect: () => {
      const target = targets[index];
      if (target !== undefined) {
        panel?.logs.open(target);
      }
    },
    disabledReason:
      panel === undefined ? 'This version of Omniview cannot show logs here.' : undefined,
  }));
}
