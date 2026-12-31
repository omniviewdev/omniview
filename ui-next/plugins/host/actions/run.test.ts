import type { ActivityRecord } from '@omniviewdev/runtime';
import {
  ErrorTypes,
  parseAppError,
  type ActionDescriptor,
  type Value,
} from '@omniviewdev/runtime/ui/v2';
import { CancellablePromise } from '@wailsio/runtime/cancellable';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import type * as HostRuntime from '../../../../packages/omniviewdev-runtime/src/action/host';
import type {
  ActionSnapshot,
  DeleteBatchResult,
} from '../../../../packages/omniviewdev-runtime/src/action/host';
// The question's part loads lazily in the app: loaded here, its load does not count against a test's wait.
import './asking';
import { places } from './places';
import { HOLD_MS, type Runs } from './firstAnswer';
import type { ActivityRecordLike } from '../../../shell/panel/activity';
import { createActionRunner, triggerAction, type Followed, type Typed } from './run';
import { createActionStore, type ActionStore } from './store';
import { HOST_DELETE_ENTRY, type ActionItemV1 } from './types';

const native = vi.hoisted(() => ({
  callHostAction: vi.fn(),
  startResourceAction: vi.fn(),
  StreamAction: vi.fn(),
  AttachStreamAction: vi.fn(),
  ListenStreamAction: vi.fn(),
  CancelStreamAction: vi.fn(),
  watchHostActionReadiness: vi.fn(),
  withHostActionConnectionReady: vi.fn(),
  runBulkAction: vi.fn(),
  retryAction: vi.fn(),
  PlanAction: vi.fn(),
  PlannedForm: vi.fn(),
  StopPlan: vi.fn(),
}));
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  ...native,
}));
/** The generation of the connection a run is read in: `undefined` while nothing has seen it ready. */
const generation = vi.hoisted(() => vi.fn<() => number | undefined>());
vi.mock(
  '../../../../packages/omniviewdev-runtime/src/connection/connectionReadiness',
  async (original) => ({
    ...(await original<Record<string, unknown>>()),
    captureConnectionReadiness: () => {
      const captured = generation();
      return captured === undefined
        ? undefined
        : { generation: captured, current: () => generation() === captured };
    },
  }),
);
const byName = vi.hoisted(() => vi.fn());
/** Who listens for what the host tells the window, by the event's name. */
const listening = vi.hoisted(
  () => new Map<string, Set<(event: { readonly data: unknown }) => void>>(),
);
vi.mock('@wailsio/runtime', async (original) => {
  const actual = await original<{
    Call: Record<string, unknown>;
    Events: Record<string, unknown>;
  }>();
  const On = (name: string, told: (event: { readonly data: unknown }) => void) => {
    const listeners = listening.get(name) ?? new Set();
    listening.set(name, listeners.add(told));
    return () => {
      listeners.delete(told);
    };
  };

  return { ...actual, Call: { ...actual.Call, ByName: byName }, Events: { ...actual.Events, On } };
});

const empty: Value = { kind: 'null' };
const input: Value = { kind: 'map', value: { mode: { kind: 'string', value: 'selected' } } };
const output: Value = {
  kind: 'map',
  value: { count: { kind: 'uint64', value: '18446744073709551615' } },
};
const reference = {
  address: { provider: 'fixture', authority: 'realm', type: 'fixture/item', scope: [], id: 'item' },
  incarnation: 'birth-1',
};
const route = { connection: 'work' };
const target = { pluginID: 'fixture', route, reference };
const revisionSchema = {
  type: 'object',
  additionalProperties: false,
  required: ['expectedSourceRevision'],
  properties: { expectedSourceRevision: { type: 'string' }, mode: { type: 'string' } },
} as const;

function item(overrides: Partial<ActionDescriptor> = {}): ActionItemV1 {
  const descriptor: ActionDescriptor = {
    id: 'inspect',
    label: 'Inspect',
    description: '',
    icon: '',
    scope: 'instance',
    streaming: false,
    effect: 'read',
    ...overrides,
  };
  return { ref: { target, action: descriptor.id }, descriptor };
}

