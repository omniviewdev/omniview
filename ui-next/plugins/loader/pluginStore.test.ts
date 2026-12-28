import { pluginConditions } from '../host/panel/conditions';
import { describePlugins } from '../host/window/inventory';
import { describe, expect, it, vi } from 'vitest';
import { BundleTimeoutError } from './failure';
import { CONTRIBUTION_EXPORT_V1 } from '@omniviewdev/runtime/ui/testing';
import { acme } from '../testing';
import {
  PluginStore,
  sameLoad,
  type LoaderDeps,
  type PluginDescriptor,
  type PluginEntry,
} from './pluginStore';

// The store with an injected loader: what a load comes to, one at a time, in a bounded pool, and a retry that supersedes a stale answer. No bundle, no browser.

const descriptor = (id: string): PluginDescriptor => ({ id, name: `Plugin ${id}` });
const good = () => ({ [CONTRIBUTION_EXPORT_V1]: acme() });

function deps(
  importBundle: LoaderDeps['importBundle'],
): LoaderDeps & { cleared: string[]; logged: string[] } {
  const cleared: string[] = [];
  const logged: string[] = [];
  return {
    importBundle,
    clearBundle: (id) => {
      cleared.push(id);
    },
    log: (message) => {
      logged.push(message);
    },
    cleared,
    logged,
  };
}

const entry = (store: PluginStore, id: string): PluginEntry | undefined =>
  store.getSnapshot().find((candidate) => candidate.id === id);

