import { describe, expectTypeOf, it } from 'vitest';
import type * as Hub from '../bindings/github.com/omniviewdev/omniview/backend/pkg/graphquery/models';
import type * as Service from '../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/models';
import type {
  GraphActionRun,
  GraphActionRunsResult,
  GraphAttributeCount,
  GraphCatalogEntry,
  GraphCatalogResult,
  GraphCause,
  GraphChangeKind,
  GraphChangeRun,
  GraphChanges,
  GraphCount,
  GraphCountDirection,
  GraphCountReason,
  GraphCountRow,
  GraphCounts,
  GraphCoverage,
  GraphCoverageResult,
  GraphDangling,
  GraphDependents,
  GraphDiagnostic,
  GraphEdge,
  GraphEdgeChange,
  GraphEndReason,
  GraphExplainReason,
  GraphExplanation,
  GraphFacts,
  GraphFindCount,
  GraphFindKey,
  GraphFindRequest,
  GraphGap,
  GraphHistoryInfo,
  GraphHistoryNodeState,
  GraphHistoryResult,
  GraphHistorySetting,
  GraphHistorySize,
  GraphHistoryUsage,
  GraphIndexState,
  GraphIndexing,
  GraphKeyKind,
  GraphKeysLeft,
  GraphLeftOut,
  GraphLinkCut,
  GraphLinkMode,
  GraphLinked,
  GraphLinkedRoot,
  GraphMatch,
  GraphMatches,
  GraphNeighbourhood,
  GraphNode,
  GraphNodeChange,
  GraphOrigin,
  GraphPath,
  GraphPathDirection,
  GraphPopulation,
  GraphPopulationCoverage,
  GraphRelationshipCount,
  GraphResource,
  GraphSense,
  GraphSkipReason,
  GraphSkipped,
  GraphStatementBudget,
  GraphStatementCost,
  GraphStatementResult,
  GraphStub,
  GraphTarget,
  GraphTruncation,
  GraphTypeCount,
  GraphUnit,
  GraphUnread,
  GraphUnreadReason,
  GraphVersion,
  GraphVia,
  GraphViaKey,
  GraphWatch,
  GraphWatchDelta,
  GraphWatchEndCause,
  GraphWatchKeyChange,
  GraphWatchNudge,
  GraphWatchReset,
  GraphWatchResetCause,
  GraphWatchRunChange,
  GraphWatchRunLink,
  GraphWatchStateFlags,
} from '../resource/v2/graph-history';
import type {
  GraphHistoryAttributeCount,
  GraphHistoryCause,
  GraphHistoryChangeKind,
  GraphHistoryChangeRun,
  GraphHistoryChanges,
  GraphHistoryCount,
  GraphHistoryCountDirection,
  GraphHistoryCountReason,
  GraphHistoryCountRow,
  GraphHistoryCounts,
  GraphHistoryCoverage,
  GraphHistoryCoverageResult,
  GraphHistoryDangling,
  GraphHistoryEdge,
  GraphHistoryEdgeChange,
  GraphHistoryEndReason,
  GraphHistoryFacts,
  GraphHistoryFindCount,
  GraphHistoryFindKey,
  GraphHistoryFindRequest,
  GraphHistoryGap,
  GraphHistoryIndexState,
  GraphHistoryIndexing,
  GraphHistoryKeysLeft,
  GraphHistoryLeftOut,
  GraphHistoryLinkCut,
  GraphHistoryMatch,
  GraphHistoryMatches,
  GraphHistoryNeighbourhood,
  GraphHistoryNode,
  GraphHistoryNodeChange,
  GraphHistoryOrigin,
  GraphHistoryPopulation,
  GraphHistoryPopulationCoverage,
  GraphHistoryRelationshipCount,
  GraphHistoryResource,
  GraphHistorySense,
  GraphHistorySkipReason,
  GraphHistorySkipped,
  GraphHistoryStub,
  GraphHistoryTarget,
  GraphHistoryTruncation,
  GraphHistoryUnit,
  GraphHistoryUnread,
  GraphHistoryUnreadReason,
  GraphHistoryVersion,
  GraphHistoryVersions,
  GraphHistoryVia,
  GraphHistoryViaKey,
} from '../ui/history';
import type { ReadChanges, ReadCoverageResult, ReadNeighbourhood, ReadVersion } from './read';

