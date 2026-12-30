import { isObject } from '../tabs/json';
import { candidateOf, type Cand, type Owner } from './results';
import {
  LIMITS,
  TIMING,
  type ErrorHook,
  type Provider,
  type Scheduler,
  type SearchScope,
  type SourceState,
} from './types';

// Both lanes share a concurrency cap and one deadline. Each answer is told as it comes.

/** A provider that answers asynchronously, with everything the runner needs to ask it and to read what it says. */
export type AsyncSource = {
  readonly id: string;
  readonly provider: Provider;
  readonly owner: Owner;
  readonly pluginName: string;
  readonly title: string;
  /** Rows kept, at most `LIMITS.rowsPerProvider`. */
  readonly limit: number;
};

/** What one source said, the last time it said anything: replaced as a whole when it changes. */
export type Answer = {
  readonly id: string;
  readonly source: AsyncSource;
  readonly state: SourceState;
  /** It looks again by itself, for what changed since: the state that it had, which stands meanwhile. */
  readonly stands: SourceState | undefined;
  /** The rows collected for this request. A pending refresh can still hold its previous rows. */
  readonly rows: readonly Cand[];
  readonly query: string;
  /** How many results the provider has in all, when it returned fewer; else `0`. */
  readonly limited: number;
  readonly partial: boolean;
  readonly live: boolean;
  readonly message: string;
  readonly coverage: string;
  /** A word for the failure: the provider's own (`Starting`), `Timed out`, or `Unavailable`. */
  readonly word: string;
  readonly attempts: number;
  /** Candidates of the answer that were not valid data. */
  readonly invalid: number;
  /** How long the last request took, in milliseconds. */
  readonly ms: number;
  readonly doneAt: number;
};

export type Request = { readonly query: string; readonly scope: SearchScope };

export type RunnerOptions = {
  readonly scheduler: Scheduler;
  /** Called for an answer that leaves others still out. */
  readonly onAnswer: () => void;
  /** Called once for a settled batch, including an empty request or a change from forgetting a source. */
  readonly onSettled: () => void;
  /** Called with a failure of a provider's code that was not an expected one (not a timeout, not an abort). */
  readonly onError: ErrorHook;
};

export type Runner = {
  /** The answers, in the order of the sources of the last `begin`. */
  readonly answers: () => readonly Answer[];
  /**
   * Supersedes everything in flight. Every source settles within `TIMING.timeout` after the last applicable debounce (no debounce when immediate).
   */
  readonly begin: (
    request: Request,
    sources: readonly AsyncSource[],
    options: { readonly immediate: boolean },
  ) => void;
  /** Asks one source again at once; `@live` asks every source whose live updates stopped. */
  readonly retry: (id: string) => boolean;
  /** Asks again every source that failed. Returns how many. */
  readonly retryAll: () => number;
  /** Refreshes one local source. Invalidation supersedes its current run; a background refresh does not delay a pending batch. */
  readonly refresh: (id: string, invalidate?: boolean) => boolean;
  /** The sources that `leaving` names are gone (a plugin left, PO1): their requests are aborted, their answers dropped. */
  readonly forget: (leaving: (source: AsyncSource) => boolean) => boolean;
  /** Aborts everything, clears the timers and drops every answer. */
  readonly stop: () => void;
  readonly pending: () => number;
  readonly inFlight: () => number;
};

type Mode = 'search' | 'retry' | 'refresh';
type Work = { readonly previous: Answer; readonly mode: Mode; readonly lane?: Lane };
type Run = {
  readonly work: Work;
  readonly controller: AbortController;
  readonly startedAt: number;
  timer: unknown;
};
type Lane = { readonly delay: number; ready: boolean; timer: unknown };
type Deadline = { readonly at: number; timer: unknown };

const LIVE_STATES: readonly SourceState[] = ['ready', 'partial', 'limited'];
const NO_SCOPE: SearchScope = { plugin: null, chips: [], scope: null, kind: 'all' };
/** A source of the host's own whose index is in memory: the list waits a moment for it. */
export const isLocal = ({ provider }: AsyncSource): boolean =>
  provider.plugin === 'host' && provider.local === true;

