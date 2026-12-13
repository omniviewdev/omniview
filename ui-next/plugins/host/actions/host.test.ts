import { setImmediate as nextTurn } from 'node:timers/promises';
import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { afterEach, expect, it, vi } from 'vitest';
import { createTabsStore, type Route } from '../../../shell';
import { acme } from '../../testing';
import { connection, connectionStore, pluginSource } from '../homeTesting';
import { createActionHost, type ActionPagePlace } from './host';
import type { ActionItemV1, ActionTargetV1 } from './types';

const nativeList = vi.hoisted(() => vi.fn());
const nativeRetry = vi.hoisted(() => vi.fn());
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async original => ({
  ...await original<Record<string, unknown>>(),
  GetActions: nativeList,
  retryAction: nativeRetry,
  withHostActionConnectionReady: async (_plugin: string, _route: unknown, dispatch: () => Promise<unknown>) => dispatch(),
  watchHostActionReadiness: () => () => undefined,
}));

const owner = { id: 'acme', name: 'Acme', phase: 'ready', generation: 'first', contribution: acme() } as const;
const north = connection(owner.id, 'north', 'North');
const south = connection(owner.id, 'south', 'South');
const widget: NonNullable<ActionTargetV1['typeTarget']> = { provider: 'acme', authority: 'native', type: 'widgets', scope: [] };
const pluginTarget: ActionTargetV1 = { pluginID: owner.id, route: { connection: '' } };
const stops: Array<() => void> = [];

afterEach(() => {
  for (const stop of stops.splice(0).reverse()) {
    stop();
  }
});

function descriptor(id: string, scope: ActionDescriptor['scope']): ActionDescriptor {
  return { id, scope, label: id, description: '', icon: '', streaming: false, effect: 'write' };
}

function windowHost(contributors?: Parameters<typeof createActionHost>[0]['contributors']) {
  const plugins = pluginSource([owner]);
  const connections = connectionStore([north, south]);
  const tabs = createTabsStore({ contributions: { describe: () => undefined, availability: () => ({ state: 'available' }) } });
  const requests: Array<{ pluginID: string; connection: string; type: string; resolve: (list: readonly ActionDescriptor[]) => void }> = [];
  const actions = createActionHost({ plugins, connections, tabs, contributors, load: async (pluginID, route, type) => {
    const { promise, resolve } = Promise.withResolvers<readonly ActionDescriptor[]>();
    requests.push({ pluginID, connection: route.connection, type, resolve });
    return promise;
  } });
  const route = (connection: string): Route => ({ plugin: owner.id, contribution: 'widgets', params: { connection } });
  function open(connection: string): ActionPagePlace {
    tabs.open({ route: route(connection) }, { how: 'new' });
    const { active, tabs: byId } = tabs.getSnapshot();
    if (active === null) {
      throw new Error('Expected an active tab');
    }

    return { entry: owner, location: byId[active].location, tabId: active, connection };
  }

  const stop = actions.attach();
  stops.push(stop);
  const ids = () => actions.active().map(action => action.ref.action);
  return { actions, requests, tabs, plugins, connections, ids, open, stop };
}

