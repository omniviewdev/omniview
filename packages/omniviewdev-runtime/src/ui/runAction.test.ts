import { CancellablePromise } from '@wailsio/runtime/cancellable';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { resetConnectionReadinessForTests } from '../connection/connectionReadiness';
import { ErrorTypes } from '../errors/types';
import type { EventsLink } from '../eventsReconnect';
import type { ActionRequest, Value } from '../resource/v2/domain';
import { runAction, type ActionOutcome } from './runAction';
import * as entry from './v2';

const transport = vi.hoisted(() => ({
  call: vi.fn<(method: string, plugin: string, lane: string, payload: string) => unknown>(),
  check: vi.fn(),
  link: 'unknown' as EventsLink,
}));
vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: transport.call },
  System: { IsDesktop: () => true },
  Create: { Any: (value: unknown) => value, Array: (fn: unknown) => fn, Nullable: (fn: unknown) => fn, Map: (_key: unknown, fn: unknown) => fn },
  Events: { Emit: vi.fn(), On: () => () => undefined },
}));
vi.mock('../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper', () => ({
  CheckConnection: transport.check,
  StartConnection: vi.fn(),
  StopConnection: vi.fn(),
}));
vi.mock('../eventsReconnect', () => ({
  observeEventsLink: (listener: (link: EventsLink) => void) => {
    listener(transport.link);
    return () => undefined;
  },
  onEventsReconnect: () => () => undefined,
}));

const pluginID = 'inventory/plugin';
const run = 'github.com/omniviewdev/omniview/backend/pkg/actions.Service.Run';
const SENT = 'sent-credential-4c1f7a9e';
const ANSWERED = 'answered-body-b2d8e350';
const TRANSPORT_TEXT = 'dial tcp 10.0.0.7:5432: connect: refused';

const text = (value: string): Value => ({ kind: 'string', value });
const request: ActionRequest = {
  route: { connection: 'east/β' },
  action: 'widgets.restart.v1',
  input: { kind: 'map', value: { proof: text(SENT) } },
  reference: {
    address: { provider: 'inventory.provider', authority: 'host-authority', type: 'widgets/v2', id: 'note/α', scope: [{ dimension: 'site', value: 'one' }] },
    incarnation: 'uid-1/rv-7',
  },
};
const answer: Value = { kind: 'map', value: { replicas: { kind: 'int64', value: '3' } } };

/** What the host's Wails service sends for a refusal: the public problem as the error's JSON. */
const problem = (code: string, detail: string, extra: Record<string, unknown> = {}) => new Error(JSON.stringify({
  type: ErrorTypes.RESOURCE_FORBIDDEN, title: 'Problem', status: 400, code, detail, requestId: 'request-1', ...extra,
}));

beforeEach(() => {
  transport.call.mockReset();
  transport.check.mockReset().mockResolvedValue({ status: 'CONNECTED' });
  transport.link = 'unknown';
});
afterEach(() => {
  resetConnectionReadinessForTests();
});

const outcomeOf = async (error: unknown): Promise<ActionOutcome> => {
  transport.call.mockRejectedValueOnce(error);
  return runAction({ pluginID, request });
};

