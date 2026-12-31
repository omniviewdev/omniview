import { setImmediate as nextTurn } from 'node:timers/promises';
import type * as Runtime from '@omniviewdev/runtime/runtime';
import { ErrorTypes, type ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createTabsStore, type Route } from '../../../shell';
import { createTabContextStore } from '../../../shell/core/context';
import { boot } from '../../../shell/core/panel/testing';
import { acme } from '../../testing';
import { createPageContext, type PageContextDeps } from '../context/context';
import { connection, connectionStore, pluginSource } from '../home/homeTesting';
import { createScopeSelection } from '../scopes';
import type { ActionOutcome, ActionRequest as ActionRequestV2 } from '@omniviewdev/runtime/ui/v2';
import type { PageApplyHooks } from '../../../../packages/omniviewdev-runtime/src/ui/callAction';
import {
  APPLY_ACTION,
  providePageApplyGate,
  runPageRequest,
  type PageRunTransport,
} from '../../loader/pageApplyGate';
import { admitPageApply, takenBackSentence } from '../pages/pageApply';
import { createActionHost, type ActionPagePlace } from './host';
import { projectPalette } from './project/palette';
import { projectRowMenu } from './project/rowMenu';
import type { ActionItemV1, ActionTargetV1 } from './types';

const nativeList = vi.hoisted(() => vi.fn());
const features = vi.hoisted(() => vi.fn());
const nativeRetry = vi.hoisted(() => vi.fn());
const nativeRead = vi.hoisted(() => vi.fn());
const nativeStart = vi.hoisted(() => vi.fn());
const resetListeners = vi.hoisted(
  () => new Set<(event: { data: unknown; sender?: string }) => void>(),
);
const hostChangeListeners = vi.hoisted(
  () => new Set<(event: { data: unknown; sender?: string }) => void>(),
);
const statusListeners = vi.hoisted(
  () => new Set<(event: { data: unknown; sender?: string }) => void>(),
);
vi.mock('@omniviewdev/runtime/runtime', async (original) => {
  const runtime = await original<typeof Runtime>();
  return {
    ...runtime,
    Events: {
      ...runtime.Events,
      On: (name: string, listen: (event: { data: unknown; sender?: string }) => void) => {
        const listeners =
          name === 'action/catalog-reset'
            ? resetListeners
            : name === 'action/host-catalog/changed'
              ? hostChangeListeners
              : name === 'connection/status'
                ? statusListeners
                : undefined;
        if (listeners === undefined) {
          return () => undefined;
        }

        listeners.add(listen);
        return () => {
          listeners.delete(listen);
        };
      },
    },
  };
});
const linkListeners = vi.hoisted(() => new Set<(link: 'up' | 'down' | 'unknown') => void>());
vi.mock('../../../../packages/omniviewdev-runtime/src/eventsReconnect', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  observeEventsLink: (listen: (link: 'up' | 'down' | 'unknown') => void) => {
    linkListeners.add(listen);
    return () => linkListeners.delete(listen);
  },
}));
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...(await original<Record<string, unknown>>()),
  GetActions: nativeList,
  Features: features,
  retryAction: nativeRetry,
  callHostAction: nativeRead,
  startResourceAction: nativeStart,
  withHostActionConnectionReady: async (
    _plugin: string,
    _route: unknown,
    dispatch: () => Promise<unknown>,
  ) => dispatch(),
  watchHostActionReadiness: () => () => undefined,
}));

const owner = {
  id: 'acme',
  name: 'Acme',
  phase: 'ready',
  generation: 'first',
  contribution: acme(),
} as const;
const north = connection(owner.id, 'north', 'North');
const south = connection(owner.id, 'south', 'South');
const widget: NonNullable<ActionTargetV1['typeTarget']> = {
  provider: 'acme',
  authority: 'native',
  type: 'widgets',
  scope: [],
};
const pluginTarget: ActionTargetV1 = { pluginID: owner.id, route: { connection: '' } };
const stops: Array<() => void> = [];

afterEach(() => {
  for (const stop of stops.splice(0).reverse()) {
    stop();
  }
});

/** The window's facts of the page on screen, as `createHost` gives them to the action host. */
const factsOf = (deps: Pick<PageContextDeps, 'tabs' | 'plugins' | 'connections'>) =>
  createPageContext({
    ...deps,
    scopes: undefined,
    parts: createTabContextStore(),
    panel: boot().store,
    actions: () => undefined,
  }).facts;

function descriptor(id: string, scope: ActionDescriptor['scope']): ActionDescriptor {
  return { id, scope, label: id, description: '', icon: '', streaming: false, effect: 'write' };
}

function windowHost(contributors?: Parameters<typeof createActionHost>[0]['contributors']) {
  const plugins = pluginSource([owner]);
  const connections = connectionStore([north, south]);
  const tabs = createTabsStore({
    contributions: { describe: () => undefined, availability: () => ({ state: 'available' }) },
  });
  const requests: Array<{
    pluginID: string;
    connection: string;
    type: string;
    lentBy: string | undefined;
    resolve: (list: readonly ActionDescriptor[]) => void;
    reject: (reason: Error) => void;
  }> = [];
  const facts = factsOf({ tabs, plugins, connections });
  const actions = createActionHost({
    plugins,
    connections,
    tabs,
    facts,
    contributors,
    load: async (pluginID, route, type) => {
      const { promise, resolve, reject } = Promise.withResolvers<readonly ActionDescriptor[]>();
      requests.push({
        pluginID,
        connection: route.connection,
        type,
        lentBy: (route as { readonly owner?: string }).owner,
        resolve,
        reject,
      });
      return promise;
    },
  });
  const route = (connection: string): Route => ({
    plugin: owner.id,
    contribution: 'widgets',
    params: { connection },
  });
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
  const ids = () => actions.active().map((action) => action.ref.action);
  return { actions, requests, tabs, plugins, connections, ids, open, stop, facts };
}

function hostHarness(answers: Array<{ revision: number; actions: ActionDescriptor[] } | Error>) {
  const loadHost = vi.fn(async () => {
    const next = answers.shift() ?? { revision: 0, actions: [] };
    if (next instanceof Error) {
      throw next;
    }

    return next;
  });
  const plugins = pluginSource([owner]);
  const tabs = createTabsStore({
    contributions: { describe: () => undefined, availability: () => ({ state: 'available' }) },
  });
  const connections = connectionStore([north]);
  const actions = createActionHost({
    plugins,
    connections,
    tabs,
    facts: factsOf({ tabs, plugins, connections }),
    load: async () => [],
    loadHost,
  });
  stops.push(actions.attach());
  return { actions, loadHost, tabs };
}

const setLink = (link: 'up' | 'down' | 'unknown') => {
  for (const listen of [...linkListeners]) {
    listen(link);
  }
};

const hubEntry = (id: string, patch: Partial<ActionDescriptor> = {}): ActionDescriptor => ({
  ...descriptor(id, 'plugin'),
  label: id,
  ...patch,
});