function setup(app = false, runs?: Runs, unheard?: (title: string) => void) {
  const listeners = new Set<() => void>();
  const current = vi.fn(() => true);
  const store: ActionStore = {
    current,
    retain: vi.fn(),
    invalidate: vi.fn(),
    reread: () => undefined,
    refreshAfterReset: vi.fn(),
    retryFailedDiscovery: vi.fn(),
    catalogToken: () => undefined,
    items: vi.fn(),
    snapshot: vi.fn(),
    dispose: vi.fn(),
    instanceDescriptors: () => [],
    typeCatalog: () => ({ state: 'unread', declared: new Map() }),
    typeLoad: () => undefined,
    registerBuiltinDelete: () => undefined,
    readHost: () => undefined,
    retryHost: () => undefined,
    hostState: () => 'ready',
    hostItems: () => [],
    hostEntry: () => undefined,
    requestAccess: () => () => undefined,
    subscribe: (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
  };
  const runner = createActionRunner(store, undefined, app, runs, unheard);
  return {
    runner,
    current,
    typeCatalog: () => ({ state: 'unread', declared: new Map() }),
    changed: () => {
      for (const listener of listeners) {
        listener();
      }
    },
  };
}

async function nextNativeDispatch(): Promise<void> {
  const { promise, resolve } = Promise.withResolvers<void>();
  native.watchHostActionReadiness.mockImplementation(() => {
    resolve();
    return () => undefined;
  });
  return promise;
}

beforeEach(() => {
  vi.resetAllMocks();
  native.callHostAction.mockResolvedValue(empty);
  native.startResourceAction.mockResolvedValue({ id: 'tracked' });
  native.CancelStreamAction.mockResolvedValue(undefined);
  native.watchHostActionReadiness.mockReturnValue(() => undefined);
  native.withHostActionConnectionReady.mockImplementation(
    async (_plugin, _route, run, beforeDispatch) => {
      await beforeDispatch?.();
      return run();
    },
  );
});

describe('window action runner', () => {
  it('reports busy while dispatch is pending, but not while its finished result is visible', async () => {
    const { runner } = setup();
    const answer = Promise.withResolvers<Value>();
    native.callHostAction.mockReturnValue(answer.promise);
    const run = runner.runAction(item());
    expect(runner.busy()).toBe(true);
    await expect(runner.runAction(item())).rejects.toThrow(
      'Another action is already running in this window.',
    );
    answer.resolve(empty);
    await run;
    expect(runner.getSnapshot()).toMatchObject({ kind: 'result' });
    expect(runner.busy()).toBe(false);
    expect(native.callHostAction).toHaveBeenCalledTimes(1);
    runner.dispose();
  });

  it('never opens a form for a disabled item or stale context', async () => {
    const { runner } = setup();
    const action = item({
      paramsSchema: { type: 'object', properties: { mode: { type: 'string' } } },
    });
    await expect(
      runner.runAction({ ...action, disabledReason: 'provider words' }),
    ).rejects.toThrow();
    expect(runner.getSnapshot()).toMatchObject({ kind: 'failure' });
    await expect(runner.runAction(action, { current: () => false })).rejects.toThrow();
    expect(runner.getSnapshot()).toMatchObject({ kind: 'failure' });
    expect(native.callHostAction).not.toHaveBeenCalled();
    runner.dispose();
  });

  it('rechecks the live target when a form submits, without sending its draft', async () => {
    const { runner } = setup();
    let live = true;
    const run = runner.runAction(
      item({ paramsSchema: { type: 'object', properties: { mode: { type: 'string' } } } }),
      { current: () => live },
    );
    const form = runner.getSnapshot();
    expect(form?.kind).toBe('parameters');
    if (form?.kind !== 'parameters') {
      throw new Error('Missing parameter form');
    }

    live = false;
    form.submit(input);
    await expect(run).rejects.toThrow('This action is no longer available for the current target.');
    expect(native.callHostAction).not.toHaveBeenCalled();
    expect(runner.getSnapshot()).toMatchObject({ kind: 'failure' });
    runner.dispose();
  });

  it('closes a form when the catalog replaces its item and ignores its late callbacks', async () => {
    const { runner, current, changed } = setup();
    const run = runner.runAction(item({ paramsSchema: { type: 'object' } }));
    const form = runner.getSnapshot();
    if (form?.kind !== 'parameters') {
      throw new Error('Missing parameter form');
    }

    current.mockReturnValue(false);
    changed();
    await expect(run).rejects.toThrow();
    form.submit(input);
    expect(native.callHostAction).not.toHaveBeenCalled();
    expect(runner.getSnapshot()).toMatchObject({ kind: 'failure' });
    runner.dispose();
  });

  it.each(['write', 'destructive'] as const)(
    'sends %s through tracked host admission, with exact metadata and no local approval',
    async (effect) => {
      const { runner } = setup();
      const action = item({ effect, confirmation: { title: 'Apply changes?', label: 'Apply' } });
      const run = runner.runAction(action, { input });
      expect(runner.getSnapshot()).not.toMatchObject({ kind: 'parameters' });
      await run;
      const sent = native.startResourceAction.mock.calls[0][0];
      expect(sent).toEqual({
        pluginID: 'fixture',
        presentation: { title: 'Inspect' },
        request: {
          route,
          action: 'inspect',
          input,
          reference,
          expectedDescriptor: action.descriptor,
        },
      });
      expect(sent.request.expectedDescriptor).toBe(action.descriptor);
      expect(native.callHostAction).not.toHaveBeenCalled();
      expect(native.StreamAction).not.toHaveBeenCalled();
      expect(runner.getSnapshot()).toBeNull();
      runner.dispose();
    },
  );

  it('marks the action pending while the host confirms and dispatches, with no dialog', async () => {
    const { runner } = setup();
    const action = item({
      effect: 'write',
      confirmation: { title: 'Apply changes?', label: 'Apply' },
    });
    const sibling = { ...item({ effect: 'write', id: 'other' }) };
    const admission = Promise.withResolvers<{ id: string }>();
    native.startResourceAction.mockReturnValue(admission.promise);
    const changes = vi.fn();
    runner.subscribe(changes);
    const run = runner.runAction(action, { input });
    expect(runner.pending(action)).toBe(true);
    expect(runner.pending(sibling)).toBe(false);
    expect(runner.getSnapshot()).toBeNull();
    // A second press is dropped without a window.
    await expect(runner.runAction(action, { input })).rejects.toThrow(
      'Another action is already running in this window.',
    );
    expect(runner.getSnapshot()).toBeNull();
    admission.resolve({ id: 'tracked' });
    await run;
    expect(runner.pending(action)).toBe(false);
    expect(runner.getPending()).toBeUndefined();
    expect(changes).toHaveBeenCalled();
    runner.dispose();
  });

  it("treats a declined confirmation as the person's choice: pending clears and no failure is shown", async () => {
    const { runner } = setup();
    const action = item({
      effect: 'destructive',
      confirmation: { title: 'Apply changes?', label: 'Apply' },
    });
    native.startResourceAction.mockRejectedValue({
      code: 'DECLINED',
      title: 'Declined',
      message: 'The request was not approved.',
    });
    const run = runner.runAction(action, { input });
    expect(runner.pending(action)).toBe(true);
    await expect(run).rejects.toThrow('The request was not approved.');
    expect(runner.getSnapshot()).toBeNull();
    expect(runner.pending(action)).toBe(false);
    runner.dispose();
  });

  it('reports a refused permission as a failure, not as a decline', async () => {
    const { runner } = setup();
    const action = item({
      effect: 'destructive',
      confirmation: { title: 'Apply changes?', label: 'Apply' },
    });
    const refusal = {
      type: 'omniview:resource/forbidden',
      code: 'FORBIDDEN',
      title: 'Access denied',
      status: 403,
      detail: 'The operation is not permitted.',
    };
    native.startResourceAction.mockRejectedValue(refusal);
    const failure = await runner.runAction(action, { input }).catch((error: unknown) => error);
    expect(failure).toBeInstanceOf(Error);
    expect(failure).toMatchObject({ show: true });
    expect((failure as Error).message).not.toBe('The request was not approved.');
    expect(runner.pending(action)).toBe(false);
    runner.dispose();
  });

  it('adds the exact observed revision to supplied parameters before tracked admission', async () => {
    const { runner } = setup();
    const action = {
      ...item({ effect: 'write', paramsSchema: revisionSchema }),
      expectedSourceRevision: '  /007  ',
    };
    await runner.runAction(action, { input, current: () => true });
    expect(native.startResourceAction).toHaveBeenCalledOnce();
    expect(native.startResourceAction.mock.calls[0][0].request.input).toEqual({
      kind: 'map',
      value: {
        mode: { kind: 'string', value: 'selected' },
        expectedSourceRevision: { kind: 'string', value: '  /007  ' },
      },
    });
    runner.dispose();
  });

  it('rejects a mismatched revision from direct input or form submission before admission', async () => {
    const { runner } = setup();
    const action = {
      ...item({ effect: 'write', paramsSchema: revisionSchema }),
      expectedSourceRevision: 'current',
    };
    const forged: Value = {
      kind: 'map',
      value: { expectedSourceRevision: { kind: 'string', value: 'forged' } },
    };
    const current = () => true;
    await expect(runner.runAction(action, { input: forged, current })).rejects.toThrow();

    const run = runner.runAction(action, { current });
    const form = runner.getSnapshot();
    if (form?.kind !== 'parameters') {
      throw new Error('Missing parameter form');
    }

    expect(() => {
      form.validateInput(forged);
    }).toThrow(TypeError);
    form.submit(forged);
    await expect(run).rejects.toThrow();
    expect(native.withHostActionConnectionReady).not.toHaveBeenCalled();
    expect(native.startResourceAction).not.toHaveBeenCalled();
    runner.dispose();
  });

  it('requires a live displayed target guard even when the item has an observed revision', async () => {
    const { runner } = setup();
    const action = {
      ...item({ effect: 'write', paramsSchema: revisionSchema }),
      expectedSourceRevision: 'observed',
    };
    await expect(runner.runAction(action, { input })).rejects.toThrow(
      'This action is no longer available for the current target.',
    );
    expect(native.startResourceAction).not.toHaveBeenCalled();
    runner.dispose();
  });

  it('pins supplied parameters before connection readiness settles', async () => {
    const { runner } = setup();
    const ready = Promise.withResolvers<void>();
    native.withHostActionConnectionReady.mockImplementation(async (_plugin, _route, run) => {
      await ready.promise;
      return run();
    });
    const body: { mode: Value } = { mode: { kind: 'string', value: 'first' } };
    const run = runner.runAction(item({ effect: 'write' }), {
      input: { kind: 'map', value: body },
    });
    body.mode = { kind: 'string', value: 'replaced' };
    ready.resolve();
    await run;
    expect(native.startResourceAction).toHaveBeenCalledOnce();
    expect(native.startResourceAction.mock.calls[0][0]).toMatchObject({
      request: { input: { kind: 'map', value: { mode: { kind: 'string', value: 'first' } } } },
    });
    runner.dispose();
  });

  it('does not report failure when an acknowledged write outlives the readiness fence', async () => {
    const { runner } = setup();
    native.withHostActionConnectionReady.mockImplementation(async (_plugin, _route, run) => {
      await run();
      throw new Error('postflight generation changed');
    });
    await expect(runner.runAction(item({ effect: 'write' }))).resolves.toBeUndefined();
    expect(runner.getSnapshot()).toBeNull();
    expect(native.startResourceAction).toHaveBeenCalledTimes(1);
    runner.dispose();
  });

  it('preserves a settled Wails admission before the runtime projection delivers it', async () => {
    const { runner } = setup();
    const actual = await vi.importActual<typeof HostRuntime>(
      '../../../../packages/omniviewdev-runtime/src/action/host',
    );
    native.startResourceAction.mockImplementation(actual.startResourceAction);
    const nativeReceipt = CancellablePromise.withResolvers<{ record: ActivityRecord }>();
    const started = Promise.withResolvers<void>();
    const cancel = vi.fn();
    nativeReceipt.oncancelled = cancel;
    let invalidate: (() => void) | undefined;
    native.watchHostActionReadiness.mockImplementation((_plugin, _route, changed) => {
      invalidate = changed;
      started.resolve();
      return () => undefined;
    });
    byName.mockReturnValue(nativeReceipt.promise);
    const run = runner.runAction(item({ effect: 'write' }));
    await started.promise;
    nativeReceipt.resolve({
      record: {
        id: 'native-record',
        revision: 1,
        source: {},
        kind: 'task',
        severity: 'info',
        createdAt: '',
        updatedAt: '',
        presentation: { title: 'Inspect' },
        visibility: { collapsed: false, toastDismissed: false, read: false },
        task: { state: 'running', cancellation: 'unsupported' },
      },
    });
    invalidate?.();
    await expect(run).resolves.toBeUndefined();
    expect(byName).toHaveBeenCalledExactlyOnceWith(
      'github.com/omniviewdev/omniview/backend/pkg/actions.Service.RunAsking',
      'fixture',
      'tracked',
      expect.any(String),
    );
    expect(cancel).not.toHaveBeenCalled();
    expect(runner.getSnapshot()).toBeNull();
    runner.dispose();
  });

  it('reads the state of a form with the read the action names, whatever offers it, and only a finite read that nothing is asked for', async () => {
    const schema = {
      type: 'object',
      additionalProperties: false,
      properties: { size: { type: 'integer' } },
    } as const;
    const declare = (
      id: string,
      scope: ActionDescriptor['scope'],
      more: Partial<ActionDescriptor> = {},
    ): ActionDescriptor => ({
      id,
      label: id,
      description: '',
      icon: '',
      scope,
      streaming: false,
      effect: 'read',
      ...more,
    });
    const lent = { connectionOwner: 'fixture' };
    for (const { name, pluginID, owner, reference: object, change, peek, reads } of [
      { name: 'one object, a hidden read', reference, reads: true },
      { name: 'a connection, which has no type', reads: true },
      {
        name: 'a write named as the read',
        reference,
        peek: { effect: 'write' as const },
        reads: false,
      },
      { name: 'a stream', reference, peek: { streaming: true }, reads: false },
      // A run on a borrowed connection asks a person every time: a form that opens asks nothing of them by itself, and says nothing.
      {
        name: 'a borrowed connection',
        pluginID: 'consumer',
        owner: 'fixture',
        change: lent,
        peek: lent,
        reads: false,
      },
    ]) {
      vi.clearAllMocks();
      native.callHostAction.mockResolvedValue(empty);
      const scope = object === undefined ? 'connection' : 'instance';
      const at = {
        pluginID: pluginID ?? 'fixture',
        route,
        ...(owner && { owner }),
        ...(object && { reference: object }),
      };
      const store = createActionStore(async () => [
        declare('resize', scope, {
          effect: 'write',
          formState: 'peek',
          paramsSchema: schema,
          ...change,
        }),
        declare('peek', scope, { hidden: true, ...peek }),
      ]);
      store.retain(at);
      await Promise.resolve();
      const runner = createActionRunner(store);
      const run = runner.runAction(store.items(at)[0]);
      const dialog = runner.getSnapshot();
      if (dialog?.kind !== 'parameters') {
        throw new Error(`${name}: the form did not open`);
      }

      expect(dialog.state !== undefined, name).toBe(reads);
      await dialog.state?.read(new AbortController().signal);
      expect(
        native.callHostAction.mock.calls.map(([call]) => call.request.action),
        name,
      ).toEqual(reads ? ['peek'] : []);
      dialog.dismiss();
      await expect(run).rejects.toThrow();
      runner.dispose();
      store.dispose();
    }
  });

  it('runs a targetless read once using closed empty parameters', async () => {
    const { runner } = setup();
    const descriptor = item({
      scope: 'plugin',
      paramsSchema: { type: 'object', additionalProperties: false },
    }).descriptor;
    const pluginRoute = { connection: '' };
    await runner.runAction({
      ref: { target: { pluginID: 'fixture', route: pluginRoute }, action: descriptor.id },
      descriptor,
    });
    expect(native.callHostAction).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({
        pluginID: 'fixture',
        request: {
          route: pluginRoute,
          action: descriptor.id,
          input: { kind: 'map', value: {} },
          expectedDescriptor: descriptor,
        },
      }),
    );
    expect(runner.getSnapshot()).toMatchObject({ kind: 'result', text: undefined });
    runner.dispose();
  });

  it('refuses provider open-ui commands before showing inputs or dispatching', async () => {
    const { runner } = setup();
    const action = item({ effect: 'open-ui', paramsSchema: { type: 'object' } });
    await expect(runner.runAction(action)).rejects.toThrow(
      'This action requires a local UI handler.',
    );
    expect(runner.getSnapshot()).toMatchObject({ kind: 'failure' });
    expect(native.callHostAction).not.toHaveBeenCalled();
    expect(native.StreamAction).not.toHaveBeenCalled();
    expect(native.startResourceAction).not.toHaveBeenCalled();
    runner.dispose();
  });

  it.each([
    { id: 'inspect', label: '', title: 'inspect' },
    { id: 'inspect', label: 'é'.repeat(256), title: 'é'.repeat(256) },
    { id: 'inspect', label: `${'é'.repeat(256)}x`, title: 'inspect' },
    { id: 'x'.repeat(513), label: '', title: 'Resource action' },
  ])(
    'keeps a valid UTF-8 activity title for a tracked connection action',
    async ({ id, label, title }) => {
      const { runner } = setup();
      const descriptor = item({ id, label, scope: 'connection', effect: 'write' }).descriptor;
      await runner.runAction({
        ref: { target: { pluginID: 'fixture', route }, action: id },
        descriptor,
      });
      expect(native.startResourceAction).toHaveBeenCalledOnce();
      expect(native.startResourceAction.mock.calls[0][0]).toEqual({
        pluginID: 'fixture',
        request: { route, action: id, input: empty, expectedDescriptor: descriptor },
        presentation: { title },
      });
      runner.dispose();
    },
  );

  it('shows an exact bounded caller result, drops it when the target is stale, and shares nothing across windows', async () => {
    const { runner, current, changed } = setup();
    const second = setup().runner;
    native.callHostAction.mockResolvedValue(output);
    await runner.runAction(item({ outputSchema: { type: 'object' } }));
    expect(runner.getSnapshot()).toMatchObject({
      kind: 'result',
      facts: [['count', '18446744073709551615']],
    });
    expect(second.getSnapshot()).toBeNull();
    current.mockReturnValue(false);
    changed();
    expect(runner.getSnapshot()).toBeNull();
    native.callHostAction.mockResolvedValue({
      kind: 'map',
      value: { text: { kind: 'string', value: 'x'.repeat(10_000) } },
    });
    await second.runAction(item({ outputSchema: { type: 'object' } }));
    expect(second.getSnapshot()).toMatchObject({ kind: 'result', text: undefined });
    runner.dispose();
    second.dispose();
  });

  it('keeps the live origin watch until its caller result is gone', async () => {
    const { runner } = setup();
    let live = true;
    let notify: (() => void) | undefined;
    const stop = vi.fn();
    native.callHostAction.mockResolvedValue(output);
    await runner.runAction(item({ outputSchema: { type: 'object' } }), {
      current: () => live,
      watch: (callback) => {
        notify = callback;
        return stop;
      },
    });
    expect(runner.getSnapshot()).toMatchObject({
      kind: 'result',
      facts: [['count', '18446744073709551615']],
    });
    expect(stop).not.toHaveBeenCalled();
    live = false;
    notify?.();
    expect(runner.getSnapshot()).toBeNull();
    expect(stop).toHaveBeenCalledTimes(1);
    runner.dispose();
  });

  it('drops a caller result on readiness drift alone, even after the read has settled', async () => {
    const { runner } = setup();
    let invalidate: (() => void) | undefined;
    const stop = vi.fn();
    native.watchHostActionReadiness.mockImplementation((_plugin, _route, callback) => {
      invalidate = callback;
      return stop;
    });
    native.callHostAction.mockImplementation(async ({ current }) => {
      if (!current()) {
        throw new Error('Refused action');
      }

      return output;
    });
    await runner.runAction(item({ outputSchema: { type: 'object' } }));
    expect(runner.getSnapshot()).toMatchObject({ kind: 'result' });
    expect(stop).not.toHaveBeenCalled();
    invalidate?.();
    expect(runner.getSnapshot()).toBeNull();
    expect(stop).toHaveBeenCalledTimes(1);
    runner.dispose();
  });

  it('never displays an undeclared or confirmation-gated read answer', async () => {
    const { runner } = setup();
    native.callHostAction.mockResolvedValue(output);
    await runner.runAction(item());
    expect(runner.getSnapshot()).toMatchObject({ kind: 'result', text: undefined });
    await runner.runAction(
      item({
        outputSchema: { type: 'object' },
        confirmation: { title: 'Reveal?', label: 'Reveal' },
      }),
    );
    expect(runner.getSnapshot()).toMatchObject({ kind: 'result', text: undefined });
    runner.dispose();
  });

  it('rejects with only fixed words and presents them, even through a void event handler', async () => {
    const { runner } = setup();
    const secret = new Error('raw provider input');
    native.callHostAction.mockRejectedValue(secret);
    const action = item();
    await expect(runner.runAction(action)).rejects.toThrow('The action could not be completed.');
    expect(runner.getSnapshot()).toMatchObject({
      kind: 'failure',
      message: 'The action could not be completed.',
    });
    triggerAction(runner, action);
    await vi.waitFor(() => {
      expect(runner.getSnapshot()).toMatchObject({
        kind: 'failure',
        message: 'The action could not be completed.',
      });
    });
    expect(native.callHostAction).toHaveBeenCalledTimes(2);
    runner.dispose();
  });

  it('says that the source is unavailable where it did not answer, with none of its words', async () => {
    const { runner } = setup();
    for (const code of ['UNAVAILABLE', 'CONNECTION_ERROR']) {
      native.callHostAction.mockRejectedValueOnce(
        JSON.stringify({
          type: 'omniview:connection/failed',
          title: 'x',
          status: 503,
          detail: 'dial tcp 10.0.0.1:443',
          code,
        }),
      );
      await expect(runner.runAction(item())).rejects.toThrow(
        'The action could not be completed. The source is unavailable.',
      );
    }

    runner.dispose();
  });

  it('does not say that the outcome of a write is unknown where nothing was handed to the host', async () => {
    const { runner } = setup();
    const write = item({ effect: 'write' });
    // What the request's encoding refuses is thrown before there is a call.
    native.startResourceAction.mockImplementationOnce(() => {
      throw new TypeError('Invalid action request.');
    });
    await expect(runner.runAction(write)).rejects.toThrow('The action could not be completed.');
    // A question that the window could not put was answered in place of a run: nothing ran.
    native.startResourceAction.mockImplementationOnce(
      async (
        _request: unknown,
        _observe: unknown,
        approval: { ask: (question: null) => Promise<boolean> },
      ) => {
        await approval.ask(null);
        throw new Error('unreachable');
      },
    );
    await expect(runner.runAction(write)).rejects.toThrow('The action could not be completed.');

    runner.dispose();
  });

  it('does not say that a write could not be completed where its answer was lost on the way', async () => {
    const { runner } = setup();
    const write = item({ effect: 'write' });
    const unavailable = {
      type: 'omniview:connection/failed',
      title: 'x',
      status: 503,
      detail: 'y',
      code: 'UNAVAILABLE',
    };
    for (const lost of [new TypeError('Failed to fetch'), JSON.stringify(unavailable)]) {
      native.startResourceAction.mockRejectedValueOnce(lost);
      await expect(runner.runAction(write)).rejects.toThrow('The action outcome is unknown.');
      expect(runner.getSnapshot()).toMatchObject({
        kind: 'failure',
        message: 'The action outcome is unknown.',
      });
    }

    // The host's own refusal of a start says that nothing was sent.
    native.startResourceAction.mockRejectedValueOnce(
      JSON.stringify({ ...unavailable, notDispatched: true }),
    );
    await expect(runner.runAction(write)).rejects.toThrow(
      'The action could not be completed. The source is unavailable.',
    );

    runner.dispose();
  });

  it('shows a plugin’s denial as its own quoted sentence under its id, and the host’s counts for a batch', async () => {
    const forbidden = (providerAccess: unknown) =>
      JSON.stringify({
        type: 'omniview:resource/forbidden',
        title: 'Access denied',
        status: 403,
        detail: 'The operation is not permitted.',
        code: 'FORBIDDEN',
        requestId: 'request-1',
        providerAccess,
      });
    const { runner } = setup();
    native.callHostAction.mockRejectedValueOnce(
      forbidden({ reason: 'Your role cannot restart <b>widgets</b>. ”x“', denied: 1, targets: 1 }),
    );
    await expect(runner.runAction(item())).rejects.toThrow();
    expect(runner.getSnapshot()).toMatchObject({
      kind: 'failure',
      message:
        'The action was not run. fixture says: “Your role cannot restart <b>widgets</b>. "x"”',
    });
    // A denial with no sentence is the host's counts and the plugin's name, with nothing in quotes.
    native.callHostAction.mockRejectedValueOnce(forbidden({ denied: 1, targets: 1 }));
    await expect(runner.runAction(item())).rejects.toThrow();
    expect(runner.getSnapshot()).toMatchObject({
      kind: 'failure',
      message: 'The action was not run: fixture reports that your credential does not allow it.',
    });
    native.callHostAction.mockRejectedValueOnce(forbidden({ denied: 2, targets: 5 }));
    await expect(runner.runAction(item())).rejects.toThrow();
    expect(runner.getSnapshot()).toMatchObject({
      kind: 'failure',
      message:
        'The action was not run: fixture reports that 2 of 5 selected resources are not allowed for your credential.',
    });
    // A refusal that carries no denial stays the host's fixed words.
    native.callHostAction.mockRejectedValueOnce(
      JSON.stringify({
        type: 'omniview:resource/forbidden',
        title: 'Access denied',
        status: 403,
        detail: 'x',
        code: 'FORBIDDEN',
      }),
    );
    await expect(runner.runAction(item())).rejects.toThrow('The action could not be completed.');
    runner.dispose();
  });

  it('subscribes before attaching and releases the handle after a terminal snapshot', async () => {
    const { runner } = setup();
    const initial = Promise.withResolvers<ActionSnapshot>();
    const listening = Promise.withResolvers<(snapshot: ActionSnapshot) => void>();
    const stop = vi.fn();
    native.StreamAction.mockResolvedValue('owner-handle');
    native.ListenStreamAction.mockImplementation((_handle, callback) => {
      listening.resolve(callback);
      return stop;
    });
    native.AttachStreamAction.mockReturnValue(Object.assign(initial.promise, { cancel: vi.fn() }));
    const action = item({ streaming: true, outputSchema: { type: 'object' } });
    const run = runner.runAction(action);
    const receive = await listening.promise;
    expect(native.ListenStreamAction.mock.invocationCallOrder[0]).toBeLessThan(
      native.AttachStreamAction.mock.invocationCallOrder[0],
    );
    receive({ sequence: 2, terminal: true, event: { type: 'complete', data: output } });
    initial.resolve({ sequence: 1, terminal: false, event: { type: 'ready' } });
    await run;
    expect(runner.getSnapshot()).toMatchObject({
      kind: 'result',
      facts: [['count', '18446744073709551615']],
    });
    expect(native.StreamAction).toHaveBeenCalledExactlyOnceWith(
      'fixture',
      { route, action: 'inspect', input: empty, reference, expectedDescriptor: action.descriptor },
      expect.anything(),
    );
    expect(stop).toHaveBeenCalledTimes(1);
    expect(native.CancelStreamAction).toHaveBeenCalledExactlyOnceWith('owner-handle');
    runner.dispose();
  });

  it('never delivers a terminal stream result after readiness changed during observation', async () => {
    const { runner } = setup();
    const listening = Promise.withResolvers<(snapshot: ActionSnapshot) => void>();
    const stop = vi.fn();
    let live = true;
    native.withHostActionConnectionReady.mockImplementation(async (_plugin, _route, run) => {
      const result = await run(() => live);
      if (!live) {
        throw new Error('generation changed');
      }

      return result;
    });
    native.StreamAction.mockResolvedValue('owner-handle');
    native.ListenStreamAction.mockImplementation((_handle, callback) => {
      listening.resolve(callback);
      return stop;
    });
    native.AttachStreamAction.mockResolvedValue({
      sequence: 1,
      terminal: false,
      event: { type: 'ready' },
    });
    const run = runner.runAction(item({ streaming: true, outputSchema: { type: 'object' } }));
    const receive = await listening.promise;
    live = false;
    receive({ sequence: 2, terminal: true, event: { type: 'complete', data: output } });
    await expect(run).rejects.toThrow();
    expect(runner.getSnapshot()).toMatchObject({ kind: 'failure' });
    expect(stop).toHaveBeenCalledTimes(1);
    expect(native.CancelStreamAction).toHaveBeenCalledExactlyOnceWith('owner-handle');
    runner.dispose();
  });

  it('refreshes a retained streaming catalog but preserves uncertainty when terminal observation resets', async () => {
    const old = item({ streaming: true }).descriptor;
    const load = vi
      .fn()
      .mockResolvedValueOnce([old])
      .mockResolvedValueOnce([{ ...old, label: 'Updated' }]);
    const store = createActionStore(load);
    const runner = createActionRunner(store);
    store.retain(target);
    await Promise.resolve();
    const [selected] = store.items(target);
    const listening = Promise.withResolvers<(snapshot: ActionSnapshot) => void>();
    native.StreamAction.mockResolvedValue('owner-handle');
    native.ListenStreamAction.mockImplementation((_handle, receive) => {
      listening.resolve(receive);
      return () => undefined;
    });
    native.AttachStreamAction.mockResolvedValue({
      sequence: 1,
      terminal: false,
      event: { type: 'ready' },
    });

    const run = runner.runAction(selected);
    const receive = await listening.promise;
    receive({
      sequence: 2,
      terminal: true,
      event: {
        type: 'unknown',
        error: {
          type: ErrorTypes.RESOURCE_PARTIAL,
          code: 'RESET_REQUIRED',
          status: 422,
          title: 'Unknown',
          detail: 'The catalog changed while observing the action.',
        },
      },
    });
    await expect(run).rejects.toThrow('The action outcome is unknown.');
    expect(store.items(target)[0]?.descriptor.label).toBe('Updated');
    await expect(runner.runAction(selected)).rejects.toThrow(
      'This action is no longer available for the current target.',
    );
    expect(load).toHaveBeenCalledTimes(2);
    expect(native.StreamAction).toHaveBeenCalledOnce();
    expect(native.CancelStreamAction).toHaveBeenCalledExactlyOnceWith('owner-handle');
    runner.dispose();
    store.dispose();
  });

  it('reports lost observation without exposing snapshot errors or launching again', async () => {
    const { runner } = setup();
    const stop = vi.fn();
    native.StreamAction.mockResolvedValue('owner-handle');
    native.ListenStreamAction.mockReturnValue(stop);
    native.AttachStreamAction.mockRejectedValue(new Error('attach details'));
    await expect(runner.runAction(item({ streaming: true }))).rejects.toThrow(
      'The action outcome is unknown.',
    );
    expect(runner.getSnapshot()).toMatchObject({
      kind: 'failure',
      message: 'The action outcome is unknown.',
    });
    expect(native.StreamAction).toHaveBeenCalledTimes(1);
    expect(stop).toHaveBeenCalledTimes(1);
    runner.dispose();
  });

  it('releases a handle that arrives after disposal without attaching or publishing it', async () => {
    const { runner } = setup();
    const opening = Promise.withResolvers<string>();
    const started = nextNativeDispatch();
    native.StreamAction.mockReturnValue(Object.assign(opening.promise, { cancel: vi.fn() }));
    const run = runner.runAction(item({ streaming: true }));
    await started;
    runner.dispose();
    await expect(run).rejects.toThrow();
    opening.resolve('late-handle');
    await vi.waitFor(() => {
      expect(native.CancelStreamAction).toHaveBeenCalledExactlyOnceWith('late-handle');
    });
    expect(native.AttachStreamAction).not.toHaveBeenCalled();
    expect(runner.getSnapshot()).toBeNull();
  });
});