it('suppresses native discovery for explicit UI-only owners, not legacy or route-less providers', async () => {
  nativeList.mockClear().mockResolvedValue([]);
  const uiOnly = { ...owner, resourceProvider: false };
  const legacy = { ...owner, id: 'legacy', generation: undefined };
  const plugins = pluginSource([uiOnly, legacy]);
  const tabs = createTabsStore({ contributions: { describe: () => undefined } });
  const peer = { pluginID: 'route-less', generation: 'one', signal: new AbortController().signal };
  const actions = createActionHost({
    plugins, tabs, connections: connectionStore([north]),
    contributors: { actionProviders: () => [peer], subscribeCatalogue: () => () => undefined },
  });
  stops.push(actions.attach());
  tabs.open({ route: { plugin: owner.id, contribution: 'widgets', params: { connection: 'north' } } });
  const { active, tabs: byId } = tabs.getSnapshot();
  if (active === null) {
    throw new Error('Expected an active tab');
  }

  const slot = {};
  const place = { entry: uiOnly, location: byId[active].location, tabId: active, connection: 'north' };
  const target = { pluginID: owner.id, route: { connection: 'north' }, typeTarget: widget };
  actions.publish(slot, place, { type: target, current: () => true });
  stops.push(actions.store.retain({ ...target, typeTarget: { ...widget, type: 'lazy' } }));
  await nextTurn();
  expect(nativeList.mock.calls).toEqual([
    [legacy.id, { connection: '' }, ''],
    [peer.pluginID, { connection: '' }, ''],
  ]);

  const capable = { ...owner, resourceProvider: true };
  plugins.set([capable, legacy]);
  actions.publish(slot, { ...place, entry: capable }, { type: target, current: () => true });
  await nextTurn();
  expect(nativeList).toHaveBeenCalledWith(owner.id, { connection: '' }, '');
  expect(nativeList).toHaveBeenCalledWith(owner.id, { connection: 'north' }, '');
  expect(nativeList).toHaveBeenCalledWith(owner.id, { connection: 'north' }, widget.type);
});

it('warms the ready plugin and both live connections, but projects only the active tab', async () => {
  const { actions, open, ids, requests, tabs } = windowHost();
  expect(requests.map(({ connection, type }) => [connection, type])).toEqual([['', ''], ['north', ''], ['south', '']]);
  requests[0].resolve([descriptor('Plugin', 'plugin')]);
  requests[1].resolve([descriptor('North', 'connection')]);
  requests[2].resolve([descriptor('South', 'connection')]);
  await nextTurn();
  expect(ids()).toEqual([]);
  const first = open('north');
  expect(ids()).toEqual(['Plugin', 'North']);
  const [pluginAction, northAction] = actions.active();
  open('south');
  expect(ids()).toEqual(['Plugin', 'South']);
  expect(actions.current(pluginAction)).toBe(false);
  expect(actions.current(northAction)).toBe(false);
  tabs.activate(first.tabId);
  expect(ids()).toEqual(['Plugin', 'North']);
  expect(actions.current(northAction)).toBe(false);
  expect(requests).toHaveLength(3);
});

it('does not reuse focus or an old type reply when another tab takes over', async () => {
  const { actions, open, ids, requests, tabs } = windowHost();
  const place = open('north');
  const slot = {};
  const route = { connection: 'north' };
  const type: ActionTargetV1 = { pluginID: owner.id, route, typeTarget: widget };
  const instance: ActionTargetV1 = { pluginID: owner.id, route, reference: { address: { provider: widget.provider, authority: widget.authority, type: widget.type, scope: [], id: 'a' } } };
  actions.publish(slot, place, { type, instance, current: () => true });
  expect(requests.slice(3).map(({ connection, type }) => [connection, type])).toEqual([['north', 'widgets']]);
  open('south');
  requests[3].resolve([descriptor('Stale', 'instance')]);
  await nextTurn();
  expect(ids()).toEqual([]);
  tabs.activate(place.tabId);
  actions.publish(slot, place, { type, current: () => true });
  requests[4].resolve([descriptor('Type', 'type'), descriptor('Row', 'instance')]);
  await nextTurn();
  expect(ids()).toEqual(['Type']);

  let filterCurrent = true;
  actions.publish(slot, place, { type, instance, current: () => filterCurrent });
  const item = actions.active().find(action => action.ref.action === 'Row')!;
  filterCurrent = false;
  expect(actions.current(item)).toBe(false);
  expect(ids()).toEqual([]);
  expect(requests).toHaveLength(5);
});

