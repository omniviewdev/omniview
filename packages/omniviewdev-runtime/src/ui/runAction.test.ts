import { CancellablePromise } from '@wailsio/runtime/cancellable';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { resetConnectionReadinessForTests } from '../connection/connectionReadiness';
import { ErrorTypes } from '../errors/types';
import type { EventsLink } from '../eventsReconnect';
import type { ActionRequest, Value } from '../resource/v2/domain';
import { runAction, runFrontAction, type ActionOutcome } from './runAction';
import * as entry from './v2';

const transport = vi.hoisted(() => ({
  events: new Map<string, (event: unknown) => void>(),
  call: vi.fn<
    (method: string, plugin: string, lane: string, payload: string, question?: string) => unknown
  >(),
  check: vi.fn(),
  link: 'unknown' as EventsLink,
}));
vi.mock('@wailsio/runtime', async () => ({
  ...(await import('@wailsio/runtime/cancellable')),
  Call: { ByName: transport.call },
  System: { IsDesktop: () => true },
  Create: {
    Any: (value: unknown) => value,
    Array: (fn: unknown) => fn,
    Nullable: (fn: unknown) => fn,
    Map: (_key: unknown, fn: unknown) => fn,
  },
  Events: {
    Emit: vi.fn(),
    On: (name: string, listener: (event: unknown) => void) => {
      transport.events.set(name, listener);
      return () => undefined;
    },
  },
}));
vi.mock(
  '../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper',
  () => ({ CheckConnection: transport.check, StartConnection: vi.fn(), StopConnection: vi.fn() }),
);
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
    address: {
      provider: 'inventory.provider',
      authority: 'host-authority',
      type: 'widgets/v2',
      id: 'note/α',
      scope: [{ dimension: 'site', value: 'one' }],
    },
    incarnation: 'uid-1/rv-7',
  },
};
const answer: Value = { kind: 'map', value: { replicas: { kind: 'int64', value: '3' } } };

