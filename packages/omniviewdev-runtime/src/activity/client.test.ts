import { CancellablePromise } from '@wailsio/runtime/cancellable';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type { HostStartResourceActionRequest } from '../action/hostTypes';
import { startResourceAction } from '../action/tracked';
import type { ActivityClient } from './client';
import type {
  ActivityChange,
  ActivityPresentation,
  ActivityRecord,
  ResourceActionProposal,
  StartResourceActionRequest,
} from './types';

const native = vi.hoisted(() => ({ invoke: vi.fn(), listen: vi.fn() }));
vi.mock('@wailsio/runtime', () => ({
  Call: { ByName: native.invoke },
  Events: { On: native.listen },
}));
const proposal = {
  route: { connection: 'route' },
  reference: { address: { provider: 'p', authority: 'a', type: 'disk', scope: [], id: 'worker-03' } },
  action: 'resize',
  input: { kind: 'uint64', value: '18446744073709551615' },
} satisfies ResourceActionProposal;
const proposalAction = {
  id: 'resize',
  kind: 'resource-action' as const,
  label: 'Review resize',
  intent: { pluginID: 'p', request: proposal },
};
const pinnedRequest = Object.freeze({
  ...proposal,
  expectedDescriptor: {
    id: 'resize', label: 'Resize', scope: 'instance', effect: 'write', streaming: false,
    paramsSchema: { type: 'object', properties: { capacity: { type: 'integer', maximum: Number('18446744073709551615') } } },
  },
  operationId: 'previous-operation',
  expectedRevision: 'previous-revision',
});
const cleanRecord: ActivityRecord = {
  id: 'activity', revision: 1, source: {}, kind: 'task', severity: 'info',
  createdAt: '2026-12-03T00:00:00Z', updatedAt: '2026-12-03T00:00:00Z',
  presentation: { title: 'Capacity', actions: [proposalAction] },
  visibility: { collapsed: false, toastDismissed: false, read: false },
};
const wireRecord: ActivityRecord = {
  ...cleanRecord,
  id: 'wire',
  action: { id: 'resize', label: 'Resize', scope: 'instance', effect: 'write', digest: 'digest' },
  presentation: {
    title: 'Capacity',
    actions: [{ ...proposalAction, intent: { pluginID: 'p', request: pinnedRequest } }],
  },
};

let activityClient: ActivityClient;
beforeEach(async () => {
  vi.resetAllMocks();
  vi.resetModules();
  // Reload the module to model a fresh document and its private producer capability.
  ({ activityClient } = await import('./client'));
});