describe('bound action joins', () => {
  const first = item({ effect: 'write', bulk: true });
  const second: ActionItemV1 = {
    ...first,
    ref: {
      ...first.ref,
      target: {
        ...target,
        reference: { ...reference, address: { ...reference.address, id: 'another-item' } },
      },
    },
  };

  it('goes back to the common form, with what was typed and why, when the plugin does not allow the batch', async () => {
    const { runner } = setup();
    const receipt = { id: 'activity-parent', task: { state: 'running' } };
    native.runBulkAction
      .mockRejectedValueOnce(
        JSON.stringify({
          type: 'omniview:resource/forbidden',
          title: 'Access denied',
          status: 403,
          detail: 'The operation is not permitted.',
          code: 'FORBIDDEN',
          notDispatched: true,
          providerAccess: { denied: 1, targets: 2 },
        }),
      )
      .mockResolvedValueOnce(receipt);
    const descriptor = { ...first.descriptor, paramsSchema: { type: 'object' } as const };
    const run = runner.runBulk([
      { ...first, descriptor },
      { ...second, descriptor },
    ]);
    const typed = { mode: 'fast' };
    const send = () => {
      const form = runner.getSnapshot();
      if (form?.kind !== 'parameters') {
        throw new Error('Missing batch form');
      }

      form.keep(typed);
      form.submit(input);
    };

    send();
    await vi.waitFor(() => {
      expect(runner.getSnapshot()).toMatchObject({
        kind: 'parameters',
        draft: typed,
        failure:
          'The action was not run: fixture reports that 1 of 2 selected resources are not allowed for your credential.',
      });
    });
    expect(runner.getPending()).toBeUndefined();
    send();
    await expect(run).resolves.toBe(receipt);
    expect(native.runBulkAction).toHaveBeenCalledTimes(2);
    runner.dispose();
  });

  it('collects one common input, then releases the runner on an immutable batch admission', async () => {
    const { runner } = setup();
    const receipt = { id: 'activity-parent', task: { state: 'running' } };
    native.runBulkAction.mockResolvedValue(receipt);
    const descriptor = { ...first.descriptor, paramsSchema: { type: 'object' } as const };
    const batch = [
      { ...first, descriptor },
      { ...second, descriptor },
    ];
    const run = runner.runBulk(batch);
    const form = runner.getSnapshot();
    if (form?.kind !== 'parameters') {
      throw new Error('Missing batch form');
    }

    batch.pop();
    form.submit(input);
    await expect(run).resolves.toBe(receipt);
    expect(runner.busy()).toBe(false);
    expect(native.runBulkAction).toHaveBeenCalledOnce();
    expect(native.runBulkAction.mock.calls[0].slice(0, 2)).toEqual([
      'fixture',
      {
        requests: [
          { route, reference, input, action: descriptor.id, expectedDescriptor: descriptor },
          {
            route,
            reference: second.ref.target.reference,
            input,
            action: descriptor.id,
            expectedDescriptor: descriptor,
          },
        ],
      },
    ]);
    expect(native.startResourceAction).not.toHaveBeenCalled();
    runner.dispose();
  });

  it.each(['failed', 'unknown', 'cancelled', 'denied'] as const)(
    'does not report a %s batch as accepted',
    async (state) => {
      const { runner } = setup();
      native.runBulkAction.mockResolvedValue({ task: { state } });
      await expect(runner.runBulk([first, second])).rejects.toThrow();
      expect(runner.getSnapshot()).toMatchObject({ kind: 'failure' });
      expect(native.runBulkAction).toHaveBeenCalledTimes(1);
      runner.dispose();
    },
  );

  it('checks the multiplied input budget against the exact batch without closing the form', async () => {
    const { runner } = setup();
    const descriptor = { ...first.descriptor, paramsSchema: { type: 'object' } as const };
    const template = { ...first, descriptor };
    const batch = Array.from({ length: 50 }, (_, index) => ({
      ...template,
      ref: {
        ...first.ref,
        target: {
          ...target,
          reference: { ...reference, address: { ...reference.address, id: `item-${index}` } },
        },
      },
    }));
    const result = runner.runBulk(batch);
    const form = runner.getSnapshot();
    if (form?.kind !== 'parameters') {
      throw new Error('Missing batch form');
    }

    const many: Value = { kind: 'list', value: Array.from({ length: 3000 }, () => empty) };
    expect(() => {
      form.validateInput({ kind: 'map', value: { many } });
    }).toThrow();
    expect(runner.getSnapshot()).toBe(form);
    expect(native.runBulkAction).not.toHaveBeenCalled();
    form.dismiss();
    await expect(result).rejects.toThrow('The action was cancelled.');
    runner.dispose();
  });

  it('never applies a shared input to a batch that needs instance-specific revisions', async () => {
    const { runner } = setup();
    const descriptor = { ...first.descriptor, paramsSchema: revisionSchema };
    const batch = [
      { ...first, descriptor, expectedSourceRevision: 'one' },
      { ...second, descriptor, expectedSourceRevision: 'two' },
    ];
    await expect(
      runner.runBulk(batch, {
        input: { kind: 'map', value: { expectedSourceRevision: { kind: 'string', value: 'one' } } },
        current: () => true,
      }),
    ).rejects.toThrow('This set of targets cannot run the action together.');
    expect(native.runBulkAction).not.toHaveBeenCalled();
    runner.dispose();
  });

  it('rejects duplicate addresses before issuing native approval', async () => {
    const { runner } = setup();
    const reincarnated = {
      ...first,
      ref: {
        ...first.ref,
        target: { ...target, reference: { ...reference, incarnation: 'birth-2' } },
      },
    };
    await expect(runner.runBulk([first, reincarnated])).rejects.toThrow();
    expect(native.runBulkAction).not.toHaveBeenCalled();
    runner.dispose();
  });

  it('retiring a watched batch cancels its pending host call without reporting success', async () => {
    const { runner } = setup();
    const pending = Promise.withResolvers<Record<string, unknown>>();
    const started = nextNativeDispatch();
    const cancel = vi.fn();
    native.runBulkAction.mockReturnValue(Object.assign(pending.promise, { cancel }));
    let notify: (() => void) | undefined;
    let live = true;
    const unwatch = vi.fn();
    const run = runner.runBulk([first, second], {
      current: () => live,
      watch: (changed) => {
        notify = changed;
        return unwatch;
      },
    });
    await started;
    live = false;
    notify?.();
    await expect(run).rejects.toThrow();
    expect(cancel).toHaveBeenCalledTimes(1);
    expect(unwatch).toHaveBeenCalledTimes(1);
    pending.resolve({ task: { state: 'succeeded' } });
    expect(runner.getSnapshot()).toMatchObject({ kind: 'failure' });
    runner.dispose();
  });

  it('gathers a new draft for retry and sends only a linked tracked attempt', async () => {
    const { runner } = setup();
    native.retryAction.mockResolvedValue({ task: { state: 'running' } });
    const action = item({ effect: 'write', paramsSchema: { type: 'object' } });
    const run = runner.runAction(action, {
      retryOf: 'prior',
      input: { kind: 'string', value: 'discard' },
    });
    const form = runner.getSnapshot();
    if (form?.kind !== 'parameters') {
      throw new Error('Missing fresh retry form');
    }

    form.submit(input);
    await run;
    expect(native.retryAction).toHaveBeenCalledOnce();
    expect(native.retryAction.mock.calls[0].slice(0, 2)).toEqual([
      'fixture',
      {
        retryOf: 'prior',
        request: {
          route,
          reference,
          input,
          action: action.descriptor.id,
          expectedDescriptor: action.descriptor,
        },
      },
    ]);
    expect(native.startResourceAction).not.toHaveBeenCalled();
    runner.dispose();
  });

  it('keeps a retry in native consent when its own successor supersedes the predecessor', async () => {
    const { runner, changed } = setup();
    const nativeReceipt = Promise.withResolvers<Record<string, unknown>>();
    const nativeStarted = nextNativeDispatch();
    const cancel = vi.fn();
    native.retryAction.mockReturnValue(Object.assign(nativeReceipt.promise, { cancel }));
    let eligible = true;
    const run = runner.runAction(first, { retryOf: 'prior', retryCurrent: () => eligible });
    await nativeStarted;
    eligible = false;
    changed();
    expect(cancel).not.toHaveBeenCalled();
    nativeReceipt.resolve({ task: { state: 'running' } });
    await run;
    runner.dispose();
  });

  it('checks predecessor eligibility again after waiting for retry readiness', async () => {
    const { runner } = setup();
    const ready = Promise.withResolvers<void>();
    native.withHostActionConnectionReady.mockImplementation(async (_plugin, _route, run) => {
      await ready.promise;
      return run();
    });
    let eligible = true;
    const run = runner.runAction(first, { retryOf: 'prior', retryCurrent: () => eligible });
    eligible = false;
    ready.resolve();
    await expect(run).rejects.toThrow('This action is no longer available for the current target.');
    expect(native.retryAction).not.toHaveBeenCalled();
    runner.dispose();
  });

  it('keeps item authority armed after dispatching a retry', async () => {
    const { runner, current, changed } = setup();
    const nativeReceipt = Promise.withResolvers<Record<string, unknown>>();
    const nativeStarted = nextNativeDispatch();
    const cancel = vi.fn();
    native.retryAction.mockReturnValue(Object.assign(nativeReceipt.promise, { cancel }));
    const run = runner.runAction(first, { retryOf: 'prior', retryCurrent: () => true });
    await nativeStarted;
    current.mockReturnValue(false);
    changed();
    await expect(run).rejects.toThrow(
      'The page, connection or selection changed after the action was sent. Check Activity to see whether it ran.',
    );
    expect(cancel).toHaveBeenCalledTimes(1);
    nativeReceipt.resolve({ task: { state: 'running' } });
    runner.dispose();
  });

  it('withdraws an extension demand while native consent is pending', async () => {
    const { runner } = setup();
    const demand = new AbortController();
    const pending = Promise.withResolvers<Record<string, unknown>>();
    const started = nextNativeDispatch();
    const cancel = vi.fn();
    const release = vi.fn();
    native.startResourceAction.mockReturnValue(Object.assign(pending.promise, { cancel }));
    const run = runner.runAction(first, { signal: demand.signal, release });
    await started;
    demand.abort();
    await expect(run).rejects.toThrow('The action was cancelled.');
    expect(cancel).toHaveBeenCalledTimes(1);
    expect(release).toHaveBeenCalledTimes(1);
    pending.resolve({ task: { state: 'running' } });
    runner.dispose();
  });

  it.each(['dismiss', 'withdraw'] as const)(
    'preserves caller demand for a visible read until %s',
    async (close) => {
      const { runner, changed } = setup();
      const demand = new AbortController();
      const release = vi.fn(() => {
        demand.abort();
      });
      native.callHostAction.mockResolvedValue(output);
      await runner.runAction(item({ outputSchema: { type: 'object' } }), {
        current: () => !demand.signal.aborted,
        signal: demand.signal,
        release,
      });
      changed();
      const result = runner.getSnapshot();
      expect(result).toMatchObject({ kind: 'result', facts: [['count', '18446744073709551615']] });
      expect(release).not.toHaveBeenCalled();
      if (close === 'withdraw') {
        demand.abort();
      } else if (result?.kind === 'result') {
        result.dismiss();
      }

      expect(runner.getSnapshot()).toBeNull();
      expect(release).toHaveBeenCalledTimes(1);
      runner.dispose();
    },
  );

  it('runs extension authorization after input and rechecks the target after authorization awaits', async () => {
    const { runner } = setup();
    const approved = Promise.withResolvers<boolean>();
    const started = Promise.withResolvers<void>();
    let live = true;
    const authorize = vi.fn(async () => {
      started.resolve();
      return approved.promise;
    });
    const run = runner.runAction(first, { current: () => live, authorize });
    await started.promise;
    live = false;
    approved.resolve(true);
    await expect(run).rejects.toThrow();
    expect(native.startResourceAction).not.toHaveBeenCalled();
    runner.dispose();
  });

  it('keeps unary demand cancellation armed until async authorization finishes', async () => {
    const { runner } = setup();
    const demand = new AbortController();
    const approval = Promise.withResolvers<boolean>();
    const authorizing = Promise.withResolvers<AbortSignal>();
    const dispatched = vi.fn();
    native.callHostAction.mockImplementation(async ({ signal, authorize, current }) => {
      authorizing.resolve(signal);
      const allowed = await authorize();
      signal.throwIfAborted();
      if (allowed && current()) {
        dispatched();
      }

      return output;
    });
    const run = runner.runAction(item(), {
      signal: demand.signal,
      authorize: async () => approval.promise,
    });
    const signal = await authorizing.promise;
    demand.abort();
    expect(signal.aborted).toBe(true);
    approval.resolve(true);
    await expect(run).rejects.toThrow('The action was cancelled.');
    expect(dispatched).not.toHaveBeenCalled();
    expect(runner.getSnapshot()).toBeNull();
    runner.dispose();
  });

  it('retiring extension demand closes the parameter form without starting authorization', async () => {
    const { runner } = setup();
    const demand = new AbortController();
    const authorize = vi.fn();
    const action = item({ effect: 'write', paramsSchema: { type: 'object' } });
    const run = runner.runAction(action, { signal: demand.signal, authorize });
    expect(runner.getSnapshot()).toMatchObject({ kind: 'parameters' });
    demand.abort(new Error('private reason'));
    await expect(run).rejects.toThrow('The action was cancelled.');
    expect(runner.getSnapshot()).toBeNull();
    expect(authorize).not.toHaveBeenCalled();
    runner.dispose();
  });

  it('refuses delete as busy without replacing or sending another action draft', async () => {
    const { runner } = setup();
    const execute = vi.fn();
    const deletion = item({ id: HOST_DELETE_ENTRY, effect: 'destructive' });
    const run = runner.runAction(
      item({ paramsSchema: { type: 'object', properties: { mode: { type: 'string' } } } }),
    );
    const draft = runner.getSnapshot();
    try {
      await expect(
        runner
          .runDelete(deletion, {
            request: { route, targets: [{ reference }] },
            current: () => true,
            execute,
          })
          .catch(parseAppError),
      ).resolves.toMatchObject({
        type: ErrorTypes.RESOURCE_LIMIT,
        status: 429,
        code: 'RESOURCE_LIMIT',
        notDispatched: true,
      });
      expect(runner.getSnapshot()).toBe(draft);
      expect(execute).not.toHaveBeenCalled();
      expect(native.callHostAction).not.toHaveBeenCalled();
      if (draft?.kind !== 'parameters') {
        throw new Error('Missing parameter form');
      }

      draft.submit(input);
      await run;
      expect(native.callHostAction).toHaveBeenCalledWith(
        expect.objectContaining({ request: expect.objectContaining({ input }) }),
      );
    } finally {
      runner.dispose();
      await run.catch(() => undefined);
    }
  });

  it('refuses delete as busy while another action awaits its native result', async () => {
    const { runner } = setup();
    const execute = vi.fn();
    const deletion = item({ id: HOST_DELETE_ENTRY, effect: 'destructive' });
    const started = Promise.withResolvers<void>();
    const answer = Promise.withResolvers<Value>();
    native.callHostAction.mockImplementation(async () => {
      started.resolve();
      return answer.promise;
    });
    const run = runner.runAction(item());
    await started.promise;
    const running = runner.getSnapshot();
    try {
      await expect(
        runner
          .runDelete(deletion, {
            request: { route, targets: [{ reference }] },
            current: () => true,
            execute,
          })
          .catch(parseAppError),
      ).resolves.toMatchObject({
        type: ErrorTypes.RESOURCE_LIMIT,
        status: 429,
        code: 'RESOURCE_LIMIT',
        notDispatched: true,
      });
      expect(runner.getSnapshot()).toBe(running);
      expect(execute).not.toHaveBeenCalled();
      expect(native.callHostAction).toHaveBeenCalledTimes(1);
    } finally {
      answer.resolve(empty);
      try {
        await run;
      } finally {
        runner.dispose();
      }
    }
  });

  it('keeps reserved delete out of the generic action lanes and binds its adapter to the window', async () => {
    const { runner, current, changed } = setup();
    const deletion = item({ id: HOST_DELETE_ENTRY, effect: 'destructive' });
    await expect(runner.runAction(deletion)).rejects.toThrow();
    expect(native.startResourceAction).not.toHaveBeenCalled();
    const receipt: DeleteBatchResult = {
      record: {
        id: 'deleted',
        revision: 1,
        kind: 'task',
        severity: 'info',
        source: {},
        createdAt: '',
        updatedAt: '',
        presentation: { title: 'Delete item' },
        visibility: { collapsed: false, toastDismissed: false, read: false },
      },
      outcomes: [{ target: { reference }, status: 'accepted', reference }],
    };
    const pending = Promise.withResolvers<DeleteBatchResult>();
    const started = Promise.withResolvers<void>();
    const invalidated = vi.fn();
    const execute = vi.fn(
      async ({
        current: live,
        watch,
      }: {
        current: () => boolean;
        watch: (changed: () => void) => () => void;
      }) => {
        const stop = watch(() => {
          if (!live()) {
            invalidated();
          }
        });
        started.resolve();
        try {
          return await pending.promise;
        } finally {
          stop();
        }
      },
    );
    await expect(
      runner
        .runDelete(deletion, {
          request: { route, targets: [{ reference: { ...reference, incarnation: 'birth-2' } }] },
          current: () => true,
          execute,
        })
        .catch(parseAppError),
    ).resolves.toMatchObject({
      type: ErrorTypes.RESOURCE_RESET_REQUIRED,
      status: 409,
      code: 'RESET_REQUIRED',
      notDispatched: true,
    });
    expect(execute).not.toHaveBeenCalled();
    const run = runner.runDelete(deletion, {
      request: { route, targets: [{ reference }] },
      current: () => true,
      execute,
    });
    await started.promise;
    current.mockReturnValue(false);
    changed();
    expect(invalidated).toHaveBeenCalledTimes(1);
    pending.resolve(receipt);
    await expect(run).resolves.toBe(receipt);
    runner.dispose();
  });
});

