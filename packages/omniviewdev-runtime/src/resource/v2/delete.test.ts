import { CancellablePromise } from '@wailsio/runtime';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { DeleteBatchResult, DeleteBatchTarget } from '../../action/hostTypes';
import { resetConnectionReadinessForTests } from '../../connection/connectionReadiness';
import { ErrorTypes } from '../../errors/types';
import { executeResourceDelete, MAX_RESOURCE_DELETE_TARGETS } from './delete';

const transport = vi.hoisted(() => ({
  call: vi.fn(),
  check: vi.fn(),
  start: vi.fn(),
  listeners: new Map<string, (event: { data: unknown }) => void>(),
}));
vi.mock('@wailsio/runtime', async original => ({
  ...await original<object>(),
  Call: { ByName: transport.call },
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
const run = 'github.com/omniviewdev/omniview/backend/pkg/actions.Service.Run';
const fresh = () => true;
const record: DeleteBatchResult['record'] = {
  id: 'native-delete-1', revision: 8, kind: 'task', severity: 'warning', source: { pluginID, connectionID: route.connection },
  createdAt: '2026-12-01T00:00:00Z', updatedAt: '2026-12-01T00:00:00Z', presentation: { title: 'Delete resources' },
  visibility: { collapsed: false, toastDismissed: false, read: false },
};

function emitConnectionStatus(status: string) {
  transport.listeners.get('connection/status')?.({ data: { pluginID, connectionID: route.connection, status } });
}

function target(scope: string, expectedRevision = 'native:92'): DeleteBatchTarget {
  return {
    reference: {
      address: {
        provider: 'inventory.provider', authority: 'host-authority~東', type: 'widgets/v2', id: 'note/α',
        scope: [{ dimension: 'site', value: scope }, { dimension: 'rack', value: '' }],
      },
      incarnation: `current/uid/${scope}`,
    },
    expectedRevision,
  };
}

beforeEach(() => {
  transport.call.mockReset();
  transport.check.mockReset().mockResolvedValue({ status: 'CONNECTED' });
  transport.start.mockReset();
});
afterEach(() => {
  resetConnectionReadinessForTests();
  vi.useRealTimers();
});

describe('executeResourceDelete', () => {
  it('mints the deletion token after readiness and sends one batch with exact revisions', async () => {
    vi.useFakeTimers();
    const checked = Promise.withResolvers<{ status: string }>();
    transport.check.mockReturnValueOnce(checked.promise);
    const targets = [target('one', '9007199254740993'), target('two'), target('three')];
    const denied = {
      type: ErrorTypes.RESOURCE_FORBIDDEN, title: 'Access denied', status: 403,
      code: 'FORBIDDEN', detail: 'The operation is not permitted.', recovery: 'none', requestId: 'delete-refusal-123',
    } as const;
    const reference = { ...targets[0].reference, address: { ...targets[0].reference.address, scope: [...targets[0].reference.address.scope].reverse() } };
    const result: DeleteBatchResult = {
      record,
      outcomes: [
        { target: targets[0], status: 'accepted', reference },
        { target: targets[1], status: 'uncertain', error: denied },
        { target: targets[2], status: 'skipped', error: { ...denied, notDispatched: true } },
      ],
    };
    transport.call.mockReturnValueOnce(CancellablePromise.resolve({ delete: result }));

    const execution = executeResourceDelete({ pluginID, route, targets, current: fresh });
    const readyAt = Date.now() + 31_000;
    vi.setSystemTime(readyAt);
    checked.resolve({ status: 'CONNECTED' });

    expect(await execution).toEqual(result);
    expect(transport.call).toHaveBeenCalledTimes(1);
    const [method, plugin, lane, encoded] = transport.call.mock.calls[0];
    const token = new RegExp(`^${readyAt}\\.[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`);
    expect([method, plugin, lane, JSON.parse(encoded)]).toEqual([run, pluginID, 'delete', {
      route, targets, token: expect.stringMatching(token),
    }]);
  });

  it.each([true, false])('preserves a native refusal and its dispatch knowledge (%s) without replay', async notDispatched => {
    const denied = {
      type: ErrorTypes.RESOURCE_FORBIDDEN, title: 'Access denied', status: 403, code: 'FORBIDDEN',
      detail: 'The operation is not permitted.', requestId: 'delete-refusal-123',
      ...(notDispatched ? { notDispatched: true } : {}),
    };
    transport.call.mockImplementationOnce(() => CancellablePromise.reject(new Error(JSON.stringify(denied))));

    const error = await executeResourceDelete({ pluginID, route, targets: [target('one')], current: fresh }).catch((cause: unknown) => cause);
    expect(error).toMatchObject(denied);
    if (!notDispatched) expect(error).not.toHaveProperty('notDispatched');
    expect(transport.call).toHaveBeenCalledOnce();
  });

  it('latches evidence withdrawal while waiting for readiness; later restoration does not send the batch', async () => {
    const checked = Promise.withResolvers<{ status: string }>();
    transport.check.mockReturnValueOnce(checked.promise);
    let current = true;
    let changed!: () => void;
    const cleanup = vi.fn();
    const execution = executeResourceDelete({
      pluginID, route, targets: [target('one')], current: () => current,
      watch(notify) { changed = notify; return cleanup; },
    });
    current = false;
    changed();
    current = true;
    changed();

    await expect(execution).rejects.toMatchObject({ code: 'RESET_REQUIRED', notDispatched: true });
    expect(cleanup).toHaveBeenCalledOnce();
    checked.resolve({ status: 'CONNECTED' });
    expect(transport.call).not.toHaveBeenCalled();
  });

  it('rechecks the observed target after readiness even without a change notification', async () => {
    const checked = Promise.withResolvers<{ status: string }>();
    transport.check.mockReturnValueOnce(checked.promise);
    let current = true;
    const execution = executeResourceDelete({ pluginID, route, targets: [target('one')], current: () => current });
    current = false;
    checked.resolve({ status: 'CONNECTED' });

    await expect(execution).rejects.toMatchObject({ code: 'RESET_REQUIRED', notDispatched: true });
    expect(transport.call).not.toHaveBeenCalled();
  });

  it('refuses a new readiness generation before the native request', async () => {
    const checked = Promise.withResolvers<{ status: string }>();
    transport.check.mockReturnValueOnce(checked.promise);
    const execution = executeResourceDelete({ pluginID, route, targets: [target('one')], current: fresh });
    emitConnectionStatus('DISCONNECTED');
    emitConnectionStatus('CONNECTED');
    checked.resolve({ status: 'CONNECTED' });

    await expect(execution).rejects.toMatchObject({ code: 'RESET_REQUIRED', notDispatched: true });
    expect(transport.call).not.toHaveBeenCalled();
  });

  it('withdraws through the same token and retains receipts after native commit and a generation change', async () => {
    const targets = [target('one'), target('two')];
    const result: DeleteBatchResult = {
      record, outcomes: targets.map(target => ({ target, status: 'accepted', reference: target.reference })),
    };
    const started = Promise.withResolvers<void>();
    const reply = Promise.withResolvers<{ delete: DeleteBatchResult }>();
    const cancel = vi.fn<() => void>();
    transport.call.mockImplementationOnce(() => {
      started.resolve();
      return new CancellablePromise(resolve => { resolve(reply.promise); }, cancel);
    }).mockReturnValueOnce(CancellablePromise.resolve({ value: { kind: 'bool', value: true } }));
    const execution = executeResourceDelete({ pluginID, route, targets, current: fresh });
    await started.promise;
    const { token } = JSON.parse(transport.call.mock.calls[0][3]);
    emitConnectionStatus('DISCONNECTED');
    emitConnectionStatus('CONNECTED');

    expect(transport.call).toHaveBeenLastCalledWith(run, pluginID, 'delete-withdraw', JSON.stringify({ token }));
    reply.resolve({ delete: result });
    await expect(execution).resolves.toEqual(result);
    expect(cancel).not.toHaveBeenCalled();
    expect(transport.call).toHaveBeenCalledTimes(2);
  });

  it.each(['unacknowledged', 'rejected', 'unanswered'] as const)('reports uncertainty after a %s withdrawal', async reply => {
    const stalledCleanup = reply === 'unanswered' ? Promise.withResolvers<void>() : undefined;
    if (stalledCleanup !== undefined) vi.useFakeTimers();
    const started = Promise.withResolvers<void>();
    const cancel = vi.fn(() => stalledCleanup?.promise);
    transport.call.mockImplementationOnce(() => {
      started.resolve();
      return new CancellablePromise(() => undefined, cancel);
    }).mockImplementationOnce(() => {
      switch (reply) {
        case 'unacknowledged': return CancellablePromise.resolve({ value: { kind: 'bool', value: false } });
        case 'rejected': return CancellablePromise.reject(new Error('lost withdrawal reply'));
        case 'unanswered': return new CancellablePromise(() => undefined, () => stalledCleanup?.promise);
      }
    });
    let current = true;
    let changed!: () => void;
    const cleanup = vi.fn();
    const execution = executeResourceDelete({
      pluginID, route, targets: [target('one')], current: () => current,
      watch(notify) { changed = notify; return cleanup; },
    });
    const observed = vi.fn<(cause: unknown) => void>();
    const error = execution.catch((cause: unknown) => {
      observed(cause);
      return cause;
    });
    await started.promise;
    current = false;
    changed();
    changed();
    if (stalledCleanup !== undefined) {
      await vi.advanceTimersByTimeAsync(5_000);
      expect(observed).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ code: 'CANCELLED' }));
      expect(cleanup).toHaveBeenCalledOnce();
      stalledCleanup.resolve();
    }

    expect(await error).toMatchObject({ code: 'CANCELLED' });
    expect(await error).not.toHaveProperty('notDispatched');
    expect(cancel).toHaveBeenCalledOnce();
    expect(cleanup).toHaveBeenCalledOnce();
    expect(transport.call).toHaveBeenCalledTimes(2);
  });

  it('refuses disconnected readiness without auto-connecting', async () => {
    transport.check.mockResolvedValue({ status: 'DISCONNECTED' });
    await expect(executeResourceDelete({ pluginID, route, targets: [target('one')], current: fresh })).rejects.toMatchObject({
      code: 'CONNECTION_ERROR', notDispatched: true,
    });
    expect(transport.start).not.toHaveBeenCalled();
    expect(transport.call).not.toHaveBeenCalled();
  });

  it('refuses oversized, duplicate, mixed-collection and unpinned batches before native admission', async () => {
    const oversized = Array.from({ length: MAX_RESOURCE_DELETE_TARGETS + 1 }, (_, index) => target(String(index)));
    await expect(executeResourceDelete({ pluginID, route, targets: oversized, current: fresh })).rejects.toMatchObject({
      code: 'RESOURCE_LIMIT', notDispatched: true,
    });
    const first = target('one');
    const { address } = first.reference;
    const duplicate = { ...first, reference: { address: { ...address, scope: [...address.scope].reverse() }, incarnation: 'replacement' } };
    const mixed = { ...first, reference: { ...first.reference, address: { ...address, authority: 'other-authority' } } };
    for (const targets of [[], [first, duplicate], [first, mixed], [{ ...first, reference: { address } }], [{ reference: first.reference }]]) {
      await expect(executeResourceDelete({ pluginID, route, targets, current: fresh })).rejects.toMatchObject({
        code: 'INVALID_REQUEST', notDispatched: true,
      });
    }
    expect(transport.check).not.toHaveBeenCalled();
    expect(transport.call).not.toHaveBeenCalled();
  });
});