describe('load', () => {
  it('a new generation reloads the page', async () => {
    const loader = deps(async () => good());
    const importBundle = vi.spyOn(loader, 'importBundle');
    const store = new PluginStore(loader);
    const one = { ...descriptor('acme'), generation: 'one' };

    await store.load(one);
    await store.load({ ...one });

    expect(importBundle).toHaveBeenCalledOnce();
    expect(entry(store, 'acme')).toMatchObject({ phase: 'ready', generation: 'one' });

    await store.load({ ...one, generation: 'two' });

    expect(loader.cleared).toEqual(['acme']);
    expect(importBundle).toHaveBeenCalledTimes(2);
    expect(entry(store, 'acme')).toMatchObject({ phase: 'ready', generation: 'two' });
  });

  it('keeps the latest resource capability when a bundle is already loading for the same generation', async () => {
    const pending = Promise.withResolvers<unknown>();
    const loader = deps(async () => pending.promise);
    const importBundle = vi.spyOn(loader, 'importBundle');
    const store = new PluginStore(loader);
    const plugin = descriptor('acme');

    const loading = store.load(plugin);
    await store.load({ ...plugin, resourceProvider: false });
    pending.resolve(good());
    await loading;

    expect(entry(store, 'acme')).toMatchObject({ phase: 'ready', resourceProvider: false });
    await store.load({ ...plugin, resourceProvider: true });
    expect(entry(store, 'acme')).toMatchObject({ phase: 'ready', resourceProvider: true });
    expect(importBundle).toHaveBeenCalledOnce();
  });

  it('drops the answer of a load still in flight for a generation that a newer one replaced', async () => {
    const pending = Promise.withResolvers<unknown>();
    const started = Promise.withResolvers<AbortSignal>();
    const answers = [pending.promise, Promise.resolve(good())];
    const loader = deps(async (_id, _dev, signal) => {
      if (answers.length === 2) {
        started.resolve(signal);
      }

      return answers.shift();
    });
    const store = new PluginStore(loader);
    const one = { ...descriptor('acme'), generation: 'one' };

    const old = store.load(one);
    const signal = await started.promise;
    await store.load({ ...one, generation: 'two' });
    expect(signal.aborted).toBe(true);
    pending.resolve({ plugin: {} });
    await old;

    expect(loader.cleared).toEqual(['acme']);
    expect(entry(store, 'acme')).toMatchObject({ phase: 'ready', generation: 'two' });
  });

  it('shows the plugin as loading at once and ready with its contribution when the bundle admits', async () => {
    const release = Promise.withResolvers<unknown>();
    const store = new PluginStore(deps(async () => release.promise));

    const loading = store.load(descriptor('acme'));
    expect(entry(store, 'acme')).toEqual({ id: 'acme', name: 'Plugin acme', phase: 'loading' });

    release.resolve(good());
    await loading;

    expect(entry(store, 'acme')).toMatchObject({
      phase: 'ready',
      contribution: { plugin: { name: 'Acme' } },
    });
  });

  it('is a failed entry, never a throw, when the bundle cannot be read, and logs it', async () => {
    const loader = deps(async () => Promise.reject(new TypeError('Failed to fetch')));
    const store = new PluginStore(loader);

    await store.load(descriptor('acme'));

    expect(entry(store, 'acme')).toMatchObject({ phase: 'failed', failure: { kind: 'missing' } });
    expect(loader.logged).toEqual(['plugin "acme" did not load (missing)']);
  });

  it('is a contract failure when the bundle loads but hands over no contribution of this version', async () => {
    const store = new PluginStore(deps(async () => ({ plugin: {} })));

    await store.load(descriptor('acme'));

    expect(entry(store, 'acme')).toMatchObject({
      phase: 'failed',
      failure: { kind: 'contract', detail: 'the bundle exports no contributionV1' },
    });
  });

  it('binds status declarations to their installed owner without reserving local ids across loads', async () => {
    const store = new PluginStore(
      deps(async (id) => ({
        [CONTRIBUTION_EXPORT_V1]: acme({
          statusRefinements: [
            {
              owner: id === 'foreign' ? 'acme' : id,
              id: 'status-stalled',
              refines: 'status-error',
            },
          ],
        }),
      })),
    );

    await store.load({ ...descriptor('acme'), generation: 'one' });
    await store.load(descriptor('other'));
    await store.load(descriptor('foreign'));
    await store.load({ ...descriptor('acme'), generation: 'two' });

    expect(entry(store, 'acme')).toMatchObject({ phase: 'ready', generation: 'two' });
    expect(entry(store, 'other')).toMatchObject({ phase: 'ready' });
    expect(entry(store, 'foreign')).toMatchObject({
      phase: 'failed',
      failure: {
        kind: 'contract',
        detail: 'statusRefinements[0].owner must match the installed plugin ID "foreign"',
      },
    });
  });

  it('is a timeout failure when the loader says so', async () => {
    const store = new PluginStore(deps(async () => Promise.reject(new BundleTimeoutError(30_000))));

    await store.load(descriptor('acme'));

    expect(entry(store, 'acme')).toMatchObject({ phase: 'failed', failure: { kind: 'timeout' } });
  });

  it('leaves a plugin it already knows alone: a retry is explicit', async () => {
    const importBundle = vi.fn(async () => Promise.reject(new Error('boom')));
    const store = new PluginStore(deps(importBundle));

    await store.load(descriptor('acme'));
    await store.load(descriptor('acme'));

    expect(importBundle).toHaveBeenCalledTimes(1);
  });
});

