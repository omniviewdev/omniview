import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { SchemaDocumentRequest, SchemaRequest } from './domain';
import type { HostGetRequest } from './host';
import type { QuerySpec } from './query';

const transport = vi.hoisted(() => ({ call: vi.fn(), listen: vi.fn() }));
vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: transport.call },
  Events: { On: transport.listen },
  Create: { Any: (value: unknown) => value, Nullable: (fn: unknown) => fn, Map: (_key: unknown, fn: unknown) => fn, Array: (fn: unknown) => fn },
}));
vi.mock('../../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper', () => ({}));
import {
  AttachStreamAction, Catalog, Get, GetSchemaDocument, GetSchemaFields, ListenStreamAction,
  QueryOnce, ResolveEditorSchema, ResolveSchema, type ActionSnapshot,
} from './client';
import { setFrontendSpanRecorder, type FrontendSpanRecorder } from '../../telemetry/frontendSpans';

const request: SchemaRequest = {
  route: { connection: 'route/雪' }, type: 'opaque/type',
  target: { representation: { id: 'native/format', revision: 'format-7' } },
};
const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ServiceWrapper';

let records: Parameters<FrontendSpanRecorder>[];
beforeEach(() => {
  transport.call.mockReset();
  records = [];
  setFrontendSpanRecorder((...args) => records.push(args));
});
afterEach(() => { setFrontendSpanRecorder(null); vi.clearAllMocks(); });

describe('target-qualified schema Wails calls', () => {
  it('passes exact target requests without extra bulk or document follow-up calls', () => {
    const pending = Object.assign(Promise.resolve({ status: 'absent' }), { cancel: vi.fn() });
    transport.call.mockReturnValue(pending);
    expect(ResolveEditorSchema('provider', request)).toBe(pending);
    expect(transport.call).toHaveBeenCalledExactlyOnceWith(`${service}.ResolveEditorSchema`, 'provider', request);
  });

  it('retains cancellable binding and field calls with their target-qualified payloads', () => {
    const pending = Object.assign(Promise.resolve({}), { cancel: vi.fn() });
    transport.call.mockReturnValue(pending);
    expect(ResolveSchema('provider', request)).toBe(pending);
    const fields = { request, path: [{ Kind: 'field' as const, Name: 'spec' }] };
    expect(GetSchemaFields('provider', fields)).toBe(pending);
    expect(transport.call.mock.calls).toEqual([
      [`${service}.ResolveSchema`, 'provider', request],
      [`${service}.GetSchemaFields`, 'provider', fields],
    ]);
  });

  it('passes the admitted target request and exact reference together to the document call', () => {
    const document: SchemaDocumentRequest = { request, reference: { id: 'shared-content', revision: 'document-3' } };
    const pending = Object.assign(Promise.resolve({}), { cancel: vi.fn() });
    transport.call.mockReturnValue(pending);
    expect(GetSchemaDocument('provider', document)).toBe(pending);
    expect(transport.call).toHaveBeenCalledExactlyOnceWith(`${service}.GetSchemaDocument`, 'provider', document);
  });

  it('passes ordinary catalog observation and explicit refresh without changing either request', () => {
    const observation = { route: request.route };
    const refresh = { route: request.route, refresh: true };
    Catalog('provider', observation);
    Catalog('provider', refresh);
    expect(transport.call.mock.calls).toEqual([
      [`${service}.Catalog`, 'provider', observation],
      [`${service}.Catalog`, 'provider', refresh],
    ]);
  });
});

it('rejects a lossy query binding before making a resource call', () => {
  const spec: QuerySpec = {
    version: 'omniview.query.v1',
    targets: [{
      targetId: 't', provider: 'native', authority: 'admitted', type: 'opaque/type',
      accessRoute: { connection: 'route/雪' }, representation: { id: 'native', revision: 'r1' }, scope: [],
    }],
    predicate: { language: 'cel', profile: 'omniview.resource-predicate.v1', source: 'resource.number == limit' },
    declarations: { limit: { kind: 'int64' } },
    bindings: { limit: { kind: 'int64', value: '9007199254740993' } },
    projection: [], order: [], delivery: { mode: 'once', pageSize: 1 },
  };
  const pending = Object.assign(Promise.resolve({}), { cancel: vi.fn() });
  transport.call.mockReturnValue(pending);
  expect(QueryOnce('plugin', spec)).toBe(pending);
  expect(transport.call).toHaveBeenCalledExactlyOnceWith(`${service}.QueryOnce`, 'plugin', JSON.stringify(spec));
  transport.call.mockClear();
  const invalid = { ...spec, bindings: { limit: { kind: 'int64', value: BigInt('9007199254740993') } } };
  expect(() => QueryOnce('plugin', invalid as unknown as QuerySpec)).toThrow(TypeError);
  expect(transport.call).not.toHaveBeenCalled();
});

