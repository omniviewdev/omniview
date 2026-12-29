import type {
  GraphCatalogRequest,
  GraphCatalogResult,
  GraphChanges,
  GraphCoverageRequest,
  GraphCoverageResult,
  GraphDependents,
  GraphDependentsRequest,
  GraphDiffRequest,
  GraphExplainRequest,
  GraphExplanation,
  GraphFindRequest,
  GraphHistoryInfoRequest,
  GraphHistoryRequest,
  GraphHistoryResult,
  GraphLinked,
  GraphMatches,
  GraphNeighbourhood,
  GraphNeighbourhoodRequest,
  GraphPath,
  GraphPathRequest,
} from '../resource/v2/graph-history';
import type {
  GraphByHandleV1,
  GraphLinkedByHandleV1,
  GraphHostV1,
  GraphPageActionRunsRequest,
  GraphPageActionRunsResult,
  GraphPageChangesRequest,
  GraphPageInfo,
  GraphReadOptionsV1,
  GraphShowRequestV1,
  GraphShowResultV1,
} from './graphHost';

// A stand-in for the graph handle (`ContextV1.graph`), for a plugin's tests of the views it draws from the graph. Every read it is asked waits for the test to answer it, so a test chooses the order of the answers, and sees what each read asked
// and whether the view ended it. It holds nothing of a host: no history, no connection, no authority. What a view binds with `useBinding` is not the handle's: a test stands in for that hook itself.
//
//   const graph = createGraphDouble();
//   render(<VersionsTab graph={graph.host} />);
//   graph.readsOf('history')[0]?.answer(versions);   // or `.fail(error)` for a failed read
//
// The double is a test's: a plugin's bundle never imports it.

/** What each read of the handle is asked and answers. */
export type GraphOperations = {
  readonly info: {
    readonly request: GraphByHandleV1<GraphHistoryInfoRequest>;
    readonly answer: GraphPageInfo;
  };
  readonly neighbourhood: {
    readonly request: GraphByHandleV1<GraphNeighbourhoodRequest>;
    readonly answer: GraphNeighbourhood;
  };
  readonly linked: { readonly request: GraphLinkedByHandleV1; readonly answer: GraphLinked };
  readonly history: {
    readonly request: GraphByHandleV1<GraphHistoryRequest>;
    readonly answer: GraphHistoryResult;
  };
  readonly changes: {
    readonly request: GraphByHandleV1<GraphPageChangesRequest>;
    readonly answer: GraphChanges;
  };
  readonly find: { readonly request: GraphFindRequest; readonly answer: GraphMatches };
  readonly path: {
    readonly request: GraphByHandleV1<GraphPathRequest>;
    readonly answer: GraphPath;
  };
  readonly diff: {
    readonly request: GraphByHandleV1<GraphDiffRequest>;
    readonly answer: GraphChanges;
  };
  readonly explain: {
    readonly request: GraphByHandleV1<GraphExplainRequest>;
    readonly answer: GraphExplanation;
  };
  readonly dependents: {
    readonly request: GraphByHandleV1<GraphDependentsRequest>;
    readonly answer: GraphDependents;
  };
  readonly coverage: {
    readonly request: GraphCoverageRequest;
    readonly answer: GraphCoverageResult;
  };
  readonly catalog: {
    readonly request: GraphByHandleV1<GraphCatalogRequest>;
    readonly answer: GraphCatalogResult;
  };
  readonly actionRuns: {
    readonly request: GraphByHandleV1<GraphPageActionRunsRequest>;
    readonly answer: GraphPageActionRunsResult;
  };
};

/** The reads of the handle, by name. */
export type GraphOperation = keyof GraphOperations;

