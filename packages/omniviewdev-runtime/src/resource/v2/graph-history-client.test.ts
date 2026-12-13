import { afterEach, beforeEach, describe, expect, expectTypeOf, it, vi } from 'vitest';

const transport = vi.hoisted(() => ({ call: vi.fn() }));
vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: transport.call },
  Create: { Any: (value: unknown) => value, Nullable: (fn: unknown) => fn, Map: (_key: unknown, fn: unknown) => fn, Array: (fn: unknown) => fn },
}));
import * as client from './graph-history-client';
import * as generated from '../../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/graphhistoryservice';
import type {
  GraphActionRun as GeneratedActionRun,
  GraphActionRunsResult as GeneratedActionRunsResult,
  GraphHistoryClearRequest as GeneratedClearRequest,
  GraphHistoryCompactionCost as GeneratedCompactionCost,
  GraphHistoryConnectionClear as GeneratedConnectionClear,
  GraphHistoryConnectionOlderDetails as GeneratedConnectionOlderDetails,
  GraphHistoryCoveredConnection as GeneratedCoveredConnection,
  GraphHistoryEdgeChange as GeneratedEdgeChange,
  GraphHistoryFindRequest as GeneratedFindRequest,
  GraphHistoryMatch as GeneratedMatch,
  GraphHistoryMatches as GeneratedMatches,
  GraphHistoryNodeChange as GeneratedNodeChange,
  GraphHistoryOlderDetails as GeneratedOlderDetails,
  GraphHistoryOlderDetailsDecision as GeneratedOlderDetailsDecision,
  GraphHistoryOlderDetailsQuestion as GeneratedOlderDetailsQuestion,
  GraphHistoryRecordedType as GeneratedRecordedType,
  GraphHistoryRecordLoss as GeneratedRecordLoss,
  GraphHistoryResource as GeneratedResource,
} from '../../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/models';
import type { Version as GeneratedVersion } from '../../bindings/github.com/omniviewdev/omniview/backend/pkg/graphhistory/models';
import type { ResourceReference } from './domain';
import type {
  GraphActionRun,
  GraphActionRunsResult,
  GraphHistoryChangesRequest,
  GraphHistoryClearRequest,
  GraphHistoryCompactionCost,
  GraphHistoryConnectionClear,
  GraphHistoryConnectionOlderDetails,
  GraphHistoryCoverageRequest,
  GraphHistoryCoveredConnection,
  GraphHistoryEdgeChange,
  GraphHistoryFindRequest,
  GraphHistoryMatch,
  GraphHistoryMatches,
  GraphHistoryNodeChange,
  GraphHistoryOlderDetails,
  GraphHistoryOlderDetailsDecision,
  GraphHistoryOlderDetailsQuestion,
  GraphHistoryRecordedType,
  GraphHistoryRecordLoss,
  GraphHistoryResource,
  GraphHistoryStatementResult,
  GraphHistoryTarget,
  GraphHistoryVersion,
} from './graph-history';

const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.GraphHistoryService';
const reference: ResourceReference = {
  address: { provider: 'kubernetes', authority: 'cluster-authority', type: 'core::v1::Pod', scope: [{ dimension: 'namespace', value: 'default' }], id: 'web-0' },
  incarnation: 'uid-1',
};
const target: GraphHistoryTarget = { pluginID: 'kubernetes', route: { connection: 'cluster/雪' }, reference };
// Typed, so that the type check of this file holds the request shapes: the scope of changes is one resource and how far
// around it, and a coverage request names units or asks to discover.
const changes: GraphHistoryChangesRequest = { target, up: 2, down: 1, relationships: ['owner'], from: '1', to: '2', cursor: 'next' };
const coverage: GraphHistoryCoverageRequest = {
  target,
  units: [{ type: 'core::v1::Pod', scope: [{ dimension: 'namespace', value: 'default' }] }, { type: 'core::v1::Node' }],
  from: '1',
  to: '2',
};
// A find names one type and what its names begin with, in one scope or in every scope, and may ask for the removed resources too.
const find: GraphHistoryFindRequest = {
  target,
  type: 'core::v1::Pod',
  scope: [{ dimension: 'namespace', value: 'default' }],
  prefix: 'web-',
  at: '1700000000123456',
  limit: 50,
  cursor: 'next',
  includeRemoved: true,
};

beforeEach(() => transport.call.mockReset());
afterEach(() => vi.clearAllMocks());