describe('a plugin linked to its source tree', () => {
  const linked = { ...descriptor('acme'), dev: true };

  it('is imported from its dev server, and an installed plugin is not', async () => {
    const importBundle = vi.fn<LoaderDeps['importBundle']>(async () => good());
    const store = new PluginStore(deps(importBundle));

    await store.load(linked);
    await store.load(descriptor('other'));

    expect(importBundle.mock.calls.map(([id, dev]) => [id, dev])).toEqual([
      ['acme', true],
      ['other', false],
    ]);
    expect(entry(store, 'acme')).toMatchObject({ phase: 'ready', dev: true });
  });

  it('is imported from its dev server again by a retry, and by the load after the host restarted it', async () => {
    const importBundle = vi.fn<LoaderDeps['importBundle']>(async () =>
      Promise.reject(new Error('Failed to fetch')),
    );
    const store = new PluginStore(deps(importBundle));
    await store.load(linked);
    importBundle.mockImplementation(async () => good());
    await store.retry(linked);

    store.unload('acme', 'reloaded');
    await store.revive('acme');

    expect(importBundle.mock.calls.map(([, dev]) => dev)).toEqual([true, true, true]);
  });

  it('is held as loading and imported from nothing while its dev server has not answered, and loads under its first generation when it has', async () => {
    const importBundle = vi.fn<LoaderDeps['importBundle']>(async () => good());
    const store = new PluginStore(deps(importBundle));

    await store.load({ ...linked, pending: true });
    await store.load({ ...linked, pending: true });

    expect(entry(store, 'acme')).toMatchObject({ phase: 'loading', dev: true });
    expect(importBundle).not.toHaveBeenCalled();

    await store.load({ ...linked, generation: 'one' });

    expect(importBundle).toHaveBeenCalledOnce();
    expect(entry(store, 'acme')).toMatchObject({ phase: 'ready', generation: 'one' });
  });

  it('is held as loading, and no longer as the failure it had, when its dev server is answering again', async () => {
    const importBundle = vi.fn<LoaderDeps['importBundle']>(async () =>
      Promise.reject(new Error('Failed to fetch')),
    );
    const store = new PluginStore(deps(importBundle));
    await store.load(linked);
    expect(entry(store, 'acme')).toMatchObject({ phase: 'failed' });

    await store.load({ ...linked, pending: true });

    expect(entry(store, 'acme')).toMatchObject({ phase: 'loading' });
    expect(importBundle).toHaveBeenCalledOnce();
  });

  it('is forgotten when the host says it has no page, and what was on its way is never ready', async () => {
    const release = Promise.withResolvers<unknown>();
    const loader = deps(async () => release.promise);
    const store = new PluginStore(loader);
    const loading = store.load(linked);

    store.retract('acme');
    release.resolve(good());
    await loading;

    expect(entry(store, 'acme')).toBeUndefined();
    expect(loader.cleared).toEqual(['acme']);
    expect(() => {
      store.retract('unknown');
    }).not.toThrow();
  });
});

describe('retry', () => {
  it("drops the plugin's modules before it loads again, and the new answer replaces the failure", async () => {
    let attempt = 0;
    const loader = deps(async () => {
      attempt += 1;
      return attempt === 1 ? Promise.reject(new Error('boom')) : good();
    });
    const store = new PluginStore(loader);
    await store.load(descriptor('acme'));
    expect(entry(store, 'acme')).toMatchObject({ phase: 'failed' });

    await store.retry(descriptor('acme'));

    expect(loader.cleared).toEqual(['acme']);
    expect(entry(store, 'acme')).toMatchObject({ phase: 'ready' });
  });

  it('drops the answer of a load that a retry superseded', async () => {
    const first = Promise.withResolvers<unknown>();
    const second = Promise.withResolvers<unknown>();
    const started = Promise.withResolvers<AbortSignal>();
    const answers = [first, second];
    const store = new PluginStore(
      deps(async (_id, _dev, signal) => {
        if (answers.length === 2) {
          started.resolve(signal);
        }

        return answers.shift()!.promise;
      }),
    );

    const stale = store.load(descriptor('acme'));
    const signal = await started.promise;
    const fresh = store.retry(descriptor('acme'));
    expect(signal.aborted).toBe(true);
    second.resolve({ [CONTRIBUTION_EXPORT_V1]: acme({ plugin: { name: 'Newer' } }) });
    await fresh;
    first.resolve({ [CONTRIBUTION_EXPORT_V1]: acme({ plugin: { name: 'Older' } }) });
    await stale;

    expect(entry(store, 'acme')).toMatchObject({
      phase: 'ready',
      contribution: { plugin: { name: 'Newer' } },
    });
  });
});

