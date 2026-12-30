import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  createUpdates,
  MODAL_RETRY_MS,
  PLUGIN_READ_IDLE_MS,
  RESTART_WAIT_MS,
  type Updates,
} from './store';
import { available, fakeHost, gadgetUpdate, wireStatus, type FakeHost } from './testing';

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

const settle = async (ms = 0) => vi.advanceTimersByTimeAsync(ms);

async function started(
  host: FakeHost,
  options: { main?: boolean; modalOpen?: () => boolean } = {},
): Promise<Updates> {
  const updates = createUpdates(host.client, { modalOpen: options.modalOpen });
  updates.attach({ main: options.main ?? true });
  await settle();
  return updates;
}

describe('the status', () => {
  it('drops an answer that is older than an event', async () => {
    const host = fakeHost();
    let answer: (value: unknown) => void = () => undefined;
    host.client.status.mockImplementationOnce(
      async () =>
        new Promise((resolve) => {
          answer = resolve;
        }),
    );
    const updates = await started(host);

    host.changed(available());
    answer(wireStatus());
    await settle();

    expect(updates.getSnapshot().status?.state).toBe('available');
  });

  it('reads missing members as empty', async () => {
    const updates = await started(fakeHost({ state: 'idle' }));
    expect(updates.getSnapshot().status).toMatchObject({
      changes: [],
      installProblem: '',
      installation: { manager: '' },
    });
  });
});

describe('a failed call', () => {
  it('says nothing of its own when its text is the host’s with a prefix', async () => {
    const host = fakeHost();
    const updates = await started(host);
    host.client.check.mockImplementationOnce(async () => {
      host.held.status = wireStatus({ state: 'error', error: 'No release has been published.' });
      throw new Error('updater: all providers failed: No release has been published.');
    });
    await updates.check();
    expect(updates.getSnapshot()).toMatchObject({
      error: '',
      status: { error: 'No release has been published.' },
    });
  });
});

describe('plugin updates', () => {
  it('are read once when the window has been idle, not before', async () => {
    const host = fakeHost();
    await started(host);
    host.emit('plugin/inventory_changed');
    expect(host.client.pluginUpdates).not.toHaveBeenCalled();

    await settle(PLUGIN_READ_IDLE_MS);
    host.emit('plugin/init_complete');
    await settle();
    expect(host.client.pluginUpdates).toHaveBeenCalledOnce();
  });

  it('are read when the plugins finish loading, and again for a new check time only', async () => {
    const host = fakeHost();
    await started(host);
    host.emit('plugin/init_complete');
    await settle(PLUGIN_READ_IDLE_MS);
    host.changed(wireStatus());
    await settle();
    expect(host.client.pluginUpdates).toHaveBeenCalledOnce();

    host.changed(wireStatus({ lastCheckedAt: '2026-12-21T12:00:00Z' }));
    await settle();
    expect(host.client.pluginUpdates).toHaveBeenCalledTimes(2);
  });

  it('makes one more read for everything asked while one is under way', async () => {
    const host = fakeHost();
    let finish: (value: unknown) => void = () => undefined;
    host.client.pluginUpdates.mockImplementationOnce(
      async () =>
        new Promise((resolve) => {
          finish = resolve;
        }),
    );
    const updates = await started(host);
    host.emit('plugin/init_complete');
    await settle();
    host.held.plugins = { available: [gadgetUpdate], applied: [], failed: [] };
    host.emit('plugin/updates_changed');
    host.emit('plugin/inventory_changed');
    finish({});
    await settle();

    expect(host.client.pluginUpdates).toHaveBeenCalledTimes(2);
    expect(updates.getSnapshot().plugins.available).toHaveLength(1);
  });

  it('are read in manual mode only when the person checks', async () => {
    const host = fakeHost(wireStatus({ mode: 'manual' }));
    const updates = await started(host);
    host.emit('plugin/init_complete');
    host.emit('plugin/inventory_changed');
    await settle(PLUGIN_READ_IDLE_MS);
    expect(host.client.pluginUpdates).not.toHaveBeenCalled();

    host.client.check.mockImplementationOnce(async () => {
      host.changed(wireStatus({ mode: 'manual', lastCheckedAt: '2026-12-22T12:00:00Z' }));
    });
    await updates.check();
    expect(host.client.pluginUpdates).toHaveBeenCalledOnce();

    // What was installed since is no longer offered.
    host.emit('plugin/inventory_changed');
    await settle();
    expect(host.client.pluginUpdates).toHaveBeenCalledTimes(2);
  });

  it('keeps the read asked for during one that fails', async () => {
    const host = fakeHost();
    let fail: (reason: Error) => void = () => undefined;
    host.client.pluginUpdates.mockImplementationOnce(
      async () =>
        new Promise((_, reject) => {
          fail = reject;
        }),
    );
    await started(host);
    host.emit('plugin/init_complete');
    await settle();
    host.emit('plugin/updates_changed');
    fail(new Error('the registry is away'));
    await settle();
    expect(host.client.pluginUpdates).toHaveBeenCalledTimes(2);
  });

  it('are read once for a check that brings a new check time', async () => {
    const host = fakeHost();
    const updates = await started(host);
    await settle(PLUGIN_READ_IDLE_MS);
    host.client.pluginUpdates.mockClear();
    host.client.check.mockImplementationOnce(async () => {
      host.changed(wireStatus({ lastCheckedAt: '2026-12-22T12:00:00Z' }));
    });
    await updates.check();
    await settle();
    expect(host.client.pluginUpdates).toHaveBeenCalledOnce();
  });

  it('are not read by a window that is not the main one', async () => {
    const host = fakeHost();
    await started(host, { main: false });
    host.emit('plugin/init_complete');
    await settle(PLUGIN_READ_IDLE_MS);
    expect(host.client.pluginUpdates).not.toHaveBeenCalled();
  });
});

