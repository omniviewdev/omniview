import { CancellablePromise } from '@wailsio/runtime/cancellable';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { ActivityRecord } from '../activity/types';
import { ErrorTypes } from '../errors/types';
import type { ActionRequest } from '../resource/v2/domain';
import { decodePinnedActionCatalog } from './catalogJSON';
import {
  confirmExtensionCommand,
  retryAction,
  runBulkAction,
  runDeleteBatch,
  withdrawDeleteBatch,
} from './hostClient';
import type { ConfirmExtensionCommandRequest, DeleteBatchResult } from './hostTypes';
import { startResourceAction } from './tracked';

const native = vi.hoisted(() => ({ invoke: vi.fn() }));
vi.mock('@wailsio/runtime', () => ({ Call: { ByName: native.invoke } }));

const run = 'github.com/omniviewdev/omniview/backend/pkg/actions.Service.Run';
const pluginID = 'inventory/plugin';
const route = { connection: 'route/雪' };
const deleteToken = '1796601600000.a9f08d14-3210-4f61-a3ba-49d07d978586';
const reference = {
  address: { provider: 'p', authority: 'a', type: 'disk', scope: [], id: 'worker-03' },
  incarnation: 'original/3',
};
const second = {
  ...reference,
  address: { ...reference.address, id: 'worker-04' },
  incarnation: 'original/4',
};
const [{ descriptor }] = decodePinnedActionCatalog(`[{"digest":"d","descriptor":{
  "id":"resize","label":"Resize","description":"","icon":"","scope":"instance","effect":"write","streaming":false,"bulk":true,
  "paramsSchema":{"type":"object","properties":{"size":{"type":"integer","maximum":18446744073709551615}}}
}}]`);
const request: ActionRequest = {
  route,
  reference,
  action: descriptor.id,
  expectedDescriptor: descriptor,
  input: {
    kind: 'map',
    value: {
      size: { kind: 'uint64', value: '18446744073709551615' },
      offset: { kind: 'double', value: -0 },
    },
  },
};
const record: ActivityRecord = {
  id: 'native-record',
  revision: 1,
  source: {},
  kind: 'task',
  severity: 'info',
  createdAt: '2026-12-07T00:00:00Z',
  updatedAt: '2026-12-07T00:00:00Z',
  presentation: { title: 'Resize' },
  visibility: { collapsed: false, toastDismissed: false, read: false },
};
const question: ConfirmExtensionCommandRequest = {
  point: 'owner/page',
  offer: 'inventory/plugin/inspect',
  ownerGeneration: 'install/19',
  contributorGeneration: 'dev/29',
  target: { subject: 'resource', scopeKey: 'live-scope', connection: route.connection },
  input: { view: 'detail', row: 3, paths: ['spec', 'status'] },
};

beforeEach(() => {
  native.invoke.mockReset();
});