describe('the pool', () => {
  it('never imports more than its limit at once, and loads every plugin', async () => {
    const gates = new Map<string, PromiseWithResolvers<unknown>>();
    let running = 0;
    let peak = 0;
    const store = new PluginStore(
      deps(async (id) => {
        running += 1;
        peak = Math.max(peak, running);
        const gate = Promise.withResolvers<unknown>();
        gates.set(id, gate);
        try {
          return await gate.promise;
        } finally {
          running -= 1;
        }
      }),
      2,
    );

    const all = ['a', 'b', 'c', 'd', 'e'].map(async (id) => store.load(descriptor(id)));
    await vi.waitFor(() => {
      expect(gates.size).toBe(2);
    });
    expect(store.getSnapshot().map((candidate) => candidate.phase)).toEqual([
      'loading',
      'loading',
      'loading',
      'loading',
      'loading',
    ]);

    for (const id of ['a', 'b', 'c', 'd', 'e']) {
      await vi.waitFor(() => {
        expect(gates.has(id)).toBe(true);
      });
      gates.get(id)?.resolve(good());
    }

    await Promise.all(all);

    expect(peak).toBe(2);
    expect(store.getSnapshot().map((candidate) => candidate.phase)).toEqual([
      'ready',
      'ready',
      'ready',
      'ready',
      'ready',
    ]);
  });
});

describe('the snapshot', () => {
  it('lists plugins by id, and is the same array until something changes', async () => {
    const store = new PluginStore(deps(async () => good()));
    await store.load(descriptor('b'));
    await store.load(descriptor('a'));

    const before = store.getSnapshot();
    expect(before.map((candidate) => candidate.id)).toEqual(['a', 'b']);
    expect(store.getSnapshot()).toBe(before);

    await store.retry(descriptor('a'));
    expect(store.getSnapshot()).not.toBe(before);
  });

  it('tells a subscriber of each change, and stops after it unsubscribes', async () => {
    const store = new PluginStore(deps(async () => good()));
    const listener = vi.fn();
    const stop = store.subscribe(listener);

    await store.load(descriptor('a'));
    expect(listener).toHaveBeenCalledTimes(2);

    stop();
    await store.load(descriptor('b'));
    expect(listener).toHaveBeenCalledTimes(2);
  });
});

// A plugin that stops (PU1): the host says so (`plugin/unloaded`, `lifecycle.ts`) and the store lets go of what it drew from the plugin through the paths that already know a plugin that has no
// contribution. A process that crashed and a plugin that is reloading are plugins the window will want again, so they stay, as a failed entry with the host's own sentence (the plugin's words are
// never read); a plugin that was removed or turned off is gone, and the store holds nothing of it, as it would not if the window had opened now.

const CRASHED = "The plugin process stopped unexpectedly, so its pages can't load data.";

/** A store with these plugins loaded and ready. `read` changes what the bundles answer from then on. */
async function loaded(...ids: readonly string[]) {
  let reading: LoaderDeps['importBundle'] = async () => good();
  const loader = deps(async (id, dev, signal) => reading(id, dev, signal));
  const store = new PluginStore(loader);
  for (const id of ids) {
    await store.load(descriptor(id));
  }

  return {
    store,
    loader,
    read: (next: LoaderDeps['importBundle']): void => {
      reading = next;
    },
  };
}