describe('a form belongs to the object, not to one version of it', () => {
  const taint: Partial<ActionDescriptor> = {
    effect: 'destructive',
    paramsSchema: { type: 'object', properties: { mode: { type: 'string' } } },
  };
  const formOf = (runner: ReturnType<typeof setup>['runner']) => {
    const dialog = runner.getSnapshot();
    if (dialog?.kind !== 'parameters') {
      throw new Error('Missing parameter form');
    }

    return dialog;
  };

  /** A page that says what the object is now. Each version is a new item, as the store projects one. */
  function followed(action: ActionItemV1) {
    let seen: Followed | undefined = action;
    const { changed, ...window } = setup();
    return {
      ...window,
      follow: () => seen,
      see(next: typeof seen) {
        seen = next;
        changed();
      },
    };
  }

  it.each([
    ['the page says so', true],
    ['the form is submitted', false],
  ] as const)(
    'keeps the form and sends nothing when its connection was made again, noticed when %s',
    async (_name, told) => {
      generation.mockReturnValue(1);
      const action = item(taint);
      const { runner } = setup();
      let notify = (): void => undefined;
      // The page of the row is of the connection as it was: a connection made again ends it.
      const run = runner.runAction(action, {
        current: () => generation() === 1,
        follow: () => action,
        watch: (changed) => {
          notify = changed;
          return () => undefined;
        },
      });
      const id = formOf(runner).id;

      generation.mockReturnValue(2);
      if (told) {
        notify();
      } else {
        formOf(runner).submit(input);
      }

      const said = 'The connection changed. Open the action again.';
      expect(formOf(runner)).toMatchObject({ id, blocked: said });
      formOf(runner).submit(input);
      expect(formOf(runner)).toMatchObject({ id, blocked: said });
      expect(native.startResourceAction).not.toHaveBeenCalled();
      formOf(runner).dismiss();
      await expect(run).rejects.toThrow('The action was cancelled.');
    },
  );

  it('offers to open a lapsed form again once the action can be, and fills the new one with what was typed', async () => {
    generation.mockReturnValue(1);
    const action = item(taint);
    const { runner } = setup();
    let notify = (): void => undefined;
    let live = true;
    const second: Array<Promise<void>> = [];
    // No page stands yet that has the object.
    const none = places.stand(() => undefined);
    const run = runner.runAction(action, {
      current: () => live,
      watch: (changed) => {
        notify = changed;
        return () => undefined;
      },
      stays: () => true,
    });
    const id = formOf(runner).id;

    live = false;
    notify();
    expect(formOf(runner)).toMatchObject({ id, blocked: 'This page changed.', again: null });

    // A page that stands later is asked without a word from the place the form was opened in.
    const stop = places.stand(() => () => (typed) => {
      second.push(runner.runAction(action, { draft: typed }));
    });
    const typed = { mode: 'kept' } as unknown as Typed;
    formOf(runner).again?.(typed);

    await expect(run).rejects.toThrow('The action was cancelled.');
    await vi.waitFor(() => {
      expect(formOf(runner).id).not.toBe(id);
    });
    expect(formOf(runner)).toMatchObject({ draft: typed, blocked: undefined });
    expect(formOf(runner).again).toBeUndefined();
    expect(native.startResourceAction).not.toHaveBeenCalled();
    formOf(runner).dismiss();
    await expect(second[0]).rejects.toThrow('The action was cancelled.');
    none();
    stop();
  });

  it('keeps the form through many versions and sends the descriptor of the newest one', async () => {
    const action = item(taint);
    const { runner, follow, see } = followed(action);
    const run = runner.runAction(action, { follow });
    const form = formOf(runner);
    for (let version = 0; version < 20; version++) {
      see({ ...action });
    }

    expect(formOf(runner)).toMatchObject({ id: form.id, blocked: undefined });
    formOf(runner).submit(input);
    await run;
    expect(native.startResourceAction.mock.calls[0]?.[0]).toMatchObject({
      request: { reference, input },
    });
  });

  it.each([
    [
      'replaced',
      'replaced',
      'This resource was replaced by another one with the same name. Close this form and open the action on the new one.',
    ],
    ['gone', 'gone', 'This resource is no longer here. It was deleted, or it left this view.'],
    [
      'no longer offering the action',
      'withdrawn',
      'This action is no longer offered for this resource.',
    ],
  ] as const)(
    'keeps the form, says so and sends nothing when the object is %s',
    async (_name, seen, message) => {
      const action = item(taint);
      const { runner, follow, see } = followed(action);
      const run = runner.runAction(action, { follow });
      see(seen);
      expect(formOf(runner).blocked).toBe(message);
      formOf(runner).submit(input);
      expect(formOf(runner).blocked).toBe(message);
      expect(native.startResourceAction).not.toHaveBeenCalled();
      formOf(runner).dismiss();
      await expect(run).rejects.toThrow('The action was cancelled.');
    },
  );

  it('says why the newest version does not offer the action, and offers it again when a later one does', async () => {
    const action = item(taint);
    const { runner, follow, see } = followed(action);
    const run = runner.runAction(action, { follow });
    see({ ...action, disabledReason: 'The node is draining.' });
    expect(formOf(runner).blocked).toBe('This action is no longer offered: The node is draining.');
    see({ ...action });
    expect(formOf(runner).blocked).toBeUndefined();
    formOf(runner).submit(input);
    await run;
    expect(native.startResourceAction).toHaveBeenCalledOnce();
  });

  it('takes a submit pressed while the object was being read as soon as it can be told', async () => {
    const action = item(taint);
    const { runner, follow, see } = followed(action);
    const run = runner.runAction(action, { follow });
    see(undefined);
    formOf(runner).submit(input);
    expect(formOf(runner).blocked).toBe('Waiting for the resource to be read again.');
    expect(native.startResourceAction).not.toHaveBeenCalled();
    see({ ...action });
    await run;
    expect(native.startResourceAction.mock.calls[0]?.[0]).toMatchObject({ request: { input } });
  });

  it('sends nothing when the input was edited after a submit that waits', async () => {
    const action = item(taint);
    const { runner, follow, see } = followed(action);
    const run = runner.runAction(action, { follow });
    see(undefined);
    formOf(runner).submit(input);
    formOf(runner).edit();
    expect(formOf(runner).blocked).toBeUndefined();
    see({ ...action });
    expect(native.startResourceAction).not.toHaveBeenCalled();
    formOf(runner).dismiss();
    await expect(run).rejects.toThrow('The action was cancelled.');
  });

  it('shows the newest revision of a revision-bound action and sends the one that was shown', async () => {
    const action = {
      ...item({ effect: 'write', paramsSchema: revisionSchema }),
      expectedSourceRevision: '1',
    };
    const { runner, follow, see } = followed(action);
    const run = runner.runAction(action, { follow });
    see({ ...action, expectedSourceRevision: '2' });
    expect(formOf(runner).item.expectedSourceRevision).toBe('2');
    formOf(runner).submit({
      kind: 'map',
      value: { expectedSourceRevision: { kind: 'string', value: '2' } },
    });
    await run;
    expect(native.startResourceAction.mock.calls[0]?.[0]).toMatchObject({
      request: { input: { value: { expectedSourceRevision: { value: '2' } } } },
    });
  });

  it.each([
    ['a new version', 'version'],
    ['a version that no longer offers the action', 'withdrawn'],
    ['an unread moment', 'unread'],
  ] as const)('does not withdraw a sent call for %s of the object', async (_name, change) => {
    const action = item(taint);
    const { runner, follow, see } = followed(action);
    const admission = Promise.withResolvers<{ id: string }>();
    const cancel = vi.fn();
    native.startResourceAction.mockReturnValue(Object.assign(admission.promise, { cancel }));
    const sent = nextNativeDispatch();
    const run = runner.runAction(action, { follow, input });
    await sent;
    see(change === 'version' ? { ...action } : change === 'withdrawn' ? 'withdrawn' : undefined);
    admission.resolve({ id: 'tracked' });
    await run;
    expect(cancel).not.toHaveBeenCalled();
    expect(runner.getSnapshot()).toBeNull();
  });

  it.each([
    [
      'replaced',
      'replaced',
      taint,
      'This resource was replaced by another one with the same name, so the action was cancelled. Nothing was sent, unless you had just approved it: then check Activity.',
    ],
    [
      'gone',
      'gone',
      taint,
      'This resource is no longer here, so the action was cancelled. Nothing was sent, unless you had just approved it: then check Activity.',
    ],
    [
      'replaced, with no question asked',
      'replaced',
      { effect: 'write' },
      'The resource was replaced after the action was sent. Check Activity to see whether it ran.',
    ],
  ] as const)(
    'withdraws an unanswered call when the object is %s, and says what became of it',
    async (_name, seen, overrides, message) => {
      const action = item(overrides);
      const { runner, follow, see } = followed(action);
      const admission = Promise.withResolvers<{ id: string }>();
      const cancel = vi.fn();
      native.startResourceAction.mockReturnValue(Object.assign(admission.promise, { cancel }));
      const sent = nextNativeDispatch();
      const run = runner.runAction(action, { follow, input });
      await sent;
      await Promise.resolve();
      see(seen);
      await expect(run).rejects.toThrow(message);
      expect(cancel).toHaveBeenCalledOnce();
    },
  );

  it('says that nothing was sent when the place is left while the question is unanswered', async () => {
    const action = item(taint);
    const { runner, changed } = setup();
    let here = true;
    const admission = Promise.withResolvers<{ id: string }>();
    native.startResourceAction.mockReturnValue(
      Object.assign(admission.promise, { cancel: vi.fn() }),
    );
    const sent = nextNativeDispatch();
    const run = runner.runAction(action, { current: () => here, input });
    await sent;
    here = false;
    changed();
    await expect(run).rejects.toThrow(
      'The page, connection or selection changed, so the action was cancelled. Nothing was sent, unless you had just approved it: then check Activity.',
    );
  });

  it('says the same of a write on a borrowed connection, which the host asks about whatever it declares', async () => {
    const action = item({ scope: 'connection', effect: 'write', connectionOwner: 'owner' });
    const { runner, changed } = setup();
    let here = true;
    const admission = Promise.withResolvers<{ id: string }>();
    native.startResourceAction.mockReturnValue(
      Object.assign(admission.promise, { cancel: vi.fn() }),
    );
    const sent = nextNativeDispatch();
    const run = runner.runAction(action, { current: () => here, input });
    await sent;
    here = false;
    changed();
    await expect(run).rejects.toThrow('Nothing was sent, unless you had just approved it');
  });
});