describe('graph history client', () => {
  it('offers exactly the methods the host binds, so a method added to the service cannot be missed here', () => {
    expect(Object.keys(client).map((method) => method === 'actionRuns' ? 'ActionRuns' : method).sort()).toEqual(Object.keys(generated).sort());
  });

  it('names every field of the versions, the changes, the resources, the finds and the recorded types that the host generates, so that a field added to one cannot be missed here', () => {
    // A version carries the keys of the labels whose values are withheld apart from its labels, so that a label with an empty value is told from one that is withheld.
    // A version and a change carry the start of the gap they were found in, and a resource the host's key of its address, which the window draws its visual from.
    expectTypeOf<keyof GraphHistoryVersion>().toEqualTypeOf<keyof GeneratedVersion>();
    expectTypeOf<keyof GraphActionRun>().toEqualTypeOf<keyof GeneratedActionRun>();
    expectTypeOf<keyof GraphActionRunsResult>().toEqualTypeOf<keyof GeneratedActionRunsResult>();
    expectTypeOf<GraphActionRun['finished']>().toEqualTypeOf<GeneratedActionRun['finished']>();
    expectTypeOf<keyof GraphHistoryNodeChange>().toEqualTypeOf<keyof GeneratedNodeChange>();
    expectTypeOf<keyof GraphHistoryEdgeChange>().toEqualTypeOf<keyof GeneratedEdgeChange>();
    expectTypeOf<keyof GraphHistoryResource>().toEqualTypeOf<keyof GeneratedResource>();
    expectTypeOf<keyof GraphHistoryFindRequest>().toEqualTypeOf<keyof GeneratedFindRequest>();
    expectTypeOf<keyof GraphHistoryMatch>().toEqualTypeOf<keyof GeneratedMatch>();
    expectTypeOf<keyof GraphHistoryMatches>().toEqualTypeOf<keyof GeneratedMatches>();
    expectTypeOf<keyof GraphHistoryRecordedType>().toEqualTypeOf<keyof GeneratedRecordedType>();
    // A find that asks for the removed resources says of each match whether it was removed and when, in the generated types as in the generated names.
    expectTypeOf<NonNullable<GraphHistoryFindRequest['includeRemoved']>>().toEqualTypeOf<GeneratedFindRequest['includeRemoved']>();
    expectTypeOf<GraphHistoryMatch['removed']>().toEqualTypeOf<GeneratedMatch['removed']>();
    expectTypeOf<GraphHistoryMatch['removedAt']>().toEqualTypeOf<GeneratedMatch['removedAt']>();
    expectTypeOf<GraphHistoryMatch['removedGap']>().toEqualTypeOf<GeneratedMatch['removedGap']>();
  });

  it.each([
    ['Info', { pluginID: 'kubernetes', route: { connection: 'c' } }],
    ['History', { target, from: '1700000000000000', limit: 50 }],
    ['Neighbourhood', { target, at: '1700000000123456', up: 1, down: 2, relationships: ['owner'], maxNodes: 100 }],
    ['Find', find],
    ['Changes', changes],
    ['Coverage', coverage],
    ['Statement', { target, text: 'any statement text', params: { a: 1 }, explain: true, maxRows: 10 }],
    ['Catalog', { target }],
  ] as const)('%s passes its request to the host under its own name and returns the call unchanged', (method, request) => {
    const pending = Object.assign(Promise.resolve({}), { cancel: vi.fn() });
    transport.call.mockReturnValue(pending);

    const returned = (client[method] as (request: unknown) => unknown)(request);

    expect(returned).toBe(pending);
    expect(transport.call).toHaveBeenCalledExactlyOnceWith(`${service}.${method}`, request);
  });

  it('reads the selected incarnation with its continuation cursor and returns the cancellable call', () => {
    const pending = Object.assign(Promise.resolve({ runs: [], next: '' }), { cancel: vi.fn() });
    transport.call.mockReturnValue(pending);
    const request = { target, from: '1700000000000000', cursor: 'opaque-cursor', limit: 10 };

    expect(client.actionRuns(request)).toBe(pending);
    expect(transport.call).toHaveBeenCalledExactlyOnceWith(`${service}.ActionRuns`, request);
  });

  it('compacts by its own name, with no request, and returns the call unchanged', () => {
    const pending = Object.assign(Promise.resolve(), { cancel: vi.fn() });
    transport.call.mockReturnValue(pending);

    const returned = client.Compact();

    expect(returned).toBe(pending);
    expect(transport.call).toHaveBeenCalledExactlyOnceWith(`${service}.Compact`);
  });

  it('lists older details with no request, and chooses to remove or keep them with the types the person was told about, each under its own name', () => {
    const pending = Object.assign(Promise.resolve([]), { cancel: vi.fn() });
    transport.call.mockReturnValue(pending);
    const decision: GraphHistoryOlderDetailsDecision = { target: { pluginID: 'kubernetes', route: { connection: 'c' } }, types: [{ type: 'core::v1::Secret', stopped: '1700000000000000' }] };

    expect(client.ListOlderDetails()).toBe(pending);
    expect(transport.call).toHaveBeenLastCalledWith(`${service}.ListOlderDetails`);
    expect(client.RemoveOlderDetails(decision)).toBe(pending);
    expect(transport.call).toHaveBeenLastCalledWith(`${service}.RemoveOlderDetails`, decision);
    expect(client.KeepOlderDetails(decision)).toBe(pending);
    expect(transport.call).toHaveBeenLastCalledWith(`${service}.KeepOlderDetails`, decision);
    expect(transport.call).toHaveBeenCalledTimes(3);
  });

  it('names every field of the older details that the host generates, so that a field added to them cannot be missed here', () => {
    expectTypeOf<keyof GraphHistoryOlderDetails>().toEqualTypeOf<keyof GeneratedOlderDetails>();
    expectTypeOf<keyof GraphHistoryConnectionOlderDetails>().toEqualTypeOf<keyof GeneratedConnectionOlderDetails>();
    expectTypeOf<keyof GraphHistoryOlderDetailsDecision>().toEqualTypeOf<keyof GeneratedOlderDetailsDecision>();
    expectTypeOf<keyof GraphHistoryOlderDetailsQuestion>().toEqualTypeOf<keyof GeneratedOlderDetailsQuestion>();
    expectTypeOf<keyof GraphHistoryCoveredConnection>().toEqualTypeOf<keyof GeneratedCoveredConnection>();
    expectTypeOf<keyof GraphHistoryCompactionCost>().toEqualTypeOf<keyof GeneratedCompactionCost>();
  });

  it('asks what compacting costs with no request, by its own name, and returns the call unchanged', () => {
    const pending = Object.assign(Promise.resolve({ fileBytes: 1, neededBytes: 2, freeBytes: 3, freeKnown: true }), { cancel: vi.fn() });
    transport.call.mockReturnValue(pending);

    expect(client.CompactionCost()).toBe(pending);
    expect(transport.call).toHaveBeenCalledExactlyOnceWith(`${service}.CompactionCost`);
  });

  it('lists the histories that may be cleared with no request, and clears one with the connections the person was told share it, each under its own name', () => {
    const pending = Object.assign(Promise.resolve([]), { cancel: vi.fn() });
    transport.call.mockReturnValue(pending);
    const request: GraphHistoryClearRequest = { target: { pluginID: 'acme', route: { connection: 'east' } }, also: [{ pluginID: 'acme', connection: 'west' }] };

    expect(client.ListClearable()).toBe(pending);
    expect(transport.call).toHaveBeenLastCalledWith(`${service}.ListClearable`);
    expect(client.ClearHistory(request)).toBe(pending);
    expect(transport.call).toHaveBeenLastCalledWith(`${service}.ClearHistory`, request);
    expect(transport.call).toHaveBeenCalledTimes(2);
  });

  it('retries and stops a clearing of a connection by its own names, naming the connection and no history, and asks whether the host lost its record', () => {
    const pending = Object.assign(Promise.resolve({}), { cancel: vi.fn() });
    transport.call.mockReturnValue(pending);
    const connection: GraphHistoryTarget = { pluginID: 'acme', route: { connection: 'east' } };

    expect(client.RetryClearing(connection)).toBe(pending);
    expect(transport.call).toHaveBeenLastCalledWith(`${service}.RetryClearing`, connection);
    expect(client.StopClearing(connection)).toBe(pending);
    expect(transport.call).toHaveBeenLastCalledWith(`${service}.StopClearing`, connection);
    expect(client.RecordLoss()).toBe(pending);
    expect(transport.call).toHaveBeenLastCalledWith(`${service}.RecordLoss`);
    expect(transport.call).toHaveBeenCalledTimes(3);
  });

  it('names every field of the clearing that the host generates, so that a field added to it cannot be missed here', () => {
    expectTypeOf<keyof GraphHistoryConnectionClear>().toEqualTypeOf<keyof GeneratedConnectionClear>();
    expectTypeOf<keyof GraphHistoryClearRequest>().toEqualTypeOf<keyof GeneratedClearRequest>();
    expectTypeOf<keyof GraphHistoryRecordLoss>().toEqualTypeOf<keyof GeneratedRecordLoss>();
  });

  it('gives a statement result that is the envelope or the diagnostic of its refusal, told apart by the diagnostic', () => {
    const describeResult = (result: GraphHistoryStatementResult): string =>
      result.diagnostic === null ? `rows of version ${result.envelopeVersion}` : `${result.diagnostic.message} at ${result.diagnostic.line}:${result.diagnostic.column}`;

    expect(describeResult({ envelopeVersion: 1, envelope: { rows: [] }, diagnostic: null })).toBe('rows of version 1');
    expect(describeResult({ envelopeVersion: 0, envelope: null, diagnostic: { message: 'RETRUN is not a keyword.', line: 2, column: 1 } })).toBe(
      'RETRUN is not a keyword. at 2:1',
    );
  });
});
