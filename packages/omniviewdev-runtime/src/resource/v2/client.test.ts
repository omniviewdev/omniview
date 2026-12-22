import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { actionDescriptorDigestOf, GetActions as getHostActions } from '../../action/pinnedCatalog';
import type { ActionRequest, SchemaDocumentRequest, SchemaRequest } from './domain';
import type { HostGetRequest } from './host';
import type { QuerySpec } from './query';

const transport = vi.hoisted(() => ({
  call: vi.fn(),
  listen: vi.fn<(_topic: string, notify: (event: { sender?: string; data?: unknown }) => void) => () => void>(),
  reconnect: vi.fn<(notify: () => void) => () => void>(),
}));
vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: transport.call },
  Events: { On: transport.listen },
  Create: { Any: (value: unknown) => value, Nullable: (fn: unknown) => fn, Map: (_key: unknown, fn: unknown) => fn, Array: (fn: unknown) => fn },
}));
vi.mock('../../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper', () => ({}));
vi.mock('../../eventsReconnect', () => ({ onEventsReconnect: transport.reconnect }));
import * as client from './client';
import {
  AttachStreamAction, CancelStreamAction, Catalog, Get, GetAction, GetActions, GetSchemaDocument,
  GetSchemaFields, ListenStreamAction, QueryOnce, ResolveEditorSchema, ResolveSchema, StreamAction,
  type ActionSnapshot,
} from './client';
import { setFrontendSpanRecorder, type FrontendSpanRecorder } from '../../telemetry/frontendSpans';

const request: SchemaRequest = {
  route: { connection: 'route/雪' }, type: 'opaque/type',
  target: { representation: { id: 'native/format', revision: 'format-7' } },
};
const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ServiceWrapper';
const actionService = 'github.com/omniviewdev/omniview/backend/pkg/actions.Service';

let records: Parameters<FrontendSpanRecorder>[];
beforeEach(() => {
  transport.call.mockReset();
  records = [];
  setFrontendSpanRecorder((...args) => records.push(args));
});
afterEach(() => { setFrontendSpanRecorder(null); vi.clearAllMocks(); });