describe('unload', () => {
  it("keeps a plugin whose process crashed as a failed entry that says so in the host's words, and touches no other plugin", async () => {
    const { store } = await loaded('acme', 'other');
    const other = entry(store, 'other');

    store.unload('acme', 'crashed');

    expect(entry(store, 'acme')).toEqual({
      id: 'acme',
      name: 'Plugin acme',
      phase: 'failed',
      failure: { kind: 'unloaded', cause: 'crashed', message: CRASHED },
    });
    expect(entry(store, 'other')).toBe(other);
  });

  it('keeps a plugin that is reloading as a failed entry that says it starts again, with no text of anyone but the host', async () => {
    const { store } = await loaded('acme');

    store.unload('acme', 'reloaded');

    expect(entry(store, 'acme')).toEqual({
      id: 'acme',
      name: 'Plugin acme',
      phase: 'failed',
      failure: {
        kind: 'unloaded',
        cause: 'reloaded',
        message: 'The plugin is starting again. The page opens when it is ready.',
      },
    });
  });

  it.each(['uninstalled', 'disabled'] as const)(
    'forgets a plugin that was %s: the store holds nothing of it, as it would not if the window had opened now',
    async (cause) => {
      const { store } = await loaded('acme', 'other');
      const listener = vi.fn();
      store.subscribe(listener);

      store.unload('acme', cause);

      expect(store.getSnapshot().map((candidate) => candidate.id)).toEqual(['other']);
      expect(listener).toHaveBeenCalledTimes(1);
    },
  );

  it("drops the plugin's modules as it goes, so what loads next is read from its files", async () => {
    const { store, loader } = await loaded('acme');

    store.unload('acme', 'crashed');

    expect(loader.cleared).toEqual(['acme']);
  });

  it('leaves a plugin that is already gone as it is: the first cause stands and nobody is told again', async () => {
    const { store } = await loaded('acme');
    store.unload('acme', 'crashed');
    const gone = store.getSnapshot();
    const listener = vi.fn();
    store.subscribe(listener);

    // The recovery of a crash reloads the plugin, which the host says as well: the plugin went away because it crashed.
    store.unload('acme', 'reloaded');

    expect(store.getSnapshot()).toBe(gone);
    expect(entry(store, 'acme')).toMatchObject({ failure: { cause: 'crashed' } });
    expect(listener).not.toHaveBeenCalled();
  });

  it('has nothing to do for a plugin it has no entry for, and tells nobody', async () => {
    const { store } = await loaded('acme');
    const before = store.getSnapshot();
    const listener = vi.fn();
    store.subscribe(listener);

    store.unload('missing', 'crashed');
    store.unload('missing', 'disabled');

    expect(store.getSnapshot()).toBe(before);
    expect(listener).not.toHaveBeenCalled();
  });

  it('drops the answer of a load that was on its way when the plugin went: it never makes the plugin ready', async () => {
    const answer = Promise.withResolvers<unknown>();
    const store = new PluginStore(deps(async () => answer.promise));
    const loading = store.load(descriptor('acme'));

    store.unload('acme', 'crashed');
    answer.resolve(good());
    await loading;

    expect(entry(store, 'acme')).toMatchObject({
      phase: 'failed',
      failure: { kind: 'unloaded', cause: 'crashed' },
    });
  });

  it("replaces a failure to load: the plugin's files are changing, and it loads again when it runs", async () => {
    const store = new PluginStore(deps(async () => Promise.reject(new Error('boom'))));
    await store.load(descriptor('acme'));
    expect(entry(store, 'acme')).toMatchObject({ failure: { kind: 'broken' } });

    store.unload('acme', 'reloaded');

    expect(entry(store, 'acme')).toMatchObject({
      phase: 'failed',
      failure: { kind: 'unloaded', cause: 'reloaded' },
    });
  });
});