describe('opening', () => {
  it('waits for another modal to close, then checks', async () => {
    const host = fakeHost();
    let modal = true;
    const updates = await started(host, { modalOpen: () => modal });
    host.emit('update/open', { check: true });
    await settle(MODAL_RETRY_MS * 3);
    expect(updates.getSnapshot().open).toBe(false);
    expect(host.client.check).not.toHaveBeenCalled();

    modal = false;
    await settle(MODAL_RETRY_MS);
    expect(updates.getSnapshot().open).toBe(true);
    expect(host.client.check).toHaveBeenCalledOnce();
  });

  it('only checks when the dialog is open already', async () => {
    const host = fakeHost();
    const updates = await started(host, { modalOpen: () => updates.getSnapshot().open });
    updates.request();
    host.emit('update/open', { check: true });
    await settle();
    expect(host.client.check).toHaveBeenCalledOnce();
  });

  it.each(['checking', 'downloading', 'verifying', 'installing'])(
    'does not check while the update is %s',
    async (state) => {
      const host = fakeHost(available({ state }));
      await started(host);
      host.emit('update/open', { check: true });
      await settle();
      expect(host.client.check).not.toHaveBeenCalled();
    },
  );

  it('checks for something newer while an update is staged', async () => {
    const host = fakeHost(available({ state: 'ready' }));
    await started(host);
    host.emit('update/open', { check: true });
    await settle();
    expect(host.client.check).toHaveBeenCalledOnce();
  });

  it('is left to the main window by any other', async () => {
    const host = fakeHost();
    const updates = await started(host, { main: false });
    updates.request({ check: true });
    host.emit('update/open', { check: true });
    expect(host.client.showUpdates).toHaveBeenCalledExactlyOnceWith(true);
    expect(updates.getSnapshot().open).toBe(false);
  });
});

describe('restart', () => {
  it('gives the window back when the app does not close', async () => {
    const host = fakeHost(available({ state: 'ready' }));
    const updates = await started(host);
    updates.request();
    await updates.restart();
    updates.close();
    expect(updates.getSnapshot().open).toBe(true);

    await settle(RESTART_WAIT_MS);
    updates.close();
    await updates.restart();
    expect(updates.getSnapshot()).toMatchObject({ open: false, restart: { phase: 'stuck' } });
    expect(host.client.restart).toHaveBeenCalledOnce();
  });

  it('stays under way while the host installs, and comes back when that fails', async () => {
    const host = fakeHost(available({ state: 'ready' }));
    const updates = await started(host);
    await updates.restart();
    host.changed(available({ state: 'installing' }));
    expect(updates.getSnapshot()).toMatchObject({
      status: { state: 'ready' },
      restart: { phase: 'restarting' },
    });

    host.changed(available({ state: 'ready', error: 'The swap failed.' }));
    expect(updates.getSnapshot()).toMatchObject({
      status: { error: 'The swap failed.' },
      restart: { phase: 'none' },
    });
    await settle(RESTART_WAIT_MS);
    expect(updates.getSnapshot().restart.phase).toBe('none');
  });

  it('is not carried out after a wait behind another modal', async () => {
    const host = fakeHost(available({ state: 'ready' }));
    let modal = true;
    const updates = await started(host, { modalOpen: () => modal });
    updates.request({ restart: true });
    modal = false;
    await settle(MODAL_RETRY_MS);
    expect(updates.getSnapshot().open).toBe(true);
    expect(host.client.restart).not.toHaveBeenCalled();
  });

  it('restarts at once when nothing would end', async () => {
    const host = fakeHost(available({ state: 'ready' }));
    const updates = await started(host);
    await updates.restart();
    expect(host.client.restart).toHaveBeenCalledExactlyOnceWith(false);
    expect(updates.getSnapshot().restart.phase).toBe('restarting');
  });

  it('says nothing of a restart that the person took back', async () => {
    const host = fakeHost(available({ state: 'ready' }));
    const updates = await started(host);
    host.client.restart.mockRejectedValueOnce({
      type: 'omniview:action/declined',
      code: 'DECLINED',
      title: 'Declined',
      status: 499,
      detail: 'The request was not approved.',
    });
    await updates.restart();
    expect(updates.getSnapshot()).toMatchObject({ restart: { phase: 'none' }, error: '' });
  });

  it('asks again, with the new list, when work started meanwhile', async () => {
    const host = fakeHost(available({ state: 'ready' }));
    const updates = await started(host);
    host.client.restart.mockImplementationOnce(async () => {
      host.held.work = [{ kind: 'terminal', description: 'A shell' }];
      throw new Error('active work would be lost; confirm restart');
    });
    await updates.restart();
    expect(updates.getSnapshot().restart).toEqual({
      phase: 'confirm',
      work: [{ kind: 'terminal', description: 'A shell' }],
    });

    await updates.restartAnyway();
    expect(host.client.restart).toHaveBeenLastCalledWith(true);
    expect(updates.getSnapshot().restart.phase).toBe('restarting');
  });
});

