import { beforeEach, describe, expect, it, vi } from 'vitest';
import { connectionReadinessStore, requireConnectionReady } from '../../connection/connectionReadiness';
import { ErrorTypes } from '../../errors/types';
import { executeResourceDelete, MAX_RESOURCE_DELETE_TARGETS, type ResourceDeleteTarget } from './delete';

const transport = vi.hoisted(() => ({
  call: vi.fn(),
  check: vi.fn(),
  start: vi.fn(),
  listeners: new Map<string, (event: { data: unknown }) => void>(),
}));
vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: transport.call },
  Create: { Any: (value: unknown) => value, Array: (fn: unknown) => fn, Nullable: (fn: unknown) => fn, Map: (_key: unknown, fn: unknown) => fn },
  Events: {
    On: (name: string, listener: (event: { data: unknown }) => void) => {
      transport.listeners.set(name, listener);
      return () => transport.listeners.delete(name);
    },
  },
}));
vi.mock('../../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper', () => ({
  CheckConnection: transport.check,
  StartConnection: transport.start,
}));

const pluginID = 'inventory/plugin';
const route = { connection: 'east/β' };
const service = 'github.com/omniviewdev/omniview/backend/pkg/plugin/resource.ServiceWrapper';
function emitConnectionStatus(status: string) {
  transport.listeners.get('connection/status')?.({ data: { pluginID, connectionID: route.connection, status } });
}

function target(scope: string, revision?: string): ResourceDeleteTarget {
  return {
    reference: {
      address: {
        provider: 'inventory.provider', authority: 'host-authority~東', type: 'widgets/v2', id: 'note/α',
        scope: [{ dimension: 'site', value: scope }, { dimension: 'rack', value: '' }],
      },
      incarnation: `current/uid/${scope}`,
    },
    ...(revision === undefined ? {} : { expectedRevision: revision }),
  };
}
function deferred() {
  let resolve!: () => void;
  const promise = new Promise<void>((complete) => { resolve = complete; });
  return { promise, resolve };
}

beforeEach(() => {
  transport.call.mockReset();
  transport.check.mockReset().mockResolvedValue({ status: 'CONNECTED' });
  transport.start.mockReset();
});