describe('what the host asks is asked in the window', () => {
  const question = { id: 'q-1', title: 'Restart item?', label: 'Restart' };
  const restart = item({
    id: 'restart',
    label: 'Restart',
    effect: 'write',
    confirmation: { title: 'Restart?', label: 'Restart' },
  });
  const record = { id: 'tracked' };
  const declined = () =>
    Object.assign(new Error('The request was not approved.'), {
      code: 'DECLINED',
      title: 'Declined',
      status: 499,
    });
  /** The runtime's part, tested there: a lane that answers the question puts it to the approval it was given, and runs on a yes. */
  const asked = async <T>(approval: HostRuntime.Approval | undefined, result: T): Promise<T> => {
    if (approval === undefined || (approval.reviewed !== true && !(await approval.ask(question)))) {
      throw declined();
    }

    return result;
  };

  const host = () => {
    const ran = vi.fn();
    native.startResourceAction.mockImplementation(
      async (_request, observe: (value: unknown) => void, approval: HostRuntime.Approval) => {
        await asked(approval, record);
        ran();
        observe(record);
        return record;
      },
    );
    return ran;
  };

  const open = (runner: ReturnType<typeof setup>['runner']) => {
    const dialog = runner.getSnapshot();
    if (dialog?.kind !== 'question') {
      throw new Error('No question');
    }

    return dialog;
  };

  const shown = async (runner: ReturnType<typeof setup>['runner']) => {
    await vi.waitFor(() => {
      expect(runner.getSnapshot()).toMatchObject({ kind: 'question' });
    });
    return open(runner);
  };

  it('says that the run waits on the host only once the question has its yes', async () => {
    let end: () => void = () => undefined;
    native.startResourceAction.mockImplementation(
      async (_request, observe: (value: unknown) => void, approval: HostRuntime.Approval) => {
        await asked(approval, record);
        await new Promise<void>((resolve) => {
          end = resolve;
        });
        observe(record);
        return record;
      },
    );
    const { runner } = setup();
    const run = runner.runAction(restart);
    const dialog = await shown(runner);
    expect(runner.pending(restart)).toBe(false);
    dialog.answer(true);
    await vi.waitFor(() => {
      expect(runner.pending(restart)).toBe(true);
    });
    end();
    await run;
    expect(runner.getPending()).toBeUndefined();
  });

  it('shows the question over what it is on, and runs once the person says yes', async () => {
    const ran = host();
    const { runner } = setup();
    const run = runner.runAction(restart);
    const dialog = await shown(runner);
    expect(dialog).toMatchObject({ question, blocked: undefined, about: { items: [restart] } });
    expect(ran).not.toHaveBeenCalled();
    dialog.answer(true);
    await run;
    expect(ran).toHaveBeenCalledOnce();
    expect(runner.getSnapshot()).toBeNull();
    runner.dispose();
  });

  it('is quiet when the person says no', async () => {
    const ran = host();
    const { runner } = setup();
    const run = runner.runAction(restart);
    (await shown(runner)).dismiss();
    await expect(run).rejects.toThrow('The request was not approved.');
    expect(ran).not.toHaveBeenCalled();
    expect(runner.getSnapshot()).toBeNull();
    runner.dispose();
  });

  it("takes the press of the form's own button for the yes, and no parameters that code filled", async () => {
    const ran = host();
    const { runner } = setup();
    const scale = item({
      id: 'scale',
      effect: 'write',
      paramsSchema: { type: 'object', properties: { mode: { type: 'string' } } },
    });
    const run = runner.runAction(scale);
    const form = runner.getSnapshot();
    if (form?.kind !== 'parameters') {
      throw new Error('Missing form');
    }

    form.submit(input);
    await run;
    expect(ran).toHaveBeenCalledOnce();

    // A sheet with nothing to fill shows what would happen, and its button is no yes: the question follows.
    const preview = runner.runAction(
      item({
        id: 'drain',
        effect: 'write',
        preview: 'dryRun',
        paramsSchema: { type: 'object', additionalProperties: false },
      }),
      { preview: true },
    );
    const sheet = runner.getSnapshot();
    if (sheet?.kind !== 'parameters') {
      throw new Error('Missing preview sheet');
    }

    sheet.submit({ kind: 'map', value: {} });
    (await shown(runner)).dismiss();
    await expect(preview).rejects.toThrow('The request was not approved.');
    expect(ran).toHaveBeenCalledOnce();

    const filled = runner.runAction(scale, { input });
    (await shown(runner)).dismiss();
    await expect(filled).rejects.toThrow('The request was not approved.');
    expect(ran).toHaveBeenCalledOnce();
    runner.dispose();
  });

  it.each([
    [
      'the object is gone',
      'gone',
      'This resource is no longer here. It was deleted, or it left this view.',
    ],
    [
      'another object took its name',
      'replaced',
      'This resource was replaced by another one with the same name. Close this form and open the action on the new one.',
    ],
    [
      'the action is offered no longer',
      'withdrawn',
      'This action is no longer offered for this resource.',
    ],
  ] as const)('keeps the question with its button off where %s', async (_name, seen, said) => {
    const ran = host();
    const { runner, changed } = setup();
    let now: Followed = restart;
    const run = runner.runAction(restart, { follow: () => now });
    await shown(runner);
    now = seen;
    changed();
    expect(open(runner).blocked).toBe(said);
    open(runner).answer(true);
    expect(open(runner).blocked).toBe(said);
    open(runner).dismiss();
    await expect(run).rejects.toThrow('The request was not approved.');
    expect(ran).not.toHaveBeenCalled();
    runner.dispose();
  });

  it.each([
    ['the page is left', 'This page changed.'],
    ['the connection is lost', 'Connection lost. Nothing was sent.'],
  ] as const)('keeps the question with its button off where %s', async (name, said) => {
    const ran = host();
    let lost = (): void => undefined;
    native.watchHostActionReadiness.mockImplementation(
      (_plugin, _route, invalidated: () => void) => {
        lost = invalidated;
        return () => undefined;
      },
    );
    const { runner, changed } = setup();
    let here = true;
    const run = runner.runAction(restart, { current: () => here, follow: () => restart });
    await shown(runner);
    if (name === 'the page is left') {
      here = false;
      changed();
    } else {
      lost();
    }

    expect(open(runner).blocked).toBe(said);
    open(runner).answer(true);
    open(runner).dismiss();
    await expect(run).rejects.toThrow('The request was not approved.');
    expect(ran).not.toHaveBeenCalled();
    runner.dispose();
  });

  it('stays answerable through a new version of the object, which is no other object', async () => {
    const ran = host();
    const { runner, changed } = setup();
    let now: Followed = restart;
    const run = runner.runAction(restart, { follow: () => now });
    await shown(runner);
    now = { ...restart };
    changed();
    expect(open(runner).blocked).toBeUndefined();
    open(runner).answer(true);
    await run;
    expect(ran).toHaveBeenCalledOnce();
    runner.dispose();
  });

  it('asks once for a batch, and names every target of it', async () => {
    const { runner } = setup();
    const receipt = { id: 'activity-parent', task: { state: 'running' } };
    native.runBulkAction.mockImplementation(
      async (
        _plugin,
        _request,
        observe: (value: unknown) => void,
        approval: HostRuntime.Approval,
      ) => {
        await asked(approval, receipt);
        observe(receipt);
        return receipt;
      },
    );
    const action = item({ effect: 'destructive', bulk: true });
    const of = (id: string): ActionItemV1 => ({
      ...action,
      ref: {
        ...action.ref,
        target: { ...target, reference: { ...reference, address: { ...reference.address, id } } },
      },
    });
    const run = runner.runBulk([of('a'), of('b')]);
    const dialog = await shown(runner);
    expect(dialog.about.items.map(({ ref }) => ref.target.reference?.address.id)).toEqual([
      'a',
      'b',
    ]);
    dialog.answer(true);
    await expect(run).resolves.toBe(receipt);
    expect(native.runBulkAction).toHaveBeenCalledOnce();
    runner.dispose();
  });

  it('puts the question of a delete to the person who chose it', async () => {
    const { runner } = setup();
    const receipt = { record: { id: 'deleted' }, outcomes: [] } as unknown as DeleteBatchResult;
    const deletion = item({ id: HOST_DELETE_ENTRY, effect: 'destructive' });
    const other = { ...reference, address: { ...reference.address, id: 'other' } };
    const run = runner.runDelete(deletion, {
      request: { route, targets: [{ reference }, { reference: other }] },
      current: () => true,
      execute: async ({ approval }) => asked(approval, receipt),
    });
    const dialog = await shown(runner);
    // The delete's own connection is followed while it is asked.
    const lost = native.watchHostActionReadiness.mock.lastCall?.[2] as () => void;
    lost();
    expect(runner.getSnapshot()).toMatchObject({ blocked: 'Connection lost. Nothing was sent.' });
    // Every target of the batch is what it is about: its names and its places.
    expect(dialog.about.items.map(({ ref }) => ref.target.reference)).toEqual([reference, other]);
    open(runner).dismiss();
    await expect(run).rejects.toThrow('The request was not approved.');
    expect(runner.getSnapshot()).toBeNull();
    runner.dispose();
  });
});