describe('the client the plugins\' UI shares', () => {
  it('offers no pull of source view events, which would take them from the view that opened them', () => {
    expect(Object.keys(client).filter(name => /pull/i.test(name))).toEqual([]);
  });
});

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
    transport.call.mockReturnValue(Promise.resolve({ catalog: { revision: 'r1', types: [] } }));
    void Catalog('provider', observation);
    void Catalog('provider', refresh);
    expect(transport.call.mock.calls).toEqual([
      [`${service}.Catalog`, 'provider', observation],
      [`${service}.Catalog`, 'provider', refresh],
    ]);
  });

  it('gives each type of a catalog what the host found of its write-only values, and no other type anything', async () => {
    const writeOnly = { paths: [[{ Kind: 'field', Name: 'code' }]] };
    const types = [{ type: 'widgets' }, { type: 'constructor' }, { type: 'gadgets' }];
    transport.call.mockReturnValue(Promise.resolve({ catalog: { revision: 'r1', types }, writeOnly: { widgets: writeOnly, gadgets: {} } }));

    await expect(Catalog('provider', { route: request.route })).resolves.toEqual({
      revision: 'r1', types: [{ type: 'widgets', writeOnly }, { type: 'constructor' }, { type: 'gadgets', writeOnly: {} }],
    });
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

describe('action service transport', () => {
  it('keeps exact schema bounds in both the advertised catalog and a selected descriptor', async () => {
    const { route, type } = request;
    const encoded = `{
      "id":"resize","label":"Resize","description":"","icon":"",
      "scope":"instance","effect":"write","streaming":false,
      "paramsSchema":{"type":"object","properties":{"size":{"type":"integer","maximum":18446744073709551615}}}
    }`;
    transport.call.mockResolvedValueOnce(`[${encoded}]`).mockResolvedValueOnce(encoded);
    const listed = await GetActions('provider', route, type);
    const selected = await GetAction('provider', route, type, 'resize');

    expect(selected.paramsSchema?.properties?.size).toEqual({
      type: 'integer', maximum: '18446744073709551615',
    });
    expect(listed).toEqual([selected]);
    expect(transport.call.mock.calls).toEqual([
      [`${actionService}.List`, 'provider', route, type],
      [`${actionService}.Get`, 'provider', route, type, 'resize'],
    ]);
  });

  it.each([
    ['plugin', ''],
    ['connection', 'route/雪'],
  ] as const)('observes the %s catalog and pins the exact decoded descriptor instance', async (scope, connection) => {
    const route = { connection };
    const digest = 'f'.repeat(64);
    transport.call.mockResolvedValueOnce(`[{
      "digest":"${digest}",
      "descriptor":{
        "id":"rotate","label":"Rotate","description":"","icon":"","scope":"${scope}","effect":"write","streaming":false,
        "paramsSchema":{"type":"object","properties":{"limit":{"type":"integer","maximum":18446744073709551615}}}
      }
    }]`);

    expect(() => GetActions('provider', route, '')).toThrow('The action requires a resource target.');
    expect(transport.call).not.toHaveBeenCalled();

    const [descriptor] = await getHostActions('provider', route, '');
    expect(descriptor!.paramsSchema?.properties?.limit).toEqual({ type: 'integer', maximum: '18446744073709551615' });
    expect(actionDescriptorDigestOf(descriptor!)).toBe(digest);
    expect(actionDescriptorDigestOf({ ...descriptor! })).toBeUndefined();
    expect(transport.call).toHaveBeenCalledExactlyOnceWith(`${actionService}.ListPinned`, 'provider', route, '');
  });

  it('opens one stream with exact input and only cancels the returned handle', async () => {
    const action: ActionRequest = {
      route: request.route,
      typeTarget: { provider: 'provider', authority: 'authority', type: request.type, scope: [] },
      action: 'inspect',
      input: {
        kind: 'map',
        value: {
          count: { kind: 'uint64', value: '18446744073709551615' },
          offset: { kind: 'double', value: -0 },
        },
      },
    };
    transport.call.mockResolvedValueOnce({ handle: 'owner-bound-handle' }).mockResolvedValueOnce(undefined);

    const handle = await StreamAction('provider', action);
    await CancelStreamAction(handle);

    const encoded = transport.call.mock.calls[0][3];
    expect(JSON.parse(encoded)).toEqual(action);
    expect(transport.call.mock.calls).toEqual([
      [`${actionService}.Run`, 'provider', 'stream', encoded],
      [`${actionService}.Cancel`, 'owner-bound-handle'],
    ]);
  });
});

it('attaches native action snapshots with only canonical resource proposals', async () => {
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
  expect(attached.event.activity?.actions?.map(action =>
    action.kind === 'resource-action' ? action.intent : action,
  )).toEqual([
    { pluginID: 'p', request: proposal },
    { pluginID: 'p', request: typeProposal },
  ]);
  expect(attached.event.data).toBe(snapshot.event.data);
  expect(snapshot.event.activity.actions[0]).toMatchObject({ intent: { request: pinnedRequest } });
});

describe('owner-bound action stream observation', () => {
  const removeListener = vi.fn();
  const removeReconnect = vi.fn();
  const progress: ActionSnapshot = {
    sequence: 2, terminal: false, event: { type: 'progress', data: { kind: 'int64', value: '9007199254740993' } },
  };
  const completed: ActionSnapshot = { sequence: 3, terminal: true, event: { type: 'complete' } };
  let stop: (() => void) | undefined;

  beforeEach(() => {
    vi.useFakeTimers();
    transport.listen.mockReturnValue(removeListener);
    transport.reconnect.mockReturnValue(removeReconnect);
  });
  afterEach(() => {
    stop?.();
    stop = undefined;
    vi.useRealTimers();
  });

  function observe() {
    const receive = vi.fn<(snapshot: ActionSnapshot) => void>();
    stop = ListenStreamAction('run', receive);
    return {
      receive,
      notify: transport.listen.mock.calls[0][1],
      reconnect: transport.reconnect.mock.calls[0][0],
    };
  }

  it('pulls on a payload-free native signal but ignores both forged senders and notification payloads', async () => {
    transport.call.mockResolvedValue(progress);
    const { notify, receive } = observe();
    notify({ sender: 'plugin-page', data: completed });
    expect(transport.call).not.toHaveBeenCalled();

    notify({});
    await vi.advanceTimersByTimeAsync(0);
    expect(transport.call).toHaveBeenCalledExactlyOnceWith(`${actionService}.Attach`, 'run');
    expect(receive).toHaveBeenCalledExactlyOnceWith(progress);

    notify({ sender: '', data: completed });
    await vi.advanceTimersByTimeAsync(0);
    expect(receive).toHaveBeenCalledTimes(1);
  });

  it('coalesces signals behind a single attach and discards duplicate or older snapshots', async () => {
    const first = Promise.withResolvers<ActionSnapshot>();
    transport.call.mockReturnValueOnce(first.promise)
      .mockResolvedValueOnce(progress)
      .mockResolvedValueOnce({ ...progress, sequence: 1 })
      .mockResolvedValueOnce(completed);
    const { notify, reconnect, receive } = observe();
    notify({});
    notify({});
    reconnect();
    expect(transport.call).toHaveBeenCalledTimes(1);

    first.resolve(progress);
    await vi.advanceTimersByTimeAsync(0);
    expect(transport.call).toHaveBeenCalledTimes(2);
    expect(receive).toHaveBeenCalledExactlyOnceWith(progress);

    notify({});
    await vi.advanceTimersByTimeAsync(0);
    expect(receive).toHaveBeenCalledTimes(1);

    notify({});
    await vi.advanceTimersByTimeAsync(0);
    expect(receive.mock.calls).toEqual([[progress], [completed]]);
    expect(removeListener).toHaveBeenCalledOnce();
    expect(removeReconnect).toHaveBeenCalledOnce();
    notify({});
    reconnect();
    await vi.advanceTimersByTimeAsync(30_000);
    expect(transport.call).toHaveBeenCalledTimes(4);
  });

  it('cancels a pending pull on disposal and never delivers its late reply', async () => {
    const reply = Promise.withResolvers<ActionSnapshot>();
    const cancel = vi.fn().mockResolvedValue(undefined);
    // The projection's chained Wails promise carries the binding's cancellation.
    transport.call.mockReturnValue({
      then: (project: (snapshot: ActionSnapshot) => ActionSnapshot) =>
        Object.assign(reply.promise.then(project), { cancel }),
    });
    const { notify, reconnect, receive } = observe();
    notify({});
    notify({});

    stop?.();
    stop?.();
    expect(cancel).toHaveBeenCalledOnce();
    expect(removeListener).toHaveBeenCalledOnce();
    expect(removeReconnect).toHaveBeenCalledOnce();

    reply.resolve(completed);
    notify({});
    reconnect();
    await vi.advanceTimersByTimeAsync(30_000);
    expect(receive).not.toHaveBeenCalled();
    expect(transport.call).toHaveBeenCalledTimes(1);
  });

  it('reconciles on reconnect and finds a terminal snapshot within retention without another signal', async () => {
    transport.call.mockResolvedValueOnce(progress).mockResolvedValueOnce(completed);
    const { reconnect, receive } = observe();

    reconnect();
    await vi.advanceTimersByTimeAsync(0);
    expect(receive).toHaveBeenCalledExactlyOnceWith(progress);

    await vi.advanceTimersByTimeAsync(29_000);
    expect(receive.mock.calls).toEqual([[progress], [completed]]);
    expect(transport.call).toHaveBeenCalledTimes(2);
  });

  it('ends observation as unknown after a silent loss without exposing a rejection or the previous result', async () => {
    transport.call.mockResolvedValueOnce(progress).mockRejectedValueOnce(new Error('private transport diagnostic'));
    const { notify, receive } = observe();
    notify({});
    await vi.advanceTimersByTimeAsync(29_000);

    expect(receive.mock.calls).toEqual([
      [progress],
      [{
        sequence: 3,
        terminal: true,
        event: { type: 'unknown', error: {
          type: 'omniview:resource/partial',
          title: 'Action outcome unknown',
          status: 422,
          detail: 'The host can no longer observe the action outcome.',
          code: 'ACTIVITY_OBSERVATION_LOST',
          recovery: 'none',
        } },
      }],
    ]);
    expect(transport.call).toHaveBeenCalledTimes(2);
    expect(removeListener).toHaveBeenCalledOnce();
    expect(removeReconnect).toHaveBeenCalledOnce();
  });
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