it('attaches and listens for native action snapshots with only canonical resource proposals', async () => {
  const proposal = {
    route: { connection: 'route' },
    reference: { address: { provider: 'p', authority: 'a', type: 'disk', scope: [], id: 'worker-03' } },
    action: 'resize',
    input: { kind: 'uint64', value: '18446744073709551615' } as const,
  };
  const pinnedRequest = Object.freeze({
    ...proposal,
    expectedDescriptor: { id: 'resize', scope: 'instance', effect: 'write' },
    operationId: 'previous-operation',
  });
  const typeProposal = {
    route: proposal.route, action: 'inspect', input: { kind: 'null' },
    typeTarget: { provider: 'p', authority: 'a', type: 'disk', scope: [] },
    reference: { address: { provider: '', authority: '', type: '', id: '', scope: null } },
  };
  const connectionProposal = { route: proposal.route, action: 'connection-information', input: { kind: 'null' } };
  const pluginProposal = { action: 'plugin-information', input: { kind: 'null' } };
  const ambiguousProposal = { ...typeProposal, reference: proposal.reference, action: 'ambiguous' };
  const snapshot = {
    sequence: 2,
    terminal: false,
    event: {
      type: 'progress',
      data: { kind: 'uint64', value: '9007199254740993' },
      activity: {
        title: 'Resizing',
        actions: [pinnedRequest, connectionProposal, typeProposal, ambiguousProposal, pluginProposal].map(request => ({
          id: request.action, kind: 'resource-action', label: request.action, intent: { pluginID: 'p', request },
        })),
      },
    },
  };
  transport.call.mockResolvedValue(snapshot);
  const attached = await AttachStreamAction('run');
  const receive = vi.fn<(snapshot: ActionSnapshot) => void>();
  ListenStreamAction('run', receive);
  const deliver = transport.listen.mock.calls[0][1];
  deliver({ sender: 'plugin-page', data: null });
  expect(receive).not.toHaveBeenCalled();
  deliver({ data: snapshot });
  for (const observed of [attached, receive.mock.calls[0][0]]) {
    expect(observed.event.activity?.actions?.map(action =>
      action.kind === 'resource-action' ? action.intent : action,
    )).toEqual([
      { pluginID: 'p', request: proposal },
      { pluginID: 'p', request: typeProposal },
    ]);
    expect(observed.event.data).toBe(snapshot.event.data);
  }
  expect(snapshot.event.activity?.actions?.[0]).toMatchObject({ intent: { request: pinnedRequest } });

  const completed: ActionSnapshot = { sequence: 3, terminal: true, event: { type: 'complete' } };
  deliver({ sender: '', data: completed });
  expect(receive.mock.calls[1][0]).toBe(completed);
});

describe('resource client spans', () => {
  const getRequest = { targetId: 't', request: { route: { connection: 'c' }, reference: { address: { type: 'core::v1::Pod' } }, representation: 'x' } } as unknown as HostGetRequest;

  it('records a classified failure without the error text and keeps cancel', async () => {
    const promise = Object.assign(Promise.reject({ code: 'FORBIDDEN', title: 'Denied', message: 'token=abc123' }), { cancel: vi.fn() });
    transport.call.mockReturnValue(promise);
    const result = Get('kubernetes', getRequest);
    expect(result).toBe(promise);
    expect(result.cancel).toBeTypeOf('function');
    await expect(result).rejects.toBeDefined();
    expect(records).toHaveLength(1);
    expect(records[0][0]).toBe('frontend.resource.call');
    expect(records[0][1]).toMatchObject({ operation: 'get', plugin_id: 'kubernetes', resource_type: 'core::v1::Pod', outcome: 'failure', error_class: 'FORBIDDEN' });
    expect(JSON.stringify(records)).not.toContain('abc123');
  });

  it('records a cancelled call as canceled', async () => {
    transport.call.mockReturnValue(Object.assign(Promise.reject({ type: 'CANCELLED', code: 'CANCELLED', title: 'Cancelled', message: 'x' }), { cancel: vi.fn() }));
    await expect(Get('kubernetes', getRequest)).rejects.toBeDefined();
    expect(records[0][1]).toMatchObject({ operation: 'get', outcome: 'canceled' });
    expect(records[0][4]).toBe(false);
  });

  it('records success', async () => {
    transport.call.mockReturnValue(Object.assign(Promise.resolve({}), { cancel: vi.fn() }));
    await Get('kubernetes', getRequest);
    expect(records[0][1]).toMatchObject({ operation: 'get', outcome: 'success' });
  });
});