describe('activity host bridge', () => {
  it('encodes the whole reviewed action request without losing integer or negative-zero intent', async () => {
    const request: StartResourceActionRequest = {
      pluginID: 'opaque-provider',
      request: {
        route: { connection: 'connection' },
        action: 'run',
        typeTarget: { provider: 'opaque-provider', authority: 'connection', type: 'work', scope: [] },
        expectedDescriptor: {
          id: 'run', label: 'Run', description: '', icon: '', scope: 'type', effect: 'write', streaming: false,
          paramsSchema: { type: 'object', properties: { count: { type: 'integer', maximum: '18446744073709551615' } } },
        },
        input: {
          kind: 'map',
          value: {
            count: { kind: 'uint64', value: '18446744073709551615' },
            offset: { kind: 'double', value: -0 },
          },
        },
      },
      presentation: {
        title: 'Work',
        progress: {
          kind: 'units',
          current: '9007199254740993',
          total: '18446744073709551615',
          unit: 'bytes',
        },
      },
    };
    native.invoke.mockResolvedValue({ record: wireRecord });
    const record = await activityClient.startResourceAction(request);
    const [, , , encoded] = native.invoke.mock.calls[0];
    const decoded = JSON.parse(encoded);
    expect(native.invoke).toHaveBeenCalledExactlyOnceWith(
      'github.com/omniviewdev/omniview/backend/pkg/actions.Service.Run',
      request.pluginID, 'tracked', encoded,
    );
    expect(record).toEqual({ ...wireRecord, presentation: cleanRecord.presentation });
    expect(decoded.pluginID).toBe(request.pluginID);
    expect(decoded.request.input.value.count.value).toBe('18446744073709551615');
    expect(Object.is(decoded.request.input.value.offset.value, -0)).toBe(true);
    expect(decoded.presentation.progress.current).toBe('9007199254740993');
    expect(decoded.request.expectedDescriptor.effect).toBe('write');
    expect(encoded).toContain('"maximum":18446744073709551615');
  });

  it.each([
    ['plugin', ''],
    ['connection', 'connection'],
  ] as const)('restricts a tracked %s action to the private host caller', async (scope, connection) => {
    const request: HostStartResourceActionRequest = {
      pluginID: 'opaque-provider',
      request: {
        route: { connection }, action: 'run', input: { kind: 'null' },
        expectedDescriptor: {
          id: 'run', label: 'Run', description: '', icon: '', scope, effect: 'write', streaming: false,
        },
      },
      presentation: { title: 'Work' },
    };
    native.invoke.mockResolvedValueOnce({ record: cleanRecord });

    expect(() => activityClient.startResourceAction(request as StartResourceActionRequest)).toThrow('The action requires a resource target.');
    expect(native.invoke).not.toHaveBeenCalled();

    await expect(startResourceAction(request)).resolves.toEqual(cleanRecord);
    const [, , , encoded] = native.invoke.mock.calls[0];
    expect(native.invoke).toHaveBeenCalledExactlyOnceWith(
      'github.com/omniviewdev/omniview/backend/pkg/actions.Service.Run',
      request.pluginID, 'tracked', encoded,
    );
    const { route, ...targetless } = request.request;
    expect(JSON.parse(encoded)).toEqual({ ...request, request: connection ? { route, ...targetless } : targetless });
  });

  it('cancels the host call while waiting for a tracked run', async () => {
    const reply = CancellablePromise.withResolvers<{ record: ActivityRecord }>();
    const cancelNative = vi.fn();
    reply.oncancelled = cancelNative;
    native.invoke.mockReturnValue(reply.promise);

    const pending = activityClient.startResourceAction({
      pluginID: 'p', request: proposal, presentation: { title: 'Resize' },
    });
    const reason = new DOMException('Review closed', 'AbortError');
    const stopped = expect(pending).rejects.toMatchObject({ name: 'CancelError', cause: reason });
    await pending.cancel(reason);
    await stopped;
    expect(cancelNative).toHaveBeenCalledExactlyOnceWith(reason);
  });

  it('shares an early producer capability with hydration and retains it across observer remounts', async () => {
    let next = 0;
    native.invoke.mockImplementation(async (name) =>
      name.endsWith('.SubscribeWithText')
        ? { id: `session-${++next}`, snapshot: { revision: 0, records: [] } }
        : cleanRecord,
    );
    const publish = activityClient.publishMessage({ presentation: { title: 'Early diagnostic' } });
    const initial = await activityClient.subscribe();
    await publish;
    await activityClient.unsubscribe(initial.id);
    const remounted = await activityClient.subscribe();
    expect(remounted.id).not.toBe(initial.id);
    await activityClient.heartbeat();
    await activityClient.beginTask({ presentation: { title: 'Task' } });
    await activityClient.reportTask({ id: 'task', presentation: { title: 'Progress' } });
    await activityClient.finishTask({ id: 'task', state: 'succeeded' });
    await activityClient.upsertAlert({
      key: 'rule',
      observedAt: '2026-11-03T00:00:00Z',
      presentation: { title: 'Alert' },
    });
    await activityClient.resolveAlert({ key: 'rule', observedAt: '2026-11-03T00:00:01Z' });
    for (const method of [
      'Heartbeat',
      'BeginTask',
      'ReportTask',
      'FinishTask',
      'PublishMessage',
      'UpsertAlert',
      'ResolveAlert',
    ]) {
      const call = native.invoke.mock.calls.find(([name]) => name.endsWith(`.${method}`));
      expect(call?.[1]).toBe(initial.id);
    }
  });

  it('drops an expired producer capability without replaying any mutation', async () => {
    let next = 0;
    native.invoke.mockImplementation(async (name) => {
      if (name.endsWith('.Heartbeat')) throw new Error('Producer lease expired');
      if (name.endsWith('.SubscribeWithText')) return { id: `session-${++next}`, snapshot: { revision: 0, records: [] } };
      return cleanRecord;
    });
    const old = await activityClient.subscribe();
    native.invoke.mockClear();
    await expect(activityClient.heartbeat()).rejects.toThrow('Producer lease expired');
    expect(native.invoke.mock.calls.every(([name]) => name.endsWith('.Heartbeat'))).toBe(true);
    const fresh = await activityClient.subscribe();
    await activityClient.publishMessage({ presentation: { title: 'New explicit notification' } });
    expect(fresh.id).not.toBe(old.id);
    const published = native.invoke.mock.calls.find(([name]) => name.endsWith('.PublishMessage'));
    expect(published?.[1]).toBe(fresh.id);
  });

  it('preserves exact Values embedded in every producer presentation', async () => {
    const presentation: ActivityPresentation = {
      title: 'Precise action',
      actions: [
        {
          id: 'run',
          kind: 'resource-action',
          label: 'Run',
          intent: {
            pluginID: 'p',
            request: {
              route: { connection: 'c' },
              action: 'run',
              typeTarget: { provider: 'p', authority: 'c', type: 'work', scope: [] },
              input: {
                kind: 'map',
                value: {
                  count: { kind: 'uint64', value: '18446744073709551615' },
                  offset: { kind: 'double', value: -0 },
                },
              },
            },
          },
        },
      ],
    };
    native.invoke.mockImplementation(async (name) =>
      name.endsWith('.SubscribeWithText')
        ? { id: 'document', snapshot: { revision: 0, records: [] } }
        : cleanRecord,
    );
    await activityClient.subscribe();
    native.invoke.mockClear();
    await activityClient.beginTask({ presentation });
    await activityClient.reportTask({ id: 'task', presentation });
    await activityClient.finishTask({ id: 'task', state: 'succeeded', presentation });
    await activityClient.publishMessage({ presentation });
    await activityClient.upsertAlert({
      key: 'rule',
      observedAt: '2026-11-03T00:00:00Z',
      presentation,
    });
    expect(native.invoke.mock.calls).toHaveLength(5);
    for (const [, , encoded] of native.invoke.mock.calls) {
      const input = JSON.parse(encoded).presentation.actions[0].intent.request.input.value;
      expect(input.count.value).toBe('18446744073709551615');
      expect(Object.is(input.offset.value, -0)).toBe(true);
    }
  });

  it('projects subscription, attach, and change records without changing shared wire values', async () => {
    const snapshot = { revision: 1, records: [wireRecord, cleanRecord] };
    native.invoke.mockImplementation(async (name) => name.endsWith('.SubscribeWithText')
      ? { id: 'document', snapshot }
      : snapshot);
    const subscribed = await activityClient.subscribe();
    const attached = await activityClient.attach(subscribed.id);
    const current = await activityClient.snapshot();
    const apply = vi.fn<(change: ActivityChange) => void>();
    activityClient.listen(subscribed.id, apply);
    const deliver = native.listen.mock.calls[0][1];
    deliver({ sender: 'plugin-page', data: null });
    expect(apply).not.toHaveBeenCalled();
    deliver({ sender: '', data: snapshot });

    for (const observed of [subscribed.snapshot, attached, current, apply.mock.calls[0][0]]) {
      expect(observed.records?.[0].presentation.actions).toEqual([proposalAction]);
      expect(observed.records?.[0].action).toBe(wireRecord.action);
      expect(observed.records?.[1]).toBe(cleanRecord);
    }
    expect(snapshot.records[0].presentation.actions?.[0]).toMatchObject({
      intent: { request: pinnedRequest },
    });

    const alreadyProjected = { revision: 1, records: [cleanRecord] };
    native.invoke.mockResolvedValue(alreadyProjected);
    expect(await activityClient.snapshot()).toBe(alreadyProjected);
  });

  it('reads the feed without the texts of messages where those are refused', async () => {
    const bare = { revision: 1, records: [cleanRecord] };
    native.invoke.mockImplementation(async (name) => {
      if (name.endsWith('WithText')) throw new Error('Refused');
      return name.endsWith('.Subscribe') ? { id: 'document', snapshot: bare } : bare;
    });
    expect((await activityClient.subscribe()).id).toBe('document');
    expect(await activityClient.attach('document')).toBe(bare);
    expect(await activityClient.snapshot()).toBe(bare);
  });

  it('hears a feed by either of its names, until it stops', () => {
    const apply = vi.fn();
    const ends = [vi.fn(), vi.fn()];
    native.listen.mockReturnValueOnce(ends[0]).mockReturnValueOnce(ends[1]);
    const stop = activityClient.listen('document', apply);
    expect(native.listen.mock.calls.map(([name]) => name)).toEqual(['activity/text/document', 'activity/change/document']);
    for (const [, deliver] of native.listen.mock.calls) deliver({ sender: '', data: { revision: 2, records: [] } });
    expect(apply).toHaveBeenCalledTimes(2);
    stop();
    for (const end of ends) expect(end).toHaveBeenCalledOnce();
  });

  it('delivers native observation errors, not window-sent errors', () => {
    const receive = vi.fn();
    activityClient.listenObservationErrors(receive);
    const deliver = native.listen.mock.calls[0][1];
    const error = { id: 'activity', pluginID: 'p', message: 'Observation ended' };
    deliver({ sender: 'plugin-page', data: error });
    deliver({ data: error });
    expect(receive).toHaveBeenCalledExactlyOnceWith(error);
  });

  it('allows a producer to report a returned presentation without reusing a stale pin', async () => {
    native.invoke.mockImplementation(async (name) => name.endsWith('.SubscribeWithText')
      ? { id: 'producer', snapshot: { revision: 0, records: [] } }
      : wireRecord);
    const started = await activityClient.beginTask({ presentation: { title: 'Capacity' } });
    await activityClient.reportTask({ id: started.id, presentation: started.presentation });
    const encoded = native.invoke.mock.lastCall?.[2];
    expect(JSON.parse(encoded).presentation.actions).toEqual([proposalAction]);
  });

  it.each([
    { expectedDescriptor: pinnedRequest.expectedDescriptor },
    { operationId: pinnedRequest.operationId },
    { expectedRevision: pinnedRequest.expectedRevision },
  ])('rejects a pinned proposal in UI writes before any native call', pin => {
    const request = { ...proposal, ...pin };
    const presentation: ActivityPresentation = {
      title: 'Capacity',
      actions: [{ ...proposalAction, intent: { pluginID: 'p', request } }],
    };
    expect(() => activityClient.publishMessage({ presentation }))
      .toThrow('Activity action proposals cannot carry a descriptor pin or operation ID.');
    expect(() => activityClient.startResourceAction({
      pluginID: 'p',
      request: proposal,
      presentation,
    })).toThrow('Activity action proposals cannot carry a descriptor pin or operation ID.');
    expect(native.invoke).not.toHaveBeenCalled();
  });

  it('asks before it stops a run, and answers the question the person said yes to', async () => {
    const { askStop, stopRun } = await import('./client');
    native.invoke.mockResolvedValueOnce({ id: 'q-1' });
    expect(await askStop('run')).toEqual({ id: 'q-1' });
    native.invoke.mockResolvedValueOnce({ record: cleanRecord });
    expect(await stopRun('run', 'q-1')).toEqual(cleanRecord);
    expect(native.invoke.mock.calls.map(([name, ...args]) => [String(name).split('.').at(-1), ...args])).toEqual([['AskStop', 'run'], ['StopRun', 'run', 'q-1']]);
  });

  it('answers a new question where the host no longer holds the one of the yes, and hears a no', async () => {
    const { stopRun } = await import('./client');
    native.invoke.mockResolvedValueOnce({ question: { id: 'q-2', apart: true } }).mockResolvedValueOnce({});
    expect(await stopRun('run', 'q-1')).toBeUndefined();
    expect(native.invoke.mock.calls.map((call) => call.slice(1))).toEqual([['run', 'q-1'], ['run', 'q-2']]);
  });
});