describe('runAction', () => {
  it('asks the host once in the run lane and answers the value as it came', async () => {
    transport.call.mockResolvedValueOnce({ value: answer });

    const outcome = await runAction({ pluginID, request });

    expect(outcome).toEqual({ status: 'ok', value: answer });
    expect(transport.call).toHaveBeenCalledExactlyOnceWith(run, pluginID, 'run', expect.any(String));
    // Exactly what the page asked: nothing the call adds travels in the request, and no member of it says anything was approved.
    expect(JSON.parse(transport.call.mock.calls[0]?.[3] ?? '')).toEqual(request);
  });

  describe('denied', () => {
    it.each([
      ['the person declined the confirmation', problem('DECLINED', 'The request was not approved.', { type: ErrorTypes.ACTION_DECLINED, status: 499 })],
      ['the confirmation expired before dispatch', problem('TIMEOUT', 'The confirmation expired.', { notDispatched: true, status: 408 })],
      ['the host refused the request before dispatch', problem('FORBIDDEN', 'The operation is not permitted.', { notDispatched: true, status: 403 })],
    ])('when %s', async (_name, error) => {
      expect(await outcomeOf(error)).toEqual({ status: 'denied' });
    });

    it('when the target is not a resource, without asking the host', async () => {
      const { reference: _instance, ...common } = request;
      // Untyped plugin code can send what the types do not allow.
      const targetless = common as unknown as ActionRequest;

      expect(await runAction({ pluginID, request: targetless })).toEqual({ status: 'denied' });
      expect(transport.call).not.toHaveBeenCalled();
    });

    it('is not a plugin\'s own refusal after the action was sent: that is an error', async () => {
      expect(await outcomeOf(problem('FORBIDDEN', 'The operation is not permitted.', { status: 403 }))).toMatchObject({ status: 'error', code: 'FORBIDDEN' });
      expect(await outcomeOf(problem('TIMEOUT', 'The operation exceeded its deadline.', { status: 408 }))).toMatchObject({ status: 'error', code: 'TIMEOUT' });
    });
  });

  describe('error', () => {
    it('holds the host\'s class and public sentence and nothing else', async () => {
      const outcome = await outcomeOf(problem('CONFLICT', 'The operation conflicts with current state.', { status: 409, type: ErrorTypes.RESOURCE_CONFLICT }));

      expect(outcome).toEqual({ status: 'error', code: 'CONFLICT', message: 'The operation conflicts with current state.' });
    });

    it('says the class of a limit that carries no code, so the page can tell it from a plugin failure', async () => {
      const limit = new Error(JSON.stringify({ type: ErrorTypes.RESOURCE_LIMIT, title: 'Resource limit', status: 429, detail: 'Too many active actions.', notDispatched: true }));

      expect(await outcomeOf(limit)).toEqual({ status: 'error', code: ErrorTypes.RESOURCE_LIMIT, message: 'Too many active actions.' });
    });

    it.each([
      ['a transport error that echoes the request', () => Object.assign(new Error(`could not write ${SENT}: ${TRANSPORT_TEXT}`), { cause: { echoed: request.input }, details: SENT })],
      ['a transport error that carries the answer', () => Object.assign(new Error(`late reply ${ANSWERED}`), { reply: answer })],
      ['a plain string', () => `failed on ${SENT}`],
    ])('says nothing of %s but that the operation could not be completed', async (_name, make) => {
      const outcome = await outcomeOf(make());

      expect(outcome).toMatchObject({ status: 'error', message: 'The operation could not be completed.' });
      const everything = JSON.stringify(outcome);
      expect(everything).not.toContain(SENT);
      expect(everything).not.toContain(ANSWERED);
      expect(everything).not.toContain(TRANSPORT_TEXT);
      expect(Object.keys(outcome).sort()).toEqual(['code', 'message', 'status']);
    });
  });

  describe('cancelled', () => {
    const reason = new DOMException('The page moved on', 'AbortError');

    it('when the signal was aborted before the call, and sends nothing', async () => {
      const stop = new AbortController();
      stop.abort(reason);

      expect(await runAction({ pluginID, request, signal: stop.signal })).toEqual({ status: 'cancelled' });
      expect(transport.call).not.toHaveBeenCalled();
    });

    it('when the signal stops a call in flight, and cancels the host call', async () => {
      const reply = CancellablePromise.withResolvers<{ value: Value }>();
      const cancel = vi.fn();
      reply.oncancelled = cancel;
      const sent = Promise.withResolvers<void>();
      transport.call.mockImplementationOnce(() => {
        sent.resolve();
        return reply.promise;
      });
      const stop = new AbortController();

      const pending = runAction({ pluginID, request, signal: stop.signal });
      await sent.promise;
      stop.abort(reason);

      expect(await pending).toEqual({ status: 'cancelled' });
      expect(cancel).toHaveBeenCalledExactlyOnceWith(reason);
    });

    it('when the host says the run was cancelled', async () => {
      expect(await outcomeOf(problem('CANCELLED', 'The operation was cancelled.', { status: 499, type: ErrorTypes.CANCELLED }))).toEqual({ status: 'cancelled' });
    });
  });

  it('is exported by the curated entry and never rejects for a failure of the call', async () => {
    expect(entry.runAction).toBe(runAction);
    transport.call.mockRejectedValueOnce(new Error('boom'));

    await expect(entry.runAction({ pluginID, request })).resolves.toMatchObject({ status: 'error' });
  });
});
