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

function pendingDeletion(targets = [target('one')], cancel?: () => void | Promise<void>) {
  const sent = Promise.withResolvers<string>();
  const receipt = Promise.withResolvers<{ delete: DeleteBatchResult }>();
  const result: DeleteBatchResult = {
    record, outcomes: targets.map(target => ({ target, status: 'accepted', reference: target.reference })),
  };
  transport.call.mockImplementationOnce((_method, _plugin, _lane, encoded: string) => {
    const { token } = JSON.parse(encoded) as { token: string };
    sent.resolve(token);
    return new CancellablePromise(resolve => { resolve(receipt.promise); }, cancel);
  });
  return { targets, token: sent.promise, receipt, result };
}

type OriginReply = { value: { kind: 'string'; value: string } };

function originReply(challenge: string): OriginReply {
  return { value: { kind: 'string', value: challenge } };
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
    await vi.advanceTimersByTimeAsync(10_000);
    expect(transport.call).toHaveBeenCalledOnce();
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

  it('stops withdrawal after native acknowledgment but retains the original receipt across readiness changes', async () => {
    vi.useFakeTimers();
    const cancel = vi.fn();
    const { targets, token, receipt, result } = pendingDeletion([target('one'), target('two')], cancel);
    transport.call.mockReturnValueOnce(CancellablePromise.resolve({ value: { kind: 'bool', value: true } }));
    const execution = executeResourceDelete({ pluginID, route, targets, current: fresh });
    const submitted = await token;
    emitConnectionStatus('DISCONNECTED');
    emitConnectionStatus('CONNECTED');

    await vi.advanceTimersByTimeAsync(30_000);
    expect(transport.call).toHaveBeenLastCalledWith(run, pluginID, 'delete-withdraw', JSON.stringify({ token: submitted }));
    expect(transport.call).toHaveBeenCalledTimes(2);
    receipt.resolve({ delete: result });
    await expect(execution).resolves.toEqual(result);
    expect(cancel).not.toHaveBeenCalled();
  });

  it.each(['unacknowledged', 'rejected', 'unanswered'] as const)('bounds %s same-token withdrawals without losing the original receipt', async reply => {
    vi.useFakeTimers();
    const cancel = vi.fn();
    const { targets, token, receipt, result } = pendingDeletion(undefined, cancel);
    const stalledCleanup = Promise.withResolvers<void>();
    transport.call.mockImplementation(() => {
      switch (reply) {
        case 'unacknowledged': return CancellablePromise.resolve({ value: { kind: 'bool', value: false } });
        case 'rejected': return CancellablePromise.reject(new Error('lost withdrawal reply'));
        case 'unanswered': return new CancellablePromise(() => undefined, () => stalledCleanup.promise);
      }
    });
    let current = true;
    let changed!: () => void;
    const cleanup = vi.fn();
    const execution = executeResourceDelete({
      pluginID, route, targets, current: () => current,
      watch(notify) { changed = notify; return cleanup; },
    });
    const settled = vi.fn();
    void execution.then(settled, settled);
    const submitted = await token;
    current = false;
    changed();
    changed();

    await vi.advanceTimersByTimeAsync(30_000);
    expect(settled).not.toHaveBeenCalled();
    expect(cancel).not.toHaveBeenCalled();
    expect(transport.call).toHaveBeenCalledTimes(4);
    for (const nth of [2, 3, 4]) {
      expect(transport.call).toHaveBeenNthCalledWith(nth, run, pluginID, 'delete-withdraw', JSON.stringify({ token: submitted }));
    }

    receipt.resolve({ delete: result });
    await expect(execution).resolves.toEqual(result);
    expect(cleanup).toHaveBeenCalledOnce();
    stalledCleanup.resolve();
  });

  it('returns the original receipt without waiting for a pending withdrawal or its cleanup', async () => {
    vi.useFakeTimers();
    const { targets, token, receipt, result } = pendingDeletion();
    const withdrawal = Promise.withResolvers<{ value: { kind: 'bool'; value: boolean } }>();
    const stalledCleanup = Promise.withResolvers<void>();
    transport.call.mockReturnValueOnce(new CancellablePromise(resolve => { resolve(withdrawal.promise); }, () => stalledCleanup.promise));
    const execution = executeResourceDelete({ pluginID, route, targets, current: fresh });
    const submitted = await token;
    emitConnectionStatus('DISCONNECTED');

    const fulfilled = vi.fn();
    void execution.then(fulfilled, () => undefined);
    receipt.resolve({ delete: result });
    await vi.advanceTimersByTimeAsync(0);
    expect(fulfilled).toHaveBeenCalledExactlyOnceWith(result);

    withdrawal.resolve({ value: { kind: 'bool', value: false } });
    await vi.advanceTimersByTimeAsync(30_000);
    expect(transport.call).toHaveBeenCalledTimes(2);
    expect(transport.call).toHaveBeenLastCalledWith(run, pluginID, 'delete-withdraw', JSON.stringify({ token: submitted }));
    stalledCleanup.resolve();
  });

  it('reports an unknown outcome 1240 seconds after submission when the original receipt is missing', async () => {
    vi.useFakeTimers();
    const checked = Promise.withResolvers<{ status: string }>();
    transport.check.mockReturnValueOnce(checked.promise);
    const stalledCleanup = Promise.withResolvers<void>();
    const { targets, token } = pendingDeletion(undefined, () => stalledCleanup.promise);
    transport.call.mockReturnValueOnce(new CancellablePromise(() => undefined))
      .mockReturnValueOnce(CancellablePromise.resolve({ value: { kind: 'bool', value: true } }));
    const execution = executeResourceDelete({ pluginID, route, targets, current: fresh });
    const settled = vi.fn();
    void execution.then(settled, settled);

    await vi.advanceTimersByTimeAsync(30_000);
    expect(transport.call).not.toHaveBeenCalled();
    checked.resolve({ status: 'CONNECTED' });
    await token;
    await vi.advanceTimersByTimeAsync(1_000);
    emitConnectionStatus('DISCONNECTED');

    await vi.advanceTimersByTimeAsync(1_238_999);
    expect(settled).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(1);
    expect(settled).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ code: 'TIMEOUT' }));
    expect(settled.mock.calls[0][0]).not.toHaveProperty('notDispatched');
    expect(transport.call).toHaveBeenCalledTimes(3);
    stalledCleanup.resolve();
  });

  it.each(['rejected', 'unanswered'] as const)('polls every 500ms with one probe in flight and stops after a %s echo', async reply => {
    vi.useFakeTimers();
    const { targets, token, receipt, result } = pendingDeletion();
    const probe = CancellablePromise.withResolvers<OriginReply>();
    const echo = CancellablePromise.withResolvers<OriginReply>();
    const cancel = vi.fn();
    echo.oncancelled = cancel;
    const nonce = 'opaque-native-challenge';
    transport.call.mockReturnValueOnce(probe.promise)
      .mockReturnValueOnce(CancellablePromise.resolve(originReply(nonce)))
      .mockReturnValueOnce(echo.promise);
    const execution = executeResourceDelete({ pluginID, route, targets, current: fresh });
    const settled = vi.fn();
    void execution.then(settled, settled);
    const submitted = await token;
    const query = JSON.stringify({ token: submitted, challenge: '' });

    await vi.advanceTimersByTimeAsync(499);
    expect(transport.call).toHaveBeenCalledOnce();
    await vi.advanceTimersByTimeAsync(1);
    expect(transport.call).toHaveBeenNthCalledWith(2, run, pluginID, 'delete-current', query);

    await vi.advanceTimersByTimeAsync(1_500);
    expect(transport.call).toHaveBeenCalledTimes(2);
    probe.resolve(originReply(''));
    await vi.advanceTimersByTimeAsync(499);
    expect(transport.call).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(1);
    expect(transport.call).toHaveBeenNthCalledWith(3, run, pluginID, 'delete-current', query);
    expect(transport.call).toHaveBeenNthCalledWith(4, run, pluginID, 'delete-current', JSON.stringify({ token: submitted, challenge: nonce }));

    await vi.advanceTimersByTimeAsync(2_000);
    if (reply === 'rejected') echo.reject(new Error('lost echo reply'));
    await vi.advanceTimersByTimeAsync(10_000);
    expect(transport.call).toHaveBeenCalledTimes(4);
    expect(cancel).toHaveBeenCalledTimes(reply === 'unanswered' ? 1 : 0);
    expect(settled).not.toHaveBeenCalled();
    receipt.resolve({ delete: result });
    await expect(execution).resolves.toEqual(result);
  });

  it('retires a hung probe before polling again without waiting for transport cleanup', async () => {
    vi.useFakeTimers();
    const { targets, token, receipt, result } = pendingDeletion();
    const probe = Promise.withResolvers<OriginReply>();
    const stalledCleanup = Promise.withResolvers<void>();
    const cancel = vi.fn(() => stalledCleanup.promise);
    transport.call.mockReturnValueOnce(new CancellablePromise(resolve => { resolve(probe.promise); }, cancel))
      .mockReturnValueOnce(CancellablePromise.resolve(originReply('')));
    const execution = executeResourceDelete({ pluginID, route, targets, current: fresh });
    const submitted = await token;
    const query = JSON.stringify({ token: submitted, challenge: '' });

    await vi.advanceTimersByTimeAsync(3_499 + 500);
    expect(transport.call).toHaveBeenCalledTimes(2);
    expect(cancel).toHaveBeenCalledOnce();
    await vi.advanceTimersByTimeAsync(1);
    expect(transport.call).toHaveBeenNthCalledWith(3, run, pluginID, 'delete-current', query);

    probe.resolve(originReply('too-late'));
    receipt.resolve({ delete: result });
    await expect(execution).resolves.toEqual(result);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(transport.call).toHaveBeenCalledTimes(3);
    stalledCleanup.resolve();
  });

  it('rechecks evidence before echoing an in-flight challenge even without a watch notification', async () => {
    vi.useFakeTimers();
    const { targets, token, receipt, result } = pendingDeletion();
    const probe = CancellablePromise.withResolvers<OriginReply>();
    transport.call.mockReturnValueOnce(probe.promise)
      .mockReturnValueOnce(CancellablePromise.resolve({ value: { kind: 'bool', value: true } }));
    let current = true;
    const execution = executeResourceDelete({ pluginID, route, targets, current: () => current });
    const submitted = await token;
    await vi.advanceTimersByTimeAsync(500);
    current = false;
    probe.resolve(originReply('too-late'));

    await vi.advanceTimersByTimeAsync(10_000);
    current = true;
    await vi.advanceTimersByTimeAsync(10_000);
    expect(transport.call).toHaveBeenCalledTimes(3);
    expect(transport.call).toHaveBeenNthCalledWith(2, run, pluginID, 'delete-current', JSON.stringify({ token: submitted, challenge: '' }));
    expect(transport.call).toHaveBeenNthCalledWith(3, run, pluginID, 'delete-withdraw', JSON.stringify({ token: submitted }));
    receipt.resolve({ delete: result });
    await expect(execution).resolves.toEqual(result);
  });

  it.each(['origin loss', 'receipt'] as const)('ignores a late challenge after %s stops polling', async stop => {
    vi.useFakeTimers();
    const { targets, token, receipt, result } = pendingDeletion();
    const probe = CancellablePromise.withResolvers<OriginReply>();
    transport.call.mockReturnValueOnce(probe.promise)
      .mockReturnValueOnce(CancellablePromise.resolve({ value: { kind: 'bool', value: true } }));
    let current = true;
    let changed!: () => void;
    const execution = executeResourceDelete({
      pluginID, route, targets, current: () => current,
      watch(notify) { changed = notify; return () => undefined; },
    });
    const submitted = await token;
    await vi.advanceTimersByTimeAsync(500);
    expect(transport.call).toHaveBeenNthCalledWith(2, run, pluginID, 'delete-current', JSON.stringify({ token: submitted, challenge: '' }));
    if (stop === 'origin loss') {
      current = false;
      changed();
      current = true;
      changed();
      expect(transport.call).toHaveBeenNthCalledWith(3, run, pluginID, 'delete-withdraw', JSON.stringify({ token: submitted }));
    } else {
      receipt.resolve({ delete: result });
      await expect(execution).resolves.toEqual(result);
    }

    probe.resolve(originReply('too-late'));
    await vi.advanceTimersByTimeAsync(30_000);
    expect(transport.call).toHaveBeenCalledTimes(stop === 'origin loss' ? 3 : 2);
    if (stop === 'origin loss') {
      receipt.resolve({ delete: result });
      await expect(execution).resolves.toEqual(result);
    }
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
