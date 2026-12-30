import { act, cleanup, renderHook } from '@testing-library/react';
import {
  QueryClient,
  QueryClientProvider,
  useMutation,
  useQueryClient,
} from '@tanstack/react-query';
import { CancellablePromise } from '@wailsio/runtime/cancellable';
import { createElement, type ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ActivityActionsContext, useNotifications } from '../activity/context';
import {
  READINESS_FRESH_MS,
  READINESS_LINGER_MS,
  connectionReadinessStore,
  resetConnectionReadinessForTests,
} from '../connection/connectionReadiness';
import { parseAppError } from '../errors/parseAppError';
import { ErrorTypes } from '../errors/types';
import type { EventsLink } from '../eventsReconnect';
import type { HostActionRequest } from '../action/hostTypes';
import type { ActionRequest, Value } from '../resource/v2/domain';
import { setFrontendSpanRecorder } from '../telemetry/frontendSpans';
import {
  callAction,
  callHostAction,
  callPageApply,
  watchHostActionReadiness,
  withdrawPageApply,
} from './callAction';

const transport = vi.hoisted(() => ({
  call: vi.fn<
    (method: string, plugin: string, lane: 'unary' | 'read' | 'run', payload: string) => unknown
  >(),
  check: vi.fn(),
  start: vi.fn(),
  stop: vi.fn(),
  emit: vi.fn(),
  listeners: new Map<string, (event: { data: unknown; sender?: string }) => void>(),
  desktop: true,
  link: 'unknown' as EventsLink,
  linkListeners: new Set<(link: EventsLink) => void>(),
  reconnectListeners: new Set<() => void>(),
}));
vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: transport.call },
  System: { IsDesktop: () => transport.desktop },
  Create: {
    Any: (value: unknown) => value,
    Array: (fn: unknown) => fn,
    Nullable: (fn: unknown) => fn,
    Map: (_key: unknown, fn: unknown) => fn,
  },
  Events: {
    Emit: transport.emit,
    On: (name: string, listener: (event: { data: unknown; sender?: string }) => void) => {
      transport.listeners.set(name, listener);
      return () => transport.listeners.delete(name);
    },
  },
}));
vi.mock(
  '../bindings/github.com/omniviewdev/omniview/backend/pkg/plugin/resource/servicewrapper',
  () => ({
    CheckConnection: transport.check,
    StartConnection: transport.start,
    StopConnection: transport.stop,
  }),
);
vi.mock('../eventsReconnect', () => ({
  observeEventsLink: (listener: (link: EventsLink) => void) => {
    transport.linkListeners.add(listener);
    listener(transport.link);
    return () => transport.linkListeners.delete(listener);
  },
  onEventsReconnect: (listener: () => void) => {
    transport.reconnectListeners.add(listener);
    return () => transport.reconnectListeners.delete(listener);
  },
}));

// A call that runs one action of a plugin and hands its value to the page that asked, and to nothing else. The value is what a page reveals or what it submitted: the two sentinels
// stand for a stored secret that the plugin answers and for a credential that the page sends, and neither may be found anywhere but where its owner put it.
const pluginID = 'inventory/plugin';
const run = 'github.com/omniviewdev/omniview/backend/pkg/actions.Service.Run';
const SENT = 'sent-credential-4c1f7a9e';
const ANSWERED = 'answered-secret-b2d8e350';

