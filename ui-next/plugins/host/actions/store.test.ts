import { describe, expect, it, vi } from 'vitest';
import { ErrorTypes, type ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { createActionStore, type ActionStore } from './store';
import { HOST_DELETE_ENTRY, HOST_PLUGIN, type ActionTargetV1 } from './types';

const a: ActionTargetV1 = {
  pluginID: 'example',
  route: { connection: 'a' },
  reference: {
    address: { provider: 'example', authority: 'one', type: 'widget', scope: [], id: 'one' },
  },
};
const b: ActionTargetV1 = { ...a, route: { connection: 'b' } };
const type: ActionTargetV1 = {
  pluginID: a.pluginID,
  route: a.route,
  typeTarget: { provider: 'example', authority: 'one', type: 'widget', scope: [] },
};

function descriptor(id: string, patch: Partial<ActionDescriptor> = {}): ActionDescriptor {
  return {
    id,
    label: id,
    description: '',
    icon: '',
    scope: 'instance',
    streaming: false,
    effect: 'write',
    ...patch,
  };
}

function deferredCatalog() {
  const requests: Array<{
    connection: string;
    type: string;
    resolve: (list: readonly ActionDescriptor[]) => Promise<readonly ActionDescriptor[]>;
    reject: (reason: unknown) => Promise<void>;
  }> = [];
  const load = vi.fn(async (_plugin: string, route: ActionTargetV1['route'], key: string) => {
    const { promise, resolve, reject } = Promise.withResolvers<readonly ActionDescriptor[]>();
    const index = requests.length;
    requests.push({
      connection: route.connection,
      type: key,
      async resolve(list) {
        resolve(list);
        // Wait for the loader's returned promise, which the store is already observing.
        return load.mock.results[index].value;
      },
      async reject(reason) {
        reject(reason);
        await load.mock.results[index].value.catch(() => undefined);
      },
    });
    return promise;
  });
  return { store: createActionStore(load), requests, load };
}

const ids = (store: ActionStore, target: ActionTargetV1) =>
  store.items(target).map((item) => item.ref.action);

describe('window action store', () => {
  it.each([
    ['an empty', []],
    ['a hidden-only', [descriptor('tidy', { hidden: true })]],
  ] as const)(
    'says that %s catalog was invalidated, though it offered nothing',
    async (_name, list) => {
      const { store, requests } = deferredCatalog();
      store.retain(a);
      await requests[0].resolve(list);
      await Promise.resolve();
      expect(store.typeCatalog(a.pluginID, 'a', 'widget').state).toBe('ready');

      const changed = vi.fn();
      store.subscribe(changed);
      store.invalidate(a.pluginID, 'a');
      expect(changed).toHaveBeenCalled();
      expect(store.typeCatalog(a.pluginID, 'a', 'widget').state).toBe('unread');
    },
  );

  it('answers every declaration of a type it read, those it offers nobody included, and whether it was read', async () => {
    const { store, requests } = deferredCatalog();
    const read = () => store.typeCatalog(a.pluginID, 'a', 'widget');
    expect(read().state).toBe('unread');
    store.retain(a);
    expect(read().state).toBe('unread');

    await requests[0].resolve([
      descriptor('shown'),
      descriptor('hidden', { hidden: true }),
      descriptor('page', { effect: 'open-ui' }),
    ]);

    expect(read().state).toBe('ready');
    expect([...read().declared.keys()]).toEqual(['shown', 'hidden', 'page']);
    expect(ids(store, a)).toEqual(['shown']);
  });

  it('loads on retain, shares a catalog across instance and type, and projects only their own scopes', async () => {
    const { store, requests } = deferredCatalog();
    const connection = { pluginID: a.pluginID, route: a.route };
    const plugin = { ...connection, route: { connection: '' } };
    const otherType: ActionTargetV1 = {
      ...type,
      typeTarget: { ...type.typeTarget!, type: 'gadget' },
    };
    expect(ids(store, a)).toEqual([]);
    expect(requests).toHaveLength(0);
    const releaseA = store.retain(a);
    const releaseType = store.retain(type);
    store.retain(connection);
    store.retain(plugin);
    store.retain(otherType);
    expect(requests.map(({ connection, type }) => [connection, type])).toEqual([
      ['a', 'widget'],
      ['a', ''],
      ['', ''],
      ['a', 'gadget'],
    ]);
    await Promise.all([
      requests[0].resolve([
        descriptor('hidden', { hidden: true }),
        descriptor('agents-only', { presentation: { agentOnly: true } }),
        descriptor('read-by-caller', {
          effect: 'read',
          confirmation: { title: 'Read?', label: 'Read' },
        }),
        descriptor('read', { effect: 'read' }),
        descriptor('write', { confirmation: { title: 'Write?', label: 'Write' } }),
        descriptor('local-instance', { effect: 'open-ui' }),
        descriptor('local-type', { effect: 'open-ui', scope: 'type' }),
        descriptor('type', { scope: 'type' }),
      ]),
      requests[1].resolve([descriptor('connection', { scope: 'connection' })]),
      requests[2].resolve([descriptor('plugin', { scope: 'plugin' })]),
      requests[3].resolve([descriptor('gadget', { scope: 'type' })]),
    ]);
    expect(ids(store, a)).toEqual(['read', 'write']);
    expect(ids(store, type)).toEqual(['type']);
    expect(ids(store, connection)).toEqual(['connection']);
    expect(ids(store, plugin)).toEqual(['plugin']);
    expect(ids(store, otherType)).toEqual(['gadget']);
    const borrowed = structuredClone(a);
    const [item] = store.items(borrowed);
    borrowed.reference!.address.id = 'different';
    borrowed.route.connection = 'b';
    expect(item.ref.target.reference?.address.id).toBe('one');
    expect(item.ref.target.route.connection).toBe('a');
    expect(store.current(item)).toBe(true);
    expect(store.current({ ...item })).toBe(false);
    releaseA();
    releaseA();
    expect(store.current(item)).toBe(true);
    releaseType();
    expect(store.current(item)).toBe(false);
    expect(ids(store, a)).toEqual([]);
  });

  it('discovers instance descriptors from a retained type before any row exists', async () => {
    const { store, requests } = deferredCatalog();
    expect(store.instanceDescriptors(type)).toEqual([]);
    expect(requests).toHaveLength(0);
    const release = store.retain(type);
    await requests[0].resolve([
      descriptor('visible', {
        availability: {
          representation: 'native',
          reason: 'Paused.',
          when: [{ field: ['paused'], op: 'absent' }],
        },
      }),
      descriptor('hidden', { hidden: true }),
      descriptor('agents-only', { presentation: { agentOnly: true } }),
      descriptor('caller-only', {
        effect: 'read',
        confirmation: { title: 'Read?', label: 'Read' },
      }),
      descriptor('local', { effect: 'open-ui' }),
      descriptor('type', { scope: 'type' }),
    ]);
    expect(store.instanceDescriptors(type).map(({ id }) => id)).toEqual(['visible']);
    expect(ids(store, type)).toEqual(['type']);
    release();
    expect(store.instanceDescriptors(type)).toEqual([]);
  });

  it('keeps only explicitly registered native deletes current and out of plugin discovery', async () => {
    const { requests, load } = deferredCatalog();
    const deletion = descriptor(HOST_DELETE_ENTRY, { effect: 'destructive' });
    const store = createActionStore(load, undefined, async () => ({
      revision: 1,
      actions: [deletion],
    }));
    expect(
      store.registerBuiltinDelete({ ...a, reference: { ...a.reference!, incarnation: 'birth' } }),
    ).toBeUndefined();
    store.readHost();
    await vi.waitFor(() => {
      expect(store.hostEntry(HOST_DELETE_ENTRY)).toBeDefined();
    });
    const target = { ...a, reference: { ...a.reference!, incarnation: 'birth' } };
    expect(store.registerBuiltinDelete(a)).toBeUndefined();
    const first = store.registerBuiltinDelete(target)!;
    expect(first.item.descriptor).toBe(store.hostEntry(HOST_DELETE_ENTRY));
    expect(store.current(first.item)).toBe(true);
    expect(store.current({ ...first.item })).toBe(false);
    expect(requests).toHaveLength(0);

    store.retain(type);
    await requests[0].resolve([deletion, descriptor('legitimate-plugin-action')]);
    expect(ids(store, target)).toEqual(['legitimate-plugin-action']);
    expect(store.instanceDescriptors(type).map(({ id }) => id)).toEqual([
      'legitimate-plugin-action',
    ]);
    store.invalidate(a.pluginID, b.route.connection);
    expect(store.current(first.item)).toBe(true);
    store.invalidate(a.pluginID, a.route.connection);
    expect(store.current(first.item)).toBe(false);

    const second = store.registerBuiltinDelete(target)!;
    first.release();
    expect(store.current(second.item)).toBe(true);
    second.release();
    expect(store.current(second.item)).toBe(false);
    const atClose = store.registerBuiltinDelete(target)!;
    store.dispose();
    expect(store.current(atClose.item)).toBe(false);
  });

  describe('the host catalog', () => {
    const deletion = (patch: Partial<ActionDescriptor> = {}) =>
      descriptor(HOST_DELETE_ENTRY, {
        label: 'Delete',
        effect: 'destructive',
        bulk: true,
        ...patch,
      });
    const birth = { ...a, reference: { ...a.reference!, incarnation: 'birth' } };

    function hostStore(answers: Array<{ revision: number; actions: ActionDescriptor[] } | Error>) {
      const loadHost = vi.fn(async () => {
        const next = answers.shift();
        if (next === undefined || next instanceof Error) {
          throw next ?? new Error('no answer');
        }

        return next;
      });
      const store = createActionStore(async () => [], undefined, loadHost);
      const published = vi.fn();
      store.subscribe(published);
      return { store, loadHost, published };
    }

    async function settle(store: ActionStore, expected: number) {
      await vi.waitFor(() => {
        expect(store.hostItems()).toHaveLength(expected);
      });
    }

    it('lists each entry as an item of the host with no connection, and offers no delete without its entry', async () => {
      const { store } = hostStore([
        {
          revision: 1,
          actions: [descriptor('omniview/fixture.scan.v1', { scope: 'plugin', effect: 'read' })],
        },
      ]);
      expect(store.hostItems()).toEqual([]);
      store.readHost();
      await settle(store, 1);
      const [item] = store.hostItems();
      expect(item.ref.target).toEqual({ pluginID: HOST_PLUGIN, route: { connection: '' } });
      expect(item.ref.action).toBe('omniview/fixture.scan.v1');
      expect(store.current(item)).toBe(true);
      expect(store.registerBuiltinDelete(birth)).toBeUndefined();
      expect(Object.isFrozen(item.descriptor)).toBe(true);
    });

    it('drops an id that is not of the host form and a repeated id', async () => {
      const { store } = hostStore([
        {
          revision: 1,
          actions: [descriptor('plugin-owned'), deletion(), deletion({ label: 'Again' })],
        },
      ]);
      store.readHost();
      await settle(store, 1);
      expect(store.hostEntry('plugin-owned')).toBeUndefined();
      expect(store.hostEntry(HOST_DELETE_ENTRY)?.label).toBe('Delete');
    });

    it('reads again once for a change that arrives during a read, and publishes only a list that moved', async () => {
      const first = Promise.withResolvers<{ revision: number; actions: ActionDescriptor[] }>();
      const answers = [first.promise, Promise.resolve({ revision: 1, actions: [deletion()] })];
      const loadHost = vi.fn(async () => answers.shift()!);
      const store = createActionStore(async () => [], undefined, loadHost);
      const published = vi.fn();
      store.subscribe(published);
      store.readHost();
      store.readHost();
      store.readHost();
      expect(loadHost).toHaveBeenCalledTimes(1);
      first.resolve({ revision: 1, actions: [deletion()] });
      await vi.waitFor(() => {
        expect(loadHost).toHaveBeenCalledTimes(2);
      });
      await settle(store, 1);
      // The second answer was the same revision: one publication, not two.
      expect(published).toHaveBeenCalledTimes(1);
    });

    it('keeps an entry the host declared again, and retires a registered delete the host changed or removed', async () => {
      const { store, published } = hostStore([
        {
          revision: 1,
          actions: [deletion(), descriptor('omniview/fixture.scan.v1', { scope: 'plugin' })],
        },
        {
          revision: 2,
          actions: [
            deletion(),
            descriptor('omniview/fixture.scan.v1', { scope: 'plugin', label: 'Scan' }),
          ],
        },
        { revision: 3, actions: [deletion({ label: 'Remove' })] },
        { revision: 4, actions: [] },
      ]);
      store.readHost();
      await settle(store, 2);
      const [first] = store.hostItems();
      const registered = store.registerBuiltinDelete(birth)!;
      store.readHost();
      await vi.waitFor(() => {
        expect(store.hostEntry('omniview/fixture.scan.v1')?.label).toBe('Scan');
      });
      expect(store.hostItems()[0]).toBe(first);
      expect(store.current(registered.item)).toBe(true);
      store.readHost();
      await settle(store, 1);
      expect(store.current(registered.item)).toBe(false);
      expect(store.registerBuiltinDelete(birth)?.item.descriptor.label).toBe('Remove');
      store.readHost();
      await settle(store, 0);
      expect(store.registerBuiltinDelete(birth)).toBeUndefined();
      expect(published).toHaveBeenCalled();
    });

    it('says when the list could not be read, once, and when it can be read again; the retry owed reads only after a failure', async () => {
      const { store, loadHost, published } = hostStore([
        new Error('offline'),
        { revision: 1, actions: [deletion()] },
      ]);
      expect(store.hostState()).toBe('unread');
      store.retryHost();
      expect(loadHost).not.toHaveBeenCalled();
      store.readHost();
      await vi.waitFor(() => {
        expect(store.hostState()).toBe('failed');
      });
      expect(published).toHaveBeenCalledTimes(1);
      store.retryHost();
      await settle(store, 1);
      expect(store.hostState()).toBe('ready');
      store.retryHost();
      expect(loadHost).toHaveBeenCalledTimes(2);
    });

    it('keeps the last list while a later read fails, and publishes the recovery even when the revision did not move', async () => {
      const { store, published } = hostStore([
        { revision: 1, actions: [deletion()] },
        new Error('offline'),
        { revision: 1, actions: [deletion()] },
      ]);
      store.readHost();
      await settle(store, 1);
      const held = store.hostEntry(HOST_DELETE_ENTRY);
      published.mockClear();
      store.readHost();
      await vi.waitFor(() => {
        expect(store.hostState()).toBe('failed');
      });
      expect(store.hostEntry(HOST_DELETE_ENTRY)).toBe(held);
      expect(published).toHaveBeenCalledTimes(1);
      store.retryHost();
      await vi.waitFor(() => {
        expect(store.hostState()).toBe('ready');
      });
      expect(published).toHaveBeenCalledTimes(2);
    });

    it('asks again after a failed read only when discovery is retried', async () => {
      const { store, loadHost } = hostStore([
        new Error('offline'),
        { revision: 1, actions: [deletion()] },
      ]);
      store.readHost();
      await vi.waitFor(() => {
        expect(loadHost).toHaveBeenCalledTimes(1);
      });
      store.retryFailedDiscovery();
      await settle(store, 1);
      store.retryFailedDiscovery();
      expect(loadHost).toHaveBeenCalledTimes(2);
    });
  });

  it('does not resurrect a released A request after switching A–B–A', async () => {
    const { store, requests } = deferredCatalog();
    const releaseA = store.retain(a);
    releaseA();
    const releaseB = store.retain(b);
    releaseB();
    const releaseNewA = store.retain(a);
    await Promise.all([
      requests[0].resolve([descriptor('old-a')]),
      requests[1].resolve([descriptor('old-b')]),
    ]);
    expect(ids(store, a)).toEqual([]);
    expect(ids(store, b)).toEqual([]);
    await requests[2].resolve([descriptor('new-a')]);
    releaseA();
    expect(ids(store, a)).toEqual(['new-a']);
    releaseNewA();
    expect(ids(store, a)).toEqual([]);
  });

  it('retires only invalidated generations and ignores their in-flight completions', async () => {
    const { store, requests } = deferredCatalog();
    store.retain(a);
    store.retain(b);
    await Promise.all([
      requests[0].resolve([descriptor('same')]),
      requests[1].resolve([descriptor('other')]),
    ]);
    const [oldA] = store.items(a);
    const [oldB] = store.items(b);
    store.invalidate(a.pluginID, a.route.connection);
    expect(store.current(oldA)).toBe(false);
    expect(store.current(oldB)).toBe(true);
    expect(ids(store, a)).toEqual([]);
    store.invalidate(a.pluginID, a.route.connection);
    await requests[3].resolve([descriptor('same')]);
    const [newA] = store.items(a);
    await requests[2].resolve([descriptor('stale')]);
    expect(ids(store, a)).toEqual(['same']);
    expect(store.current(oldA)).toBe(false);
    expect(store.current(newA)).toBe(true);
    store.invalidate(a.pluginID);
    expect(store.current(newA)).toBe(false);
    expect(store.current(oldB)).toBe(false);
  });

  it('observes new snapshots after subscribing without delivering an older publication to replacement subscriptions', async () => {
    const { store, requests } = deferredCatalog();
    const before = store.snapshot();
    store.retain(a);
    await requests[0].resolve([descriptor('ready')]);
    const observed: number[] = [];
    const listener = () => observed.push(store.snapshot());
    const unsubscribeFirst = store.subscribe(() => {
      unsubscribeFirst();
      unsubscribeOld();
      store.subscribe(listener);
    });
    const unsubscribeOld = store.subscribe(listener);
    expect(store.snapshot()).not.toBe(before);
    expect(ids(store, a)).toEqual(['ready']);
    store.invalidate(a.pluginID);
    expect(observed).toEqual([]);
    await requests[1].resolve([descriptor('reloaded')]);
    expect(observed).toEqual([store.snapshot()]);
  });

  it('bounds discovery resets and never reloads a released observation', async () => {
    const { store, requests } = deferredCatalog();
    const reset = {
      type: ErrorTypes.RESOURCE_RESET_REQUIRED,
      code: 'RESET_REQUIRED',
      status: 409,
      title: 'Reset required',
      detail: 'Catalog changed.',
    };
    const release = store.retain(a);
    await requests[0].resolve([descriptor('old')]);
    const [item] = store.items(a);
    store.refreshAfterReset(item);
    expect(ids(store, a)).toEqual([]);
    await requests[1].reject(reset);
    expect(requests).toHaveLength(3);
    await requests[2].reject(reset);
    expect(requests).toHaveLength(3);
    expect(ids(store, a)).toEqual([]);
    expect(store.current(item)).toBe(false);

    store.invalidate(a.pluginID, a.route.connection);
    release();
    await requests[3].reject(reset);
    store.retryFailedDiscovery();
    expect(requests).toHaveLength(4);
    expect(ids(store, a)).toEqual([]);
  });

  it('retries failed discovery when another consumer retains the same catalog', async () => {
    const { store, requests } = deferredCatalog();
    const release = store.retain(a);
    await requests[0].resolve([descriptor('old')]);
    const [old] = store.items(a);
    store.refreshAfterReset(old);
    await requests[1].reject(new Error('Temporary discovery failure'));
    expect(ids(store, a)).toEqual([]);

    const releaseType = store.retain(type);
    const releaseRow = store.retain(a);
    store.retryFailedDiscovery();
    expect(requests).toHaveLength(3);
    releaseType();
    releaseRow();

    await requests[2].resolve([descriptor('updated')]);
    expect(ids(store, a)).toEqual(['updated']);
    expect(store.current(old)).toBe(false);
    release();
  });

  it('suppresses errors until explicit refresh, and dispose fences later completion', async () => {
    const finish = Promise.withResolvers<readonly ActionDescriptor[]>();
    const load = vi.fn(async () => finish.promise);
    load.mockRejectedValueOnce(new Error('disconnected'));
    const store = createActionStore(load);
    store.retain(a);
    await load.mock.results[0].value.catch(() => undefined);
    expect(ids(store, a)).toEqual([]);
    expect(load).toHaveBeenCalledTimes(1);
    store.invalidate(a.pluginID);
    expect(load).toHaveBeenCalledTimes(2);
    store.dispose();
    const retired = store.snapshot();
    finish.resolve([descriptor('too-late')]);
    await load.mock.results[1].value;
    expect(ids(store, a)).toEqual([]);
    expect(store.snapshot()).toBe(retired);
  });

  it('uses matching record evidence without retaining it on the item', async () => {
    const { store, requests } = deferredCatalog();
    store.retain(a);
    await requests[0].resolve([
      descriptor('run', {
        availability: {
          representation: 'native',
          reason: 'Already paused.',
          when: [{ field: ['paused'], op: 'absent' }],
        },
      }),
    ]);
    const [withEvidence] = store.items({
      ...a,
      record: {
        reference: a.reference!,
        representation: { id: 'native', revision: '1' },
        coverage: { kind: 'complete', paths: [] },
        body: {},
      },
    });
    const [withoutEvidence] = store.items(a);
    expect(withEvidence.disabledReason).toBeUndefined();
    expect(withEvidence.ref.target).not.toHaveProperty('record');
    expect(withoutEvidence.disabledReason).toMatch(/unavailable/i);
  });

  it('binds only a required top-level string to the exact revision of the matching instance', async () => {
    const { store, requests } = deferredCatalog();
    const reference = { ...a.reference!, incarnation: 'original' };
    const target = { ...a, reference };
    const paramsSchema = {
      type: 'object',
      required: ['expectedSourceRevision'],
      properties: { expectedSourceRevision: { type: 'string' } },
    } as const;
    store.retain(target);
    await requests[0].resolve([
      descriptor('bound', { paramsSchema }),
      descriptor('optional', { paramsSchema: { ...paramsSchema, required: [] } }),
      descriptor('nested', {
        paramsSchema: { type: 'object', properties: { options: paramsSchema } },
      }),
      descriptor('numeric', {
        paramsSchema: {
          ...paramsSchema,
          properties: { expectedSourceRevision: { type: 'integer' } },
        },
      }),
    ]);
    const record = {
      reference: structuredClone(reference),
      representation: { id: 'native', revision: 'representation-only' },
      body: null,
      coverage: { kind: 'complete', paths: [] },
      sourceRevision: '  opaque/007  ',
    } as const;

    for (const missing of [
      target,
      { ...target, record: { ...record, sourceRevision: '' } },
      { ...target, record: { ...record, reference: { ...reference, incarnation: 'replacement' } } },
    ]) {
      const [bound, ...ordinary] = store.items(missing);
      expect(bound.disabledReason).toBe('The current resource revision is unavailable.');
      expect(bound).not.toHaveProperty('expectedSourceRevision');
      expect(ordinary.map(({ disabledReason }) => disabledReason)).toEqual([
        undefined,
        undefined,
        undefined,
      ]);
    }

    const [bound, ...ordinary] = store.items({ ...target, record });
    expect(bound.expectedSourceRevision).toBe('  opaque/007  ');
    expect(bound.disabledReason).toBeUndefined();
    expect(bound.ref.target).not.toHaveProperty('record');
    for (const item of ordinary) {
      expect(item).not.toHaveProperty('expectedSourceRevision');
    }
  });
});