it('reads the host catalog once on attach and once more for each change event, and lists its entries beside the foreground', async () => {
  const everywhere = { kind: 'all', plugin: null, chips: [], scope: null } as const;
  const { actions, loadHost } = hostHarness([
    {
      revision: 1,
      actions: [
        hubEntry('omniview/fixture.scan.v1', {
          label: '<img src=x onerror=alert(1)>',
          presentation: { palette: true },
        }),
        hubEntry('omniview/resource.delete.v1', { scope: 'instance', effect: 'destructive' }),
      ],
    },
    {
      revision: 2,
      actions: [
        hubEntry('omniview/fixture.scan.v1', { label: 'Scan', presentation: { palette: true } }),
      ],
    },
  ]);
  await vi.waitFor(() => {
    expect(actions.active()).toHaveLength(2);
  });
  expect(loadHost).toHaveBeenCalledTimes(1);
  expect(hostChangeListeners.size).toBe(1);
  const before = actions.active();
  expect(actions.active()).toBe(before);
  const receipts = { get: () => 1 };
  // Only the entry that opts in is a row, and what its label says is data: it reaches the row as the same string, never as markup.
  expect(projectPalette(before, { ...everywhere }, receipts).map((row) => row.title)).toEqual([
    '<img src=x onerror=alert(1)>',
  ]);

  const notified = vi.fn();
  actions.subscribe(notified);
  for (const listen of hostChangeListeners) {
    listen({ data: undefined, sender: '' });
  }

  await vi.waitFor(() => {
    expect(actions.active()).toHaveLength(1);
  });
  expect(loadHost).toHaveBeenCalledTimes(2);
  expect(notified).toHaveBeenCalled();
  expect(
    projectPalette(actions.active(), { ...everywhere }, receipts).map((row) => row.title),
  ).toEqual(['Scan']);
  expect(actions.current(actions.active()[0])).toBe(true);
});

it('reads the host catalog again when the events connection comes back, since an event told while it was down is not replayed', async () => {
  const { actions, loadHost } = hostHarness([
    { revision: 1, actions: [] },
    {
      revision: 2,
      actions: [hubEntry('omniview/fixture.scan.v1', { presentation: { palette: true } })],
    },
  ]);
  await vi.waitFor(() => {
    expect(loadHost).toHaveBeenCalledTimes(1);
  });
  setLink('down');
  expect(loadHost).toHaveBeenCalledTimes(1);
  setLink('up');
  await vi.waitFor(() => {
    expect(actions.active()).toHaveLength(1);
  });
  expect(loadHost).toHaveBeenCalledTimes(2);
});

it('owes one read after a failed one and makes it when the person goes to another page, with no timer', async () => {
  const { actions, loadHost, tabs } = hostHarness([
    new Error('offline'),
    {
      revision: 1,
      actions: [hubEntry('omniview/fixture.scan.v1', { presentation: { palette: true } })],
    },
  ]);
  await vi.waitFor(() => {
    expect(actions.store.hostState()).toBe('failed');
  });
  expect(actions.active()).toHaveLength(0);
  tabs.open(
    { route: { plugin: owner.id, contribution: 'widgets', params: { connection: 'north' } } },
    { how: 'new' },
  );
  await vi.waitFor(() => {
    expect(actions.active()).toHaveLength(1);
  });
  expect(loadHost).toHaveBeenCalledTimes(2);
  // Nothing is owed once the list is read.
  tabs.open(
    { route: { plugin: owner.id, contribution: 'widgets', params: { connection: 'north' } } },
    { how: 'new' },
  );
  expect(loadHost).toHaveBeenCalledTimes(2);
});

it('does not read the host catalog for an event another window sent', async () => {
  const { loadHost } = hostHarness([{ revision: 1, actions: [] }]);
  await vi.waitFor(() => {
    expect(loadHost).toHaveBeenCalledTimes(1);
  });
  for (const listen of hostChangeListeners) {
    listen({ data: undefined, sender: 'other' });
  }

  await nextTurn();
  expect(loadHost).toHaveBeenCalledTimes(1);
});

it('suppresses native discovery for explicit UI-only owners, not legacy or route-less providers', async () => {
  nativeList.mockClear().mockResolvedValue([]);
  const uiOnly = { ...owner, resourceProvider: false };
  const legacy = { ...owner, id: 'legacy', generation: undefined };
  const plugins = pluginSource([uiOnly, legacy]);
  const tabs = createTabsStore({ contributions: { describe: () => undefined } });
  const peer = { pluginID: 'route-less', generation: 'one', signal: new AbortController().signal };
  const connections = connectionStore([north]);
  const actions = createActionHost({
    plugins,
    tabs,
    connections,
    facts: factsOf({ tabs, plugins, connections }),
    contributors: { actionProviders: () => [peer], subscribeCatalogue: () => () => undefined },
  });
  stops.push(actions.attach());
  tabs.open({
    route: { plugin: owner.id, contribution: 'widgets', params: { connection: 'north' } },
  });
  const { active, tabs: byId } = tabs.getSnapshot();
  if (active === null) {
    throw new Error('Expected an active tab');
  }

  const slot = {};
  const place = {
    entry: uiOnly,
    location: byId[active].location,
    tabId: active,
    connection: 'north',
  };
  const target = { pluginID: owner.id, route: { connection: 'north' }, typeTarget: widget };
  actions.publish(slot, place, { type: target, current: () => true });
  stops.push(actions.store.retain({ ...target, typeTarget: { ...widget, type: 'lazy' } }));
  await nextTurn();
  expect(nativeList.mock.calls).toEqual([
    [legacy.id, { connection: '' }, ''],
    [peer.pluginID, { connection: '' }, ''],
  ]);
  // Nothing was read, so nothing is proven to be offered no longer.
  expect(actions.store.typeCatalog(owner.id, 'north', 'lazy').state).toBe('unread');

  const capable = { ...owner, resourceProvider: true };
  plugins.set([capable, legacy]);
  actions.publish(slot, { ...place, entry: capable }, { type: target, current: () => true });
  await nextTurn();
  expect(nativeList).toHaveBeenCalledWith(owner.id, { connection: '' }, '');
  expect(nativeList).toHaveBeenCalledWith(owner.id, { connection: 'north' }, '');
  expect(nativeList).toHaveBeenCalledWith(owner.id, { connection: 'north' }, widget.type);
});

it.each([true, false])(
  'offers Preview only with the negotiated trait (%s) without changing the descriptor pin',
  async (supported) => {
    const pinned = {
      ...descriptor('restart', 'instance'),
      preview: 'dryRun' as const,
      presentation: { palette: true },
    };
    nativeList.mockResolvedValue([pinned]);
    features.mockResolvedValue({
      traits: supported ? ['actionCatalog', 'actionPreview'] : ['actionCatalog'],
    });
    const tabs = createTabsStore({ contributions: { describe: () => undefined } });
    const plugins = pluginSource([owner]);
    const actions = createActionHost({
      plugins,
      tabs,
      facts: factsOf({ tabs, plugins, connections: undefined }),
    });
    stops.push(actions.attach());
    const target = {
      pluginID: owner.id,
      route: { connection: 'north' },
      reference: { address: { ...widget, scope: [], id: 'sample' } },
    };
    stops.push(actions.store.retain(target));
    await nextTurn();
    const items = actions.store.items(target);
    expect(items[0].descriptor).toBe(pinned);
    const menu = projectRowMenu(items, vi.fn(), vi.fn());
    const palette = projectPalette(
      items,
      { kind: 'all', plugin: null, chips: [], scope: null },
      { get: () => 1 },
    );
    const labels = supported ? ['restart', 'Preview restart'] : ['restart'];
    expect(menu?.regular.map((entry) => entry.kind === 'action' && entry.label)).toEqual(labels);
    expect(palette.map((entry) => entry.title)).toEqual(labels);
  },
);

