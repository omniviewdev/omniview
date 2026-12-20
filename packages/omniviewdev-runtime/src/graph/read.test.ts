import { describe, expectTypeOf, it } from 'vitest';
import type { Changes, CoverageResult, EndReason, Neighbourhood, NodeState, Origin, Resource, Sense, Version, Via } from '../bindings/github.com/omniviewdev/omniview/backend/pkg/graphquery/models';
import type { GraphNeighbourhoodRequest } from '../resource/v2/graph-history';
import type { GraphHistoryEdge, GraphHistoryNeighbourhood, GraphHistoryNode, GraphHistoryResource, GraphHistoryVia, HistoryNeighbourhoodRequestV1 } from '../ui/history';
import type { ReadChanges, ReadCoverageResult, ReadEdge, ReadEndReason, ReadNeighbourhood, ReadNode, ReadNodeState, ReadVersion } from './read';

// The helpers of this folder read the hub's answers as plain data, and a plugin hands them what the hub's generated model holds. These checks are of types, and the type check of the test project runs them: when the hub's model changes in a way that its readers cannot take,
// this file stops compiling, and the change is made here and in the helper, not found in a plugin.
describe('what the helpers read of the hub’s model', () => {
  it('is what the generated classes hold', () => {
    expectTypeOf<Neighbourhood>().toExtend<ReadNeighbourhood<Resource>>();
    expectTypeOf<Changes>().toExtend<ReadChanges>();
    expectTypeOf<Version>().toExtend<ReadVersion>();
    expectTypeOf<CoverageResult>().toExtend<ReadCoverageResult>();
  });

  it('accepts a plugin neighbourhood and exposes the same requested node facts and recorded edge facts', () => {
    expectTypeOf<GraphHistoryNeighbourhood>().toExtend<ReadNeighbourhood<GraphHistoryResource>>();
    expectTypeOf<HistoryNeighbourhoodRequestV1['attributes']>().toEqualTypeOf<GraphNeighbourhoodRequest['attributes']>();
    expectTypeOf<ReadNode['attributes']>().toEqualTypeOf<GraphHistoryNode['attributes']>();
    expectTypeOf<ReadEdge['attributes']>().toEqualTypeOf<GraphHistoryEdge['attributes']>();
  });

  it('keeps the stored sense and origin, and accepts both forms of a paired key', () => {
    expectTypeOf<`${Sense}`>().toEqualTypeOf<NonNullable<ReadEdge['sense']>>();
    expectTypeOf<`${Origin}`>().toEqualTypeOf<NonNullable<ReadEdge['origin']>>();
    expectTypeOf<Via | null>().toExtend<ReadEdge['via']>();
    expectTypeOf<NonNullable<ReadEdge['via']>['with']>().toEqualTypeOf<GraphHistoryVia['with'] | null>();
  });

  it('names every state and every reason a version ends for that the model has', () => {
    expectTypeOf<`${NodeState}`>().toEqualTypeOf<ReadNodeState | ''>();
    expectTypeOf<`${EndReason}`>().toEqualTypeOf<ReadEndReason>();
  });
});