/** What the host's Wails service sends for a refusal: the public problem as the error's JSON. */
const problem = (code: string, detail: string, extra: Record<string, unknown> = {}) =>
  new Error(
    JSON.stringify({
      type: ErrorTypes.RESOURCE_FORBIDDEN,
      title: 'Problem',
      status: 400,
      code,
      detail,
      requestId: 'request-1',
      ...extra,
    }),
  );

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
    expect(transport.call).toHaveBeenCalledExactlyOnceWith(
      run,
      pluginID,
      'run',
      expect.any(String),
    );
    // Exactly what the page asked: nothing the call adds travels in the request, and no member of it says anything was approved.
    expect(JSON.parse(transport.call.mock.calls[0]?.[3] ?? '')).toEqual(request);
  });

  it('answers a run that goes on with the id of its record, and an abort after that stops nothing', async () => {
    transport.call.mockResolvedValueOnce({ value: { kind: 'null' }, activityId: 'activity-1' });
    const stop = new AbortController();

    const outcome = await runAction({ pluginID, request, signal: stop.signal });
    stop.abort();

    expect(outcome).toEqual({ status: 'ok', value: { kind: 'null' }, activityId: 'activity-1' });
    expect(transport.call).toHaveBeenCalledOnce();
  });

  it('tells a run that goes on with its id though the connection changed while it was asked, so that nobody starts it again', async () => {
    const reply = Promise.withResolvers<unknown>();
    const sent = Promise.withResolvers<void>();
    transport.call.mockImplementation(() => {
      sent.resolve();
      return reply.promise;
    });
    const change = () =>
      transport.events.get('connection/status')?.({
        data: { pluginID, connectionID: 'east/β', status: 'DISCONNECTED' },
      });

    const pending = runAction({ pluginID, request });
    await sent.promise;
    change();
    reply.resolve({ value: { kind: 'null' }, activityId: 'activity-1' });
    expect(await pending).toEqual({
      status: 'ok',
      value: { kind: 'null' },
      activityId: 'activity-1',
    });
  });

  describe('denied', () => {
    it.each([
      [
        'the person declined the confirmation',
        problem('DECLINED', 'The request was not approved.', {
          type: ErrorTypes.ACTION_DECLINED,
          status: 499,
        }),
      ],
    ])('when %s', async (_name, error) => {
      expect(await outcomeOf(error)).toEqual({ status: 'denied' });
    });

    it('says when nobody was asked because permission was refused', async () => {
      expect(
        await outcomeOf(
          problem('FORBIDDEN', 'The operation is not permitted.', {
            notDispatched: true,
            status: 403,
          }),
        ),
      ).toEqual({ status: 'denied', code: 'FORBIDDEN' });
    });

    it("says that the login was not accepted, which is no answer of the person's", async () => {
      expect(
        await outcomeOf(
          problem('UNAUTHORIZED', 'The provider requires authentication.', {
            notDispatched: true,
            status: 401,
          }),
        ),
      ).toEqual({ status: 'denied', code: 'UNAUTHORIZED' });
      transport.check.mockResolvedValue({ status: 'UNAUTHORIZED', error: 'private-text' });
      expect(await runAction({ pluginID, request })).toEqual({
        status: 'denied',
        code: 'UNAUTHORIZED',
      });
    });

    it('says for how long the host asks nobody, and takes no other word for it', async () => {
      const declined = (retryAfterSeconds: unknown) =>
        problem('DECLINED', 'The request was not approved.', {
          type: ErrorTypes.ACTION_DECLINED,
          status: 499,
          notDispatched: true,
          retryAfterSeconds,
        });
      expect(await outcomeOf(declined(24))).toEqual({
        status: 'denied',
        code: 'PAUSED',
        retryAfterSeconds: 24,
      });
      for (const wrong of [0, -1, 1.5, '24', null]) {
        expect(await outcomeOf(declined(wrong))).toEqual({ status: 'denied' });
      }
    });

    it('when the target is not a resource, without asking the host', async () => {
      const { reference: _instance, ...common } = request;
      // Untyped plugin code can send what the types do not allow.
      const targetless = common as unknown as ActionRequest;

      expect(await runAction({ pluginID, request: targetless })).toEqual({
        status: 'denied',
        code: 'FORBIDDEN',
      });
      expect(
        await runAction({ pluginID, request: { ...request, route: { connection: '' } } }),
      ).toEqual({ status: 'denied', code: 'FORBIDDEN' });
      expect(transport.call).not.toHaveBeenCalled();
    });

    it("is not a plugin's own refusal after the action was sent: that is an error", async () => {
      expect(
        await outcomeOf(problem('FORBIDDEN', 'The operation is not permitted.', { status: 403 })),
      ).toMatchObject({ status: 'error', code: 'FORBIDDEN' });
    });

    it("is not a deadline of the host's own work, even before dispatch: that is an error", async () => {
      // The host turns an unanswered confirmation into DECLINED itself; a TIMEOUT is the host's slowness, not the person's answer.
      expect(
        await outcomeOf(
          problem('TIMEOUT', 'The operation exceeded its deadline.', {
            notDispatched: true,
            status: 408,
          }),
        ),
      ).toMatchObject({ status: 'error', code: 'TIMEOUT' });
    });

    it("is a refusal of permission that the connection's readiness raised, in the host's fixed words and not the provider's", async () => {
      const PRIVATE = 'provider-private-diagnostic-71c2';
      transport.check.mockResolvedValue({ status: 'FORBIDDEN', error: PRIVATE, details: PRIVATE });

      const outcome = await runAction({ pluginID, request });

      expect(outcome).toEqual({ status: 'denied', code: 'FORBIDDEN' });
      expect(transport.call).not.toHaveBeenCalled();
    });
  });

  describe('error', () => {
    it("holds the host's class and public sentence and nothing else", async () => {
      const outcome = await outcomeOf(
        problem('CONFLICT', 'The operation conflicts with current state.', {
          status: 409,
          type: ErrorTypes.RESOURCE_CONFLICT,
        }),
      );

      expect(outcome).toEqual({
        status: 'error',
        code: 'CONFLICT',
        message: 'The operation conflicts with current state.',
      });
    });

    it('holds the field map of a problem that has one, and nothing of the request', async () => {
      const fields = { '/proof': 'Too short.' };

      const outcome = await outcomeOf(
        problem('INVALID_REQUEST', 'The request is invalid.', { fields }),
      );

      expect(outcome).toEqual({
        status: 'error',
        code: 'INVALID_REQUEST',
        message: 'The request is invalid.',
        fields,
      });
      expect(JSON.stringify(outcome)).not.toContain(SENT);
    });

    it('has no field map on a run that was denied or cancelled', async () => {
      const fields = { '/proof': 'Too short.' };

      expect(
        await outcomeOf(problem('DECLINED', 'The request was not approved.', { fields })),
      ).toEqual({ status: 'denied' });
      expect(
        await outcomeOf(problem('CANCELLED', 'The operation was cancelled.', { fields })),
      ).toEqual({ status: 'cancelled' });
    });

    it.each(['error', 'details'] as const)(
      "says only the fixed sentence of a connection that is not ready, never the provider's %s",
      async (member) => {
        const PRIVATE = 'provider-private-diagnostic-71c2';
        transport.check.mockResolvedValue({ status: 'ERROR', [member]: PRIVATE });

        const outcome = await runAction({ pluginID, request });

        expect(outcome).toEqual({
          status: 'error',
          code: 'UNAVAILABLE',
          message: 'The connection is not ready.',
          unchanged: true,
        });
        expect(JSON.stringify(outcome)).not.toContain(PRIVATE);
        expect(transport.call).not.toHaveBeenCalled();
      },
    );

    it('says the fixed sentence of a connection that is not found or not connected', async () => {
      transport.check.mockResolvedValue({ status: 'NOT_FOUND', error: 'private-text' });
      expect(await runAction({ pluginID, request })).toEqual({
        status: 'error',
        code: 'NOT_FOUND',
        message: 'The connection was not found.',
        unchanged: true,
      });
      transport.check.mockResolvedValue({ status: 'DISCONNECTED', details: 'private-text' });
      expect(await runAction({ pluginID, request })).toEqual({
        status: 'error',
        code: 'CONNECTION_ERROR',
        message: 'The connection is not connected.',
        unchanged: true,
      });
    });

    it('says that nothing was changed only where the host does, whatever the class', async () => {
      const sent = problem('CONFLICT', 'It changed.', { status: 409 });
      expect(await outcomeOf(sent)).toEqual({
        status: 'error',
        code: 'CONFLICT',
        message: 'It changed.',
      });
      const settled = problem('CONFLICT', 'It changed.', { status: 409, unchanged: true });
      expect(await outcomeOf(settled)).toMatchObject({ code: 'CONFLICT', unchanged: true });
    });

    it("is the host's class for a run past the limit of a window, and for a full confirmation line", async () => {
      const limit = problem('RESOURCE_LIMIT', 'The operation exceeds a host resource limit.', {
        type: ErrorTypes.RESOURCE_LIMIT,
        status: 429,
        notDispatched: true,
      });

      expect(await outcomeOf(limit)).toEqual({
        status: 'error',
        code: 'RESOURCE_LIMIT',
        message: 'The operation exceeds a host resource limit.',
        unchanged: true,
      });
    });

    it.each([
      [
        'a transport error that echoes the request',
        () =>
          Object.assign(new Error(`could not write ${SENT}: ${TRANSPORT_TEXT}`), {
            cause: { echoed: request.input },
            details: SENT,
          }),
      ],
      [
        'a transport error that carries the answer',
        () => Object.assign(new Error(`late reply ${ANSWERED}`), { reply: answer }),
      ],
      ['a plain string', () => `failed on ${SENT}`],
    ])('says nothing of %s but that the operation could not be completed', async (_name, make) => {
      const outcome = await outcomeOf(make());

      expect(outcome).toMatchObject({
        status: 'error',
        message: 'The operation could not be completed.',
      });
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

      expect(await runAction({ pluginID, request, signal: stop.signal })).toEqual({
        status: 'cancelled',
      });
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
      expect(
        await outcomeOf(
          problem('CANCELLED', 'The operation was cancelled.', {
            status: 499,
            type: ErrorTypes.CANCELLED,
          }),
        ),
      ).toEqual({ status: 'cancelled' });
    });
  });

  it('is exported by the curated entry and never rejects for a failure of the call', async () => {
    expect(entry.runAction).toBe(runAction);
    transport.call.mockRejectedValueOnce(new Error('boom'));

    await expect(entry.runAction({ pluginID, request })).resolves.toMatchObject({
      status: 'error',
    });
  });
});