// The hub's model as the host's pages read it (`resource/v2/graph-history.ts`) is written by hand, as plain data, and the answers of the hub are made of the classes that `bindings/…/graphquery` generates. These checks are of types, and the type check of the test
// project runs them: when the hub changes a member that a reader needs, or what a member holds, this file stops compiling, and the change is made in the model and in its readers, not found in a window.
//
// `Plain` is what a window holds of a generated class: decoded JSON. An enum is its string, a list is a list that a reader never changes, and a class holds its members and nothing else. The model's type of an answer is what the readers need of it, so each check
// says two things of it: that it says nothing the class contradicts (`Loose`: the model may be narrower than the class, as it is when it names the values of a member that the class types as a string, and may leave out what the class has), and that it needs of
// the answer only what the class always has (every member the model requires is one the class requires).

type Plain<T> = 0 extends 1 & T
  ? unknown
  : T extends string
    ? `${T}`
    : T extends readonly (infer Item)[]
      ? readonly Plain<Item>[]
      : T extends object
        ? { [Key in keyof T]: Plain<T[Key]> }
        : T;

type Loose<T> = T extends readonly (infer Item)[] ? readonly Loose<Item>[] : T extends object ? { [Key in keyof T]?: Loose<T[Key]> } : T;

type RequiredKeys<T> = { [Key in keyof T]-?: object extends Pick<T, Key> ? never : Key }[keyof T];

/** The values of an enum that the hub sends: its zero value, the empty string, is the one it never does. */
type Sent<Enum extends string> = Exclude<`${Enum}`, ''>;

/** Compiles when the model's type of a class's answer says nothing that the class contradicts, and requires of it only members that the class requires. */
const agrees = <Class, Model extends Loose<Plain<Class>>>(...needs: [RequiredKeys<Model>] extends [RequiredKeys<Plain<Class>>] ? [] : [never]): void => void needs;