describe('host action run lanes', () => {
  it('sends one exact batch without losing bounds in individual descriptors', async () => {
    native.invoke.mockResolvedValueOnce({ record });

    await expect(
      runBulkAction(pluginID, { requests: [request, { ...request, reference: second }] }),
    ).resolves.toEqual(record);

    const encoded = native.invoke.mock.calls[0][3] as string;
    expect(native.invoke).toHaveBeenCalledExactlyOnceWith(run, pluginID, 'bulk', encoded);
    expect(encoded.match(/"maximum":18446744073709551615/g)).toHaveLength(2);
    const { requests } = JSON.parse(encoded);
    expect(requests.map((item: ActionRequest) => item.reference)).toEqual([reference, second]);
    expect(requests[1].input).toEqual(request.input);
  });

  it('supplies the prior attempt separately from fresh exact parameters', async () => {
    native.invoke.mockResolvedValueOnce({ record });

    await expect(retryAction(pluginID, { retryOf: 'first-attempt', request })).resolves.toEqual(
      record,
    );

    const encoded = native.invoke.mock.calls[0][3] as string;
    expect(native.invoke).toHaveBeenCalledExactlyOnceWith(run, pluginID, 'retry', encoded);
    expect(encoded).toContain('"maximum":18446744073709551615');
    const retry = JSON.parse(encoded);
    expect(retry.retryOf).toBe('first-attempt');
    expect(retry.request.input).toEqual(request.input);
    expect(retry).not.toHaveProperty('parentId');
  });

  it.each(['tracked', 'bulk', 'retry'] as const)(
    'observes the raw %s receipt even if its projection is cancelled in the same turn',
    async (lane) => {
      const reply = CancellablePromise.withResolvers<{ record: ActivityRecord }>();
      const nativeCancel = vi.fn();
      reply.oncancelled = nativeCancel;
      native.invoke.mockReturnValueOnce(reply.promise);
      const observe = vi.fn();
      const pending =
        lane === 'tracked'
          ? startResourceAction({ pluginID, request, presentation: { title: 'Resize' } }, observe)
          : lane === 'bulk'
            ? runBulkAction(pluginID, { requests: [request] }, observe)
            : retryAction(pluginID, { retryOf: 'first', request }, observe);
      const stopped = expect(pending).rejects.toMatchObject({ name: 'CancelError' });

      reply.resolve({ record });
      await pending.cancel();
      await stopped;

      expect(observe).toHaveBeenCalledExactlyOnceWith(record);
      expect(nativeCancel).not.toHaveBeenCalled();
    },
  );

  it('returns the native deletion dispositions without treating an uncertain target as accepted', async () => {
    const targets = [{ reference }, { reference: second }];
    const result: DeleteBatchResult = {
      record,
      outcomes: [
        { target: targets[0]!, status: 'accepted', reference },
        {
          target: targets[1]!,
          status: 'uncertain',
          error: {
            type: ErrorTypes.RESOURCE_PARTIAL,
            code: 'PARTIAL_RESULT',
            status: 422,
            title: 'Deletion outcome unknown',
            detail: 'The host lost observation.',
            recovery: 'none',
          },
        },
      ],
    };
    native.invoke.mockResolvedValueOnce({ delete: result });

    await expect(runDeleteBatch(pluginID, { route, targets }, deleteToken)).resolves.toEqual(
      result,
    );
    const encoded = native.invoke.mock.calls[0][3] as string;
    expect(native.invoke).toHaveBeenCalledExactlyOnceWith(run, pluginID, 'delete', encoded);
    expect(JSON.parse(encoded)).toEqual({ route, targets, token: deleteToken });
  });

  it.each([true, false])(
    'returns native delete withdrawal match %s without replacing the original reply',
    async (matched) => {
      const original = CancellablePromise.withResolvers<{ delete: DeleteBatchResult }>();
      const cancel = vi.fn();
      original.oncancelled = cancel;
      native.invoke
        .mockReturnValueOnce(original.promise)
        .mockResolvedValueOnce({ value: { kind: 'bool', value: matched } });
      const targets = [{ reference }];
      const pending = runDeleteBatch(pluginID, { route, targets }, deleteToken);

      await expect(withdrawDeleteBatch(pluginID, { token: deleteToken })).resolves.toBe(matched);

      const encoded = native.invoke.mock.calls[1][3] as string;
      expect(native.invoke).toHaveBeenNthCalledWith(2, run, pluginID, 'delete-withdraw', encoded);
      expect(JSON.parse(encoded)).toEqual({ token: deleteToken });
      expect(cancel).not.toHaveBeenCalled();
      const result: DeleteBatchResult = {
        record,
        outcomes: [{ target: targets[0]!, status: 'accepted', reference }],
      };
      original.resolve({ delete: result });
      await expect(pending).resolves.toEqual(result);
    },
  );

  it.each([true, false])(
    'returns the broker decision %s without changing the demand identity',
    async (decision) => {
      native.invoke.mockResolvedValueOnce({ value: { kind: 'bool', value: decision } });

      await expect(confirmExtensionCommand(pluginID, question)).resolves.toBe(decision);
      const encoded = native.invoke.mock.calls[0][3] as string;
      expect(native.invoke).toHaveBeenCalledExactlyOnceWith(run, pluginID, 'command', encoded);
      expect(JSON.parse(encoded)).toEqual(question);
    },
  );

  it('cancels a pending native command question when the demand is withdrawn', async () => {
    const pending = CancellablePromise.withResolvers<{ value: { kind: 'bool'; value: boolean } }>();
    const cancel = vi.fn();
    pending.oncancelled = cancel;
    native.invoke.mockReturnValueOnce(pending.promise);
    const decision = confirmExtensionCommand(pluginID, question);
    const reason = new DOMException('Demand withdrawn', 'AbortError');
    const rejected = expect(decision).rejects.toMatchObject({ name: 'CancelError', cause: reason });

    await decision.cancel(reason);
    await rejected;
    expect(cancel).toHaveBeenCalledExactlyOnceWith(reason);
  });
});
