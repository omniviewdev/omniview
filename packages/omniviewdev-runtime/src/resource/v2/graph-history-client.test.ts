import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const transport = vi.hoisted(() => ({ call: vi.fn() }));
vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: transport.call },
  Create: { Any: (value: unknown) => value, Nullable: (fn: unknown) => fn, Map: (_key: unknown, fn: unknown) => fn, Array: (fn: unknown) => fn },
}));
import * as client from './graph-history-client';
import * as generated from '../../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/graphhistoryservice';
import type { ResourceReference } from './domain';
import type { GraphHistoryTarget } from './graph-history';

const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.GraphHistoryService';
const reference: ResourceReference = {
  address: { provider: 'kubernetes', authority: 'cluster-authority', type: 'core::v1::Pod', scope: [{ dimension: 'namespace', value: 'default' }], id: 'web-0' },
  incarnation: 'uid-1',
};
const target: GraphHistoryTarget = { pluginID: 'kubernetes', route: { connection: 'cluster/雪' }, reference };

beforeEach(() => transport.call.mockReset());
afterEach(() => vi.clearAllMocks());

describe('graph history client', () => {
  it('offers exactly the methods the host binds, so a method added to the service cannot be missed here', () => {
    expect(Object.keys(client).sort()).toEqual(Object.keys(generated).sort());
  });

  it.each([
    ['Info', { pluginID: 'kubernetes', route: { connection: 'c' } }],
    ['History', { target, from: '1700000000000000', limit: 50 }],
    ['Neighbourhood', { target, at: '1700000000123456', up: 1, down: 2, relationships: ['owner'], maxNodes: 100 }],
    ['Changes', { target, type: 'core::v1::Pod', cursor: 'next' }],
    ['Coverage', { target, from: '1', to: '2' }],
    ['Statement', { target, text: 'any statement text', params: { a: 1 }, explain: true, maxRows: 10 }],
    ['Catalog', { target }],
  ] as const)('%s passes its request to the host under its own name and returns the call unchanged', (method, request) => {
    const pending = Object.assign(Promise.resolve({}), { cancel: vi.fn() });
    transport.call.mockReturnValue(pending);

    const returned = (client[method] as (request: unknown) => unknown)(request);

    expect(returned).toBe(pending);
    expect(transport.call).toHaveBeenCalledExactlyOnceWith(`${service}.${method}`, request);
  });
});