it('withdraws an open retry when its displayed revision disappears and binds a new observation on retry', async () => {
  nativeRetry.mockReset().mockResolvedValue({ task: { state: 'running' } });
  const { actions, open, requests } = windowHost();
  const place = open('north');
  const slot = {};
  const route = { connection: 'north' };
  const reference = { address: { provider: widget.provider, authority: widget.authority, type: widget.type, scope: [], id: 'a' }, incarnation: 'first' };
  const target = { pluginID: owner.id, route, reference };
  const publish = (revision?: string) => {
    const instance: ActionTargetV1 = revision === undefined ? target : { ...target, record: {
      reference, sourceRevision: revision, representation: { id: 'native', revision: 'representation-only' },
      coverage: { kind: 'complete', paths: [] }, body: { kind: 'null' },
    } };
    actions.publish(slot, place, { instance, instanceRevision: revision, current: () => true });
  };

  publish('old');
  const bound: ActionDescriptor = {
    ...descriptor('Update', 'instance'), paramsSchema: {
      type: 'object', additionalProperties: false,
      required: ['expectedSourceRevision'], properties: { expectedSourceRevision: { type: 'string' } },
    },
  };
  requests[3].resolve([bound]);
  await nextTurn();

  const retry = async (item: ActionItemV1) => actions.runner.runAction(item, { retryOf: 'previous', current: () => actions.current(item) });
  const old = retry(actions.active()[0]);
  const oldForm = actions.runner.getSnapshot();
  if (oldForm?.kind !== 'parameters') {
    throw new Error('Missing retry form');
  }

  publish();
  await expect(old).rejects.toThrow('This action is no longer available for the current target.');
  oldForm.submit({ kind: 'map', value: {} });
  await expect(retry(actions.active()[0])).rejects.toThrow('This action is no longer available for the current target.');
  expect(nativeRetry).not.toHaveBeenCalled();

  publish('  fresh/002  ');
  const fresh = retry(actions.active()[0]);
  const freshForm = actions.runner.getSnapshot();
  if (freshForm?.kind !== 'parameters') {
    throw new Error('Missing fresh retry form');
  }

  freshForm.submit({ kind: 'map', value: {} });
  await fresh;
  expect(nativeRetry).toHaveBeenCalledOnce();
  expect(nativeRetry.mock.calls[0].slice(0, 2)).toEqual([owner.id, {
    retryOf: 'previous', request: {
      route, reference, action: bound.id, expectedDescriptor: bound,
      input: { kind: 'map', value: { expectedSourceRevision: { kind: 'string', value: '  fresh/002  ' } } },
    },
  }]);
});

it('does not restore a captured type action after the same target is withdrawn and republished', async () => {
  const { actions, open, requests } = windowHost();
  const place = open('north');
  const slot = {};
  const type = { pluginID: owner.id, route: { connection: 'north' }, typeTarget: widget };
  actions.publish(slot, place, { type, current: () => true });
  requests[3].resolve([descriptor('Type', 'type')]);
  await nextTurn();
  const [item] = actions.active();
  expect(actions.current(item)).toBe(true);
  actions.publish(slot, place, { type, current: () => false });
  actions.publish(slot, place, { type, current: () => true });
  expect(actions.current(item)).toBe(false);
  expect(actions.active().map(action => action.ref.action)).toEqual(['Type']);
  expect(requests).toHaveLength(4);
});

it('retires a header snapshot when its catalog changes, even if the command label stays the same', async () => {
  const { actions, open, requests } = windowHost();
  const place = open('north');
  const slot = {};
  const type = { pluginID: owner.id, route: { connection: 'north' }, typeTarget: widget };
  actions.publish(slot, place, { type, current: () => true });
  requests[3].resolve([descriptor('Type', 'type')]);
  await nextTurn();
  const header = actions.binding(slot, 'type');
  const current = header?.capture();
  expect(current?.()).toBe(true);

  requests[2].resolve([descriptor('South', 'connection')]);
  await nextTurn();
  expect(actions.binding(slot, 'type')?.revision).toBe(header?.revision);
  expect(current?.()).toBe(true);

  actions.store.invalidate(owner.id, 'north');
  requests.at(-1)?.resolve([{ ...descriptor('Type', 'type'), effect: 'read' }]);
  await nextTurn();
  expect(actions.binding(slot, 'type')?.revision).not.toBe(header?.revision);
  expect(current?.()).toBe(false);
});

