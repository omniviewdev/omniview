import type { ActionSnapshot } from '@omniviewdev/runtime';
import type { ActionDescriptor, Value } from '@omniviewdev/runtime/ui/v2';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createActionRunner, triggerAction } from './run';
import type { ActionStore } from './store';
import type { ActionItemV1 } from './types';

const native = vi.hoisted(() => ({
  callHostAction: vi.fn(),
  startResourceAction: vi.fn(),
  StreamAction: vi.fn(),
  AttachStreamAction: vi.fn(),
  ListenStreamAction: vi.fn(),
  CancelStreamAction: vi.fn(),
}));
vi.mock('@omniviewdev/runtime', async (original) => ({ ...await original<object>(), ...native }));

const empty: Value = { kind: 'null' };
const input: Value = { kind: 'map', value: { mode: { kind: 'string', value: 'selected' } } };
const output: Value = { kind: 'map', value: { count: { kind: 'uint64', value: '18446744073709551615' } } };
const reference = {
  address: { provider: 'fixture', authority: 'realm', type: 'fixture/item', scope: [], id: 'item' },
  incarnation: 'birth-1',
};
const route = { connection: 'work' };
const target = { pluginID: 'fixture', route, reference };

function item(overrides: Partial<ActionDescriptor> = {}): ActionItemV1 {
  const descriptor: ActionDescriptor = {
    id: 'inspect', label: 'Inspect', description: '', icon: '', scope: 'instance',
    streaming: false, effect: 'read', ...overrides,
  };
  return { ref: { target, action: descriptor.id }, descriptor };
}

function deferred<T>() {
  let resolve!: (value: T) => void;
  let reject!: (error: unknown) => void;
  const promise = new Promise<T>((done, fail) => { resolve = done; reject = fail; });
  return { resolve, reject, promise };
}

function setup() {
  const listeners = new Set<() => void>();
  const current = vi.fn(() => true);
  const store: ActionStore = {
    current, retain: vi.fn(), invalidate: vi.fn(), items: vi.fn(), snapshot: vi.fn(), dispose: vi.fn(),
    subscribe: listener => { listeners.add(listener); return () => listeners.delete(listener); },
  };
  const runner = createActionRunner(store);
  return { runner, current, changed: () => { for (const listener of listeners) listener(); } };
}

beforeEach(() => {
  vi.resetAllMocks();
  native.callHostAction.mockResolvedValue(empty);
  native.startResourceAction.mockResolvedValue({ id: 'tracked' });
  native.CancelStreamAction.mockResolvedValue(undefined);
});