describe('executeResourceDelete', () => {
  it('retains acknowledged identity and structured errors without dropping other accepted requests', async () => {
    const observed = target('one', '9007199254740993');
    const selected = { ...observed, reference: { address: observed.reference.address } };
    const targets = [selected, target('two'), target('three'), target('four')];
    const denied = {
      type: ErrorTypes.RESOURCE_FORBIDDEN, title: 'Access denied', status: 403,
      code: 'FORBIDDEN', detail: 'The operation is not permitted.', recovery: 'none', requestId: 'delete-refusal-123',
    };
    const unsupported = {
      type: ErrorTypes.NOT_IMPLEMENTED, title: 'Unsupported operation', status: 501,
      code: 'UNSUPPORTED', detail: 'Operation is not declared for this type and scope.', recovery: 'refreshContract',
    };
    transport.call.mockResolvedValueOnce({ reference: observed.reference })
      .mockRejectedValueOnce(new Error(JSON.stringify(denied)))
      .mockRejectedValueOnce(new Error(JSON.stringify(unsupported)))
      .mockResolvedValueOnce({ reference: targets[3].reference });

    expect(await executeResourceDelete({ pluginID, route, targets })).toEqual([
      { target: targets[0], status: 'accepted', reference: observed.reference },
      { target: targets[1], status: 'uncertain', error: denied },
      { target: targets[2], status: 'uncertain', error: unsupported },
      { target: targets[3], status: 'accepted', reference: targets[3].reference },
    ]);
    expect(transport.call.mock.calls.map(([name, plugin, payload]) => [name, plugin, JSON.parse(payload)])).toEqual(
      targets.map((selected) => [`${service}.Mutate`, pluginID, {
        route, ...selected, operation: 'delete', input: { kind: 'null' },
      }]),
    );
  });

  it('reports a host refusal as unsent without mistaking a provider refusal for it', async () => {
    const targets = [target('not approved'), target('provider refusal')];
    const denied = {
      type: ErrorTypes.RESOURCE_FORBIDDEN, title: 'Access denied', status: 403,
      code: 'FORBIDDEN', detail: 'The operation is not permitted.', recovery: 'none',
      notDispatched: true,
    };
    transport.call.mockRejectedValueOnce(new Error(JSON.stringify(denied)))
      .mockRejectedValueOnce(new Error(JSON.stringify({
        code: 'FORBIDDEN', title: 'Provider refusal', message: 'The provider denied the request.', notDispatched: true,
      })));

    expect(await executeResourceDelete({ pluginID, route, targets })).toEqual([
      { target: targets[0], status: 'failed', error: denied },
      { target: targets[1], status: 'uncertain', error: expect.objectContaining({ code: 'FORBIDDEN' }) },
    ]);
    expect(transport.call).toHaveBeenCalledTimes(2);
  });

  it.each(['TIMEOUT', 'CANCELLED', 'RESET_REQUIRED', 'INVALID_REQUEST', 'NOT_FOUND', 'transport'])('reports %s after dispatch as uncertain without replay', async (code) => {
    const targets = [target('unknown'), target('next')];
    const cause = code === 'transport'
      ? new Error('lost reply with private diagnostic')
      : new Error(JSON.stringify({ code, title: 'Mutation failed', message: 'Mutation result could not be confirmed.' }));
    transport.call.mockRejectedValueOnce(cause).mockResolvedValueOnce({ reference: targets[1].reference });

    const outcomes = await executeResourceDelete({ pluginID, route, targets });
    expect(outcomes).toEqual([
      { target: targets[0], status: 'uncertain', error: expect.objectContaining(
        code === 'transport' ? { type: ErrorTypes.INTERNAL, detail: 'The operation could not be completed.' } : { code },
      ) },
      { target: targets[1], status: 'accepted', reference: targets[1].reference },
    ]);
    expect(transport.call.mock.calls.map(([, , payload]) => JSON.parse(payload).reference)).toEqual(
      targets.map((selected) => selected.reference),
    );
  });

  it('preserves acknowledgments and leaves later targets unsent when the ready generation changes', async () => {
    const targets = [target('first'), target('in flight'), target('not sent')];
    const started = deferred();
    const finish = deferred();
    transport.call.mockResolvedValueOnce({ reference: targets[0].reference }).mockImplementationOnce(() => {
      started.resolve();
      return finish.promise.then(() => ({ reference: targets[1].reference }));
    });
    const execution = executeResourceDelete({ pluginID, route, targets });
    await started.promise;
    emitConnectionStatus('DISCONNECTED');
    emitConnectionStatus('CONNECTED');
    finish.resolve();

    expect(await execution).toEqual([
      { target: targets[0], status: 'accepted', reference: targets[0].reference },
      { target: targets[1], status: 'accepted', reference: targets[1].reference },
      { target: targets[2], status: 'failed', error: expect.objectContaining({ code: 'RESET_REQUIRED' }) },
    ]);
    expect(transport.call).toHaveBeenCalledTimes(2);
  });

  it.each([false, true])('does not send any target after a reset during readiness (already observed: %s)', async (observed) => {
    const unsubscribe = observed ? connectionReadinessStore(pluginID, route.connection).subscribe(() => {}) : undefined;
    try {
      if (observed) await requireConnectionReady(pluginID, route.connection);
      const checking = deferred();
      const checked = deferred();
      transport.check.mockImplementationOnce(() => {
        checking.resolve();
        return checked.promise.then(() => ({ status: 'CONNECTED' }));
      });
      const selected = target('original');
      const execution = executeResourceDelete({ pluginID, route, targets: [selected] });
      await checking.promise;
      emitConnectionStatus('DISCONNECTED');
      emitConnectionStatus('CONNECTED');
      checked.resolve();

      expect(await execution).toEqual([
        { target: selected, status: 'failed', error: expect.objectContaining({ code: 'RESET_REQUIRED' }) },
      ]);
      expect(transport.call).not.toHaveBeenCalled();
    } finally {
      unsubscribe?.();
    }
  });

  it('reports targets as unsent when readiness refuses, without auto-connecting', async () => {
    transport.check.mockResolvedValue({ status: 'DISCONNECTED' });
    const selected = target('one');
    expect(await executeResourceDelete({ pluginID, route, targets: [selected] })).toEqual([
      { target: selected, status: 'failed', error: expect.objectContaining({
        code: 'CONNECTION_ERROR', detail: 'Connection east/β is disconnected. Connect before continuing.',
      }) },
    ]);
    expect(transport.check).toHaveBeenCalledExactlyOnceWith(pluginID, route.connection);
    expect(transport.start).not.toHaveBeenCalled();
    expect(transport.call).not.toHaveBeenCalled();
  });

  it.each([
    {
      type: ErrorTypes.CONNECTION_NOT_FOUND, title: 'Not found', status: 404, code: 'NOT_FOUND',
      detail: 'The connection was not found.', recovery: 'none', requestId: 'check-404',
    },
    {
      type: ErrorTypes.RESOURCE_FORBIDDEN, title: 'Access denied', status: 403, code: 'FORBIDDEN',
      detail: 'The operation is not permitted.', recovery: 'none', requestId: 'check-403',
    },
  ])('preserves readiness refusal $code without dispatching', async (error) => {
    transport.check.mockRejectedValue(new Error(JSON.stringify(error)));
    const selected = target('one');
    expect(await executeResourceDelete({ pluginID, route, targets: [selected] })).toEqual([
      { target: selected, status: 'failed', error },
    ]);
    expect(transport.call).not.toHaveBeenCalled();
  });

  it('rejects oversized and repeated addresses before any write', async () => {
    const oversized = Array.from({ length: MAX_RESOURCE_DELETE_TARGETS + 1 }, (_, index) => target(String(index)));
    await expect(executeResourceDelete({ pluginID, route, targets: oversized })).rejects.toMatchObject({ code: 'RESOURCE_LIMIT' });

    const first = target('one');
    const duplicate: ResourceDeleteTarget = { reference: {
      address: { ...first.reference.address, scope: [...first.reference.address.scope].reverse() },
      incarnation: 'another-observation',
    } };
    await expect(executeResourceDelete({ pluginID, route, targets: [first, duplicate] })).rejects.toMatchObject({ code: 'INVALID_REQUEST' });
    expect(transport.call).not.toHaveBeenCalled();
  });
});