describe('a question that expired while the person thought', () => {
  it("is put again with the host's new one, and its answer is the one that runs", async () => {
    const { runner } = setup();
    const questions = [
      { id: 'q-1', title: 'Restart item?', label: 'Restart' },
      { id: 'q-2', title: 'Restart item?', label: 'Restart' },
    ];
    const ran = vi.fn();
    native.startResourceAction.mockImplementation(
      async (_request, observe: (value: unknown) => void, approval: HostRuntime.Approval) => {
        for (const question of questions) {
          expect(await approval.ask(question)).toBe(true);
        }

        ran();
        observe({ id: 'tracked' });
        return { id: 'tracked' };
      },
    );
    const run = runner.runAction(
      item({
        id: 'restart',
        effect: 'write',
        confirmation: { title: 'Restart?', label: 'Restart' },
      }),
    );
    for (const question of questions) {
      await vi.waitFor(() => {
        expect(runner.getSnapshot()).toMatchObject({ kind: 'question', question });
      });
      expect(ran).not.toHaveBeenCalled();
      const dialog = runner.getSnapshot();
      if (dialog?.kind === 'question') {
        dialog.answer(true);
      }
    }

    await run;
    expect(ran).toHaveBeenCalledOnce();
    expect(runner.getSnapshot()).toBeNull();
    runner.dispose();
  });
});

describe('the question of a run that a page made', () => {
  const question = { id: 'q-1', title: 'Delete item?', label: 'Delete', destructive: true };
  const asked = item({ id: 'delete', effect: 'destructive' });
  const at = (signal = new AbortController().signal, stands: () => boolean = () => true) => ({
    stands,
    watch: () => () => undefined,
    signal,
  });

  it("is put like the window's own, and answers the person's word", async () => {
    const { runner } = setup();
    for (const yes of [true, false]) {
      const answer = runner.askPage(asked, question, at());
      await vi.waitFor(() => {
        expect(runner.getSnapshot()).toMatchObject({
          kind: 'question',
          question,
          about: { items: [asked] },
        });
      });
      const dialog = runner.getSnapshot();
      if (dialog?.kind === 'question') {
        dialog.answer(yes);
      }

      await expect(answer).resolves.toBe(yes);
      expect(runner.getSnapshot()).toBeNull();
      expect(runner.busy()).toBe(false);
    }

    runner.dispose();
  });

  it('cannot be approved once the connection that it is about is lost', async () => {
    let lost = (): void => undefined;
    native.watchHostActionReadiness.mockImplementation(
      (_plugin, _route, invalidated: () => void) => {
        lost = invalidated;
        return () => undefined;
      },
    );
    const { runner } = setup();
    const answer = runner.askPage(asked, question, at());
    await vi.waitFor(() => {
      expect(runner.getSnapshot()).toMatchObject({ kind: 'question' });
    });
    lost();
    expect(runner.getSnapshot()).toMatchObject({ blocked: 'Connection lost. Nothing was sent.' });
    const dialog = runner.getSnapshot();
    if (dialog?.kind === 'question') {
      dialog.dismiss();
    }

    await expect(answer).resolves.toBe(false);
    runner.dispose();
  });

  it("is a no where the page's call ends first, and is not put at all for a page that is gone", async () => {
    const { runner } = setup();
    const call = new AbortController();
    const answer = runner.askPage(asked, question, at(call.signal));
    await vi.waitFor(() => {
      expect(runner.getSnapshot()).toMatchObject({ kind: 'question' });
    });
    call.abort();
    await expect(answer).resolves.toBe(false);
    expect(runner.getSnapshot()).toBeNull();

    await expect(
      runner.askPage(
        asked,
        question,
        at(undefined, () => false),
      ),
    ).resolves.toBe(false);
    expect(runner.getSnapshot()).toBeNull();
    runner.dispose();
  });
});

describe('the delete dialog of the app, open before the host has read what goes with it', () => {
  const question = {
    id: 'q-1',
    title: 'Delete item?',
    label: 'Delete',
    message: 'This cannot be undone.',
    destructive: true,
  };
  const deletion = item({ id: HOST_DELETE_ENTRY, effect: 'destructive' });
  const receipt = { record: { id: 'deleted' }, outcomes: [] } as unknown as DeleteBatchResult;

  /** A delete whose host asks only when the test says, and what became of the question. */
  function started() {
    let lost = (): void => undefined;
    native.watchHostActionReadiness.mockImplementation(
      (_plugin, _route, invalidated: () => void) => {
        lost = invalidated;
        return () => undefined;
      },
    );
    const read = Promise.withResolvers<
      typeof question & {
        dependents?: string;
        typedName?: string;
        warning?: string;
        apart?: boolean;
      }
    >();
    const yes = vi.fn();
    const { runner } = setup(true);
    const run = runner.runDelete(deletion, {
      request: { route, targets: [{ reference }] },
      current: () => true,
      execute: async ({ approval, current, watch }) => {
        // As the delete on the wire: withdrawn while the host has it, its receipt says that nothing was sent.
        const withdrawn = Promise.withResolvers<never>();
        const unwatch = watch?.(() => {
          if (!current()) {
            withdrawn.reject(
              Object.assign(new Error('Closed'), {
                type: 'omniview:resource/reset-required',
                code: 'RESET_REQUIRED',
                status: 409,
                title: 'Delete question closed',
                detail: 'Closed.',
                recovery: 'restartQuery',
                notDispatched: true,
              }),
            );
          }
        });
        try {
          yes(
            await Promise.race([
              withdrawn.promise,
              read.promise.then(async (asked) => approval.ask(asked)),
            ]),
          );
          return receipt;
        } finally {
          unwatch?.();
        }
      },
    });
    const open = () => {
      const dialog = runner.getSnapshot();
      if (dialog?.kind !== 'question') {
        throw new Error('No question');
      }

      return dialog;
    };

    const shown = async () => {
      await vi.waitFor(() => {
        expect(runner.getSnapshot()).toMatchObject({ kind: 'question' });
      });
      return open();
    };

    return {
      runner,
      run,
      read,
      yes,
      open,
      shown,
      lose: () => {
        lost();
      },
    };
  }

  it('is there at once, and a yes given early runs when the question brings nothing new', async () => {
    const { runner, run, read, yes, open, shown } = started();
    expect(await shown()).toMatchObject({
      reading: true,
      pressed: false,
      about: { items: [{ ref: { target: { reference } } }] },
    });
    open().answer(true);
    expect(open()).toMatchObject({ reading: true, pressed: true });
    expect(yes).not.toHaveBeenCalled();
    read.resolve(question);
    await expect(run).resolves.toBe(receipt);
    expect(yes).toHaveBeenCalledExactlyOnceWith(true);
    expect(runner.getSnapshot()).toBeNull();
    runner.dispose();
  });

  // What depends on an object is said to a person who waits for it, and asks nothing of one who did not: a workload always has some.
  it('runs an early yes whatever depends on the object', async () => {
    const { runner, run, read, yes, shown } = started();
    (await shown()).answer(true);
    read.resolve({ ...question, dependents: '3 items depend on it.' });
    await run;
    expect(yes).toHaveBeenCalledExactlyOnceWith(true);
    expect(runner.getSnapshot()).toBeNull();
    runner.dispose();
  });

  it.each([
    ['a warning the host marks', { warning: 'A finalizer keeps it.' }],
    ['a name to type that was not asked', { typedName: 'item' }],
  ])('asks again where the question shows %s', async (_name, more) => {
    const { runner, run, read, yes, open, shown } = started();
    (await shown()).answer(true);
    read.resolve({ ...question, ...more });
    await vi.waitFor(() => {
      expect(open()).toMatchObject({
        question: more,
        pressed: false,
        notice: 'This was not known when you pressed Delete.',
      });
    });
    expect(yes).not.toHaveBeenCalled();
    open().answer(true, 'item');
    await run;
    expect(yes).toHaveBeenCalledExactlyOnceWith(true);
    runner.dispose();
  });

  it('takes the typed word given early for the one the question asks', async () => {
    const { runner, run, read, yes, shown } = started();
    (await shown()).answer(true, 'item');
    read.resolve({ ...question, typedName: 'item' });
    await run;
    expect(yes).toHaveBeenCalledExactlyOnceWith(true);
    runner.dispose();
  });

  it('sends an early yes only once the window it was given in shows again', async () => {
    const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
    const { runner, run, read, yes, shown } = started();
    (await shown()).answer(true);
    hidden.mockReturnValue(true);
    read.resolve(question);
    // The question is here and the dialog's part is loaded: what is left to do takes a few turns.
    for (let turn = 0; turn < 20; turn++) {
      await Promise.resolve();
    }

    expect(yes).not.toHaveBeenCalled();
    hidden.mockReturnValue(false);
    document.dispatchEvent(new Event('visibilitychange'));
    await run;
    expect(yes).toHaveBeenCalledExactlyOnceWith(true);
    hidden.mockRestore();
    runner.dispose();
  });

  it('waits for the host no longer than a question lives, withdraws the delete and says that nothing was sent', async () => {
    const { runner, run, read, yes, open, shown } = started();
    const ended = expect(run).rejects.toMatchObject({
      detail: 'No answer. Nothing was sent.',
      notDispatched: true,
    });
    await shown();
    vi.useFakeTimers();
    try {
      open().answer(true);
      await vi.advanceTimersByTimeAsync(119_999);
      expect(open()).toMatchObject({ pressed: true, blocked: undefined });
      await vi.advanceTimersByTimeAsync(1);
      await ended;
    } finally {
      vi.useRealTimers();
    }

    read.resolve(question);
    expect(yes).not.toHaveBeenCalled();
    expect(runner.getSnapshot()).toBeNull();
    runner.dispose();
  });

  it('forgets an early yes when the connection is lost, and says so at once', async () => {
    const { runner, run, read, yes, open, shown, lose } = started();
    (await shown()).answer(true);
    lose();
    expect(open()).toMatchObject({ pressed: false, blocked: 'Connection lost. Nothing was sent.' });
    read.resolve(question);
    await vi.waitFor(() => {
      expect(open()).toMatchObject({ question, blocked: 'Connection lost. Nothing was sent.' });
    });
    open().answer(true);
    expect(yes).not.toHaveBeenCalled();
    open().dismiss();
    await run;
    expect(yes).toHaveBeenCalledExactlyOnceWith(false);
    runner.dispose();
  });

  it.each([
    ['before', false],
    ['after', true],
  ])(
    'withdraws the delete when the person cancels %s a yes, before the host asks',
    async (_name, pressed) => {
      const { runner, run, read, yes, shown } = started();
      const ended = expect(run).rejects.toMatchObject({ code: 'DECLINED', notDispatched: true });
      const dialog = await shown();
      if (pressed) {
        dialog.answer(true);
      }

      dialog.dismiss();
      expect(runner.getSnapshot()).toBeNull();
      await ended;
      read.resolve(question);
      expect(yes).not.toHaveBeenCalled();
      runner.dispose();
    },
  );

  it.each([
    ['nobody pressed', false],
    ['pressed early', true],
  ])(
    'takes its dialog away where the host asks in its own window (%s), and sends at once',
    async (_name, pressed) => {
      const { runner, run, read, yes, shown } = started();
      const dialog = await shown();
      if (pressed) {
        dialog.answer(true);
      }

      read.resolve({ ...question, apart: true });
      await expect(run).resolves.toBe(receipt);
      expect(yes).toHaveBeenCalledExactlyOnceWith(true);
      expect(runner.getSnapshot()).toBeNull();
      runner.dispose();
    },
  );

  it('takes another delete once a yes is given, though the first still waits for its receipt', async () => {
    const { runner } = setup(true);
    const first = Promise.withResolvers<DeleteBatchResult>();
    const slow = runner.runDelete(deletion, {
      request: { route, targets: [{ reference }] },
      current: () => true,
      execute: async ({ approval }) => {
        await approval.ask(question);
        return first.promise;
      },
    });
    await vi.waitFor(() => {
      expect(runner.getSnapshot()).toMatchObject({ kind: 'question', question });
    });
    const dialog = runner.getSnapshot();
    if (dialog?.kind === 'question') {
      dialog.answer(true);
    }

    await vi.waitFor(() => {
      expect(runner.busy()).toBe(false);
    });
    await expect(
      runner.runDelete(deletion, {
        request: { route, targets: [{ reference }] },
        current: () => true,
        execute: async () => receipt,
      }),
    ).resolves.toBe(receipt);
    first.resolve(receipt);
    await expect(slow).resolves.toBe(receipt);
    runner.dispose();
  });

  it('is over as soon as the person cancels, though the host never answers', async () => {
    const { runner } = setup(true);
    const run = runner.runDelete(deletion, {
      request: { route, targets: [{ reference }] },
      current: () => true,
      execute: async () => new Promise<DeleteBatchResult>(() => undefined),
    });
    const ended = expect(run).rejects.toMatchObject({ code: 'DECLINED', notDispatched: true });
    await vi.waitFor(() => {
      expect(runner.getSnapshot()).toMatchObject({ kind: 'question' });
    });
    const dialog = runner.getSnapshot();
    if (dialog?.kind === 'question') {
      dialog.dismiss();
    }

    await ended;
    expect(runner.busy()).toBe(false);
    runner.dispose();
  });

  it('goes when the run ends with no question, and is not drawn for a page served to a browser', async () => {
    const { runner } = setup(true);
    const ends = Promise.withResolvers<DeleteBatchResult>();
    const run = runner.runDelete(deletion, {
      request: { route, targets: [{ reference }] },
      current: () => true,
      execute: async () => ends.promise,
    });
    await vi.waitFor(() => {
      expect(runner.getSnapshot()).toMatchObject({ kind: 'question' });
    });
    ends.resolve(receipt);
    await run;
    expect(runner.getSnapshot()).toBeNull();

    runner.dispose();

    const served = setup().runner;
    const inBrowser = Promise.withResolvers<DeleteBatchResult>();
    const later = served.runDelete(deletion, {
      request: { route, targets: [{ reference }] },
      current: () => true,
      execute: async () => inBrowser.promise,
    });
    expect(served.getSnapshot()).toBeNull();
    inBrowser.resolve(receipt);
    await later;
    served.dispose();
  });
});