describe('window action runner', () => {
  it('never opens a form for a disabled item or stale context', async () => {
    const { runner } = setup();
    const action = item({ paramsSchema: { type: 'object', properties: { mode: { type: 'string' } } } });
    await expect(runner.runAction({ ...action, disabledReason: 'provider words' })).rejects.toThrow();
    expect(runner.getSnapshot()).toMatchObject({ kind: 'failure' });
    await expect(runner.runAction(action, { current: () => false })).rejects.toThrow();
    expect(runner.getSnapshot()).toMatchObject({ kind: 'failure' });
    expect(native.callHostAction).not.toHaveBeenCalled();
    runner.dispose();
  });

  it('rechecks the live target when a form submits, without sending its draft', async () => {
    const { runner } = setup();
    let live = true;
    const run = runner.runAction(item({ paramsSchema: { type: 'object', properties: { mode: { type: 'string' } } } }), {
      current: () => live,
    });
    const form = runner.getSnapshot();
    expect(form?.kind).toBe('parameters');
    if (form?.kind !== 'parameters') throw new Error('Missing parameter form');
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
    if (form?.kind !== 'parameters') throw new Error('Missing parameter form');
    current.mockReturnValue(false);
    changed();
    await expect(run).rejects.toThrow();
    form.submit(input);
    expect(native.callHostAction).not.toHaveBeenCalled();
    expect(runner.getSnapshot()).toMatchObject({ kind: 'failure' });
    runner.dispose();
  });

  it.each(['write', 'destructive'] as const)('sends %s through tracked host admission, with exact metadata and no local approval', async effect => {
    const { runner } = setup();
    const action = item({ effect, confirmation: { title: 'Apply changes?', label: 'Apply' } });
    const run = runner.runAction(action, { input });
    expect(runner.getSnapshot()).not.toMatchObject({ kind: 'parameters' });
    await run;
    const sent = native.startResourceAction.mock.calls[0][0];
    expect(sent).toEqual({
      pluginID: 'fixture', presentation: { title: 'Inspect' },
      request: { route, action: 'inspect', input, reference, expectedDescriptor: action.descriptor },
    });
    expect(sent.request.expectedDescriptor).toBe(action.descriptor);
    expect(native.callHostAction).not.toHaveBeenCalled();
    expect(native.StreamAction).not.toHaveBeenCalled();
    expect(runner.getSnapshot()).toBeNull();
    runner.dispose();
  });

  it('runs a targetless open-ui action once using closed empty parameters', async () => {
    const { runner } = setup();
    const descriptor = item({ scope: 'plugin', effect: 'open-ui', paramsSchema: { type: 'object', additionalProperties: false } }).descriptor;
    const pluginRoute = { connection: '' };
    await runner.runAction({ ref: { target: { pluginID: 'fixture', route: pluginRoute }, action: descriptor.id }, descriptor });
    expect(native.callHostAction).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({
      pluginID: 'fixture', request: { route: pluginRoute, action: descriptor.id, input: { kind: 'map', value: {} }, expectedDescriptor: descriptor },
    }));
    expect(runner.getSnapshot()).toMatchObject({ kind: 'result', text: undefined });
    runner.dispose();
  });

  it('shows an exact bounded caller result, drops it when the target is stale, and shares nothing across windows', async () => {
    const { runner, current, changed } = setup();
    const second = setup().runner;
    native.callHostAction.mockResolvedValue(output);
    await runner.runAction(item({ outputSchema: { type: 'object' } }));
    expect(runner.getSnapshot()).toMatchObject({ kind: 'result', text: '{"count":18446744073709551615}' });
    expect(second.getSnapshot()).toBeNull();
    current.mockReturnValue(false);
    changed();
    expect(runner.getSnapshot()).toBeNull();
    native.callHostAction.mockResolvedValue({ kind: 'map', value: { text: { kind: 'string', value: 'x'.repeat(10_000) } } });
    await second.runAction(item({ outputSchema: { type: 'object' } }));
    expect(second.getSnapshot()).toMatchObject({ kind: 'result', text: undefined });
    runner.dispose();
    second.dispose();
  });

  it('never displays an undeclared or confirmation-gated read answer', async () => {
    const { runner } = setup();
    native.callHostAction.mockResolvedValue(output);
    await runner.runAction(item());
    expect(runner.getSnapshot()).toMatchObject({ kind: 'result', text: undefined });
    await runner.runAction(item({ outputSchema: { type: 'object' }, confirmation: { title: 'Reveal?', label: 'Reveal' } }));
    expect(runner.getSnapshot()).toMatchObject({ kind: 'result', text: undefined });
    runner.dispose();
  });

  it('rejects with only fixed words and presents them, even through a void event handler', async () => {
    const { runner } = setup();
    const secret = new Error('raw provider input');
    native.callHostAction.mockRejectedValue(secret);
    const action = item();
    await expect(runner.runAction(action)).rejects.toThrow('The action could not be completed.');
    expect(runner.getSnapshot()).toMatchObject({ kind: 'failure', message: 'The action could not be completed.' });
    triggerAction(runner, action);
    await vi.waitFor(() => expect(runner.getSnapshot()).toMatchObject({ kind: 'failure', message: 'The action could not be completed.' }));
    expect(native.callHostAction).toHaveBeenCalledTimes(2);
    runner.dispose();
  });

  it('subscribes before attaching and releases the handle after a terminal snapshot', async () => {
    const { runner } = setup();
    const initial = deferred<ActionSnapshot>();
    const listening = deferred<(snapshot: ActionSnapshot) => void>();
    const stop = vi.fn();
    native.StreamAction.mockResolvedValue('owner-handle');
    native.ListenStreamAction.mockImplementation((_handle, callback) => { listening.resolve(callback); return stop; });
    native.AttachStreamAction.mockReturnValue(initial.promise);
    const action = item({ streaming: true, outputSchema: { type: 'object' } });
    const run = runner.runAction(action);
    const receive = await listening.promise;
    expect(native.ListenStreamAction.mock.invocationCallOrder[0]).toBeLessThan(native.AttachStreamAction.mock.invocationCallOrder[0]);
    receive({ sequence: 2, terminal: true, event: { type: 'complete', data: output } });
    initial.resolve({ sequence: 1, terminal: false, event: { type: 'ready' } });
    await run;
    expect(runner.getSnapshot()).toMatchObject({ kind: 'result', text: '{"count":18446744073709551615}' });
    expect(native.StreamAction).toHaveBeenCalledExactlyOnceWith('fixture', { route, action: 'inspect', input: empty, reference, expectedDescriptor: action.descriptor });
    expect(stop).toHaveBeenCalledTimes(1);
    expect(native.CancelStreamAction).toHaveBeenCalledExactlyOnceWith('owner-handle');
    runner.dispose();
  });

  it('reports lost observation without exposing snapshot errors or launching again', async () => {
    const { runner } = setup();
    const stop = vi.fn();
    native.StreamAction.mockResolvedValue('owner-handle');
    native.ListenStreamAction.mockReturnValue(stop);
    native.AttachStreamAction.mockRejectedValue(new Error('attach details'));
    await expect(runner.runAction(item({ streaming: true }))).rejects.toThrow('The action outcome is unknown.');
    expect(runner.getSnapshot()).toMatchObject({ kind: 'failure', message: 'The action outcome is unknown.' });
    expect(native.StreamAction).toHaveBeenCalledTimes(1);
    expect(stop).toHaveBeenCalledTimes(1);
    runner.dispose();
  });

  it('releases a handle that arrives after disposal without attaching or publishing it', async () => {
    const { runner } = setup();
    const opening = deferred<string>();
    native.StreamAction.mockReturnValue(opening.promise);
    const run = runner.runAction(item({ streaming: true }));
    runner.dispose();
    await expect(run).rejects.toThrow();
    opening.resolve('late-handle');
    await opening.promise;
    expect(native.CancelStreamAction).toHaveBeenCalledExactlyOnceWith('late-handle');
    expect(native.AttachStreamAction).not.toHaveBeenCalled();
    expect(runner.getSnapshot()).toBeNull();
  });
});
