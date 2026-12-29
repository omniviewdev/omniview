import { afterEach, beforeEach, describe, expect, expectTypeOf, it, vi } from 'vitest';

const transport = vi.hoisted(() => ({ call: vi.fn() }));
vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: transport.call },
  Create: {
    Any: (value: unknown) => value,
    Nullable: (fn: unknown) => fn,
    Map: (_key: unknown, fn: unknown) => fn,
    Array: (fn: unknown) => fn,
  },
}));
import * as client from './graph-history-admin-client';
import * as generated from '../../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/graphhistoryadminservice';
import type {
  GraphHistoryClearRequest as GeneratedClearRequest,
  GraphHistoryCompactionCost as GeneratedCompactionCost,
  GraphHistoryConnectionClear as GeneratedConnectionClear,
  GraphHistoryConnectionOlderDetails as GeneratedConnectionOlderDetails,
  GraphHistoryCoveredConnection as GeneratedCoveredConnection,
  GraphHistoryOlderDetails as GeneratedOlderDetails,
  GraphHistoryOlderDetailsDecision as GeneratedOlderDetailsDecision,
  GraphHistoryOlderDetailsQuestion as GeneratedOlderDetailsQuestion,
  GraphHistoryRecordLoss as GeneratedRecordLoss,
} from '../../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/models';
import type {
  GraphHistoryClearRequest,
  GraphHistoryCompactionCost,
  GraphHistoryConnectionClear,
  GraphHistoryConnectionOlderDetails,
  GraphHistoryCoveredConnection,
  GraphHistoryOlderDetails,
  GraphHistoryOlderDetailsDecision,
  GraphHistoryOlderDetailsQuestion,
  GraphHistoryRecordLoss,
  GraphTarget,
} from './graph-history';

const service =
  'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.GraphHistoryAdminService';

beforeEach(() => transport.call.mockReset());
afterEach(() => vi.clearAllMocks());

describe('graph history admin client', () => {
  it('offers exactly the methods the host binds, so a method added to the service cannot be missed here', () => {
    expect(Object.keys(client).sort()).toEqual(Object.keys(generated).sort());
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
    const decision: GraphHistoryOlderDetailsDecision = {
      target: { pluginID: 'kubernetes', route: { connection: 'c' } },
      types: [{ type: 'core::v1::Secret', stopped: '1700000000000000' }],
    };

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
    expectTypeOf<keyof GraphHistoryConnectionOlderDetails>().toEqualTypeOf<
      keyof GeneratedConnectionOlderDetails
    >();
    expectTypeOf<keyof GraphHistoryOlderDetailsDecision>().toEqualTypeOf<
      keyof GeneratedOlderDetailsDecision
    >();
    expectTypeOf<keyof GraphHistoryOlderDetailsQuestion>().toEqualTypeOf<
      keyof GeneratedOlderDetailsQuestion
    >();
    expectTypeOf<keyof GraphHistoryCoveredConnection>().toEqualTypeOf<
      keyof GeneratedCoveredConnection
    >();
    expectTypeOf<keyof GraphHistoryCompactionCost>().toEqualTypeOf<keyof GeneratedCompactionCost>();
  });

  it('asks what compacting costs with no request, by its own name, and returns the call unchanged', () => {
    const pending = Object.assign(
      Promise.resolve({ fileBytes: 1, neededBytes: 2, freeBytes: 3, freeKnown: true }),
      { cancel: vi.fn() },
    );
    transport.call.mockReturnValue(pending);

    expect(client.CompactionCost()).toBe(pending);
    expect(transport.call).toHaveBeenCalledExactlyOnceWith(`${service}.CompactionCost`);
  });

  it('lists the histories that may be cleared with no request, and clears one with the connections the person was told share it, each under its own name', () => {
    const pending = Object.assign(Promise.resolve([]), { cancel: vi.fn() });
    transport.call.mockReturnValue(pending);
    const request: GraphHistoryClearRequest = {
      target: { pluginID: 'acme', route: { connection: 'east' } },
      also: [{ pluginID: 'acme', connection: 'west' }],
    };

    expect(client.ListClearable()).toBe(pending);
    expect(transport.call).toHaveBeenLastCalledWith(`${service}.ListClearable`);
    expect(client.ClearHistory(request)).toBe(pending);
    expect(transport.call).toHaveBeenLastCalledWith(`${service}.ClearHistory`, request);
    expect(transport.call).toHaveBeenCalledTimes(2);
  });

  it('retries and stops a clearing of a connection by its own names, naming the connection and no history, and asks whether the host lost its record', () => {
    const pending = Object.assign(Promise.resolve({}), { cancel: vi.fn() });
    transport.call.mockReturnValue(pending);
    const connection: GraphTarget = { pluginID: 'acme', route: { connection: 'east' } };

    expect(client.RetryClearing(connection)).toBe(pending);
    expect(transport.call).toHaveBeenLastCalledWith(`${service}.RetryClearing`, connection);
    expect(client.StopClearing(connection)).toBe(pending);
    expect(transport.call).toHaveBeenLastCalledWith(`${service}.StopClearing`, connection);
    expect(client.RecordLoss()).toBe(pending);
    expect(transport.call).toHaveBeenLastCalledWith(`${service}.RecordLoss`);
    expect(transport.call).toHaveBeenCalledTimes(3);
  });

  it('names every field of the clearing that the host generates, so that a field added to it cannot be missed here', () => {
    expectTypeOf<keyof GraphHistoryConnectionClear>().toEqualTypeOf<
      keyof GeneratedConnectionClear
    >();
    expectTypeOf<keyof GraphHistoryClearRequest>().toEqualTypeOf<keyof GeneratedClearRequest>();
    expectTypeOf<keyof GraphHistoryRecordLoss>().toEqualTypeOf<keyof GeneratedRecordLoss>();
  });
});