describe('a form whose write can be refused', () => {
  type Told = ActivityRecordLike;
  const record = (
    state: 'running' | 'succeeded' | 'failed' | 'cancelled' | 'unknown',
    presentation: Partial<Told['presentation']> = {},
    id = 'r1',
    refused?: boolean,
  ): Told => ({
    id,
    kind: 'task',
    severity: 'info',
    createdAt: '2026-12-26T00:00:00Z',
    source: {},
    visibility: { read: false },
    presentation: { title: 'Scale', ...presentation },
    task: { state, cancellation: 'unsupported' },
    ...(refused === undefined ? {} : { refused }),
  });
  const feedOf = () => {
    let records: readonly Told[] = [];
    const listeners = new Set<() => void>();
    let error: string | undefined;
    const runs: Runs = {
      getSnapshot: () => records,
      getError: () => error,
      subscribe: (listener) => {
        listeners.add(listener);
        return () => listeners.delete(listener);
      },
    };
    return {
      runs,
      listeners,
      lose: (said: string) => {
        error = said;
        for (const listener of listeners) {
          listener();
        }
      },
      tell: (next: Told) => {
        records = [next];
        for (const listener of listeners) {
          listener();
        }
      },
    };
  };

  const scale = item({
    effect: 'write',
    paramsSchema: {
      type: 'object',
      additionalProperties: false,
      properties: { replicas: { type: 'integer' } },
    },
  });
  const five: Value = { kind: 'map', value: { replicas: { kind: 'int64', value: '5' } } };
  const form = (runner: ReturnType<typeof setup>['runner']) => {
    const dialog = runner.getSnapshot();
    if (dialog?.kind !== 'parameters') {
      throw new Error('No form');
    }

    return dialog;
  };

  const settle = async () => {
    for (let turn = 0; turn < 10; turn++) {
      await Promise.resolve();
    }
  };

  it('stays, sending, until the run answers; a refusal leaves it with the reason, and it can be sent again', async () => {
    const feed = feedOf();
    const { runner } = setup(false, feed.runs);
    native.startResourceAction
      .mockResolvedValueOnce(record('running'))
      .mockResolvedValueOnce(record('succeeded', {}, 'r2'));
    const run = runner.runAction(scale);
    form(runner).submit(five);
    await vi.waitFor(() => {
      expect(native.startResourceAction).toHaveBeenCalledOnce();
    });
    await settle();
    expect(form(runner).sending).toBe(true);
    feed.tell(
      record(
        'failed',
        { message: 'exceeded quota: shop-quota, limited: count/items=4' },
        'r1',
        true,
      ),
    );
    await vi.waitFor(() => {
      expect(form(runner).sending).toBeFalsy();
    });
    expect(form(runner).failure).toBe('exceeded quota: shop-quota, limited: count/items=4');
    expect(runner.getPending()).toBeUndefined();
    expect(feed.listeners.size).toBe(0);

    form(runner).submit(five);
    await run;
    expect(native.startResourceAction).toHaveBeenCalledTimes(2);
    expect(runner.getSnapshot()).toBeNull();
    runner.dispose();
  });

  // The run's own notice says how it ended, from its record. A dialog beside it could only contradict it: a known failure told as unknown, or an unknown one as failed.
  it.each([
    [
      'the provider refused after work was reported, as a drain whose cordon was forbidden',
      record('failed', { message: 'The cluster refused this request.' }),
    ],
    [
      'failed with no refusal said, as a rate limit',
      record('failed', { message: 'The request exceeded a rate limit.' }),
    ],
    ['ended with an unknown outcome', record('unknown')],
  ] as const)('closes a form whose run %s, with no dialog of its own', async (_case, next) => {
    const feed = feedOf();
    const unheard = vi.fn();
    const { runner } = setup(false, feed.runs, unheard);
    for (const atAdmission of [false, true]) {
      native.startResourceAction.mockResolvedValueOnce(atAdmission ? next : record('running'));
      const run = runner.runAction(scale);
      form(runner).submit(five);
      if (!atAdmission) {
        await vi.waitFor(() => {
          expect(feed.listeners.size).toBe(1);
        });
        feed.tell(next);
      }

      await run;
      expect(runner.getSnapshot()).toBeNull();
      feed.tell(record('running'));
    }

    expect(native.startResourceAction).toHaveBeenCalledTimes(2);
    expect(unheard).not.toHaveBeenCalled();
    runner.dispose();
  });

  it('closes at once on a server that answered with the admission', async () => {
    const feed = feedOf();
    const { runner } = setup(false, feed.runs);
    native.startResourceAction.mockResolvedValueOnce(record('succeeded'));
    const run = runner.runAction(scale);
    form(runner).submit(five);
    await run;
    expect(runner.getSnapshot()).toBeNull();
    expect(feed.listeners.size).toBe(0);
    runner.dispose();
  });

  it.each([
    [
      'counts its work',
      record('running', { progress: { kind: 'units', current: '0', total: '9', unit: 'items' } }),
    ],
    ['was stopped', record('cancelled')],
  ] as const)('closes when the run %s', async (_case, next) => {
    const feed = feedOf();
    const { runner } = setup(false, feed.runs);
    native.startResourceAction.mockResolvedValueOnce(record('running'));
    const run = runner.runAction(scale);
    form(runner).submit(five);
    await vi.waitFor(() => {
      expect(feed.listeners.size).toBe(1);
    });
    feed.tell(next);
    await run;
    expect(runner.getSnapshot()).toBeNull();
    runner.dispose();
  });

  it('waits for the answer of a single write however long it takes, and closes when the window can no longer hear it', async () => {
    vi.useFakeTimers();
    try {
      const feed = feedOf();
      const unheard = vi.fn();
      const { runner } = setup(false, feed.runs, unheard);
      native.startResourceAction.mockResolvedValueOnce(record('running'));
      const run = runner.runAction(scale);
      form(runner).submit(five);
      await vi.advanceTimersByTimeAsync(10 * HOLD_MS);
      expect(form(runner).sending).toBe(true);
      feed.lose('Activity is not available.');
      await run;
      expect(runner.getSnapshot()).toBeNull();
      // No notice can come from a record that cannot be read: the window says it itself, naming the run.
      expect(unheard).toHaveBeenCalledExactlyOnceWith(expect.stringContaining('Inspect'));
      runner.dispose();
    } finally {
      vi.useRealTimers();
    }
  });

  it('closes a while after a run that streams and says neither, and when the person closes it, leaving the run alone', async () => {
    vi.useFakeTimers();
    try {
      for (const close of ['wait', 'person'] as const) {
        const feed = feedOf();
        const { runner } = setup(false, feed.runs);
        const cancel = vi.fn();
        native.startResourceAction.mockReturnValueOnce(
          Object.assign(Promise.resolve(record('running')), { cancel }),
        );
        const run = runner.runAction({
          ...scale,
          descriptor: { ...scale.descriptor, streaming: true },
        });
        form(runner).submit(five);
        await vi.advanceTimersByTimeAsync(0);
        expect(form(runner).sending).toBe(true);
        if (close === 'wait') {
          await vi.advanceTimersByTimeAsync(HOLD_MS);
        } else {
          form(runner).dismiss();
        }

        await run;
        expect(runner.getSnapshot()).toBeNull();
        expect(cancel).not.toHaveBeenCalled();
        expect(feed.listeners.size).toBe(0);
        runner.dispose();
      }
    } finally {
      vi.useRealTimers();
    }
  });
});