describe('revive', () => {
  it('loads a plugin that is gone again from its files, dropping its modules first, and it is ready with what the new files say', async () => {
    let contribution = acme();
    const loader = deps(async () => ({ [CONTRIBUTION_EXPORT_V1]: contribution }));
    const store = new PluginStore(loader);
    await store.load(descriptor('acme'));
    store.unload('acme', 'reloaded');
    loader.cleared.length = 0;
    contribution = acme({ plugin: { name: 'Newer' } });

    await store.revive('acme');

    expect(loader.cleared).toEqual(['acme']);
    expect(entry(store, 'acme')).toMatchObject({
      phase: 'ready',
      name: 'Plugin acme',
      contribution: { plugin: { name: 'Newer' } },
    });
  });

  it('shows the plugin as loading while it loads again, and not as gone', async () => {
    const { store, read } = await loaded('acme');
    const answer = Promise.withResolvers<unknown>();
    store.unload('acme', 'crashed');
    read(async () => answer.promise);

    const reviving = store.revive('acme');
    expect(entry(store, 'acme')).toEqual({ id: 'acme', name: 'Plugin acme', phase: 'loading' });

    answer.resolve(good());
    await reviving;
    expect(entry(store, 'acme')).toMatchObject({ phase: 'ready' });
  });

  it('leaves alone a plugin that is ready, one that is loading and one that failed on its own: a retry is explicit', async () => {
    const importBundle = vi.fn(async (id: string) =>
      id === 'broken' ? Promise.reject(new Error('boom')) : good(),
    );
    const store = new PluginStore(deps(importBundle));
    await store.load(descriptor('acme'));
    await store.load(descriptor('broken'));
    expect(importBundle).toHaveBeenCalledTimes(2);

    await store.revive('acme');
    await store.revive('broken');

    expect(importBundle).toHaveBeenCalledTimes(2);
    expect(entry(store, 'acme')).toMatchObject({ phase: 'ready' });
    expect(entry(store, 'broken')).toMatchObject({ failure: { kind: 'broken' } });
  });

  it('has nothing to do for a plugin it has no entry for', async () => {
    const importBundle = vi.fn(async () => good());
    const store = new PluginStore(deps(importBundle));

    await store.revive('missing');

    expect(importBundle).not.toHaveBeenCalled();
    expect(store.getSnapshot()).toEqual([]);
  });

  it('loads once for a plugin that is told it runs twice', async () => {
    const { store, read } = await loaded('acme');
    const importBundle = vi.fn(async () => good());
    read(importBundle);
    store.unload('acme', 'crashed');

    await Promise.all([store.revive('acme'), store.revive('acme')]);

    expect(importBundle).toHaveBeenCalledTimes(1);
  });
});

describe('a plugin that goes and comes back', () => {
  it('leaves one entry and one contribution after twenty round trips, whichever way it went, and no subscriber of the store more than it had', async () => {
    const { store, loader } = await loaded('acme', 'other');
    const listener = vi.fn();
    const stop = store.subscribe(listener);
    const causes = ['crashed', 'reloaded'] as const;

    for (let round = 0; round < 20; round += 1) {
      store.unload('acme', causes[round % 2] ?? 'crashed');
      expect(entry(store, 'acme')).toMatchObject({ phase: 'failed' });
      await store.revive('acme');
      expect(store.getSnapshot().map((candidate) => `${candidate.id}:${candidate.phase}`)).toEqual([
        'acme:ready',
        'other:ready',
      ]);
    }

    // A round is the stop, the load and the answer: three changes, and the other plugin is never one of them.
    expect(listener).toHaveBeenCalledTimes(20 * 3);
    expect(loader.cleared.filter((id) => id === 'other')).toEqual([]);
    expect(loader.cleared.filter((id) => id === 'acme')).toHaveLength(40);
    stop();
    store.unload('acme', 'crashed');
    expect(listener).toHaveBeenCalledTimes(20 * 3);
  });

  it('is back in a store that lost it to an uninstall by the load of the inventory, as for any plugin the store has not got', async () => {
    const { store } = await loaded('acme');
    store.unload('acme', 'uninstalled');
    expect(store.getSnapshot()).toEqual([]);

    await store.load(descriptor('acme'));

    expect(entry(store, 'acme')).toMatchObject({ phase: 'ready' });
  });
});

