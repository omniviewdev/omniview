import { afterEach, beforeEach, describe, expect, expectTypeOf, it, vi } from 'vitest';

const transport = vi.hoisted(() => ({ call: vi.fn() }));
vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: transport.call },
  Create: { Any: (value: unknown) => value, Nullable: (fn: unknown) => fn, Map: (_key: unknown, fn: unknown) => fn, Array: (fn: unknown) => fn },
}));
import * as client from './graph-history-client';
import * as generated from '../../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/graphhistoryservice';
import type { GraphHistoryRecordedType as GeneratedRecordedType } from '../../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/models';
import type { Version as GeneratedVersion } from '../../bindings/github.com/omniviewdev/omniview/backend/pkg/graphhistory/models';
import type { ResourceReference } from './domain';
import type {
  GraphHistoryChangesRequest,
  GraphHistoryCoverageRequest,
  GraphHistoryRecordedType,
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

beforeEach(() => transport.call.mockReset());
afterEach(() => vi.clearAllMocks());

describe('graph history client', () => {
  it('offers exactly the methods the host binds, so a method added to the service cannot be missed here', () => {
    expect(Object.keys(client).sort()).toEqual(Object.keys(generated).sort());
  });

  it('names every field of the versions and of the recorded types that the host generates, so that a field added to one cannot be missed here', () => {
    // A version carries the keys of the labels whose values are withheld apart from its labels, so that a label with an empty value is told from one that is withheld.
    expectTypeOf<keyof GraphHistoryVersion>().toEqualTypeOf<keyof GeneratedVersion>();
    expectTypeOf<keyof GraphHistoryRecordedType>().toEqualTypeOf<keyof GeneratedRecordedType>();
  });

  it.each([
    ['Info', { pluginID: 'kubernetes', route: { connection: 'c' } }],
    ['History', { target, from: '1700000000000000', limit: 50 }],
    ['Neighbourhood', { target, at: '1700000000123456', up: 1, down: 2, relationships: ['owner'], maxNodes: 100 }],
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

  it('compacts by its own name, with no request, and returns the call unchanged', () => {
    const pending = Object.assign(Promise.resolve(), { cancel: vi.fn() });
    transport.call.mockReturnValue(pending);

    const returned = client.Compact();

    expect(returned).toBe(pending);
    expect(transport.call).toHaveBeenCalledExactlyOnceWith(`${service}.Compact`);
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