describe('one press for all plugins', () => {
  const cog = {
    ...gadgetUpdate,
    pluginID: 'cog',
    name: 'Cog',
    release: { version: '1.2.0', previousRevision: 'c1', artifactChecksum: 'cog-bytes' },
  };
  const gadget = {
    ...gadgetUpdate,
    release: { ...gadgetUpdate.release, artifactChecksum: 'listed-bytes' },
  };

  it('does not say that a pass could not start where it did, and ended on an error', async () => {
    const warned = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const host = fakeHost();
    host.held.plugins = { available: [cog, gadget] };
    const updates = await started(host);
    await updates.check();
    updates.subscribe(() => {
      if (updates.getSnapshot().step !== undefined) {
        throw new Error('a listener failed');
      }
    });

    await updates.updateAll();

    expect(updates.getSnapshot()).toMatchObject({
      updating: false,
      step: undefined,
      unstarted: false,
    });
    warned.mockRestore();
  });

  it('does not install a release whose package is not the one that was listed', async () => {
    const host = fakeHost();
    host.held.plugins = { available: [cog, gadget] };
    const updates = await started(host);
    await updates.check();
    // The same version of the same registry and channel, published again with other bytes while the pass is at the first plugin.
    host.client.install.mockImplementationOnce(async () => {
      host.held.plugins = {
        available: [{ ...gadget, release: { ...gadget.release, artifactChecksum: 'other-bytes' } }],
      };
    });

    await updates.updateAll();

    expect(host.client.install.mock.calls.map(([id]) => id)).toEqual(['cog']);
    expect(updates.getSnapshot().plugins.available.map(({ pluginID }) => pluginID)).toEqual([
      'gadget',
    ]);
  });

  it('does not take a plugin to stable that was pinned to a channel while the pass ran', async () => {
    const host = fakeHost();
    host.held.plugins = { available: [cog, gadget] };
    const updates = await started(host);
    await updates.check();
    // The same package is offered: only what the plugin is pinned to is new.
    host.client.install.mockImplementationOnce(async () => {
      host.held.plugins = {
        available: [{ ...gadget, release: { ...gadget.release, previousChannel: 'feature-rc' } }],
      };
    });

    await updates.updateAll();

    expect(host.client.install.mock.calls.map(([id]) => id)).toEqual(['cog']);
    expect(updates.getSnapshot()).toMatchObject({
      updated: 1,
      refused: [],
      plugins: { available: [{ pluginID: 'gadget', staysOn: 'feature-rc' }] },
    });
  });

  it('leaves a plugin alone that the person kept running, and goes on with the next', async () => {
    const host = fakeHost();
    host.held.plugins = { available: [cog, gadget] };
    const updates = await started(host);
    await updates.check();
    host.client.install.mockRejectedValueOnce({
      type: 'omniview:action/declined',
      code: 'DECLINED',
      title: 'Declined',
      status: 499,
      detail: 'The request was not approved.',
    });

    await updates.updateAll();

    expect(host.client.install.mock.calls.map(([id]) => id)).toEqual(['cog', 'gadget']);
    expect(updates.getSnapshot()).toMatchObject({ updated: 1, refused: [] });
  });

  it('offers no release a second time that it installed, when the offers cannot be read again', async () => {
    const warned = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const host = fakeHost();
    host.held.plugins = { available: [cog, gadget] };
    const updates = await started(host);
    await updates.check();
    host.client.install.mockImplementationOnce(async () => {
      host.client.pluginUpdates.mockRejectedValue(new Error('the host did not answer'));
    });

    await updates.updateAll();

    expect(updates.getSnapshot()).toMatchObject({
      updating: false,
      updated: 2,
      plugins: { available: [] },
    });
    await updates.updateAll();
    expect(host.client.install).toHaveBeenCalledTimes(2);
    warned.mockRestore();
  });
});