const text = (value: string): Value => ({ kind: 'string', value });
const request: ActionRequest = {
  route: { connection: 'east/β' },
  action: 'widgets.secret-value.v1',
  input: { kind: 'map', value: { key: text('password'), proof: text(SENT) } },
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
const answer: Value = {
  kind: 'map',
  value: {
    key: text('password'),
    size: { kind: 'int64', value: '12' },
    encoding: text('base64'),
    value: text(ANSWERED),
  },
};
const answerReply = { value: answer };

const denied = {
  type: ErrorTypes.RESOURCE_FORBIDDEN,
  title: 'Access denied',
  status: 403,
  code: 'FORBIDDEN',
  detail: 'The operation is not permitted.',
  recovery: 'none',
  requestId: 'action-403',
};
const refused = (detail: string) =>
  new Error(JSON.stringify({ ...denied, code: 'INVALID_REQUEST', detail }));

function inFlight() {
  const reply = CancellablePromise.withResolvers<{ value: Value }>();
  const cancel = vi.fn();
  reply.oncancelled = cancel;
  return { call: reply.promise, resolve: (value: Value) => reply.resolve({ value }), cancel };
}
function emitConnectionStatus(status: string, sender?: string) {
  transport.listeners.get('connection/status')?.({
    data: { pluginID, connectionID: request.route.connection, status },
    ...(sender === undefined ? {} : { sender }),
  });
}
function emitEventsLink(link: EventsLink) {
  transport.link = link;
  if (link === 'up') {
    for (const listener of transport.reconnectListeners) listener();
  }
  for (const listener of transport.linkListeners) listener(link);
}
const settle = async () => {
  for (let turn = 0; turn < 8; turn++) await Promise.resolve();
};

/** Leave a current connection snapshot behind, still tracked through lifecycle events during the linger. */
async function warmConnection() {
  transport.call.mockResolvedValueOnce(answerReply);
  await callAction({ pluginID, request });
  transport.call.mockClear();
  transport.check.mockClear();
}
/** The request as the host received it: the encoded text of the nth call. */
function sentAt(index = 0): unknown {
  const call = transport.call.mock.calls[index];
  if (call === undefined)
    throw new Error(
      `The host was asked ${String(transport.call.mock.calls.length)} times, not ${String(index + 1)}.`,
    );
  return JSON.parse(call[3]);
}
/** Everything an error shows to a reader or to a log: its name, words and stack, every member it has, and what its cause chain holds. */
function everythingOf(error: unknown, seen = new Set<unknown>()): string {
  if (typeof error !== 'object' || error === null) return String(error);
  if (seen.has(error)) return '';
  seen.add(error);
  const parts = error instanceof Error ? [error.name, error.message, error.stack ?? ''] : [];
  for (const key of Reflect.ownKeys(error))
    parts.push(String(key), everythingOf(Reflect.get(error, key), seen));
  return parts.join('\n');
}
async function failureOf(work: Promise<unknown>): Promise<Error> {
  try {
    await work;
  } catch (error) {
    if (error instanceof Error) return error;
    throw new Error('The call rejected with something that is not an Error.');
  }
  throw new Error('The call was expected to reject.');
}

/** A window as a page sees it: a query client, the notification centre and the spans the runtime records, and what each of them was asked to hold. */
function surface() {
  const queryClient = new QueryClient();
  const invalidate = vi.spyOn(queryClient, 'invalidateQueries');
  const notify = vi.fn(async () => Promise.resolve(undefined));
  const spans: Array<{ name: string; attrs: unknown }> = [];
  setFrontendSpanRecorder((name, attrs) => spans.push({ name, attrs }));
  const wrapper = ({ children }: { children: ReactNode }) =>
    createElement(
      QueryClientProvider,
      { client: queryClient },
      createElement(ActivityActionsContext.Provider, { value: { notify } }, children),
    );
  return {
    wrapper,
    spans,
    notify,
    traces: () => ({
      queries: queryClient.getQueryCache().getAll().length,
      mutations: queryClient.getMutationCache().getAll().length,
      invalidations: invalidate.mock.calls.length,
      notifications: notify.mock.calls.length,
    }),
    held: () =>
      JSON.stringify([
        ...queryClient
          .getQueryCache()
          .getAll()
          .map((query) => query.state.data),
        ...queryClient
          .getMutationCache()
          .getAll()
          .map((mutation) => mutation.state),
      ]),
  };
}

const consoles = ['log', 'info', 'warn', 'error', 'debug', 'trace'] as const;

beforeEach(() => {
  transport.call.mockReset();
  transport.check.mockReset().mockResolvedValue({ status: 'CONNECTED' });
  transport.start.mockReset();
  transport.stop.mockReset();
  transport.emit.mockReset();
  transport.desktop = true;
  transport.link = 'unknown';
  localStorage.clear();
  sessionStorage.clear();
});
afterEach(() => {
  cleanup();
  resetConnectionReadinessForTests();
  setFrontendSpanRecorder(null);
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('callAction', () => {
  it("rejects with the host's sentence, which says where a write goes, when the host refuses an action that is not a read", async () => {
    const sentence =
      'This call runs only actions that read. Use runAction to run an action that changes something.';
    transport.call.mockRejectedValueOnce(
      new Error(JSON.stringify({ ...denied, detail: sentence, notDispatched: true })),
    );

    const error = await failureOf(callAction({ pluginID, request }));

    expect(error).toMatchObject({ code: 'FORBIDDEN', detail: sentence, notDispatched: true });
    expect(error.message).toBe(sentence);
    expect(everythingOf(error)).not.toContain(SENT);
  });

  it('asks the host once in the read lane and answers the value as it came', async () => {
    transport.call.mockResolvedValueOnce(answerReply);

    const value = await callAction({ pluginID, request });

    expect(value).toBe(answer);
    // The read lane: the host runs an action that reads there and refuses any other before it asks anyone.
    expect(transport.call).toHaveBeenCalledExactlyOnceWith(
      run,
      pluginID,
      'read',
      expect.any(String),
    );
    // Exactly what the page asked: the options that are the call's own never travel in the request.
    expect(sentAt()).toEqual(request);
    expect(transport.check).toHaveBeenCalledExactlyOnceWith(pluginID, 'east/β');
    expect(transport.start).not.toHaveBeenCalled();
  });

  it('runs a type-scoped action as well as an instance-scoped one', async () => {
    transport.call.mockResolvedValueOnce(answerReply);
    const { reference: _instance, ...common } = request;
    const typeScoped: ActionRequest = {
      ...common,
      typeTarget: {
        provider: 'inventory.provider',
        authority: 'host-authority',
        type: 'widgets/v2',
        scope: [],
      },
    };

    await callAction({ pluginID, request: typeScoped });

    expect(sentAt()).toEqual(typeScoped);
  });

  it.each([
    ['plugin', ''],
    ['connection', 'east/β'],
  ] as const)(
    'runs a %s action without inventing a resource target',
    async (_scope, connection) => {
      transport.call.mockResolvedValueOnce(answerReply);
      const targetless: HostActionRequest = {
        route: { connection },
        action: request.action,
        input: request.input,
      };

      expect(await callHostAction({ pluginID, request: targetless })).toBe(answer);

      expect(transport.call).toHaveBeenCalledExactlyOnceWith(
        run,
        pluginID,
        'unary',
        expect.any(String),
      );
      expect(sentAt()).toEqual(
        connection ? targetless : { action: targetless.action, input: targetless.input },
      );
      expect(transport.check.mock.calls).toEqual(connection ? [[pluginID, connection]] : []);
      expect(transport.start).not.toHaveBeenCalled();
    },
  );

  it('waits for the connection of the plugin that lends it, for an action that borrows one', async () => {
    transport.call.mockResolvedValueOnce(answerReply);
    const borrowed: HostActionRequest = {
      route: request.route,
      action: request.action,
      input: request.input,
      expectedDescriptor: {
        id: request.action,
        label: 'Mark',
        description: '',
        icon: '',
        scope: 'connection',
        effect: 'write',
        streaming: false,
        connectionOwner: 'widgets/plugin',
      },
    };

    await callHostAction({ pluginID, request: borrowed });

    expect(transport.check.mock.calls).toEqual([['widgets/plugin', 'east/β']]);
    expect(transport.call).toHaveBeenCalledExactlyOnceWith(
      run,
      pluginID,
      'unary',
      expect.any(String),
    );
  });

  it('rechecks a host action selection after readiness and refuses stale dispatch', async () => {
    const checking = Promise.withResolvers<void>();
    transport.check.mockImplementationOnce(async () =>
      checking.promise.then(() => ({ status: 'CONNECTED' })),
    );
    let current = true;
    const pending = callHostAction({ pluginID, request, current: () => current });

    current = false;
    checking.resolve();

    expect(await failureOf(pending)).toMatchObject({
      code: 'RESET_REQUIRED',
      title: 'Action target changed',
    });
    expect(transport.call).not.toHaveBeenCalled();
  });

  it.each(['connection generation', 'event link', 'selected target'])(
    'refuses a dispatch when %s changes during authorization',
    async (change) => {
      const awaiting = Promise.withResolvers<void>();
      const authorization = Promise.withResolvers<boolean>();
      let current = true;
      const pending = callHostAction({
        pluginID,
        request,
        current: () => current,
        authorize: () => {
          awaiting.resolve();
          return authorization.promise;
        },
      });
      await awaiting.promise;
      expect(transport.check).toHaveBeenCalledExactlyOnceWith(pluginID, request.route.connection);

      if (change === 'selected target') {
        current = false;
      } else if (change === 'event link') {
        emitEventsLink('down');
      } else {
        emitConnectionStatus('DISCONNECTED');
        emitConnectionStatus('CONNECTED');
      }
      authorization.resolve(true);

      expect(await failureOf(pending)).toMatchObject({ code: 'RESET_REQUIRED' });
      expect(transport.call).not.toHaveBeenCalled();
    },
  );

  it('checks current once at send, after authorization and exact encoding', async () => {
    const steps: string[] = [];
    transport.call.mockImplementationOnce(async () => {
      steps.push('send');
      return answerReply;
    });
    const input: Value = {
      kind: 'string',
      get value() {
        steps.push('encode');
        return SENT;
      },
    };

    await expect(
      callHostAction({
        pluginID,
        request: { ...request, input },
        authorize: async () => {
          steps.push('authorize');
          return true;
        },
        current: () => {
          steps.push('current');
          return true;
        },
      }),
    ).resolves.toBe(answer);

    expect(steps).toEqual(['authorize', 'encode', 'current', 'send']);
  });

  it("checks a page's apply at send and says when it is sent, after encoding; a stale page sends nothing and is told nothing was sent", async () => {
    const steps: string[] = [];
    transport.call.mockImplementationOnce(async () => {
      steps.push('send');
      return answerReply;
    });
    let onScreen = true;
    const hooks = {
      current: () => {
        steps.push('current');
        return onScreen;
      },
      sent: () => {
        steps.push('sent');
      },
    };
    await expect(callPageApply({ pluginID, request }, hooks)).resolves.toBe(answer);
    expect(steps).toEqual(['current', 'sent', 'send']);
    expect(transport.call.mock.calls[0]?.slice(0, 3)).toEqual([run, pluginID, 'run']);

    steps.length = 0;
    onScreen = false;
    await expect(callPageApply({ pluginID, request }, hooks)).rejects.toMatchObject({
      code: 'RESET_REQUIRED',
      notDispatched: true,
    });
    expect(steps).toEqual(['current']);
    expect(transport.call).toHaveBeenCalledOnce();
  });

  it("withdraws a page's apply on the withdrawal lane, with no document, and answers what the host says", async () => {
    transport.call.mockResolvedValueOnce({ value: { kind: 'bool', value: true } });
    await expect(
      withdrawPageApply(pluginID, { ...request, input: { kind: 'null' } }),
    ).resolves.toBe(true);
    const [method, plugin, lane] = transport.call.mock.calls[0] ?? [];
    expect([method, plugin, lane]).toEqual([run, pluginID, 'run-withdraw']);
    expect(sentAt()).toMatchObject({
      action: request.action,
      reference: request.reference,
      input: { kind: 'null' },
    });
    transport.call.mockResolvedValueOnce({ value: { kind: 'bool', value: false } });
    await expect(
      withdrawPageApply(pluginID, { ...request, input: { kind: 'null' } }),
    ).resolves.toBe(false);
  });

  it('does not dispatch after authorization refuses the action', async () => {
    const pending = callHostAction({ pluginID, request, authorize: async () => false });

    expect(await failureOf(pending)).toMatchObject({ code: 'FORBIDDEN' });
    expect(transport.call).not.toHaveBeenCalled();
  });

  it.each(['connection generation', 'event link'])(
    'invalidates a retained action result once when the %s changes',
    async (change) => {
      await warmConnection();
      const invalidated = vi.fn();
      const disposed = vi.fn();
      watchHostActionReadiness(pluginID, request.route, disposed)();
      const stop = watchHostActionReadiness(pluginID, request.route, invalidated);
      try {
        if (change === 'connection generation') {
          emitConnectionStatus('DISCONNECTED');
          emitConnectionStatus('CONNECTED');
        } else {
          emitEventsLink('down');
          emitEventsLink('up');
        }
        expect(invalidated).toHaveBeenCalledOnce();
        expect(disposed).not.toHaveBeenCalled();
      } finally {
        stop();
      }
    },
  );

  it('still drops a connection action answer when the connection changes', async () => {
    const running = inFlight();
    const sent = Promise.withResolvers<void>();
    transport.call.mockImplementationOnce(() => {
      sent.resolve();
      return running.call;
    });

    const pending = callHostAction({
      pluginID,
      request: { route: request.route, action: request.action, input: request.input },
    });
    await sent.promise;
    emitConnectionStatus('DISCONNECTED');
    running.resolve(answer);

    const error = await failureOf(pending);
    expect(error).toMatchObject({ code: 'RESET_REQUIRED' });
    expect(everythingOf(error)).not.toContain(ANSWERED);
  });

  it('reads an action of the plugin itself with no connection: none is checked, and the request that is sent names no route', async () => {
    transport.call.mockResolvedValueOnce(answerReply);

    expect(
      await callAction({
        pluginID,
        request: { route: { connection: '' }, action: request.action, input: request.input },
      }),
    ).toEqual(answer);
    expect(transport.check).not.toHaveBeenCalled();
    const [, , lane, encoded] = transport.call.mock.calls[0]!;
    expect(lane).toBe('read');
    expect(JSON.parse(encoded)).toEqual({ action: request.action, input: request.input });
  });

  it.each([
    [
      'a type',
      { typeTarget: { provider: 'acme', authority: 'acme', type: 'widgets/v2', scope: [] } },
    ],
    ['an object', { reference: request.reference }],
    ['a target that is no target', { reference: null }],
  ])(
    'refuses %s without a connection: a page that lost its connection asks nothing of the plugin',
    async (_name, target) => {
      const lost = {
        route: { connection: '' },
        action: request.action,
        input: request.input,
        ...target,
      } as ActionRequest;

      expect(await failureOf(callAction({ pluginID, request: lost }))).toMatchObject({
        code: 'FORBIDDEN',
      });
      expect(transport.call).not.toHaveBeenCalled();
    },
  );

  it.each([
    ['a route that says nothing', {}],
    ['a connection and no target', { connection: 'north' }],
  ])('refuses %s', async (_name, route) => {
    const untyped = {
      route,
      action: request.action,
      input: request.input,
    } as unknown as ActionRequest;
    transport.check.mockResolvedValue({ status: 'CONNECTED', error: '', details: '' });

    expect(await failureOf(callAction({ pluginID, request: untyped }))).toMatchObject({
      code: 'FORBIDDEN',
    });
    expect(transport.call).not.toHaveBeenCalled();
  });

  it.each([
    ['inherits its address', () => Object.create({ address: request.reference!.address })],
    [
      'drops its address during serialization',
      () => {
        const reference = {
          get incarnation() {
            Reflect.deleteProperty(reference, 'address');
            return undefined;
          },
          address: request.reference!.address,
        };
        return reference;
      },
    ],
    ['includes a noncanonical type alias', () => ({ address: { type: 'widgets/v2', Type: '' } })],
  ] as const)(
    'does not send a plugin resource action whose target %s',
    async (_description, reference) => {
      const untyped = { ...request, reference: reference() } as ActionRequest;

      expect(await failureOf(callAction({ pluginID, request: untyped }))).toMatchObject({
        code: 'FORBIDDEN',
      });
      expect(transport.call).not.toHaveBeenCalled();
    },
  );

  it('stops a plugin action before dispatch without waiting for a connection', async () => {
    const stop = new AbortController();
    const reason = new DOMException('The window moved on', 'AbortError');
    const pending = callHostAction({
      pluginID,
      request: { route: { connection: '' }, action: request.action, input: request.input },
      signal: stop.signal,
    });
    stop.abort(reason);

    expect(await pending.catch((error) => error)).toBe(reason);
    expect(transport.call).not.toHaveBeenCalled();
    expect(transport.check).not.toHaveBeenCalled();
  });

  it('keeps no copy: each call asks the host again and answers its own value', async () => {
    const newer: Value = { kind: 'map', value: { value: text('a-newer-value') } };
    transport.call.mockResolvedValueOnce(answerReply).mockResolvedValueOnce({ value: newer });

    const first = await callAction({ pluginID, request });
    const next = await callAction({ pluginID, request });

    expect([first, next]).toEqual([answer, newer]);
    expect(transport.call).toHaveBeenCalledTimes(2);

    // Two presses at once are two calls: a value is never handed from one caller's call to another's.
    transport.call
      .mockReset()
      .mockResolvedValueOnce(answerReply)
      .mockResolvedValueOnce({ value: newer });
    expect(
      await Promise.all([callAction({ pluginID, request }), callAction({ pluginID, request })]),
    ).toEqual([answer, newer]);
    expect(transport.call).toHaveBeenCalledTimes(2);
  });

  it('does not check a fresh connected snapshot while its lifecycle events are still observed', async () => {
    await warmConnection();
    transport.call.mockResolvedValueOnce(answerReply);

    expect(await callAction({ pluginID, request })).toBe(answer);
    expect(transport.call).toHaveBeenCalledOnce();
    expect(transport.check).not.toHaveBeenCalled();
    expect(transport.start).not.toHaveBeenCalled();
  });

  it('requires an observed open socket to reuse readiness in a browser', async () => {
    transport.desktop = false;
    await warmConnection();
    transport.call.mockResolvedValue(answerReply);

    expect(await callAction({ pluginID, request })).toBe(answer);
    expect(transport.check).toHaveBeenCalledTimes(1);

    emitEventsLink('up');
    expect(await callAction({ pluginID, request })).toBe(answer);
    expect(transport.check).toHaveBeenCalledTimes(2);
    expect(await callAction({ pluginID, request })).toBe(answer);
    expect(transport.check).toHaveBeenCalledTimes(2);
  });

  it('does not reuse readiness during an events outage or carry it across reconnect', async () => {
    transport.desktop = false;
    emitEventsLink('up');
    await warmConnection();
    transport.call.mockResolvedValue(answerReply);

    emitEventsLink('down');
    expect(await callAction({ pluginID, request })).toBe(answer);
    expect(await callAction({ pluginID, request })).toBe(answer);
    expect(transport.check).toHaveBeenCalledTimes(2);

    emitEventsLink('up');
    expect(await callAction({ pluginID, request })).toBe(answer);
    expect(await callAction({ pluginID, request })).toBe(answer);
    expect(transport.check).toHaveBeenCalledTimes(3);
    expect(transport.start).not.toHaveBeenCalled();
  });

  it.each([
    ['stale', READINESS_FRESH_MS],
    ['expired', READINESS_LINGER_MS],
  ])(
    'checks a %s snapshot once, and refuses if that check reports disconnect',
    async (_state, age) => {
      vi.useFakeTimers();
      await warmConnection();
      vi.advanceTimersByTime(age);
      transport.check.mockResolvedValueOnce({ status: 'DISCONNECTED' });

      expect(await failureOf(callAction({ pluginID, request }))).toMatchObject({
        code: 'CONNECTION_ERROR',
      });
      expect(transport.check).toHaveBeenCalledExactlyOnceWith(pluginID, request.route.connection);
      expect(transport.call).not.toHaveBeenCalled();
      expect(transport.start).not.toHaveBeenCalled();
    },
  );

  it('waits for a pending check even when an event already reported the connection ready', async () => {
    const checking = Promise.withResolvers<void>();
    const checked = Promise.withResolvers<{ status: string }>();
    transport.check.mockImplementationOnce(() => {
      checking.resolve();
      return checked.promise;
    });
    transport.call.mockResolvedValueOnce(answerReply);
    const unsubscribe = connectionReadinessStore(pluginID, request.route.connection).subscribe(
      () => {},
    );
    try {
      await checking.promise;
      emitConnectionStatus('CONNECTED');

      const pending = callAction({ pluginID, request });
      await settle();
      expect(transport.call).not.toHaveBeenCalled();

      checked.resolve({ status: 'CONNECTED' });
      expect(await pending).toBe(answer);
      expect(transport.check).toHaveBeenCalledExactlyOnceWith(pluginID, request.route.connection);
    } finally {
      unsubscribe();
    }
  });

  it('refuses warm readiness when the plugin becomes unavailable', async () => {
    await warmConnection();
    transport.listeners.get('plugin/crash')?.({ data: { pluginID, error: 'Plugin stopped.' } });

    expect(await failureOf(callAction({ pluginID, request }))).toMatchObject({
      code: 'UNAVAILABLE',
    });
    expect(transport.check).not.toHaveBeenCalled();
    expect(transport.call).not.toHaveBeenCalled();
    expect(transport.start).not.toHaveBeenCalled();
  });

  it('sends the request to the connection it checked, whatever the caller does to its object while it waits', async () => {
    const checking = Promise.withResolvers<void>();
    transport.check.mockImplementationOnce(async () =>
      checking.promise.then(() => ({ status: 'CONNECTED' })),
    );
    transport.call.mockResolvedValueOnce(answerReply);
    const mine = structuredClone(request);

    const pending = callAction({ pluginID, request: mine });
    mine.route.connection = 'west';
    checking.resolve();
    await pending;

    expect(transport.check).toHaveBeenCalledExactlyOnceWith(pluginID, 'east/β');
    expect(sentAt()).toMatchObject({ route: { connection: 'east/β' } });
  });

  it('does not let a window-sent connected event replace host readiness', async () => {
    await warmConnection();
    emitConnectionStatus('DISCONNECTED');
    emitConnectionStatus('CONNECTED', 'other-window');
    transport.check.mockResolvedValueOnce({ status: 'DISCONNECTED' });

    expect(await failureOf(callAction({ pluginID, request }))).toMatchObject({
      code: 'CONNECTION_ERROR',
    });
    expect(transport.check).toHaveBeenCalledExactlyOnceWith(pluginID, request.route.connection);
    expect(transport.call).not.toHaveBeenCalled();
    expect(transport.start).not.toHaveBeenCalled();
  });

  it.each(['plugin/recovered', 'plugin/state_change'])(
    'does not let a window-sent %s event clear a host outage',
    async (name) => {
      await warmConnection();
      transport.listeners.get('plugin/crash')?.({ data: { pluginID, error: 'Plugin stopped.' } });
      transport.listeners.get(name)?.({
        data: { pluginID, to: 'Running' },
        sender: 'other-window',
      });

      expect(await failureOf(callAction({ pluginID, request }))).toMatchObject({
        code: 'UNAVAILABLE',
      });
      expect(transport.check).not.toHaveBeenCalled();
      expect(transport.call).not.toHaveBeenCalled();
    },
  );

  it("never connects: a connection that is not ready is refused in the host's words and nothing is sent", async () => {
    transport.check.mockResolvedValue({ status: 'DISCONNECTED' });

    const error = await failureOf(callAction({ pluginID, request }));

    expect(error).toMatchObject({
      code: 'CONNECTION_ERROR',
      detail: 'Connection east/β is disconnected. Connect before continuing.',
    });
    expect(transport.start).not.toHaveBeenCalled();
    expect(transport.call).not.toHaveBeenCalled();
  });

  it('does not send when the connection changed while it was being checked', async () => {
    const checking = Promise.withResolvers<void>();
    const checked = Promise.withResolvers<void>();
    transport.check.mockImplementationOnce(async () => {
      checking.resolve();
      return checked.promise.then(() => ({ status: 'CONNECTED' }));
    });

    const pending = callAction({ pluginID, request });
    await checking.promise;
    emitConnectionStatus('DISCONNECTED');
    emitConnectionStatus('CONNECTED');
    checked.resolve();

    expect(await failureOf(pending)).toMatchObject({ code: 'RESET_REQUIRED' });
    expect(transport.call).not.toHaveBeenCalled();
  });

  it('does not dispatch on a new generation after reusing warm readiness', async () => {
    await warmConnection();

    const pending = callAction({ pluginID, request });
    emitConnectionStatus('DISCONNECTED');
    emitConnectionStatus('CONNECTED');

    expect(await failureOf(pending)).toMatchObject({ code: 'RESET_REQUIRED' });
    expect(transport.check).not.toHaveBeenCalled();
    expect(transport.call).not.toHaveBeenCalled();
  });

  it.each(['connection change', 'event gap'])(
    'drops a value that arrives after a %s',
    async (change) => {
      await warmConnection();
      const sent = Promise.withResolvers<void>();
      const reply = Promise.withResolvers<{ value: Value }>();
      transport.call.mockImplementationOnce(() => {
        sent.resolve();
        return reply.promise;
      });

      const pending = callAction({ pluginID, request });
      await sent.promise;
      if (change === 'event gap') {
        emitEventsLink('down');
      } else {
        emitConnectionStatus('DISCONNECTED');
        emitConnectionStatus('CONNECTED');
      }
      reply.resolve(answerReply);
      const error = await failureOf(pending);
      expect(error).toMatchObject({ code: 'RESET_REQUIRED', title: 'Connection changed' });
      expect(everythingOf(error)).not.toContain(ANSWERED);
      expect(transport.check).not.toHaveBeenCalled();
      expect(transport.call).toHaveBeenCalledOnce();
    },
  );

  describe('when it fails', () => {
    it("rejects with the host's public problem and with nothing else: no request, no cause, no value", async () => {
      transport.call.mockRejectedValueOnce(new Error(JSON.stringify(denied)));

      const error = await failureOf(callAction({ pluginID, request }));

      expect({ ...error }).toEqual(denied);
      expect(error.message).toBe(denied.detail);
      expect(Reflect.has(error, 'cause')).toBe(false);
      expect(parseAppError(error)).toEqual(denied);
      expect(everythingOf(error)).not.toContain(SENT);
    });

    it.each([
      [
        'a transport error that echoes the request',
        () =>
          Object.assign(new Error(`could not write ${SENT}`), {
            cause: { echoed: request.input },
            details: SENT,
          }),
      ],
      [
        'a transport error that carries the answer',
        () => Object.assign(new Error(`late reply ${ANSWERED}`), { reply: answer }),
      ],
      ['a plain string', () => `failed on ${SENT}`],
      [
        "a structured error whose cause is not the host's",
        () => ({ message: JSON.stringify({ code: 'ODD', note: SENT }), cause: SENT }),
      ],
    ])('says nothing of %s but that the operation failed', async (_name, make) => {
      transport.call.mockRejectedValueOnce(make());

      const error = await failureOf(callAction({ pluginID, request }));

      expect(error).toMatchObject({
        type: ErrorTypes.INTERNAL,
        detail: 'The operation could not be completed.',
      });
      expect(everythingOf(error)).not.toContain(SENT);
      expect(everythingOf(error)).not.toContain(ANSWERED);
      expect(Reflect.has(error, 'cause')).toBe(false);
    });

    it('says nothing of a request the wire cannot carry, and sends none', async () => {
      const unwritable: ActionRequest = {
        ...request,
        input: { kind: 'map', value: { proof: text(`${SENT}\ud800`) } },
      };

      const error = await failureOf(callAction({ pluginID, request: unwritable }));

      expect(error).toMatchObject({
        type: ErrorTypes.INTERNAL,
        detail: 'The operation could not be completed.',
      });
      expect(everythingOf(error)).not.toContain(SENT);
      expect(transport.call).not.toHaveBeenCalled();
    });

    it('names a plugin to ask, and asks none otherwise', async () => {
      await expect(callAction({ pluginID: '', request })).rejects.toThrow(/needs the plugin/);
      expect(transport.check).not.toHaveBeenCalled();
      expect(transport.call).not.toHaveBeenCalled();
    });
  });

  describe('when the caller stops waiting', () => {
    const reason = new DOMException('The page moved on', 'AbortError');

    it('rejects with the reason of an aborted signal at once and starts nothing', async () => {
      const stop = new AbortController();
      stop.abort(reason);

      await expect(callAction({ pluginID, request, signal: stop.signal })).rejects.toBe(reason);

      expect(transport.check).not.toHaveBeenCalled();
      expect(transport.call).not.toHaveBeenCalled();
    });

    it('stops waiting for the connection and never sends the request afterwards', async () => {
      const checking = Promise.withResolvers<void>();
      transport.check.mockImplementationOnce(async () =>
        checking.promise.then(() => ({ status: 'CONNECTED' })),
      );
      const stop = new AbortController();

      const pending = callAction({ pluginID, request, signal: stop.signal });
      stop.abort(reason);
      await expect(pending).rejects.toBe(reason);
      checking.resolve();
      await settle();

      expect(transport.call).not.toHaveBeenCalled();
    });

    it('can cancel before dispatch even when warm readiness skips the check', async () => {
      await warmConnection();
      const stop = new AbortController();

      const pending = callAction({ pluginID, request, signal: stop.signal });
      stop.abort(reason);
      await expect(pending).rejects.toBe(reason);
      await settle();

      expect(transport.check).not.toHaveBeenCalled();
      expect(transport.call).not.toHaveBeenCalled();
    });

    it('cancels the host call in flight, and drops the value that arrives anyway', async () => {
      await warmConnection();
      const running = inFlight();
      const sent = Promise.withResolvers<void>();
      transport.call.mockImplementationOnce(() => {
        sent.resolve();
        return running.call;
      });
      const stop = new AbortController();

      const pending = callAction({ pluginID, request, signal: stop.signal });
      await sent.promise;
      stop.abort(reason);

      await expect(pending).rejects.toBe(reason);
      expect(transport.check).not.toHaveBeenCalled();
      expect(running.cancel).toHaveBeenCalledExactlyOnceWith(reason);
      // The late answer settles nothing: a second settlement or an unhandled rejection would fail this run.
      running.resolve(answer);
      await settle();
    });

    it('leaves a finished call alone: aborting afterwards cancels nothing', async () => {
      const running = inFlight();
      transport.call.mockReturnValueOnce(running.call);
      const stop = new AbortController();

      const pending = callAction({ pluginID, request, signal: stop.signal });
      await vi.waitFor(() => {
        expect(transport.call).toHaveBeenCalledOnce();
      });
      running.resolve(answer);
      expect(await pending).toBe(answer);
      stop.abort(reason);

      expect(running.cancel).not.toHaveBeenCalled();
    });
  });

  describe('what it leaves behind', () => {
    // The control for every assertion below: a mutation of the same surface that keeps, invalidates and notifies must show its traces, or an assertion of none proves nothing.
    it('control: a mutation keeps the result in the query client, invalidates its queries and tells the notification centre what failed', async () => {
      const surfaced = surface();
      const { result, unmount } = renderHook(
        () => {
          const client = useQueryClient();
          const { notify } = useNotifications();
          return useMutation({
            retry: false,
            mutationFn: async () => callAction({ pluginID, request }),
            onSuccess: async () => client.invalidateQueries({ queryKey: [pluginID] }),
            onError: () => {
              void notify({ title: `refused ${ANSWERED}`, severity: 'error' });
            },
          });
        },
        { wrapper: surfaced.wrapper },
      );
      transport.call.mockResolvedValueOnce(answerReply).mockRejectedValueOnce(refused('refused'));

      await act(async () => {
        await result.current.mutateAsync();
      });
      await act(async () => {
        await result.current.mutateAsync().catch(() => undefined);
      });
      unmount();

      expect(surfaced.traces()).toMatchObject({ mutations: 2, invalidations: 1, notifications: 1 });
      expect(surfaced.held()).toContain(ANSWERED);
      expect(JSON.stringify(surfaced.notify.mock.calls)).toContain(ANSWERED);
    });

    it('puts nothing in a query client, invalidates nothing and tells the notification centre nothing, on success or on failure', async () => {
      const surfaced = surface();
      renderHook(() => undefined, { wrapper: surfaced.wrapper });
      transport.call
        .mockResolvedValueOnce(answerReply)
        .mockRejectedValueOnce(refused('The key is not in the record.'));

      expect(await callAction({ pluginID, request })).toBe(answer);
      await failureOf(callAction({ pluginID, request }));

      expect(surfaced.traces()).toEqual({
        queries: 0,
        mutations: 0,
        invalidations: 0,
        notifications: 0,
      });
      expect(surfaced.held()).not.toContain(ANSWERED);
    });

    it('does not start activity, notify, emit events, or connect from the caller', async () => {
      transport.call
        .mockResolvedValueOnce(answerReply)
        .mockRejectedValueOnce(new Error(JSON.stringify(denied)));

      await callAction({ pluginID, request });
      await failureOf(callAction({ pluginID, request }));

      // The host owns activity policy for actions. The runtime makes no separate activity call or event.
      expect(transport.call.mock.calls.map(([method]) => method)).toEqual([run, run]);
      expect(transport.emit).not.toHaveBeenCalled();
      expect(transport.start).not.toHaveBeenCalled();
    });

    it('records a span of the call with no member of the request or of the answer, and writes no log line and no stored copy', async () => {
      const surfaced = surface();
      const logs = consoles.map((name) =>
        vi.spyOn(console, name).mockImplementation(() => undefined),
      );
      transport.call
        .mockResolvedValueOnce(answerReply)
        .mockRejectedValueOnce(new Error(`write failed near ${SENT}`));

      await callAction({ pluginID, request });
      await failureOf(callAction({ pluginID, request }));
      await settle();

      // The connection's readiness check records its own spans as well: what matters is that each call has its one span, and that no span of any kind holds a member of either side.
      expect(surfaced.spans.filter((span) => span.name === 'frontend.resource.call')).toHaveLength(
        2,
      );
      // An Error serializes to `{}`, so what was logged is read with the same reader as an error that is thrown.
      const everything = [
        JSON.stringify([surfaced.spans, { ...localStorage }, { ...sessionStorage }]),
        everythingOf(logs.map((log) => log.mock.calls)),
      ].join('\n');
      expect(everything).not.toContain(SENT);
      expect(everything).not.toContain(ANSWERED);
      expect(everything).not.toContain('password');
      expect(logs.flatMap((log) => log.mock.calls)).toEqual([]);
      expect(localStorage).toHaveLength(0);
      expect(sessionStorage).toHaveLength(0);
    });
  });
});