describe('a Cancel of a run on chosen objects', () => {
  const replace = item({
    id: 'replace',
    scope: 'connection',
    effect: 'destructive',
    connectionOwner: 'owner',
    accepts: { types: ['fixture/item'], selection: 'many' },
  });
  const stopped = 'Cancelled. Nothing more is written.';
  const untold =
    'Cancelled, but Omniview did not answer: it is not known what was written. Look in Activity.';
  type Answer = { readonly message?: string; readonly sent?: readonly string[] };

  /** A press whose call the test answers, as the host does. */
  async function pressed() {
    const call = Promise.withResolvers<Answer>();
    const cancel = vi.fn(() => {
      call.reject(new Error('context canceled'));
    });
    native.PlanAction.mockReturnValue(Object.assign(call.promise, { cancel }));
    const { runner } = setup(true);
    const run = runner
      .runAction(replace, { planned: [reference], current: () => true })
      .catch((error: unknown) => error);
    await vi.waitFor(() => {
      expect(native.PlanAction).toHaveBeenCalledOnce();
    });
    const dismiss = () => {
      runner.getSnapshot()?.dismiss();
    };

    return { runner, run, call, cancel, dismiss };
  }

  beforeEach(() => {
    native.StopPlan.mockResolvedValue({ value: { kind: 'bool', value: true } });
  });

  it('asks the host to stop, keeps the call, and closes quietly where nothing was sent', async () => {
    for (const end of ['answered', 'refused'] as const) {
      native.PlanAction.mockReset();
      native.StopPlan.mockClear();
      const { runner, run, call, cancel, dismiss } = await pressed();
      dismiss();
      expect(native.StopPlan.mock.calls).toEqual([
        ['fixture', native.PlanAction.mock.calls[0]?.[2]],
      ]);
      expect(runner.getSnapshot()).toMatchObject({ kind: 'planning', stopping: true });
      expect(cancel).not.toHaveBeenCalled();
      if (end === 'answered') {
        call.resolve({});
      } else {
        call.reject(
          new Error(
            JSON.stringify({
              type: ErrorTypes.RESOURCE_CONFLICT,
              status: 409,
              code: 'CONFLICT',
              title: 'It changed',
              detail: 'It changed.',
              recovery: 'none',
              notDispatched: true,
            }),
          ),
        );
      }

      await run;
      expect(runner.getSnapshot()).toBeNull();
      runner.dispose();
    }
  });

  it('shows what was written where something was sent', async () => {
    const { runner, run, call, dismiss } = await pressed();
    dismiss();
    call.resolve({
      sent: ['Item a: /spec/off: false -> true', 'Item b: not known whether it was written.'],
    });
    await run;
    expect(runner.getSnapshot()).toMatchObject({
      kind: 'result',
      message: stopped,
      text: 'Item a: /spec/off: false -> true\nItem b: not known whether it was written.',
    });
    runner.dispose();
  });

  it('says which write is under way, as the host tells the window that pressed, and listens no longer once the run ended', async () => {
    const { runner, run, call, dismiss } = await pressed();
    const token = native.PlanAction.mock.calls[0]?.[2] as string;
    const tell = (data: unknown) => {
      for (const told of listening.get('action/plan-progress') ?? []) {
        told({ data });
      }
    };

    tell({ token: 'another', writing: 9, of: 9 });
    expect(runner.getSnapshot()).toMatchObject({ kind: 'planning', writing: undefined });
    tell({ token, writing: 4, of: 10 });
    expect(runner.getSnapshot()).toMatchObject({ kind: 'planning', writing: { at: 4, of: 10 } });
    // Asked again about what is left.
    tell({ token, writing: 0, of: 0 });
    expect(runner.getSnapshot()).toMatchObject({ kind: 'planning', writing: undefined });
    dismiss();
    tell({ token, writing: 5, of: 10 });
    expect(runner.getSnapshot()).toMatchObject({ kind: 'planning', stopping: true });
    call.resolve({});
    await run;
    expect(listening.get('action/plan-progress')?.size).toBe(0);
    expect(runner.getSnapshot()).toBeNull();
    runner.dispose();
  });

  it('keeps the form of a run on chosen objects while it is planned, takes a refused field back into it, and gives way once the host asks', async () => {
    const limit = item({
      ...replace.descriptor,
      paramsSchema: { type: 'object', properties: { mode: { type: 'string' } } },
    });
    const calls = [Promise.withResolvers<Answer>(), Promise.withResolvers<Answer>()];
    for (const call of calls) {
      native.PlanAction.mockReturnValueOnce(Object.assign(call.promise, { cancel: vi.fn() }));
    }

    const { runner } = setup(true);
    const run = runner.runAction(limit, {
      planned: [reference, { ...reference, address: { ...reference.address, id: 'other' } }],
      current: () => true,
    });
    const typed = { mode: 'lots' };
    const send = async () => {
      await vi.waitFor(() => {
        expect(runner.getSnapshot()).toMatchObject({ kind: 'parameters' });
        expect(runner.getSnapshot()).not.toHaveProperty('sending', true);
      });
      const form = runner.getSnapshot();
      if (form?.kind !== 'parameters') {
        throw new Error('no form');
      }

      // The form is about the chosen objects, as the status of the run is.
      expect(form.about.items.map((one) => one.ref.target.reference?.address.id)).toEqual([
        'item',
        'other',
      ]);
      form.keep(typed);
      form.submit({ kind: 'map', value: { mode: { kind: 'string', value: 'lots' } } });
    };

    await send();
    await vi.waitFor(() => {
      expect(native.PlanAction).toHaveBeenCalledOnce();
    });
    expect(runner.getSnapshot()).toMatchObject({ kind: 'parameters', sending: true, stops: true });
    calls[0].reject(
      new Error(
        JSON.stringify({
          type: ErrorTypes.RESOURCE_CONFLICT,
          status: 400,
          code: 'INVALID_REQUEST',
          title: 'It could not be planned',
          detail: 'No.',
          recovery: 'none',
          fields: { '/mode': 'Write a number.' },
        }),
      ),
    );
    await vi.waitFor(() => {
      expect(runner.getSnapshot()).toMatchObject({
        kind: 'parameters',
        refused: { draft: typed, fields: { '/mode': 'Write a number.' } },
      });
    });
    await send();
    await vi.waitFor(() => {
      expect(native.PlanAction).toHaveBeenCalledTimes(2);
    });
    for (const told of listening.get('action/plan-progress') ?? []) {
      told({ data: { token: native.PlanAction.mock.calls[1]?.[2] as string, writing: 0, of: 0 } });
    }

    expect(runner.getSnapshot()).toMatchObject({ kind: 'planning', stopping: false });
    calls[1].resolve({});
    await run;
    expect(runner.getSnapshot()).toBeNull();
    runner.dispose();
  });

  it('goes back to the form, with what was typed and the sentence, where the plan would not hold however often it was asked', async () => {
    const limit = item({
      ...replace.descriptor,
      paramsSchema: { type: 'object', properties: { mode: { type: 'string' } } },
    });
    const calls = [Promise.withResolvers<Answer>(), Promise.withResolvers<Answer>()];
    for (const call of calls) {
      native.PlanAction.mockReturnValueOnce(Object.assign(call.promise, { cancel: vi.fn() }));
    }

    const { runner } = setup(true);
    const run = runner.runAction(limit, { planned: [reference], current: () => true });
    const typed = { mode: 'lots' };
    const send = async () => {
      await vi.waitFor(() => {
        expect(runner.getSnapshot()).toMatchObject({ kind: 'parameters' });
      });
      const form = runner.getSnapshot();
      if (form?.kind === 'parameters') {
        form.keep(typed);
        form.submit({ kind: 'map', value: { mode: { kind: 'string', value: 'lots' } } });
      }
    };

    await send();
    await vi.waitFor(() => {
      expect(native.PlanAction).toHaveBeenCalledOnce();
    });
    for (const told of listening.get('action/plan-progress') ?? []) {
      told({ data: { token: native.PlanAction.mock.calls[0]?.[2] as string, writing: 0, of: 0 } });
    }

    calls[0].reject(
      new Error(
        JSON.stringify({
          type: ErrorTypes.RESOURCE_CONFLICT,
          status: 409,
          code: 'CONFLICT',
          title: 'It changed',
          detail: 'It changed while you were asked. Nothing was written.',
          recovery: 'none',
          notDispatched: true,
        }),
      ),
    );
    await vi.waitFor(() => {
      expect(runner.getSnapshot()).toMatchObject({
        kind: 'parameters',
        draft: typed,
        failure: expect.stringContaining('It changed while you were asked.') as string,
      });
    });
    await send();
    await vi.waitFor(() => {
      expect(native.PlanAction).toHaveBeenCalledTimes(2);
    });
    expect(runner.getSnapshot()).toMatchObject({
      kind: 'parameters',
      sending: true,
      failure: undefined,
    });
    calls[1].resolve({});
    await run;
    expect(runner.getSnapshot()).toBeNull();
    runner.dispose();
  });

  it('is about the one chosen object in every one of its dialogs, not about the action alone', async () => {
    const limit = item({
      ...replace.descriptor,
      paramsSchema: { type: 'object', properties: { mode: { type: 'string' } } },
    });
    native.PlanAction.mockReturnValue(
      Object.assign(Promise.withResolvers<Answer>().promise, { cancel: vi.fn() }),
    );
    const { runner } = setup(true);
    const bare = {
      ...limit,
      ref: { ...limit.ref, target: { ...limit.ref.target, reference: undefined } },
    };
    void runner
      .runAction(bare, { planned: [reference], current: () => true })
      .catch(() => undefined);
    const about = () => runner.getSnapshot()?.about.items.map((one) => one.ref.target.reference);
    await vi.waitFor(() => {
      expect(runner.getSnapshot()).toMatchObject({ kind: 'parameters' });
    });
    expect(about()).toEqual([reference]);
    const form = runner.getSnapshot();
    if (form?.kind === 'parameters') {
      form.submit({ kind: 'map', value: {} });
    }

    await vi.waitFor(() => {
      expect(native.PlanAction).toHaveBeenCalledOnce();
    });
    expect(about()).toEqual([reference]);
    runner.dispose();
  });

  it('has the host read what stands in the chosen objects for a form that names paths, and says of each such field where it cannot', async () => {
    const limit = item({
      ...replace.descriptor,
      paramsSchema: {
        type: 'object',
        properties: { cpu: { type: 'string', path: '/spec/cpu' }, note: { type: 'string' } },
      },
    });
    const stands = { kind: 'map', value: { fields: { kind: 'map', value: {} } } };
    native.PlannedForm.mockReturnValueOnce(
      Object.assign(Promise.resolve({ value: stands }), { cancel: vi.fn() }),
    );
    const { runner } = setup(true);
    const other = { ...reference, address: { ...reference.address, id: 'other' } };
    void runner
      .runAction(limit, { planned: [reference, other], current: () => true })
      .catch(() => undefined);
    await vi.waitFor(() => {
      expect(runner.getSnapshot()).toMatchObject({ kind: 'parameters', state: { host: true } });
    });
    const form = runner.getSnapshot();
    if (form?.kind !== 'parameters' || form.state === undefined) {
      throw new Error('no form');
    }

    await expect(form.state.read(new AbortController().signal)).resolves.toBe(stands);
    expect(native.PlannedForm.mock.calls).toEqual([
      [
        'fixture',
        expect.objectContaining({
          action: limit.ref.action,
          expectedDescriptor: limit.descriptor,
          chosen: [reference, other],
        }),
      ],
    ]);
    const refused = Promise.reject(new Error('no loan'));
    refused.catch(() => undefined);
    native.PlannedForm.mockReturnValueOnce(Object.assign(refused, { cancel: vi.fn() }));
    await expect(form.state.read(new AbortController().signal)).resolves.toEqual({
      kind: 'map',
      value: {
        fields: {
          kind: 'map',
          value: { cpu: { kind: 'map', value: { stands: { kind: 'string', value: 'unknown' } } } },
        },
      },
    });
    runner.dispose();
  });

  it('closes the form with the sentence that names a chosen object which is gone', async () => {
    const limit = item({
      ...replace.descriptor,
      paramsSchema: { type: 'object', properties: { mode: { type: 'string' } } },
    });
    const call = Promise.withResolvers<Answer>();
    native.PlanAction.mockReturnValue(Object.assign(call.promise, { cancel: vi.fn() }));
    const { runner } = setup(true);
    const run = runner
      .runAction(limit, { planned: [reference], current: () => true })
      .catch((error: unknown) => error);
    await vi.waitFor(() => {
      expect(runner.getSnapshot()).toMatchObject({ kind: 'parameters' });
    });
    const form = runner.getSnapshot();
    if (form?.kind === 'parameters') {
      form.submit({ kind: 'map', value: { mode: { kind: 'string', value: 'lots' } } });
    }

    await vi.waitFor(() => {
      expect(native.PlanAction).toHaveBeenCalledOnce();
    });
    call.reject(
      new Error(
        JSON.stringify({
          type: ErrorTypes.RESOURCE_NOT_FOUND,
          status: 404,
          code: 'NOT_FOUND',
          title: 'Nothing was written',
          detail: 'Item a is gone, or another one is in its place. Choose it again.',
          recovery: 'none',
          notDispatched: true,
        }),
      ),
    );
    await run;
    expect(runner.getSnapshot()).toMatchObject({
      kind: 'failure',
      message:
        'Nothing was written: Item a is gone, or another one is in its place. Choose it again.',
    });
    runner.dispose();
  });

  it('says that it waits for the yes once the host asks, apart from working the plan out and from writing', async () => {
    const { runner, run, call } = await pressed();
    const tell = (writing: number, of: number) => {
      for (const told of listening.get('action/plan-progress') ?? []) {
        told({ data: { token: native.PlanAction.mock.calls[0]?.[2] as string, writing, of } });
      }
    };

    expect(runner.getSnapshot()).toMatchObject({ kind: 'planning', asked: false });
    tell(0, 0);
    expect(runner.getSnapshot()).toMatchObject({
      kind: 'planning',
      asked: true,
      writing: undefined,
    });
    tell(1, 2);
    expect(runner.getSnapshot()).toMatchObject({
      kind: 'planning',
      asked: false,
      writing: { at: 1, of: 2 },
    });
    call.resolve({});
    await run;
    runner.dispose();
  });

  it('takes a second press for the first', async () => {
    const { runner, run, call, dismiss } = await pressed();
    dismiss();
    dismiss();
    expect(native.StopPlan).toHaveBeenCalledOnce();
    call.resolve({});
    await run;
    runner.dispose();
  });

  it('says that the outcome is not known where the connection to the host is lost', async () => {
    const { runner, run, call, dismiss } = await pressed();
    dismiss();
    call.reject(new Error('the connection was lost'));
    await run;
    expect(runner.getSnapshot()).toMatchObject({ kind: 'failure', message: untold });
    runner.dispose();
  });

  it('withdraws the call at once where the stop is refused or lost, so that nothing more is written', async () => {
    native.StopPlan.mockRejectedValue(new Error('refused'));
    const { runner, run, cancel, dismiss } = await pressed();
    dismiss();
    await run;
    expect(cancel).toHaveBeenCalledOnce();
    expect(runner.getSnapshot()).toMatchObject({ kind: 'failure', message: untold });
    runner.dispose();
  });

  it('waits a few seconds for the host and no longer, and then withdraws the call', async () => {
    vi.useFakeTimers();
    try {
      const { runner, run, cancel, dismiss } = await pressed();
      dismiss();
      await vi.advanceTimersByTimeAsync(4_999);
      expect(runner.getSnapshot()?.kind).toBe('planning');
      await vi.advanceTimersByTimeAsync(1);
      await run;
      expect(cancel).toHaveBeenCalledOnce();
      expect(runner.getSnapshot()).toMatchObject({ kind: 'failure', message: untold });
      runner.dispose();
    } finally {
      vi.useRealTimers();
    }
  });

  it('withdraws the call of a window that closes, before and after a Cancel, and says nothing', async () => {
    vi.useFakeTimers();
    try {
      for (const cancelled of [false, true]) {
        native.PlanAction.mockReset();
        const { runner, run, cancel, dismiss } = await pressed();
        if (cancelled) {
          dismiss();
        }

        runner.dispose();
        await run;
        expect(cancel).toHaveBeenCalledOnce();
        expect(runner.getSnapshot()).toBeNull();
        expect(vi.getTimerCount()).toBe(0);
      }
    } finally {
      vi.useRealTimers();
    }
  });
});
