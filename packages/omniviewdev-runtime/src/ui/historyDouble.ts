import type {
  HistoryChangeV1,
  HistoryChangesRequestV1,
  HistoryCoverageRequestV1,
  HistoryFindRequestV1,
  HistoryHostV1,
  HistoryInfoV1,
  HistoryNeighbourhoodRequestV1,
  HistoryReadOptionsV1,
  HistoryShowRequestV1,
  HistoryShowResultV1,
  HistoryVersionsRequestV1,
} from './history';
import type { GraphActionRunsResult } from '../resource/v2/graph-history';
import type { GraphHistoryChanges, GraphHistoryCoverageResult, GraphHistoryMatches, GraphHistoryNeighbourhood, GraphHistoryVersions } from './history';

// A stand-in for the history handle (`ContextV1.history`), for a plugin's tests of the views it draws from the history. Every read it is asked waits for the test to answer it, so a test chooses the order of the answers, and sees what each read asked
// and whether the view ended it. It holds nothing of a host: no history, no connection, no authority.
//
//   const history = createHistoryDouble();
//   render(<VersionsTab history={history.host} />);
//   history.readsOf('versions')[0]?.answer(versions);   // or `.fail(error)` for a failed read
//
// The double is a test's: a plugin's bundle never imports it.

/** What each read of the handle is asked and answers. */
export type HistoryOperations = {
  readonly info: { readonly request: undefined; readonly answer: HistoryInfoV1 };
  readonly versions: { readonly request: HistoryVersionsRequestV1; readonly answer: GraphHistoryVersions };
  readonly actionRuns: { readonly request: HistoryVersionsRequestV1; readonly answer: GraphActionRunsResult };
  readonly neighbourhood: { readonly request: HistoryNeighbourhoodRequestV1; readonly answer: GraphHistoryNeighbourhood };
  readonly changes: { readonly request: HistoryChangesRequestV1; readonly answer: GraphHistoryChanges };
  readonly coverage: { readonly request: HistoryCoverageRequestV1; readonly answer: GraphHistoryCoverageResult };
  readonly find: { readonly request: HistoryFindRequestV1; readonly answer: GraphHistoryMatches };
};

/** The reads of the handle, by name. */
export type HistoryOperation = keyof HistoryOperations;

/** One read the double was asked: what it asked, and the ways the test settles it. A read that is settled, or that its view ended, is settled for good: a second answer is ignored. */
export type HistoryDoubleRead<Operation extends HistoryOperation = HistoryOperation> = {
  [Name in Operation]: {
    readonly operation: Name;
    /** What the read asked, as the view gave it. `undefined` for `info`, which asks nothing. */
    readonly request: HistoryOperations[Name]['request'];
    /** Answers the read. */
    readonly answer: (value: HistoryOperations[Name]['answer']) => void;
    /** Fails the read with `error`: what the host's rejection would be (a `parseAppError`-readable value). */
    readonly fail: (error: unknown) => void;
    /** Whether the view ended the read by aborting its signal. */
    readonly aborted: () => boolean;
  };
}[Operation];

export type HistoryDouble = {
  /** What a test puts in the context it gives a page: `{ history: double.host }`. */
  readonly host: HistoryHostV1;
  /** Every read made so far, in order. */
  readonly reads: () => readonly HistoryDoubleRead[];
  /** The reads of one operation made so far, in order. */
  readonly readsOf: <Operation extends HistoryOperation>(operation: Operation) => ReadonlyArray<HistoryDoubleRead<Operation>>;
  /** What `show` was asked, in order. */
  readonly shown: () => readonly HistoryShowRequestV1[];
  /** Tells every page that listens (`host.onChange`) that the history changed, as the host does: the flags a test names are set and the others are not. */
  readonly change: (flags?: Partial<HistoryChangeV1>) => void;
  /** Says whether pages are told of changes (`host.onLive`): live until a test says otherwise. */
  readonly live: (live: boolean) => void;
  /** How many pages listen to changes and to liveness now: a test of a page that goes asks that it is none. */
  readonly listening: () => { readonly changes: number; readonly live: number };
};

/** The rejection of a read whose view aborted its signal: a cancellation, as `isCancelledError` reads it. */
const cancellation = (): Error => Object.assign(new Error('The read was cancelled.'), { name: 'AbortError' });

/** `show` answers `{ ok: true }` unless a test gives its own answer. */
export function createHistoryDouble(show: (request: HistoryShowRequestV1) => HistoryShowResultV1 = () => ({ ok: true })): HistoryDouble {
  const made: HistoryDoubleRead[] = [];
  const shown: HistoryShowRequestV1[] = [];
  const changeListeners = new Set<(change: HistoryChangeV1) => void>();
  const liveListeners = new Set<(live: boolean) => void>();
  let isLive = true;

  async function read<Operation extends HistoryOperation>(operation: Operation, request: HistoryOperations[Operation]['request'], options: HistoryReadOptionsV1 | undefined): Promise<HistoryOperations[Operation]['answer']> {
    const signal = options?.signal;
    return new Promise<HistoryOperations[Operation]['answer']>((resolve, reject) => {
      let settled = false;
      let aborted = false;
      const finish = (settle: () => void): void => {
        if (!settled) {
          settled = true;
          settle();
        }
      };

      const onAbort = (): void => {
        aborted = true;
        finish(() => {
          reject(cancellation());
        });
      };

      // The entry is one object for every operation: the union of the entries is what `reads` hands out, and `readsOf` narrows it by `operation`.
      const entry = {
        operation,
        request,
        answer: (value: HistoryOperations[Operation]['answer']) => {
          finish(() => {
            resolve(value);
          });
        },
        fail: (error: unknown) => {
          finish(() => {
            reject(error);
          });
        },
        aborted: () => aborted,
      } as unknown as HistoryDoubleRead;
      made.push(entry);
      if (signal?.aborted === true) {
        onAbort();
      } else {
        signal?.addEventListener('abort', onAbort, { once: true });
      }
    });
  }

  const host: HistoryHostV1 = Object.freeze({
    info: async (options) => read('info', undefined, options),
    versions: async (request, options) => read('versions', request, options),
    actionRuns: async (request, options) => read('actionRuns', request, options),
    neighbourhood: async (request, options) => read('neighbourhood', request, options),
    changes: async (request, options) => read('changes', request, options),
    coverage: async (request, options) => read('coverage', request, options),
    find: async (request, options) => read('find', request, options),
    show: (request) => {
      shown.push(request);
      return show(request);
    },
    onChange: (listener) => {
      changeListeners.add(listener);
      return () => {
        changeListeners.delete(listener);
      };
    },
    onLive: (listener) => {
      liveListeners.add(listener);
      listener(isLive);
      return () => {
        liveListeners.delete(listener);
      };
    },
  });

  return {
    host,
    reads: () => [...made],
    // Each entry was made by `read` for the operation it names, so the ones of an operation hold that operation's request and answer.
    readsOf: <Operation extends HistoryOperation>(operation: Operation) => made.filter((entry) => entry.operation === operation) as unknown as ReadonlyArray<HistoryDoubleRead<Operation>>,
    shown: () => [...shown],
    change: (flags) => {
      const change: HistoryChangeV1 = { data: flags?.data ?? false, recording: flags?.recording ?? false, record: flags?.record ?? false };
      for (const listener of [...changeListeners]) {
        listener(change);
      }
    },
    live: (live) => {
      isLive = live;
      for (const listener of [...liveListeners]) {
        listener(live);
      }
    },
    listening: () => ({ changes: changeListeners.size, live: liveListeners.size }),
  };
}
