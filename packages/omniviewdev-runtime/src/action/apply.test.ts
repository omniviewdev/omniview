import { CancellablePromise } from '@wailsio/runtime/cancellable';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { Value } from '../resource/v2/domain';
import { applyResource, type ApplyRequest } from './apply';

const native = vi.hoisted(() => ({ invoke: vi.fn() }));
vi.mock('@wailsio/runtime', async (importOriginal) => ({
  ...(await importOriginal<object>()),
  Call: { ByName: native.invoke },
}));
vi.mock('../connection/connectionReadiness', () => ({
  watchActionConnectionReadiness: () => () => undefined,
  withActionConnectionReady: async (
    _plugin: string,
    _connection: string,
    operation: () => Promise<unknown>,
  ) => {
    await Promise.resolve();
    return operation();
  },
}));

const run = 'github.com/omniviewdev/omniview/backend/pkg/actions.Service.RunAsking';
const input: Value = {
  kind: 'map',
  value: {
    object: { kind: 'map', value: { size: { kind: 'uint64', value: '18446744073709551615' } } },
    expectedRevision: { kind: 'string', value: '41' },
  },
};
const request: ApplyRequest = {
  route: { connection: 'west' },
  reference: {
    address: { provider: 'p', authority: 'a', type: 'disk', scope: [], id: 'worker-03' },
    incarnation: 'original/3',
  },
  input,
};
const record = { record: { id: 'r' } };
const problem = (code: string, patch: Record<string, unknown> = {}) => ({
  type: 'urn:omniview:test',
  code,
  title: 'No',
  status: 409,
  detail: "The host's sentence.",
  ...patch,
});
const apply = async (signal = new AbortController().signal) =>
  applyResource('fixture/plugin', request, signal);

beforeEach(() => {
  native.invoke.mockReset();
});

describe('applyResource', () => {
  it('runs the apply lane once, with the record, its incarnation and the exact object', async () => {
    native.invoke.mockResolvedValueOnce(record);
    await expect(apply()).resolves.toEqual({ status: 'ok' });
    const encoded = native.invoke.mock.calls[0]?.[3] as string;
    expect(native.invoke).toHaveBeenCalledExactlyOnceWith(run, 'fixture/plugin', 'apply', encoded);
    expect(JSON.parse(encoded)).toEqual(JSON.parse(JSON.stringify(request)));
    expect(encoded).toContain('"18446744073709551615"');
  });

  it.each<[string, unknown, unknown]>([
    ['a decline', problem('DECLINED', { notDispatched: true }), { status: 'denied' }],
    [
      'a stale revision',
      problem('CONFLICT', { notDispatched: true }),
      { status: 'conflict', message: "The host's sentence." },
    ],
    [
      "the plugin's conflict",
      problem('CONFLICT'),
      { status: 'conflict', message: "The host's sentence." },
    ],
    [
      'a refusal before the write was sent',
      problem('UNSUPPORTED', { notDispatched: true }),
      { status: 'refused', message: "The host's sentence." },
    ],
    [
      'a run cancelled before it was sent',
      problem('CANCELLED', { notDispatched: true }),
      { status: 'cancelled', sent: false },
    ],
    [
      'a failure after the write was sent',
      problem('TIMEOUT'),
      { status: 'unknown', message: "The host's sentence." },
    ],
    [
      "a plugin's refusal after the write was sent",
      problem('FORBIDDEN'),
      { status: 'unknown', message: "The host's sentence." },
    ],
  ])('reads %s', async (_case, rejected, outcome) => {
    native.invoke.mockRejectedValueOnce(rejected);
    await expect(apply()).resolves.toEqual(outcome);
  });

  it('does not take a transport failure after the send for a write that did not happen', async () => {
    native.invoke.mockRejectedValueOnce(new Error('socket closed: secret'));
    const outcome = await apply();
    expect(outcome.status).toBe('unknown');
    expect(JSON.stringify(outcome)).not.toContain('secret');
  });

  it('sends nothing for a signal that is already aborted', async () => {
    const stopped = new AbortController();
    stopped.abort();
    await expect(apply(stopped.signal)).resolves.toEqual({ status: 'cancelled', sent: false });
    expect(native.invoke).not.toHaveBeenCalled();
  });

  it('cancels the host call that is in flight, and says it was sent', async () => {
    const cancel = vi.fn();
    native.invoke.mockReturnValueOnce(new CancellablePromise<string>(() => undefined, cancel));
    const abort = new AbortController();
    const pending = apply(abort.signal);
    await vi.waitFor(() => {
      expect(native.invoke).toHaveBeenCalledOnce();
    });
    abort.abort();
    await expect(pending).resolves.toEqual({ status: 'cancelled', sent: true });
    expect(cancel).toHaveBeenCalledOnce();
  });
});
