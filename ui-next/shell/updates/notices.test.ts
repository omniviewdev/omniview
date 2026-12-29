import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { makeNotices, manualClock } from '../core/notices/testing';
import { watchUpdateNotices } from './notices';
import { createUpdates } from './store';
import { available, fakeHost, gadgetUpdate, wireStatus, type FakeHost } from './testing';

beforeEach(() => {
  vi.useFakeTimers();
});
afterEach(() => {
  vi.useRealTimers();
});

const settle = async () => vi.advanceTimersByTimeAsync(0);

async function watched(host: FakeHost, notices = makeNotices({}, manualClock())) {
  const updates = createUpdates(host.client);
  updates.attach({ main: true });
  watchUpdateNotices(updates, notices.store);
  await settle();
  const titles = () => notices.store.getSnapshot().recent.map((record) => record.name);
  return { updates, notices, titles };
}

describe('update notices', () => {
  it('says an available update once in check-only mode, and replaces it when the update is ready', async () => {
    const host = fakeHost(available({ mode: 'check_only' }));
    const { titles } = await watched(host);
    host.changed(available({ mode: 'check_only' }));
    await settle();
    expect(titles()).toEqual(['Omniview 1.1.0 is available']);

    host.changed(available({ state: 'ready' }));
    host.changed(available({ state: 'ready' }));
    await settle();
    expect(titles()).toEqual(['Omniview 1.1.0 is ready to install']);
  });

  it('names the other channel of a switch, and takes it back like any other', async () => {
    const host = fakeHost(
      wireStatus({
        state: 'ready',
        channel: 'feature-ui-next',
        switchTarget: 'stable',
        availableVersion: '1.1.0',
      }),
    );
    const { notices, titles } = await watched(host);
    expect(titles()).toEqual(['Omniview 1.1.0 (Stable) is ready to install']);
    expect(notices.store.getSnapshot().recent[0]?.actions.map((action) => action.label)).toEqual([
      'Restart to switch',
      'See what’s new',
    ]);
    host.changed(wireStatus({ channel: 'feature-ui-next' }));
    await settle();
    expect(titles()).toEqual([]);
  });

  it('takes back what no longer holds', async () => {
    const host = fakeHost(available({ state: 'ready' }));
    const { titles } = await watched(host);
    host.changed(available({ state: 'downloading', availableVersion: '1.2.0' }));
    await settle();
    expect(titles()).toEqual([]);
  });

  it('says nothing of an available update that downloads by itself, nor of a failed check', async () => {
    const host = fakeHost(available());
    const { titles } = await watched(host);
    host.changed(wireStatus({ error: 'no network' }));
    await settle();
    expect(titles()).toEqual([]);
  });

  it('replaces what an earlier run said, whose buttons are dead, and leaves others’ records', async () => {
    const clock = manualClock();
    const notices = makeNotices({}, clock);
    const dead = [{ id: 'view', label: 'View updates', run: () => undefined }];
    notices.store.notify({ title: 'Omniview 1.0.5 is available' });
    notices.store.notify({ title: 'Omniview 1.1.0 is ready to install' });
    notices.store.notify({ title: 'Gadget 1.1.0 is available', actions: dead });
    notices.store.notify({ title: '3 plugins were updated', actions: dead });
    notices.store.notify({ title: 'Cluster north is available' });
    await clock.advance(2000);
    const { titles } = await watched(fakeHost(available({ state: 'ready' })), notices);

    expect(titles().sort()).toEqual([
      'Cluster north is available',
      'Omniview 1.1.0 is ready to install',
    ]);
    const said = notices.store
      .getSnapshot()
      .recent.find((record) => record.name === 'Omniview 1.1.0 is ready to install');
    expect(said?.actions.map((action) => action.label)).toEqual([
      'Restart to update',
      'See what’s new',
    ]);
  });

  it('says nothing of a phase watched in the open dialog', async () => {
    const host = fakeHost();
    const { updates, titles } = await watched(host);
    updates.request();
    host.changed(available({ state: 'ready' }));
    updates.close();
    await settle();
    expect(titles()).toEqual([]);
  });

  it('says plugin updates, and once per run what was updated', async () => {
    const host = fakeHost();
    host.held.plugins = {
      available: [gadgetUpdate],
      applied: [{ pluginID: 'a' }, { pluginID: 'b' }],
      failed: [],
    };
    const { titles } = await watched(host);
    host.emit('plugin/init_complete');
    await settle();
    host.emit('plugin/updates_changed');
    await settle();
    expect(titles().sort()).toEqual(['2 plugins were updated', 'Gadget 1.2.0 is available']);

    host.held.plugins = {
      available: [gadgetUpdate, { ...gadgetUpdate, pluginID: 'cog' }],
      applied: [],
      failed: [],
    };
    host.emit('plugin/updates_changed');
    await settle();
    expect(titles().sort()).toEqual(['2 plugin updates are available', '2 plugins were updated']);
  });

  it('says, once it has waited for hours, that an update is still held, and offers it; and takes that back when it no longer waits', async () => {
    const host = fakeHost();
    host.held.plugins = { available: [{ ...gadgetUpdate, waitsForTabs: 1 }] };
    const { updates, notices, titles } = await watched(host);
    await updates.check();
    await settle();
    // The title stays short whatever it waits for: what that is, is the sentence under it.
    const said = 'Gadget 1.2.0 is waiting';
    await vi.advanceTimersByTimeAsync(60 * 60 * 1000);
    expect(titles()).not.toContain(said);

    await vi.advanceTimersByTimeAsync(60 * 60 * 1000);
    expect(titles().filter((title) => title === said)).toHaveLength(1);
    const record = notices.store.getSnapshot().recent.find((one) => one.name === said);
    expect(record?.actions.map((action) => action.label)).toEqual(['Update']);
    expect(record?.text).toBe('For unsaved changes in 1 place.');
    await vi.advanceTimersByTimeAsync(24 * 60 * 60 * 1000);
    expect(titles().filter((title) => title === said)).toHaveLength(1);

    host.held.plugins = { available: [gadgetUpdate] };
    await updates.check();
    await settle();
    expect(titles()).not.toContain(said);
  });
});
