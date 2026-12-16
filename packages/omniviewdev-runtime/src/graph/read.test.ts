import { describe, expectTypeOf, it } from 'vitest';
import type { Changes, CoverageResult, EndReason, Neighbourhood, NodeState, Resource, Version } from '../bindings/github.com/omniviewdev/omniview/backend/pkg/graphquery/models';
import type { ReadChanges, ReadCoverageResult, ReadEndReason, ReadNeighbourhood, ReadNodeState, ReadVersion } from './read';

// The helpers of this folder read the hub's answers as plain data, and a plugin hands them what the hub's generated model holds. These checks are of types, and the type check of the test project runs them: when the hub's model changes in a way that its readers cannot take,
// this file stops compiling, and the change is made here and in the helper, not found in a plugin.
describe('what the helpers read of the hub’s model', () => {
  it('is what the generated classes hold', () => {
    expectTypeOf<Neighbourhood>().toExtend<ReadNeighbourhood<Resource>>();
    expectTypeOf<Changes>().toExtend<ReadChanges>();
    expectTypeOf<Version>().toExtend<ReadVersion>();
    expectTypeOf<CoverageResult>().toExtend<ReadCoverageResult>();
  });

  it('names every state and every reason a version ends for that the model has', () => {
    expectTypeOf<`${NodeState}`>().toEqualTypeOf<ReadNodeState | ''>();
    expectTypeOf<`${EndReason}`>().toEqualTypeOf<ReadEndReason>();
  });
});
