import { setImmediate as nextTurn } from 'node:timers/promises';
import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { afterEach, expect, it, vi } from 'vitest';
import { createTabsStore, type Route } from '../../../shell';
import { acme } from '../../testing';
import { connection, connectionStore, pluginSource } from '../homeTesting';
import { createActionHost, type ActionPagePlace } from './host';
import type { ActionTargetV1 } from './types';

const nativeList = vi.hoisted(() => vi.fn());
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async original => ({
  ...await original<Record<string, unknown>>(),
  GetActions: nativeList,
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

function windowHost() {
  const plugins = pluginSource([owner]);
  const connections = connectionStore([north, south]);
  const tabs = createTabsStore({ contributions: { describe: () => undefined, availability: () => ({ state: 'available' }) } });
  const requests: Array<{ connection: string; type: string; resolve: (list: readonly ActionDescriptor[]) => void }> = [];
  const actions = createActionHost({ plugins, connections, tabs, load: async (_plugin, route, type) => {
    const { promise, resolve } = Promise.withResolvers<readonly ActionDescriptor[]>();
    requests.push({ connection: route.connection, type, resolve });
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

it('suppresses native discovery for explicit UI-only owners until their capability changes, without blocking legacy owners', async () => {
  nativeList.mockClear().mockResolvedValue([]);
  const uiOnly = { ...owner, resourceProvider: false };
  const legacy = { ...owner, id: 'legacy', generation: undefined };
  const plugins = pluginSource([uiOnly, legacy]);
  const tabs = createTabsStore({ contributions: { describe: () => undefined } });
  const actions = createActionHost({ plugins, tabs, connections: connectionStore([north]) });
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
  expect(nativeList).toHaveBeenCalledExactlyOnceWith(legacy.id, { connection: '' }, '');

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