describe('what the model says of the hub’s answers', () => {
  it('is what the generated classes hold, for the reads of a neighbourhood and of its changes', () => {
    agrees<Hub.Neighbourhood, GraphNeighbourhood>();
    agrees<Hub.Node, GraphNode>();
    agrees<Hub.Edge, GraphEdge>();
    agrees<Hub.Coverage, GraphCoverage>();
    agrees<Hub.Truncation, GraphTruncation>();
    agrees<Hub.Skipped, GraphSkipped>();
    agrees<Hub.Unread, GraphUnread>();
    agrees<Hub.Indexing, GraphIndexing>();
    agrees<Hub.KeysLeft, GraphKeysLeft>();
    agrees<Hub.Dangling, GraphDangling>();
    agrees<Hub.LeftOut, GraphLeftOut>();
    agrees<Hub.LinkCut, GraphLinkCut>();
    agrees<Hub.Stub, GraphStub>();
    agrees<Hub.Via, GraphVia>();
    agrees<Hub.ViaKey, GraphViaKey>();
    agrees<Hub.Population, GraphPopulation>();
    agrees<Hub.Changes, GraphChanges>();
    agrees<Hub.NodeChange, GraphNodeChange>();
    agrees<Hub.EdgeChange, GraphEdgeChange>();
    agrees<Hub.ChangeRun, GraphChangeRun>();
    agrees<Hub.Matches, GraphMatches>();
    agrees<Hub.Match, GraphMatch>();
  });

  it('is what the generated classes hold, for the counts, the linked read and the dependents', () => {
    agrees<Hub.Count, GraphCount>();
    agrees<Hub.RelationshipCount, GraphRelationshipCount>();
    agrees<Hub.AttributeCount, GraphAttributeCount>();
    agrees<Hub.Counts, GraphCounts>();
    agrees<Hub.CountRow, GraphCountRow>();
    agrees<Hub.LinkedRoot, GraphLinkedRoot>();
    agrees<Hub.Linked, GraphLinked>();
    agrees<Hub.TypeCount, GraphTypeCount>();
    agrees<Hub.Dependents, GraphDependents>();
  });

  it('is what the generated classes hold, for the versions, the coverage, the paths and the statements', () => {
    agrees<Hub.Version, GraphVersion>();
    agrees<Hub.HistoryResult, GraphHistoryResult>();
    agrees<Hub.Gap, GraphGap>();
    agrees<Hub.PopulationCoverage, GraphPopulationCoverage>();
    agrees<Hub.CoverageResult, GraphCoverageResult>();
    agrees<Hub.Diagnostic, GraphDiagnostic>();
    agrees<Hub.CatalogEntry, GraphCatalogEntry>();
    agrees<Hub.KeyKind, GraphKeyKind>();
    agrees<Hub.CatalogResult, GraphCatalogResult>();
    agrees<Hub.Path, GraphPath>();
    agrees<Hub.Explanation, GraphExplanation>();
    agrees<Hub.ActionRun, GraphActionRun>();
    agrees<Hub.ActionRunsResult, GraphActionRunsResult>();
  });

  // A statement answers a result or a diagnostic and never both, and the model says which by a `null` where the class has a member of each: so what is common to both of its forms is what is checked of it, and its diagnostic is checked on its own.
  it('is what the generated class holds of a statement, for what both of its forms have', () => {
    agrees<Pick<Hub.StatementResult, 'envelopeVersion' | 'settled' | 'skipped' | 'cost' | 'budget'>, Pick<GraphStatementResult, 'envelopeVersion' | 'settled' | 'skipped' | 'cost' | 'budget'>>();
    agrees<Hub.StatementCost, GraphStatementCost>();
    agrees<Hub.StatementBudget, GraphStatementBudget>();
    expectTypeOf<GraphStatementResult['envelopeVersion']>().toExtend<number>();
  });

  it('is what the generated classes hold, for what the history says of itself and for the watch', () => {
    agrees<Service.GraphQueryInfo, GraphHistoryInfo>();
    agrees<Hub.Usage, GraphHistoryUsage>();
    agrees<Hub.Size, GraphHistorySize>();
    agrees<Hub.Setting, GraphHistorySetting>();
    agrees<Hub.Watch, GraphWatch>();
    agrees<Hub.Delta, GraphWatchDelta>();
    agrees<Hub.Nudge, GraphWatchNudge>();
    agrees<Hub.Reset, GraphWatchReset>();
    agrees<Hub.StateFlags, GraphWatchStateFlags>();
    agrees<Hub.KeyChange, GraphWatchKeyChange>();
    agrees<Hub.RunChange, GraphWatchRunChange>();
    agrees<Hub.RunLink, GraphWatchRunLink>();
  });

  // A stub stands for a resource that the caller may not read, and the hub leaves the `reference` out of the resource of one. The model types `reference` as present: a reader of a resource leaves the nodes that have a `stub` out before it reads a reference (the scene
  // does), and it is `GraphNode.stub` that tells a page that a resource is not one it may read. What else the hub says of a resource, the model says.
  it('is what the generated class holds of a resource, but for the reference of a stub', () => {
    expectTypeOf<GraphResource>().toExtend<Loose<Plain<Hub.Resource>>>();
    expectTypeOf<Exclude<RequiredKeys<GraphResource>, 'reference'>>().toExtend<RequiredKeys<Plain<Hub.Resource>>>();
    expectTypeOf<RequiredKeys<Plain<Hub.Resource>>>().not.toHaveProperty('reference');
  });

  it('has the values of every enum of the hub, and no other', () => {
    expectTypeOf<Sent<Hub.NodeState>>().toEqualTypeOf<GraphHistoryNodeState>();
    expectTypeOf<Sent<Hub.EndReason>>().toEqualTypeOf<Exclude<GraphEndReason, ''>>();
    expectTypeOf<Sent<Hub.Cause>>().toEqualTypeOf<GraphCause>();
    expectTypeOf<Sent<Hub.ChangeKind>>().toEqualTypeOf<GraphChangeKind>();
    expectTypeOf<Sent<Hub.Sense>>().toEqualTypeOf<GraphSense>();
    expectTypeOf<Sent<Hub.Origin>>().toEqualTypeOf<GraphOrigin>();
    expectTypeOf<Sent<Hub.SkipReason>>().toEqualTypeOf<GraphSkipReason>();
    expectTypeOf<Sent<Hub.UnreadReason>>().toEqualTypeOf<GraphUnreadReason>();
    expectTypeOf<Sent<Hub.IndexState>>().toEqualTypeOf<GraphIndexState>();
    expectTypeOf<Sent<Hub.LinkMode>>().toEqualTypeOf<GraphLinkMode>();
    expectTypeOf<Sent<Hub.PathDirection>>().toEqualTypeOf<GraphPathDirection>();
    expectTypeOf<Sent<Hub.ExplainReason>>().toEqualTypeOf<GraphExplainReason>();
    expectTypeOf<Sent<Hub.CountDirection>>().toEqualTypeOf<GraphCountDirection>();
    expectTypeOf<Sent<Hub.CountReason>>().toEqualTypeOf<GraphCountReason>();
    expectTypeOf<Sent<Hub.ResetCause>>().toEqualTypeOf<GraphWatchResetCause>();
    expectTypeOf<Sent<Hub.EndCause>>().toEqualTypeOf<GraphWatchEndCause>();
  });

  it('is what the helpers of the graph read', () => {
    expectTypeOf<GraphNeighbourhood>().toExtend<ReadNeighbourhood<GraphResource>>();
    expectTypeOf<GraphChanges>().toExtend<ReadChanges>();
    expectTypeOf<GraphVersion>().toExtend<ReadVersion>();
    expectTypeOf<GraphCoverageResult>().toExtend<ReadCoverageResult>();
  });
});