const blank = (source: AsyncSource, query: string): Answer =>
  Object.freeze({
    id: source.id,
    source,
    state: 'pending',
    stands: undefined,
    rows: [],
    query,
    limited: 0,
    partial: false,
    live: true,
    message: '',
    coverage: '',
    word: '',
    attempts: 0,
    invalid: 0,
    ms: 0,
    doneAt: 0,
  });

/** What a provider's answer says, read. A list of candidates, or `{ rows, limited?, partial?, live?, message? }`; anything else is a failure of the provider. */
function normalise(source: AsyncSource, result: unknown): Partial<Answer> {
  const object = isObject(result) && !Array.isArray(result) ? result : undefined;
  const list: unknown = Array.isArray(result) ? result : object?.rows;
  if (!Array.isArray(list)) {
    throw new TypeError(
      'A search provider must answer with a list of candidates, or an object with `rows`.',
    );
  }

  const rows: Cand[] = [];
  const seen = new Set<string>();
  let invalid = 0;
  for (let index = 0, count = Math.min(list.length, source.limit); index < count; index += 1) {
    const cand = candidateOf(list[index], source.owner);
    if (cand === undefined) {
      invalid += 1;
    } else if (!seen.has(cand.key)) {
      seen.add(cand.key);
      rows.push(cand);
    }
  }

  const declared =
    typeof object?.limited === 'number' && Number.isFinite(object.limited)
      ? Math.floor(object.limited)
      : 0;
  const total = Math.max(declared, list.length > source.limit ? list.length : 0);
  const limited = total > rows.length ? total : 0;
  const partial = object?.partial === true;
  const state: SourceState = partial ? 'partial' : limited > 0 ? 'limited' : 'ready';
  return {
    state,
    rows,
    limited,
    partial,
    live: object?.live !== false,
    message: typeof object?.message === 'string' ? object.message : '',
    coverage: typeof object?.coverage === 'string' ? object.coverage : '',
    word: '',
    invalid,
  };
}

const wordOf = (error: unknown): string =>
  isObject(error) && typeof error.word === 'string' && error.word !== ''
    ? error.word
    : 'Unavailable';
const messageOf = (error: unknown, fallback: string): string => {
  const message =
    isObject(error) && typeof error.message === 'string'
      ? error.message
      : typeof error === 'string'
        ? error
        : '';
  return message === '' ? fallback : message;
};

const failure = (state: 'error' | 'timeout', word: string, message: string): Partial<Answer> => ({
  state,
  word,
  message,
  rows: [],
  limited: 0,
  partial: false,
  live: true,
  coverage: '',
  invalid: 0,
});

const timeoutOf = (source: AsyncSource, elapsed: number): Partial<Answer> =>
  failure(
    'timeout',
    'Timed out',
    elapsed >= TIMING.timeout
      ? `${source.title} didn't answer in ${String(TIMING.timeout / 1000)} seconds.`
      : `${source.title} did not answer.`,
  );