// The order of the host's rail is told to the store (`arrange`): each entry carries its place, from the moment it is made, and nothing is loaded or unloaded by it.
describe('arrange', () => {
  const placesOf = (store: PluginStore) =>
    Object.fromEntries(store.getSnapshot().map((one) => [one.id, one.place]));

  it('gives each entry its place in the order, and an entry the order does not name has none', async () => {
    const store = new PluginStore(deps(async () => good()));
    await Promise.all([
      store.load(descriptor('a')),
      store.load(descriptor('b')),
      store.load(descriptor('c')),
    ]);
    store.arrange(['c', 'a', 'gone']);
    expect(placesOf(store)).toEqual({ a: 1, b: undefined, c: 0 });
    expect(entry(store, 'b')).toMatchObject({ phase: 'ready' });
    expect('place' in (entry(store, 'b') ?? {})).toBe(false);
  });

  it('keeps the place of an entry across what changes it: a plugin that loads, fails, is unloaded and loads again is where the host put it', async () => {
    const loader = deps(async () => good());
    const store = new PluginStore(loader);
    store.arrange(['b', 'a']);
    expect(store.getSnapshot()).toEqual([]);

    await store.load(descriptor('a'));
    expect(entry(store, 'a')?.place).toBe(1);
    store.unload('a', 'crashed');
    expect(entry(store, 'a')).toMatchObject({ phase: 'failed', place: 1 });
    await store.revive('a');
    expect(entry(store, 'a')).toMatchObject({ phase: 'ready', place: 1 });
  });

  it('tells the subscribers once, and only of the entries that moved: the entry of a plugin that did not move is the same object', async () => {
    const store = new PluginStore(deps(async () => good()));
    await Promise.all([store.load(descriptor('a')), store.load(descriptor('b'))]);
    store.arrange(['a', 'b']);
    const before = store.getSnapshot();
    const listener = vi.fn();
    store.subscribe(listener);

    store.arrange(['a', 'b']);
    expect(listener).not.toHaveBeenCalled();
    expect(store.getSnapshot()).toBe(before);

    store.arrange(['a', 'c', 'b']);
    expect(listener).toHaveBeenCalledOnce();
    const after = store.getSnapshot();
    expect(after.find((one) => one.id === 'a')).toBe(before.find((one) => one.id === 'a'));
    expect(after.find((one) => one.id === 'b')?.place).toBe(2);
  });

  it('loads and unloads nothing: no bundle is imported or cleared by an order', async () => {
    const loader = deps(async () => good());
    const store = new PluginStore(loader);
    await store.load(descriptor('a'));
    const imported = vi.spyOn(loader, 'importBundle');
    store.arrange(['a']);
    store.arrange([]);
    expect(imported).not.toHaveBeenCalled();
    expect(loader.cleared).toEqual([]);
    expect(entry(store, 'a')).toMatchObject({ phase: 'ready' });
  });

  it('is another entry object for the same load: `sameLoad` tells a plugin that was put elsewhere from a load that ended', async () => {
    const store = new PluginStore(deps(async () => good()));
    const one = { ...descriptor('a'), generation: 'one' };
    await store.load(one);
    store.arrange(['a']);
    const held = entry(store, 'a')!;
    store.arrange(['b', 'a']);
    const moved = entry(store, 'a');
    expect(moved).not.toBe(held);
    expect(sameLoad(moved, held)).toBe(true);

    // Its icon changing is no other load either.
    await store.load({ ...one, iconUrl: '/_/plugins/a/icon?v=2' });
    expect(entry(store, 'a')).not.toBe(moved);
    expect(sameLoad(entry(store, 'a'), held)).toBe(true);

    await store.load({ ...one, generation: 'two' });
    expect(entry(store, 'a')).toMatchObject({ phase: 'ready' });
    expect(sameLoad(entry(store, 'a'), held)).toBe(false);
    store.unload('a', 'crashed');
    expect(sameLoad(entry(store, 'a'), held)).toBe(false);
    expect(sameLoad(undefined, held)).toBe(false);
  });
});