it('warms the ready plugin and both live connections, but projects only the active tab', async () => {
  const { actions, open, ids, requests, tabs } = windowHost();
  expect(requests.map(({ connection, type }) => [connection, type])).toEqual([
    ['', ''],
    ['north', ''],
    ['south', ''],
  ]);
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

it('withdraws rejected action pins, reads only the retained catalog and requires a new selection', async () => {
  nativeRead
    .mockReset()
    .mockImplementation(async ({ current }) => {
      expect(current()).toBe(true);
      return { kind: 'null' };
    })
    .mockImplementationOnce(async ({ current }) => {
      expect(current()).toBe(true);
      throw Object.assign(new Error('A private provider detail.'), {
        type: ErrorTypes.RESOURCE_RESET_REQUIRED,
        code: 'RESET_REQUIRED',
        status: 409,
        title: 'Reset required',
        detail: 'A private provider detail.',
      });
    });
  const { actions, open, ids, requests } = windowHost();
  const place = open('north');
  const slot = {};
  const target: ActionTargetV1 = {
    pluginID: owner.id,
    route: { connection: 'north' },
    typeTarget: widget,
  };
  actions.publish(slot, place, { type: target, current: () => true });
  requests[1].resolve([descriptor('North', 'connection')]);
  requests[3].resolve([{ ...descriptor('inspect', 'type'), effect: 'read', label: 'Previous' }]);
  await nextTurn();
  const [unaffected, stale] = actions.active();
  const oldHeader = actions.binding(slot, 'type');

  await expect(actions.runner.runAction(stale)).rejects.toThrow(
    'The available actions changed. Select the action again.',
  );
  expect(actions.runner.getSnapshot()).toMatchObject({
    kind: 'failure',
    message: 'The available actions changed. Select the action again.',
  });
  expect(ids()).toEqual(['North']);
  expect(actions.binding(slot, 'type')).toBeUndefined();
  expect(oldHeader?.capture()).toBeUndefined();
  expect(actions.active()[0]).toBe(unaffected);
  expect(requests.slice(4).map(({ connection, type }) => [connection, type])).toEqual([
    ['north', widget.type],
  ]);

  const fresh = { ...descriptor('inspect', 'type'), effect: 'read' as const, label: 'Current' };
  requests[4].resolve([fresh]);
  await nextTurn();
  const selected = actions.active()[1];
  expect(selected.descriptor).toEqual(fresh);
  expect(actions.binding(slot, 'type')?.capture()?.()).toBe(true);
  await expect(actions.runner.runAction(stale)).rejects.toThrow(
    'This action is no longer available for the current target.',
  );
  expect(nativeRead).toHaveBeenCalledTimes(1);
  expect(requests).toHaveLength(5);
  await actions.runner.runAction(selected);
  expect(nativeRead).toHaveBeenCalledTimes(2);
  expect(nativeRead.mock.calls[1]?.[0].request.expectedDescriptor).toBe(selected.descriptor);
  expect(requests).toHaveLength(5);
});

it.each(['focus', 'online'])(
  'recovers a retained catalog from a tracked reset and failed discovery on %s without replay',
  async (recoverOn) => {
    nativeStart.mockReset().mockResolvedValue({ id: 'admitted', task: { state: 'running' } });
    const { actions, ids, open, requests, stop } = windowHost();
    open('north');
    requests[0].resolve([descriptor('Plugin', 'plugin')]);
    requests[1].resolve([descriptor('North', 'connection')]);
    requests[2].resolve([]);
    await nextTurn();
    const [unaffected, old] = actions.active();
    await actions.runner.runAction(old);
    const token = nativeStart.mock.calls[0]?.[0].catalogToken as string;
    expect(actions.runner.getSnapshot()).toBeNull();

    for (const receive of resetListeners) {
      receive({ data: token, sender: 'another window' });
    }

    expect(ids()).toEqual(['Plugin', 'North']);
    for (const receive of resetListeners) {
      receive({ data: token });
      receive({ data: token });
    }

    expect(ids()).toEqual(['Plugin']);
    expect(requests.slice(3).map(({ connection, type }) => [connection, type])).toEqual([
      ['north', ''],
    ]);
    expect(actions.active()[0]).toBe(unaffected);
    expect(nativeStart).toHaveBeenCalledOnce();

    requests[3].reject(new Error('Temporary discovery failure'));
    await nextTurn();
    expect(ids()).toEqual(['Plugin']);
    expect(requests).toHaveLength(4);
    window.dispatchEvent(new Event(recoverOn));
    window.dispatchEvent(new Event('focus'));
    window.dispatchEvent(new Event('online'));
    expect(requests.slice(4).map(({ connection, type }) => [connection, type])).toEqual([
      ['north', ''],
    ]);
    expect(actions.active()[0]).toBe(unaffected);

    requests[4].resolve([{ ...descriptor('North', 'connection'), label: 'Updated' }]);
    await nextTurn();
    const selected = actions.active()[1];
    for (const receive of resetListeners) {
      receive({ data: token });
    }

    window.dispatchEvent(new Event(recoverOn));
    expect(requests).toHaveLength(5);
    expect(actions.current(selected)).toBe(true);
    await expect(actions.runner.runAction(old)).rejects.toThrow();
    expect(nativeStart).toHaveBeenCalledOnce();
    await actions.runner.runAction(selected);
    expect(nativeStart.mock.calls[1]?.[0].request.expectedDescriptor.label).toBe('Updated');
    const newToken = nativeStart.mock.calls[1]?.[0].catalogToken as string;
    stop();
    for (const receive of resetListeners) {
      receive({ data: newToken });
    }

    window.dispatchEvent(new Event(recoverOn));
    expect(requests).toHaveLength(5);
    expect(nativeStart).toHaveBeenCalledTimes(2);
  },
);

it('does not reuse focus or an old type reply when another tab takes over', async () => {
  const { actions, open, ids, requests, tabs } = windowHost();
  const place = open('north');
  const slot = {};
  const route = { connection: 'north' };
  const type: ActionTargetV1 = { pluginID: owner.id, route, typeTarget: widget };
  const instance: ActionTargetV1 = {
    pluginID: owner.id,
    route,
    reference: {
      address: {
        provider: widget.provider,
        authority: widget.authority,
        type: widget.type,
        scope: [],
        id: 'a',
      },
    },
  };
  actions.publish(slot, place, { type, instance, current: () => true });
  expect(requests.slice(3).map(({ connection, type }) => [connection, type])).toEqual([
    ['north', 'widgets'],
  ]);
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
  const item = actions.active().find((action) => action.ref.action === 'Row')!;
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
  const reference = {
    address: {
      provider: widget.provider,
      authority: widget.authority,
      type: widget.type,
      scope: [],
      id: 'a',
    },
    incarnation: 'first',
  };
  const target = { pluginID: owner.id, route, reference };
  const publish = (revision?: string) => {
    const instance: ActionTargetV1 =
      revision === undefined
        ? target
        : {
            ...target,
            record: {
              reference,
              sourceRevision: revision,
              representation: { id: 'native', revision: 'representation-only' },
              coverage: { kind: 'complete', paths: [] },
              body: null,
            },
          };
    actions.publish(slot, place, { instance, instanceRevision: revision, current: () => true });
  };

  publish('old');
  const bound: ActionDescriptor = {
    ...descriptor('Update', 'instance'),
    paramsSchema: {
      type: 'object',
      additionalProperties: false,
      required: ['expectedSourceRevision'],
      properties: { expectedSourceRevision: { type: 'string' } },
    },
  };
  requests[3].resolve([bound]);
  await nextTurn();

  const retry = async (item: ActionItemV1) =>
    actions.runner.runAction(item, { retryOf: 'previous', current: () => actions.current(item) });
  const old = retry(actions.active()[0]);
  const oldForm = actions.runner.getSnapshot();
  if (oldForm?.kind !== 'parameters') {
    throw new Error('Missing retry form');
  }

  publish();
  await expect(old).rejects.toThrow('This action is no longer available for the current target.');
  oldForm.submit({ kind: 'map', value: {} });
  await expect(retry(actions.active()[0])).rejects.toThrow(
    'This action is no longer available for the current target.',
  );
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
  expect(nativeRetry.mock.calls[0].slice(0, 2)).toEqual([
    owner.id,
    {
      catalogToken: expect.any(String),
      retryOf: 'previous',
      request: {
        route,
        reference,
        action: bound.id,
        expectedDescriptor: bound,
        input: {
          kind: 'map',
          value: { expectedSourceRevision: { kind: 'string', value: '  fresh/002  ' } },
        },
      },
    },
  ]);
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
  expect(actions.active().map((action) => action.ref.action)).toEqual(['Type']);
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
  expect(header?.capture()).toBeUndefined();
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

it('keeps what a silent connection offered, for a menu to draw, and lets nothing of it run', async () => {
  const { actions, connections, requests } = windowHost();
  const target = { pluginID: owner.id, route: { connection: 'north' } };
  const told = (status: string, since?: string) => {
    for (const listen of statusListeners) {
      listen({
        data: {
          pluginID: owner.id,
          connectionID: 'north',
          status,
          ...(since === undefined
            ? {}
            : {
                since,
                error: JSON.stringify({
                  type: 'omniview://problems/unavailable',
                  code: 'UNAVAILABLE',
                  status: 503,
                  title: 'Unavailable',
                  detail: 'No answer.',
                }),
              }),
        },
        sender: '',
      });
    }
  };

  requests
    .find((request) => request.connection === 'north')!
    .resolve([descriptor('Drain', 'connection')]);
  await nextTurn();
  const offered = actions.store.items(target);
  expect(offered.map((item) => item.ref.action)).toEqual(['Drain']);

  told('FAILED', '2026-12-27T08:00:00Z');
  connections.set({ connections: [connection(owner.id, 'north', 'North', 'unreachable'), south] });
  await nextTurn();
  expect(actions.store.items(target)).toEqual(offered);
  expect(actions.connectionReady(owner.id, 'north')).toBe(false);

  told('CONNECTED');
  connections.set({ connections: [north, south] });
  await nextTurn();
  expect(actions.store.items(target)).toEqual(offered);
  expect(actions.connectionReady(owner.id, 'north')).toBe(true);
  // What it may do can have changed meanwhile: it is read again, and what was held stands until the answer.
  const again = requests.filter((request) => request.connection === 'north');
  expect(again).toHaveLength(2);
  again[1].resolve([descriptor('Cordon', 'connection')]);
  await nextTurn();
  expect(actions.store.items(target).map((item) => item.ref.action)).toEqual(['Cordon']);

  // A disconnect is no silence.
  told('DISCONNECTED');
  connections.set({ connections: [connection(owner.id, 'north', 'North', 'disconnected'), south] });
  await nextTurn();
  expect(actions.store.items(target)).toEqual([]);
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
  const seen = () => requests.filter((request) => request.pluginID === pluginID);
  const target = { pluginID, route: { connection: '' } };
  expect(seen().map(({ connection, type }) => [connection, type])).toEqual([['', '']]);

  first.abort();
  provider = { pluginID, signal: second.signal, generation: 'second' };
  changed?.();
  expect(seen().map(({ connection, type }) => [connection, type])).toEqual([
    ['', ''],
    ['', ''],
  ]);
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

it('asks a contributor for what it runs on the connection of the page on screen, and on no other', async () => {
  const pluginID = 'route-less-peer';
  const load = new AbortController();
  const { actions, requests, open } = windowHost({
    actionProviders: () => [{ pluginID, signal: load.signal, generation: 'first' }],
    subscribeCatalogue: () => () => undefined,
  });
  const lent = () =>
    requests
      .filter((request) => request.lentBy !== undefined)
      .map((request) => [request.pluginID, request.connection, request.lentBy]);
  // Nothing is on screen: a contributor is told of no connection.
  expect(lent()).toEqual([]);
  open('north');
  expect(lent()).toEqual([[pluginID, 'north', owner.id]]);

  requests.at(-1)?.resolve([{ ...descriptor('Mark', 'connection'), connectionOwner: owner.id }]);
  await nextTurn();
  const borrowed = { pluginID, route: { connection: 'north' }, owner: owner.id };
  const [item] = actions.store.items(borrowed);
  expect(item?.ref.target).toEqual({ pluginID, route: { connection: 'north' } });
  // The contributor's own connection of the same name is another catalog.
  expect(actions.store.items({ pluginID, route: { connection: 'north' } })).toEqual([]);

  open('south');
  expect(actions.store.current(item)).toBe(false);
  expect(actions.store.items(borrowed)).toEqual([]);
  expect(lent()).toEqual([
    [pluginID, 'north', owner.id],
    [pluginID, 'south', owner.id],
  ]);
  load.abort();
});

it('keeps what a contributor offers on the page of a connection that goes silent', async () => {
  const pluginID = 'route-less-peer';
  const load = new AbortController();
  const { actions, connections, requests, open } = windowHost({
    actionProviders: () => [{ pluginID, signal: load.signal, generation: 'first' }],
    subscribeCatalogue: () => () => undefined,
  });
  open('north');
  requests.at(-1)!.resolve([{ ...descriptor('Mark', 'connection'), connectionOwner: owner.id }]);
  await nextTurn();
  const borrowed = { pluginID, route: { connection: 'north' }, owner: owner.id };
  const offered = actions.store.items(borrowed);
  expect(offered.map((item) => item.ref.action)).toEqual(['Mark']);

  for (const listen of statusListeners) {
    listen({
      data: {
        pluginID: owner.id,
        connectionID: 'north',
        status: 'FAILED',
        since: '2026-12-27T08:00:00Z',
        error: JSON.stringify({
          type: 'omniview://problems/unavailable',
          code: 'UNAVAILABLE',
          status: 503,
          title: 'Unavailable',
          detail: 'No answer.',
        }),
      },
      sender: '',
    });
  }

  connections.set({ connections: [connection(owner.id, 'north', 'North', 'unreachable'), south] });
  await nextTurn();
  expect(actions.store.items(borrowed)).toEqual(offered);
  expect(actions.connectionReady(owner.id, 'north')).toBe(false);
  load.abort();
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
  expect(actions.store.items(pluginTarget).map((item) => item.ref.action)).toEqual(['New']);
});

it('projects the evidence of the foreground page, the same frozen object while the publication is the same', () => {
  const { actions, open, tabs } = windowHost();
  expect(actions.evidence()).toBeUndefined();
  const place = open('north');
  expect(actions.evidence()).toBeUndefined();
  const slot = {};
  const route = { connection: 'north' };
  const type: ActionTargetV1 = { pluginID: owner.id, route, typeTarget: widget };
  const instance: ActionTargetV1 = {
    pluginID: owner.id,
    route,
    reference: {
      address: {
        provider: widget.provider,
        authority: widget.authority,
        type: widget.type,
        scope: [],
        id: 'a',
      },
      incarnation: 'first',
    },
  };
  actions.publish(slot, place, { type, instance, current: () => true });
  const visit = tabs.getSnapshot().activeVisit;
  const typeSubject = {
    kind: 'type',
    route,
    plugin: owner.id,
    provider: widget.provider,
    type: widget.type,
  };
  const held = actions.evidence();
  expect(held).toEqual({
    tabId: place.tabId,
    visit,
    type: typeSubject,
    instance: { kind: 'resource', route, reference: instance.reference },
  });
  expect(Object.isFrozen(held)).toBe(true);
  // The page publishes again with what it published: nothing changed, and nobody is given a new object.
  actions.publish(slot, place, {
    type: { ...type },
    instance: { ...instance },
    current: () => true,
  });
  expect(actions.evidence()).toBe(held);
  // A focus that moves is a new publication; one that goes leaves the type.
  const other: ActionTargetV1 = {
    ...instance,
    reference: { address: { ...instance.reference!.address, id: 'b' } },
  };
  actions.publish(slot, place, {
    type,
    instance: other,
    instanceRevision: 'second',
    current: () => true,
  });
  expect(actions.evidence()).toEqual({
    tabId: place.tabId,
    visit,
    type: typeSubject,
    instance: { kind: 'resource', route, reference: other.reference },
  });
  actions.publish(slot, place, { type, current: () => true });
  expect(actions.evidence()).toEqual({ tabId: place.tabId, visit, type: typeSubject });
  actions.clear(slot);
  expect(actions.evidence()).toBeUndefined();
});

it('projects nothing for the publication of a tab that is not on screen', () => {
  const { actions, open, tabs } = windowHost();
  const place = open('north');
  const slot = {};
  const type: ActionTargetV1 = {
    pluginID: owner.id,
    route: { connection: 'north' },
    typeTarget: widget,
  };
  actions.publish(slot, place, { type, current: () => true });
  expect(actions.evidence()).toBeDefined();
  open('south');
  expect(actions.evidence()).toBeUndefined();
  // A page of the tab that went to the background publishes late: the foreground is not its tab, so it is refused and nothing is projected.
  actions.publish(slot, place, { type, current: () => true });
  expect(actions.evidence()).toBeUndefined();
  tabs.activate(place.tabId);
  expect(actions.evidence()).toBeUndefined();
  actions.publish(slot, place, { type, current: () => true });
  expect(actions.evidence()).toMatchObject({
    tabId: place.tabId,
    type: { kind: 'type', type: widget.type },
  });
});

it('projects bounded, deeply frozen copies of the targets: nothing live, and no body of the record', () => {
  const { actions, open } = windowHost();
  const place = open('north');
  const route = { connection: 'north' };
  const address = {
    provider: widget.provider,
    authority: widget.authority,
    type: widget.type,
    scope: [{ dimension: 'zone', value: 'east' }],
    id: 'a',
  };
  const record = {
    displayName: 'alpha',
    fields: { note: 'SECRET-ROW' },
    body: 'SECRET-BODY',
  } as unknown as ActionTargetV1['record'];
  const instance: ActionTargetV1 = {
    pluginID: owner.id,
    route,
    reference: { address, incarnation: 'one' },
    record,
  };
  actions.publish({}, place, {
    type: { pluginID: owner.id, route, typeTarget: widget },
    instance,
    current: () => true,
  });
  const held = actions.evidence();
  expect(JSON.stringify(held)).not.toContain('SECRET');
  expect(held?.instance).toMatchObject({
    kind: 'resource',
    label: 'alpha',
    reference: { incarnation: 'one' },
  });
  // What the page does to its own objects afterwards changes nothing here, and nothing here can be changed.
  route.connection = 'south';
  address.id = 'changed';
  address.scope.push({ dimension: 'late', value: 'x' });
  expect(held?.instance).toMatchObject({
    route: { connection: 'north' },
    reference: { address: { id: 'a', scope: [{ dimension: 'zone', value: 'east' }] } },
  });
  const shown = held?.instance;
  expect(
    shown?.kind === 'resource' &&
      Object.isFrozen(shown.route) &&
      Object.isFrozen(shown.reference) &&
      Object.isFrozen(shown.reference.address) &&
      Object.isFrozen(shown.reference.address.scope),
  ).toBe(true);
});

it('reads the targets as own data: a getter, a Proxy and a text of no bound are never run, followed or held', () => {
  const { actions, open } = windowHost();
  const place = open('north');
  const route = { connection: 'north' };
  let ran = false;
  const record = Object.defineProperty({}, 'displayName', {
    enumerable: true,
    get() {
      ran = true;
      return 'run';
    },
  }) as unknown as ActionTargetV1['record'];
  const address = {
    provider: widget.provider,
    authority: widget.authority,
    type: widget.type,
    scope: [],
    id: 'a',
  };
  const hooked = new Proxy(
    { pluginID: owner.id, route, reference: { address } },
    {
      getOwnPropertyDescriptor() {
        throw new Error('read');
      },
    },
  ) as ActionTargetV1;
  actions.publish({}, place, {
    type: { pluginID: owner.id, route, typeTarget: widget },
    instance: hooked,
    current: () => true,
  });
  expect(actions.evidence()?.instance).toBeUndefined();
  actions.publish({}, place, {
    type: { pluginID: owner.id, route, typeTarget: widget },
    instance: { pluginID: owner.id, route, reference: { address }, record },
    current: () => true,
  });
  expect(ran).toBe(false);
  expect(actions.evidence()?.instance).toBeDefined();
  expect(actions.evidence()?.instance).not.toHaveProperty('label');
  const huge: ActionTargetV1 = {
    pluginID: owner.id,
    route,
    reference: { address: { ...address, id: 'x'.repeat(20_000) } },
  };
  actions.publish({}, place, {
    type: { pluginID: owner.id, route, typeTarget: widget },
    instance: huge,
    current: () => true,
  });
  expect(actions.evidence()?.instance).toBeUndefined();
});

it('projects no evidence once the page says it is not current, and it again when it is', () => {
  const { actions, open } = windowHost();
  const place = open('north');
  let current = true;
  const type: ActionTargetV1 = {
    pluginID: owner.id,
    route: { connection: 'north' },
    typeTarget: widget,
  };
  actions.publish({}, place, { type, current: () => current });
  expect(actions.evidence()).toBeDefined();
  current = false;
  expect(actions.evidence()).toBeUndefined();
  current = true;
  expect(actions.evidence()).toBeDefined();
});

it('gives the page context no row of the scope the person left, before the list has rebound to the new one', () => {
  const zone = {
    dimension: 'zone',
    label: 'Zone',
    icon: 'globe',
    words: { all: 'All', other: 'zones', search: 'Search', empty: 'None' },
  } as const;
  const scoped = { ...owner, contribution: acme({ scopes: [zone] }) };
  const plugins = pluginSource([scoped]);
  const connections = connectionStore([north]);
  const tabs = createTabsStore({
    contributions: { describe: () => undefined, availability: () => ({ state: 'available' }) },
  });
  const scopes = createScopeSelection();
  const parts = createTabContextStore();
  stops.push(parts.attach(tabs));
  const source = createPageContext({
    tabs,
    plugins,
    connections,
    scopes,
    parts,
    panel: boot().store,
    actions: () => actions,
  });
  const actions = createActionHost({
    plugins,
    connections,
    tabs,
    facts: source.facts,
    load: async () => [],
  });
  stops.push(actions.attach());
  tabs.open(
    { route: { plugin: owner.id, contribution: 'widgets', params: { connection: 'north' } } },
    { how: 'new' },
  );
  const { active, tabs: byId } = tabs.getSnapshot();
  const place = {
    entry: scoped,
    location: byId[active ?? ''].location,
    tabId: active ?? '',
    connection: 'north',
  };
  // As a list page publishes: its evidence is current while the choice of scope is the one it was bound to.
  const bound = scopes.get(owner.id, 'north', [zone]);
  const route = { connection: 'north' };
  const type: ActionTargetV1 = { pluginID: owner.id, route, typeTarget: widget };
  const instance: ActionTargetV1 = {
    pluginID: owner.id,
    route,
    reference: {
      address: {
        provider: widget.provider,
        authority: widget.authority,
        type: widget.type,
        scope: [],
        id: 'old-row',
      },
    },
  };
  actions.publish({}, place, {
    type,
    instance,
    current: () => scopes.get(owner.id, 'north', [zone]) === bound,
  });
  expect(source.get()?.focus).toMatchObject({ reference: { address: { id: 'old-row' } } });
  scopes.set(owner.id, 'north', zone, ['east']);
  const record = source.get();
  expect(record?.scope).toEqual([{ dimension: 'zone', values: ['east'] }]);
  expect(record?.focus).toBeUndefined();
  expect(record?.subject).toBeUndefined();
});

it('projects the evidence of a new visit of the same tab as another visit', () => {
  const { actions, open, tabs } = windowHost();
  const place = open('north');
  const slot = {};
  const type: ActionTargetV1 = {
    pluginID: owner.id,
    route: { connection: 'north' },
    typeTarget: widget,
  };
  actions.publish(slot, place, { type, current: () => true });
  const first = actions.evidence();
  open('south');
  tabs.activate(place.tabId);
  actions.publish(slot, place, { type, current: () => true });
  const second = actions.evidence();
  expect(second?.tabId).toBe(first?.tabId);
  expect(second?.visit).not.toBe(first?.visit);
});

// A page's apply through the window's real action host and facts and the loader's admission: the record that leaves the window is the one the page on screen
// published, verified as an invocation of the page's own action is, and the run is withdrawn when that stops being so.
function applyWindow() {
  const harness = windowHost();
  const { actions, facts, tabs, plugins, connections } = harness;
  /** What the window said of a question it took back: whether because another object stood there. */
  const closed: boolean[] = [];
  stops.push(
    providePageApplyGate((pluginID, ask) =>
      admitPageApply(
        {
          facts,
          record: () => actions.applyRecord(),
          closed: (replaced) => {
            closed.push(replaced);
          },
          kept: (active, plugin, connection) =>
            tabs.getSnapshot().tabs[active.tabId]?.location === active.location &&
            actions.connectionReady(plugin, connection),
          subscribe: (listener) => {
            const unsubscribe = [
              tabs.subscribe(listener),
              actions.subscribe(listener),
              plugins.subscribe(listener),
              connections.subscribe(listener),
            ];
            return () => {
              for (const stop of unsubscribe) {
                stop();
              }
            };
          },
        },
        pluginID,
        ask,
      ),
    ),
  );
  const record = (id: string, incarnation = 'first'): ActionTargetV1 => ({
    pluginID: owner.id,
    route: { connection: 'north' },
    reference: {
      address: {
        provider: widget.provider,
        authority: widget.authority,
        type: widget.type,
        scope: [],
        id,
      },
      incarnation,
    },
  });
  const apply = (id = 'a', on = 'north', incarnation = 'first') => ({
    route: { connection: on },
    action: APPLY_ACTION,
    input: { kind: 'map', value: { expectedRevision: { kind: 'string', value: 'r1' } } },
    reference: {
      address: {
        provider: widget.provider,
        authority: widget.authority,
        type: widget.type,
        scope: [],
        id,
      },
      incarnation,
    },
  });
  // The host as the runtime's run lane is to the loader: it waits for readiness, checks the page at send (nothing is sent when it is stale or stopped), and
  // then answers what the host answered. A withdrawal is the host's answer too.
  const ok: ActionOutcome = { status: 'ok', value: { kind: 'null' } };
  const host: {
    ready: Promise<void>;
    answer: Promise<ActionOutcome>;
    withdrawn: Promise<boolean>;
  } = { ready: Promise.resolve(), answer: Promise.resolve(ok), withdrawn: Promise.resolve(false) };
  const sent: unknown[] = [];
  const withdrawals: unknown[] = [];
  const send: PageRunTransport = {
    run: vi.fn(async () => ok),
    apply: vi.fn(
      async (
        request: ActionRequestV2,
        signal: AbortSignal,
        hooks: PageApplyHooks,
      ): Promise<ActionOutcome> => {
        await host.ready;
        if (signal.aborted) {
          return { status: 'cancelled' };
        }

        if (!hooks.current()) {
          return {
            status: 'error',
            code: 'RESET_REQUIRED',
            message: 'The action target changed before the action was sent.',
          };
        }

        hooks.sent();
        sent.push(request);
        return host.answer;
      },
    ),
    withdraw: vi.fn(async (request) => {
      withdrawals.push(request);
      return host.withdrawn;
    }),
  };
  return { ...harness, record, apply, sent, send, host, withdrawals, closed };
}

/** The nonce the window sent with an apply (its operation id). */
const nonceOf = (request: unknown): unknown =>
  typeof request === 'object' && request !== null && 'operationId' in request
    ? request.operationId
    : undefined;

it("sends a page's apply of the record on screen as the window built it, and refuses any other", async () => {
  const { actions, open, record, apply, send, sent } = applyWindow();
  const place = open('north');
  actions.publish({}, place, { instance: record('a'), current: () => true });
  await expect(
    runPageRequest(owner.id, apply(), new AbortController().signal, send),
  ).resolves.toEqual({ status: 'ok', value: { kind: 'null' } });
  // The window names each apply with a fresh nonce of its own, which a withdrawal repeats.
  expect(sent[0]).toEqual({
    route: { connection: 'north' },
    action: APPLY_ACTION,
    reference: record('a').reference,
    input: apply().input,
    operationId: expect.stringMatching(/^[A-Za-z0-9._-]{1,64}$/),
  });
  expect(Object.isFrozen(sent[0])).toBe(true);
  await expect(
    runPageRequest(owner.id, apply(), new AbortController().signal, send),
  ).resolves.toMatchObject({ status: 'ok' });
  expect(nonceOf(sent[1])).not.toBe(nonceOf(sent[0]));
  for (const [plugin, request] of [
    ['other', apply()],
    [owner.id, apply('a', 'south')],
    [owner.id, apply('b')],
    [owner.id, apply('a', 'north', 'second')],
  ] as const) {
    await expect(
      runPageRequest(plugin, request, new AbortController().signal, send),
    ).resolves.toEqual({ status: 'denied' });
  }

  expect(send.apply).toHaveBeenCalledTimes(2);
});

it('uses the record as it was published: a page that changes its published object in place names nothing new', async () => {
  const { actions, open, record, apply, send, sent } = applyWindow();
  const place = open('north');
  const published = record('a') as { reference: { address: { id: string }; incarnation: string } };
  actions.publish({}, place, { instance: published as ActionTargetV1, current: () => true });
  published.reference.address.id = 'b';
  published.reference.incarnation = 'second';
  await expect(
    runPageRequest(owner.id, apply('b', 'north', 'second'), new AbortController().signal, send),
  ).resolves.toEqual({ status: 'denied' });
  await expect(
    runPageRequest(owner.id, apply(), new AbortController().signal, send),
  ).resolves.toMatchObject({ status: 'ok' });
  expect(sent).toEqual([expect.objectContaining({ reference: record('a').reference })]);
  expect(actions.evidence()?.instance).toMatchObject({ reference: record('a').reference });
});

it("refuses a record that the page's own verification no longer holds, as an invocation of its own action would be", async () => {
  const { actions, open, record, apply, send } = applyWindow();
  const place = open('north');
  let held = false;
  actions.publish({}, place, { instance: record('a'), current: () => true, verify: () => held });
  // The evidence of discovery is there; the check made before an invocation is not.
  expect(actions.evidence()?.instance).toBeDefined();
  await expect(
    runPageRequest(owner.id, apply(), new AbortController().signal, send),
  ).resolves.toEqual({ status: 'denied' });
  held = true;
  await expect(
    runPageRequest(owner.id, apply(), new AbortController().signal, send),
  ).resolves.toMatchObject({ status: 'ok' });
});

it('refuses a page that is not on screen', async () => {
  const { actions, open, record, apply, send } = applyWindow();
  const place = open('north');
  actions.publish({}, place, { instance: record('a'), current: () => true });
  open('north');
  await expect(
    runPageRequest(owner.id, apply(), new AbortController().signal, send),
  ).resolves.toEqual({ status: 'denied' });
  expect(send.apply).not.toHaveBeenCalled();
});

it('finishes a save that was pressed when another tab comes on screen, before it is sent and after', async () => {
  const { actions, open, record, apply, send, sent, host, withdrawals, closed } = applyWindow();
  const place = open('north');
  actions.publish({}, place, { instance: record('a'), current: () => true });
  const { promise: ready, resolve: readied } = Promise.withResolvers<void>();
  const { promise: answered, resolve: answer } = Promise.withResolvers<ActionOutcome>();
  host.ready = ready;
  host.answer = answered;
  const outcome = runPageRequest(owner.id, apply(), new AbortController().signal, send);
  open('south');
  readied();
  await vi.waitFor(() => {
    expect(sent).toHaveLength(1);
  });
  open('north');
  answer({ status: 'ok', value: { kind: 'null' } });
  await expect(outcome).resolves.toMatchObject({ status: 'ok' });
  expect([closed, withdrawals]).toEqual([[], []]);
});

it.each([
  ['another object', 'b', 'first', false],
  ['another of its name', 'a', 'second', true],
])(
  'takes a save back when its page comes on screen again with %s',
  async (_what, id, incarnation, replaced) => {
    const { actions, open, record, apply, send, sent, host, closed, tabs } = applyWindow();
    const place = open('north');
    const slot = {};
    actions.publish(slot, place, { instance: record('a'), current: () => true });
    const { promise: ready, resolve: readied } = Promise.withResolvers<void>();
    host.ready = ready;
    const outcome = runPageRequest(owner.id, apply(), new AbortController().signal, send);
    open('south');
    tabs.activate(place.tabId);
    actions.publish(slot, place, { instance: record(id, incarnation), current: () => true });
    readied();
    await expect(outcome).resolves.toMatchObject(
      replaced ? { status: 'error', code: 'CONFLICT' } : { status: 'denied', withdrawn: true },
    );
    expect([sent, closed]).toEqual([[], [replaced]]);
  },
);

it('denies an apply whose page moved before it was sent, and sends nothing', async () => {
  for (const navigate of ['a closed tab', 'another record'] as const) {
    const { actions, open, record, apply, send, sent, host, withdrawals, closed, tabs } =
      applyWindow();
    const place = open('north');
    const slot = {};
    actions.publish(slot, place, { instance: record('a'), current: () => true });
    const { promise: ready, resolve: readied } = Promise.withResolvers<void>();
    host.ready = ready;
    const outcome = runPageRequest(owner.id, apply(), new AbortController().signal, send);
    if (navigate === 'a closed tab') {
      tabs.close(place.tabId, { confirmed: true });
    } else {
      actions.publish(slot, place, { instance: record('b'), current: () => true });
    }

    readied();
    await expect(outcome).resolves.toEqual({ status: 'denied', withdrawn: true });
    // A page that predates `withdrawn` reads a decline, so the window says it too.
    expect(closed).toEqual([false]);
    expect(sent).toEqual([]);
    expect(withdrawals).toEqual([]);
    for (const stop of stops.splice(0).reverse()) {
      stop();
    }
  }
});

it("withdraws a sent apply when the page moves while the person is asked, and answers the host's outcome: denied when the host withdrew it, the real outcome after the yes", async () => {
  const failed: ActionOutcome = {
    status: 'error',
    code: 'CONFLICT',
    message: 'The resource changed since it was read.',
  };
  const ok: ActionOutcome = { status: 'ok', value: { kind: 'null' } };
  const declined: ActionOutcome = { status: 'denied' };
  for (const [hostSays, withdrawn, expected] of [
    [declined, true, { status: 'denied', withdrawn: true }],
    [declined, false, declined],
    [ok, false, ok],
    [failed, false, failed],
  ] as const) {
    const { actions, open, record, apply, send, sent, host, withdrawals, closed, tabs } =
      applyWindow();
    const place = open('north');
    actions.publish({}, place, { instance: record('a'), current: () => true });
    const { promise: answered, resolve: answer } = Promise.withResolvers<ActionOutcome>();
    host.answer = answered;
    host.withdrawn = Promise.resolve(withdrawn);
    const { promise: asked, resolve: ask } = Promise.withResolvers<void>();
    vi.mocked(send.apply).mockImplementationOnce(async (request, _signal, hooks) => {
      hooks.current();
      hooks.sent();
      sent.push(request);
      ask();
      return answered;
    });
    const outcome = runPageRequest(owner.id, apply(), new AbortController().signal, send);
    await asked;
    tabs.close(place.tabId, { confirmed: true });
    // The window asks the host to withdraw what it has not been told yes to, naming the record, no document, and the nonce of this apply.
    expect(withdrawals).toEqual([
      {
        route: { connection: 'north' },
        action: APPLY_ACTION,
        reference: record('a').reference,
        input: { kind: 'null' },
        operationId: nonceOf(sent[0]),
      },
    ]);
    answer(hostSays);
    await expect(outcome).resolves.toEqual(expected);
    // The window says what it took back, and nothing of an answer that was the person's or the host's.
    expect(closed).toEqual(withdrawn ? [false] : []);
    for (const stop of stops.splice(0).reverse()) {
      stop();
    }
  }
});

it("sends beside the edit the object as the page was shown it at the revision the edit was made of, and never the page's own word for it", async () => {
  const { actions, open, record, apply, send, sent } = applyWindow();
  const place = open('north');
  // As a page publishes its object: the record it shows goes with the target.
  const shown = Object.assign(record('a'), {
    record: { sourceRevision: 'r1', body: { ready: 1 }, coverage: { kind: 'complete' } },
  });
  actions.publish({}, place, { instance: shown, current: () => true });
  const asked = apply();
  const forged = {
    ...asked,
    input: { kind: 'map', value: { ...asked.input.value, base: { kind: 'map', value: {} } } },
  };
  await runPageRequest(owner.id, forged, new AbortController().signal, send);
  const earlier = { kind: 'map', value: { expectedRevision: { kind: 'string', value: 'r0' } } };
  await runPageRequest(owner.id, { ...asked, input: earlier }, new AbortController().signal, send);
  expect(sent).toEqual([
    expect.objectContaining({
      input: {
        kind: 'map',
        value: {
          ...asked.input.value,
          base: { kind: 'map', value: { ready: { kind: 'int64', value: '1' } } },
        },
      },
    }),
    // The window was not shown what that one was made of: it says nothing of it.
    expect.objectContaining({ input: earlier }),
  ]);
});

it('leaves the object as read out where the request would not carry it beside the edit, and sends the edit', async () => {
  const { actions, open, record, apply, send, sent } = applyWindow();
  const place = open('north');
  // Once it is within what one request holds; twice it is not.
  const items = Array.from({ length: 50_000 }, () => 'x');
  const shown = Object.assign(record('a'), {
    record: { sourceRevision: 'r1', body: { items }, coverage: { kind: 'complete' } },
  });
  actions.publish({}, place, { instance: shown, current: () => true });
  const asked = apply();
  const object = {
    kind: 'map',
    value: { items: { kind: 'list', value: items.map((value) => ({ kind: 'string', value })) } },
  };
  const input = { kind: 'map', value: { ...asked.input.value, object } };
  await runPageRequest(owner.id, { ...asked, input }, new AbortController().signal, send);
  expect(sent).toEqual([expect.objectContaining({ input })]);
});

// The window can take an apply back after the person's yes too, while the host reads the object once more: what it says claims nothing about their answer.
it('says of an apply it took back that nothing was changed, and nothing of whether it was approved', () => {
  for (const replaced of [false, true]) {
    expect(takenBackSentence(replaced)).toMatch(/Nothing was changed\.$/);
    expect(takenBackSentence(replaced)).not.toMatch(/approv/i);
  }
});

/** A sent apply whose question is open, and the window's own record of the object published under it. */
async function openQuestion() {
  const harness = applyWindow();
  const { actions, open, record, apply, send, sent, host } = harness;
  const place = open('north');
  const slot = {};
  let held = true;
  const publish = (version: string, incarnation = 'first') => {
    actions.publish(slot, place, {
      instance: record('a', incarnation),
      instanceRevision: version,
      current: () => true,
      verify: () => held,
    });
  };

  publish('1');
  const { promise: answered, resolve: answer } = Promise.withResolvers<ActionOutcome>();
  const { promise: asked, resolve: ask } = Promise.withResolvers<void>();
  host.answer = answered;
  vi.mocked(send.apply).mockImplementationOnce(async (request, _signal, hooks) => {
    hooks.current();
    hooks.sent();
    sent.push(request);
    ask();
    return answered;
  });
  const outcome = runPageRequest(owner.id, apply(), new AbortController().signal, send);
  await asked;
  return {
    ...harness,
    publish,
    answer,
    outcome,
    stale: () => {
      held = false;
    },
  };
}

describe('an apply whose question is open', () => {
  afterEach(() => {
    Reflect.deleteProperty(document, 'hidden');
  });

  it('keeps the question while the page reads a newer version of the object, and while its window is covered', async () => {
    const { publish, stale, answer, outcome, withdrawals, closed } = await openQuestion();
    // What the page published is behind what it now reads, then it publishes the newer version.
    stale();
    publish('2');
    cover(true);
    cover(false);
    expect(withdrawals).toEqual([]);
    expect(closed).toEqual([]);
    answer({ status: 'ok', value: { kind: 'null' } });
    await expect(outcome).resolves.toMatchObject({ status: 'ok' });
  });

  it('closes the question when another object of that name stands there, and says that the object changed, not that anyone declined', async () => {
    const { publish, answer, outcome, host, withdrawals, closed } = await openQuestion();
    host.withdrawn = Promise.resolve(true);
    publish('2', 'second');
    expect(withdrawals).toHaveLength(1);
    answer({ status: 'denied' });
    await expect(outcome).resolves.toEqual({
      status: 'error',
      code: 'CONFLICT',
      message: 'The object changed. Review again.',
      unchanged: true,
    });
    expect(closed).toEqual([true]);
  });
});

/** What the engine does to the document of a window that is covered, or shown again. */
function cover(hidden: boolean): void {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
  document.dispatchEvent(new Event('visibilitychange'));
}

describe('the page while its window is covered', () => {
  afterEach(() => {
    Reflect.deleteProperty(document, 'hidden');
  });

  const route = { connection: 'north' };
  const type: ActionTargetV1 = { pluginID: owner.id, route, typeTarget: widget };
  const instance: ActionTargetV1 = {
    pluginID: owner.id,
    route,
    reference: {
      address: {
        provider: widget.provider,
        authority: widget.authority,
        type: widget.type,
        scope: [],
        id: 'a',
      },
      incarnation: 'first',
    },
  };

  it('keeps what the page published, the same object, and admits nothing of the page to act on', () => {
    const { actions, open } = windowHost();
    const place = open('north');
    const slot = {};
    actions.publish(slot, place, { type, instance, current: () => true });
    const held = actions.evidence();
    expect(held?.instance).toMatchObject({ reference: { incarnation: 'first' } });
    const told = vi.fn();
    stops.push(actions.subscribe(told));

    cover(true);
    expect(told).toHaveBeenCalled();
    expect(actions.evidence()).toBe(held);
    expect(actions.applyRecord()).toBeUndefined();
    expect(actions.active()).toEqual([]);

    // Shown again, it is still the same until the page publishes again.
    cover(false);
    expect(actions.evidence()).toBe(held);
    actions.publish(slot, place, { type, instance, current: () => true });
    expect(actions.evidence()).toEqual(held);
    actions.publish(slot, place, { type, current: () => false });
    expect(actions.evidence()).toBeUndefined();
  });

  it('keeps what it held when the window was covered, whatever the page publishes meanwhile', () => {
    const { actions, open, connections } = windowHost();
    const place = open('north');
    const slot = {};
    actions.publish(slot, place, { type, instance, current: () => true });
    const held = actions.evidence();

    cover(true);
    const other: ActionTargetV1 = {
      ...instance,
      reference: { ...instance.reference!, incarnation: 'second' },
    };
    actions.publish(slot, place, { type, instance: other, current: () => true });
    // Anything the window hears while it is covered has the host look at its place again.
    connections.set({});
    expect(actions.evidence()).toBe(held);
  });

  it('lets a write that was pressed on the page go on while the page is covered', async () => {
    const cancel = vi.fn(async () => undefined);
    nativeStart
      .mockReset()
      .mockReturnValue(Object.assign(new Promise<never>(() => undefined), { cancel }));
    const { actions, open, requests } = windowHost();
    const place = open('north');
    const slot = {};
    actions.publish(slot, place, { type, current: () => !document.hidden });
    requests[3].resolve([{ ...descriptor('restart', 'type'), effect: 'write' }]);
    await nextTurn();
    const item = actions.active().find((candidate) => candidate.ref.action === 'restart')!;
    const run = actions.runner.runAction(item, { current: actions.pin() }).catch(() => undefined);
    await vi.waitFor(() => {
      expect(nativeStart).toHaveBeenCalledOnce();
    });

    cover(true);
    cover(false);
    expect(cancel).not.toHaveBeenCalled();

    // Its page left is another matter: the window takes the call back.
    open('south');
    await vi.waitFor(() => {
      expect(cancel).toHaveBeenCalledOnce();
    });
    await run;
  });

  it('keeps nothing of a page that is left while it is covered', () => {
    const { actions, open, tabs } = windowHost();
    const place = open('north');
    actions.publish({}, place, { type, instance, current: () => true });

    cover(true);
    open('south');
    expect(actions.evidence()).toBeUndefined();
    tabs.activate(place.tabId);
    expect(actions.evidence()).toBeUndefined();
  });

  it('gives the record of a list its type while the list is covered', () => {
    const { actions, open, tabs, plugins, connections } = windowHost();
    const source = createPageContext({
      tabs,
      plugins,
      connections,
      scopes: undefined,
      parts: createTabContextStore(),
      panel: boot().store,
      actions: () => actions,
    });
    const place = open('north');
    actions.publish({}, place, { type, current: () => true });
    stops.push(source.subscribe(() => undefined));
    const shown = source.get();
    expect(shown?.subject).toMatchObject({ kind: 'type', type: widget.type });

    cover(true);
    expect(source.get()).toBe(shown);
    cover(false);
    expect(source.get()).toBe(shown);
  });
});