describe('runFrontAction: the run of the page in front', () => {
  const question = { id: 'q-1', title: 'Upgrade web?', label: 'Upgrade' };
  // A streaming change is answered when its plugin accepted it: no value, and the record that says how it ends.
  const accepted = { value: { kind: 'null' } as const, activityId: 'activity-7' };
  const sent = () =>
    transport.call.mock.calls.map(([method, , lane, , id]) => [
      method.slice(method.lastIndexOf('.') + 1),
      lane,
      id,
    ]);

  it("takes the press of a review sheet's own button for the yes, of a streaming run as of any", async () => {
    transport.call.mockReturnValueOnce(
      new CancellablePromise((resolve) => {
        resolve(accepted);
      }),
    );
    const ask = vi.fn(async () => true);
    await expect(runFrontAction({ pluginID, request }, { ask, reviewed: true })).resolves.toEqual({
      status: 'ok',
      ...accepted,
    });
    expect(sent()).toEqual([['RunApproved', 'front', '']]);
    expect(ask).not.toHaveBeenCalled();
  });

  it('asks where the host does, and sends the yes on the same lane', async () => {
    for (const held of [{ question }, accepted]) {
      transport.call.mockReturnValueOnce(
        new CancellablePromise((resolve) => {
          resolve(held);
        }),
      );
    }

    const ask = vi.fn(async () => true);
    await expect(runFrontAction({ pluginID, request }, { ask })).resolves.toEqual({
      status: 'ok',
      ...accepted,
    });
    expect(ask).toHaveBeenCalledExactlyOnceWith(question);
    expect(sent()).toEqual([
      ['RunAsking', 'front', undefined],
      ['RunApproved', 'front', 'q-1'],
    ]);
    expect(transport.call.mock.calls[1]?.[3]).toBe(transport.call.mock.calls[0]?.[3]);
  });

  it('reads a no as the outcome of a declined question', async () => {
    transport.call.mockReturnValueOnce(
      new CancellablePromise((resolve) => {
        resolve({ question });
      }),
    );
    await expect(
      runFrontAction({ pluginID, request }, { ask: async () => false }),
    ).resolves.toEqual({ status: 'denied' });
    expect(transport.call).toHaveBeenCalledOnce();
  });
});