/** One read the double was asked: what it asked, and the ways the test settles it. A read that is settled, or that its view ended, is settled for good: a second answer is ignored. */
export type GraphDoubleRead<Operation extends GraphOperation = GraphOperation> = {
  [Name in Operation]: {
    readonly operation: Name;
    /** What the read asked, as the view gave it. */
    readonly request: GraphOperations[Name]['request'];
    /** Answers the read. */
    readonly answer: (value: GraphOperations[Name]['answer']) => void;
    /** Fails the read with `error`: what the host's rejection would be (a `parseAppError`-readable value). */
    readonly fail: (error: unknown) => void;
    /** Whether the view ended the read by aborting its signal. */
    readonly aborted: () => boolean;
  };
}[Operation];

export type GraphDouble = {
  /** What a test puts in the context it gives a page: `{ graph: double.host }`. */
  readonly host: GraphHostV1;
  /** Every read made so far, in order. */
  readonly reads: () => readonly GraphDoubleRead[];
  /** The reads of one operation made so far, in order. */
  readonly readsOf: <Operation extends GraphOperation>(
    operation: Operation,
  ) => ReadonlyArray<GraphDoubleRead<Operation>>;
  /** What `show` was asked, in order. */
  readonly shown: () => readonly GraphShowRequestV1[];
};

/** The rejection of a read whose view aborted its signal: a cancellation, as `isCancelledError` reads it. */
const cancellation = (): Error =>
  Object.assign(new Error('The read was cancelled.'), { name: 'AbortError' });

/** `show` answers `{ ok: true }` unless a test gives its own answer. */
export function createGraphDouble(
  show: (request: GraphShowRequestV1) => GraphShowResultV1 = () => ({ ok: true }),
): GraphDouble {
  const made: GraphDoubleRead[] = [];
  const shown: GraphShowRequestV1[] = [];

  function read<Operation extends GraphOperation>(operation: Operation) {
    return async (
      request: GraphOperations[Operation]['request'],
      options?: GraphReadOptionsV1,
    ): Promise<GraphOperations[Operation]['answer']> => {
      const signal = options?.signal;
      let settled = false;
      // The executor form because this package's lib predates `Promise.withResolvers`.
      let resolve!: (answer: GraphOperations[Operation]['answer']) => void;
      let reject!: (error: unknown) => void;
      const promise = new Promise<GraphOperations[Operation]['answer']>((onValue, onError) => {
        resolve = (answer) => {
          settled = true;
          onValue(answer);
        };
        reject = (error) => {
          settled = true;
          onError(error);
        };
      });
      let aborted = false;
      const onAbort = (): void => {
        if (settled) {
          return;
        }

        aborted = true;
        reject(cancellation());
      };

      // The entry is one object for every operation: the union of the entries is what `reads` hands out, and `readsOf` narrows it by `operation`. A promise takes its first settlement and no other.
      if (signal?.aborted === true) {
        // A read ended before it was made is not a read of the host.
        onAbort();
      } else {
        made.push({
          operation,
          request,
          answer: resolve,
          fail: reject,
          aborted: () => aborted,
        } as unknown as GraphDoubleRead);
        signal?.addEventListener('abort', onAbort, { once: true });
      }

      return promise;
    };
  }

  const host: GraphHostV1 = Object.freeze({
    info: read('info'),
    neighbourhood: read('neighbourhood'),
    linked: read('linked'),
    history: read('history'),
    changes: read('changes'),
    find: read('find'),
    path: read('path'),
    diff: read('diff'),
    explain: read('explain'),
    dependents: read('dependents'),
    coverage: read('coverage'),
    catalog: read('catalog'),
    actionRuns: read('actionRuns'),
    show: (request) => {
      shown.push(request);
      return show(request);
    },
  });

  return {
    host,
    reads: () => [...made],
    // Each entry was made by `read` for the operation it names, so the ones of an operation hold that operation's request and answer.
    readsOf: <Operation extends GraphOperation>(operation: Operation) =>
      made.filter((entry) => entry.operation === operation) as unknown as ReadonlyArray<
        GraphDoubleRead<Operation>
      >,
    shown: () => [...shown],
  };
}