export function createRunner(options: RunnerOptions): Runner {
  const { scheduler, onAnswer, onSettled, onError } = options;
  const answers = new Map<string, Answer>();
  const runs = new Map<string, Run>();
  const queue: Work[] = [];
  const localLane: Lane = { delay: TIMING.localDebounce, ready: false, timer: undefined };
  const remoteLane: Lane = { delay: TIMING.debounce, ready: false, timer: undefined };
  const lanes = [localLane, remoteLane];
  let generation = 0;
  let scope = NO_SCOPE;
  let deadline: Deadline | undefined;
  let pumping = false;

  const pending = (): number => runs.size + queue.length;

  const update = (id: string, patch: Partial<Answer>): void => {
    const current = answers.get(id);
    if (current !== undefined) {
      answers.set(id, Object.freeze({ ...current, ...patch }));
    }
  };

  const abort = (run: Run): void => {
    scheduler.clearTimeout(run.timer);
    run.controller.abort();
  };

  const abortRuns = (): void => {
    if (runs.size > 0) {
      const cancelled = [...runs.values()];
      runs.clear();
      for (const run of cancelled) {
        abort(run);
      }
    }
  };

  const clearQueue = (): void => {
    queue.length = 0;
    for (const lane of lanes) {
      scheduler.clearTimeout(lane.timer);
      lane.timer = undefined;
      lane.ready = false;
    }
  };

  const clearDeadline = (): void => {
    if (deadline !== undefined) {
      scheduler.clearTimeout(deadline.timer);
      deadline = undefined;
    }
  };

  const reset = (): void => {
    generation += 1;
    clearQueue();
    clearDeadline();
    answers.clear();
    abortRuns();
  };

  const complete = ({ work, startedAt }: Run, result: Partial<Answer>, now: number): void => {
    const { mode, previous } = work;
    // A background refresh that stays in the same state keeps its place in the status band.
    const doneAt = mode === 'refresh' && previous.state === result.state ? previous.doneAt : now;
    update(previous.id, { ms: Math.round(now - startedAt), doneAt, ...result });
  };

  function expire(cutoff: Deadline, now: number): void {
    if (deadline !== cutoff) {
      return;
    }

    const current = generation;
    // Completed answers survive. A queued source cannot get another full timeout budget.
    for (const { previous } of queue) {
      update(previous.id, { ...timeoutOf(previous.source, 0), ms: 0, doneAt: now });
    }

    for (const run of runs.values()) {
      complete(run, timeoutOf(run.work.previous.source, now - run.startedAt), now);
    }

    clearQueue();
    clearDeadline();
    abortRuns();
    if (generation === current && deadline === undefined) {
      onSettled();
    }
  }

  const armDeadline = (delay: number): void => {
    if (deadline === undefined) {
      const wait = delay + TIMING.timeout;
      const cutoff: Deadline = { at: scheduler.now() + wait, timer: undefined };
      deadline = cutoff;
      cutoff.timer = scheduler.setTimeout(() => {
        expire(cutoff, scheduler.now());
      }, wait);
    }
  };

  function pump(): void {
    if (pumping) {
      return;
    }

    pumping = true;
    try {
      while (
        queue.length > 0 &&
        runs.size < LIMITS.inFlight &&
        deadline !== undefined &&
        scheduler.now() < deadline.at
      ) {
        const index = queue.findIndex((work) => work.lane?.ready !== false);
        const work = queue[index];
        if (work === undefined) {
          break;
        }

        queue.splice(index, 1);
        start(work, deadline);
      }
    } finally {
      pumping = false;
    }

    if (deadline !== undefined && pending() === 0) {
      clearQueue();
      clearDeadline();
      onSettled();
    }
  }

  function start(work: Work, cutoff: Deadline): void {
    const { mode, previous } = work;
    const { id, query, source } = previous;
    const run: Run = {
      work,
      controller: new AbortController(),
      startedAt: scheduler.now(),
      timer: undefined,
    };
    const timeoutAt = Math.min(run.startedAt + TIMING.timeout, cutoff.at);
    runs.set(id, run);
    const current = (): boolean => runs.get(id) === run;
    const finish = (result: Partial<Answer>, now: number): void => {
      if (!current()) {
        return;
      }

      runs.delete(id);
      complete(run, result, now);
      // Release resources after the answer is recorded. Late answers cannot modify it.
      abort(run);
      if (pending() > 0) {
        onAnswer();
      }

      pump();
    };

    const timedOut = (now: number): void => {
      if (now >= cutoff.at) {
        expire(cutoff, now);
      } else {
        finish(timeoutOf(source, now - run.startedAt), now);
      }
    };

    // Promise callbacks can run before a due timer. Only accept answers observed before the cutoff.
    const observedAt = (): number | undefined => {
      if (!current()) {
        return undefined;
      }

      const now = scheduler.now();
      if (now >= timeoutAt) {
        timedOut(now);
        return undefined;
      }

      return now;
    };

    const fail = (error: unknown): void => {
      const now = observedAt();
      if (now === undefined) {
        return;
      }

      if (mode !== 'refresh' || previous.state !== 'error') {
        onError(error, `search() of ${id}`);
      }

      finish(
        failure('error', wordOf(error), messageOf(error, `${source.title} did not answer.`)),
        now,
      );
    };

    // An early local run still gets no more than its own timeout.
    if (timeoutAt < cutoff.at) {
      run.timer = scheduler.setTimeout(() => {
        timedOut(scheduler.now());
      }, TIMING.timeout);
    }

    let answer: Promise<unknown>;
    try {
      answer = Promise.resolve(source.provider.search?.(query, scope, run.controller.signal));
    } catch (error) {
      fail(error);
      return;
    }

    answer
      .then((result) => {
        const now = observedAt();
        if (now !== undefined) {
          finish(normalise(source, result), now);
        }
      })
      .catch(fail);
  }

  const enqueue = (previous: Answer, mode: Mode): void => {
    update(previous.id, {
      state: 'pending',
      stands:
        mode !== 'refresh'
          ? undefined
          : previous.state === 'pending'
            ? previous.stands
            : previous.state,
      attempts: previous.attempts + (mode === 'retry' ? 1 : 0),
    });
    queue.push({ previous, mode });
  };

  const startQueued = (): void => {
    if (queue.length > 0) {
      armDeadline(0);
      pump();
    }
  };

  const retryWhere = (select: (answer: Answer) => boolean): number => {
    let count = 0;
    for (const answer of answers.values()) {
      if (answer.state !== 'pending' && select(answer)) {
        enqueue(answer, 'retry');
        count += 1;
      }
    }

    if (count > 0) {
      startQueued();
    }

    return count;
  };

  return {
    answers: () => [...answers.values()],

    begin: (next, list, { immediate }) => {
      const current = generation + 1;
      reset();
      if (generation !== current) {
        return;
      }

      if (list.length === 0) {
        onSettled();
        return;
      }

      scope = next.scope;
      const query = next.query.trim();
      for (const source of list) {
        const answer = blank(source, query);
        answers.set(source.id, answer);
        const lane = isLocal(source) ? localLane : remoteLane;
        queue.push({ previous: answer, mode: 'search', lane });
      }

      let debounce = 0;
      for (const lane of lanes) {
        if (queue.some((work) => work.lane === lane)) {
          const delay = immediate ? 0 : lane.delay;
          debounce = Math.max(debounce, delay);
          lane.timer = scheduler.setTimeout(() => {
            lane.ready = true;
            pump();
          }, delay);
        }
      }

      armDeadline(debounce);
    },

    retry: (id) =>
      retryWhere(
        id === '@live'
          ? (answer) => !answer.live && LIVE_STATES.includes(answer.state)
          : (answer) => answer.id === id,
      ) > 0,
    retryAll: () => retryWhere(({ state }) => state === 'error' || state === 'timeout'),

    refresh: (id, invalidate) => {
      const answer = answers.get(id);
      if (answer === undefined || !isLocal(answer.source) || (!invalidate && pending() > 0)) {
        return false;
      }

      const run = runs.get(id);
      if (answer.state === 'pending' && run === undefined) {
        // Already queued: it will read the new context when it starts.
        return true;
      }

      enqueue(answer, invalidate ? 'search' : 'refresh');
      if (invalidate) {
        // What it found before is not to be shown while it is asked again.
        update(id, { rows: [], limited: 0 });
      }

      if (run !== undefined) {
        runs.delete(id);
        abort(run);
      }

      startQueued();
      return true;
    },

    forget: (leaving) => {
      const cancelled: Run[] = [];
      let removed = false;
      for (const [id, answer] of answers) {
        if (leaving(answer.source)) {
          answers.delete(id);
          removed = true;
          const run = runs.get(id);
          if (run !== undefined) {
            runs.delete(id);
            cancelled.push(run);
          }
        }
      }

      if (!removed) {
        return false;
      }

      for (let index = queue.length - 1; index >= 0; index -= 1) {
        const work = queue[index];
        if (work !== undefined && !answers.has(work.previous.id)) {
          queue.splice(index, 1);
        }
      }

      const current = generation;
      const before = deadline;
      for (const run of cancelled) {
        abort(run);
      }

      if (generation === current) {
        if (before === undefined && deadline === undefined) {
          onSettled();
        } else {
          pump();
        }
      }

      return true;
    },

    stop: reset,
    pending,
    inFlight: () => runs.size,
  };
}