it('retires a changed load or connection before late replies can restore its actions', async () => {
  const { actions, open, requests, ids, plugins, connections } = windowHost();
  open('north');
  requests[1].resolve([descriptor('North', 'connection')]);
  await nextTurn();
  const [item] = actions.active();
  connections.set({ connections: [connection(owner.id, 'north', 'North', 'disconnected'), south] });
  expect(ids()).toEqual([]);
  expect(actions.current(item)).toBe(false);
  connections.set({ connections: [north, south] });
  plugins.set([{ ...owner, generation: 'second' }]);
  requests[0].resolve([descriptor('Stale plugin', 'plugin')]);
  requests[3].resolve([descriptor('Stale connection', 'connection')]);
  await nextTurn();
  expect(ids()).toEqual([]);
  requests[4].resolve([descriptor('Fresh plugin', 'plugin')]);
  await nextTurn();
  expect(ids()).toEqual(['Fresh plugin']);
});

it('publishes readiness loss and recovery without a foreground tab', () => {
  const { actions, connections, stop } = windowHost();
  const ready = () => actions.connectionReady(owner.id, 'north');
  const observed: boolean[] = [];
  const off = actions.subscribe(() => {
    observed.push(ready()); 
  });
  stops.push(off);
  expect(ready()).toBe(true);
  expect(actions.active()).toEqual([]);

  connections.set({ connections: [connection(owner.id, 'north', 'North', 'disconnected'), south] });
  expect(ready()).toBe(false);
  connections.set({ connections: [north, south] });
  expect(ready()).toBe(true);
  stop();
  expect(observed).toEqual([false, true, false]);
});

it('preloads a backend-only contributor and fences each generation before its menu can open', async () => {
  const pluginID = 'route-less-peer';
  const first = new AbortController();
  const second = new AbortController();
  let provider = { pluginID, signal: first.signal, generation: 'first' };
  let changed: (() => void) | undefined;
  const { actions, requests } = windowHost({
    actionProviders: () => [provider],
    subscribeCatalogue(listener) {
      changed = listener;
      return () => {
        changed = undefined; 
      };
    },
  });
  const seen = () => requests.filter(request => request.pluginID === pluginID);
  const target = { pluginID, route: { connection: '' } };
  expect(seen().map(({ connection, type }) => [connection, type])).toEqual([['', '']]);

  first.abort();
  provider = { pluginID, signal: second.signal, generation: 'second' };
  changed?.();
  expect(seen().map(({ connection, type }) => [connection, type])).toEqual([['', ''], ['', '']]);
  seen()[0].resolve([descriptor('Old', 'plugin')]);
  await nextTurn();
  expect(actions.store.items(target)).toEqual([]);

  seen()[1].resolve([descriptor('New', 'plugin')]);
  await nextTurn();
  const [item] = actions.store.items(target);
  expect(item?.ref.action).toBe('New');
  expect(actions.active()).toEqual([]);
  second.abort();
  expect(actions.store.current(item)).toBe(false);
  expect(actions.store.items(target)).toEqual([]);
});

it('releases a window and can attach with new stores on StrictMode replay', async () => {
  const { actions, requests, stop } = windowHost();
  const oldStore = actions.store;
  stop();
  const detach = actions.attach();
  stops.push(detach);
  requests[0].resolve([descriptor('Old', 'plugin')]);
  requests[3].resolve([descriptor('New', 'plugin')]);
  await nextTurn();
  expect(oldStore.items(pluginTarget)).toEqual([]);
  expect(actions.store.items(pluginTarget).map(item => item.ref.action)).toEqual(['New']);
});