describe('the inventory while a plugin that crashed is not served', () => {
  // What `ListPlugins` says of a package with extension files: a generation only while its process runs.
  const listed = (phase: string, generation?: string) =>
    describePlugins([
      {
        id: 'acme',
        origin: '',
        enabled: true,
        phase,
        hasPage: true,
        ...(generation === undefined ? {} : { extension: { generation } }),
        metadata: { name: 'Acme' },
      },
    ])[0];

  it.each(['before', 'after'])(
    'loads nothing and keeps the plugin stopped, so that its row stands once until it really runs, where the list is read %s the word of the crash',
    async (order) => {
      const loader = deps(async () => good());
      const imports = vi.spyOn(loader, 'importBundle');
      const store = new PluginStore(loader);
      await store.load(listed('Running', 'g1'));
      const rows: string[] = [];
      let held: ReturnType<typeof pluginConditions> = [];
      store.subscribe(() => {
        held = pluginConditions(store.getSnapshot(), held);
        const said = held.map((row) => row.label).join();
        if (rows.at(-1) !== said) {
          rows.push(said);
        }
      });

      if (order === 'before') {
        await store.load(listed('Running'));
      }

      store.unload('acme', 'crashed');
      await store.load(listed('Recovering'));
      await store.load(listed('Failed'));
      await store.load(listed('Stopped'));
      expect(imports).toHaveBeenCalledTimes(1);
      expect(store.getSnapshot()[0]).toMatchObject({
        phase: 'failed',
        failure: { kind: 'unloaded', cause: 'crashed' },
      });
      expect(rows.at(-1), 'the row stands while the process is gone').toBe('Stopped');
      store.unload('acme', 'reloaded');
      await store.load(listed('Running', 'g2'));

      expect(store.getSnapshot()[0].phase).toBe('ready');
      expect(rows).toEqual(['Stopped', '']);
    },
  );
});

describe('a plugin that crashed, as two windows report it', () => {
  type Listed = Parameters<typeof describePlugins>[0][number];
  const installed = (phase: string, generation?: string): Listed => ({
    id: 'acme',
    origin: '',
    enabled: true,
    phase,
    hasPage: true,
    ...(generation === undefined ? {} : { extension: { generation } }),
    metadata: { name: 'Acme' },
  });
  // Of a plugin linked to its source tree the host says nothing of a page while it serves no load.
  const linked = (phase: string, generation?: string): Listed => ({
    id: 'acme',
    origin: '',
    enabled: true,
    phase,
    devMode: true,
    ...(generation === undefined ? {} : { hasPage: true, extension: { generation } }),
    metadata: { name: 'Acme' },
  });
  const read = (plugin: Listed) => describePlugins([plugin])[0];

  it.each([
    ['installed', installed],
    ['linked', linked],
  ] as const)(
    'is one problem, one time, where the slower one says it after the other read the list: %s',
    async (_kind, listed) => {
      // What the host keeps of the rows: those of any window.
      const said = new Map<string, number>();
      let times = 0;
      const open = async () => {
        const store = new PluginStore(deps(async () => good()));
        await store.load(read(listed('Running', 'g1')));
        let held: ReturnType<typeof pluginConditions> = [];
        const name = String(said.size);
        said.set(name, 0);
        store.subscribe(() => {
          const listedBefore = [...said.values()].some((rows) => rows > 0);
          held = pluginConditions(store.getSnapshot(), held);
          said.set(name, held.length);
          if (!listedBefore && held.length > 0) {
            times += 1;
          }
        });
        return store;
      };

      const fast = await open();
      const slow = await open();

      fast.unload('acme', 'crashed');
      await fast.load(read(listed('Recovering')));
      slow.unload('acme', 'crashed');
      await slow.load(read(listed('Recovering')));

      expect(times).toBe(1);
    },
  );
});

describe('the inventory after an announced reload', () => {
  it('takes a failed load that the window was not told, so that it can be tried again', async () => {
    const store = new PluginStore(deps(async () => good()));
    const listed = (phase: string, generation?: string) =>
      describePlugins([
        {
          id: 'acme',
          origin: '',
          enabled: true,
          phase,
          hasPage: true,
          ...(generation === undefined ? {} : { extension: { generation } }),
          metadata: { name: 'Acme' },
        },
      ])[0];
    for (const before of [
      listed('Running', 'g1'),
      { ...listed('Running', 'g1'), generation: undefined },
    ]) {
      store.retract('acme');
      await store.load(before);
      store.unload('acme', 'reloaded');
      await store.load(listed('Failed'));

      expect(store.getSnapshot()[0]).toMatchObject({
        phase: 'failed',
        failure: { kind: 'unloaded', cause: 'failed' },
      });
    }
  });
});