// The names that a plugin's pages have for these answers are the `ctx.history` contract's (`ui/history.ts`), which `ctx.graph` replaces and which says each of them a second time. The host hands the answers of its reads to the handle as they are, so each of the
// two is the same type as the other: a change of one that is not made of the other stops this file compiling.
describe('what the contract of `ctx.history` says of the same answers', () => {
  it('is what the model says', () => {
    expectTypeOf<GraphHistoryTarget>().toEqualTypeOf<GraphTarget>();
    expectTypeOf<GraphHistoryStub>().toEqualTypeOf<GraphStub>();
    expectTypeOf<GraphHistoryLinkCut>().toEqualTypeOf<GraphLinkCut>();
    expectTypeOf<GraphHistoryIndexState>().toEqualTypeOf<GraphIndexState>();
    expectTypeOf<GraphHistoryIndexing>().toEqualTypeOf<GraphIndexing>();
    expectTypeOf<GraphHistoryKeysLeft>().toEqualTypeOf<GraphKeysLeft>();
    expectTypeOf<GraphHistoryDangling>().toEqualTypeOf<GraphDangling>();
    expectTypeOf<GraphHistoryLeftOut>().toEqualTypeOf<GraphLeftOut>();
    expectTypeOf<GraphHistoryFindRequest>().toEqualTypeOf<GraphFindRequest>();
    expectTypeOf<GraphHistoryFindKey>().toEqualTypeOf<GraphFindKey>();
    expectTypeOf<GraphHistoryFindCount>().toEqualTypeOf<GraphFindCount>();
    expectTypeOf<GraphHistoryFacts>().toEqualTypeOf<GraphFacts>();
    expectTypeOf<GraphHistoryCount>().toEqualTypeOf<GraphCount>();
    expectTypeOf<GraphHistoryCountDirection>().toEqualTypeOf<GraphCountDirection>();
    expectTypeOf<GraphHistoryRelationshipCount>().toEqualTypeOf<GraphRelationshipCount>();
    expectTypeOf<GraphHistoryAttributeCount>().toEqualTypeOf<GraphAttributeCount>();
    expectTypeOf<GraphHistoryCounts>().toEqualTypeOf<GraphCounts>();
    expectTypeOf<GraphHistoryCountReason>().toEqualTypeOf<GraphCountReason>();
    expectTypeOf<GraphHistoryCountRow>().toEqualTypeOf<GraphCountRow>();
    expectTypeOf<GraphHistoryUnit>().toEqualTypeOf<GraphUnit>();
    expectTypeOf<GraphHistoryResource>().toEqualTypeOf<GraphResource>();
    expectTypeOf<GraphHistoryPopulation>().toEqualTypeOf<GraphPopulation>();
    expectTypeOf<GraphHistoryCause>().toEqualTypeOf<GraphCause>();
    expectTypeOf<GraphHistoryTruncation>().toEqualTypeOf<GraphTruncation>();
    expectTypeOf<GraphHistorySkipReason>().toEqualTypeOf<GraphSkipReason>();
    expectTypeOf<GraphHistorySkipped>().toEqualTypeOf<GraphSkipped>();
    expectTypeOf<GraphHistoryCoverage>().toEqualTypeOf<GraphCoverage>();
    expectTypeOf<GraphHistoryUnreadReason>().toEqualTypeOf<GraphUnreadReason>();
    expectTypeOf<GraphHistoryUnread>().toEqualTypeOf<GraphUnread>();
    expectTypeOf<GraphHistoryNode>().toEqualTypeOf<GraphNode>();
    expectTypeOf<GraphHistoryEdge>().toEqualTypeOf<GraphEdge>();
    expectTypeOf<GraphHistoryNeighbourhood>().toEqualTypeOf<GraphNeighbourhood>();
    expectTypeOf<GraphHistoryMatch>().toEqualTypeOf<GraphMatch>();
    expectTypeOf<GraphHistoryMatches>().toEqualTypeOf<GraphMatches>();
    expectTypeOf<GraphHistoryChangeKind>().toEqualTypeOf<GraphChangeKind>();
    expectTypeOf<GraphHistoryNodeChange>().toEqualTypeOf<GraphNodeChange>();
    expectTypeOf<GraphHistoryEdgeChange>().toEqualTypeOf<GraphEdgeChange>();
    expectTypeOf<GraphHistoryChangeRun>().toEqualTypeOf<GraphChangeRun>();
    expectTypeOf<GraphHistoryChanges>().toEqualTypeOf<GraphChanges>();
    expectTypeOf<GraphHistorySense>().toEqualTypeOf<GraphSense>();
    expectTypeOf<GraphHistoryOrigin>().toEqualTypeOf<GraphOrigin>();
    expectTypeOf<GraphHistoryViaKey>().toEqualTypeOf<GraphViaKey>();
    expectTypeOf<GraphHistoryVia>().toEqualTypeOf<GraphVia>();
    expectTypeOf<GraphHistoryEndReason>().toEqualTypeOf<GraphEndReason>();
    expectTypeOf<GraphHistoryVersion>().toEqualTypeOf<GraphVersion>();
    expectTypeOf<GraphHistoryVersions>().toEqualTypeOf<GraphHistoryResult>();
    expectTypeOf<GraphHistoryGap>().toEqualTypeOf<GraphGap>();
    expectTypeOf<GraphHistoryPopulationCoverage>().toEqualTypeOf<GraphPopulationCoverage>();
    expectTypeOf<GraphHistoryCoverageResult>().toEqualTypeOf<GraphCoverageResult>();
  });
});
