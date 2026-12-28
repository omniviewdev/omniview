import { afterEach, describe, expect, it, vi } from 'vitest';
import { category, setting } from '../../../shell/settings/model/testing';
import type { HostCommit, HostSnapshot } from '../../../shell/settings/model/types';
import {
  createExtensionSettings,
  createHostExtensionSettings,
  type ExtensionSettingsClient,
} from './extensionSettings';

// The switches as the window reads them from the host's settings service. Everything outside the store is what the test says: a host that holds the two settings in memory, answers a snapshot and a commit as the real one does, and lets a test say when an
// answer arrives; and, for the one glue test, the runtime's own calls and events.

const runtime = vi.hoisted(() => ({
  snapshot: vi.fn<(scope: unknown) => Promise<unknown>>(),
  commit: vi.fn<(scope: unknown, values: unknown) => Promise<unknown>>(),
  on: vi.fn<(name: string, listener: (event: { readonly data?: unknown }) => void) => () => void>(),
  reconnect: vi.fn<(listener: () => void) => () => void>(),
}));
vi.mock('@omniviewdev/runtime/api', () => ({
  SettingsService: { GetSnapshot: runtime.snapshot, Commit: runtime.commit },
}));
vi.mock('@omniviewdev/runtime/runtime', () => ({
  Events: { On: runtime.on },
  onEventsReconnect: runtime.reconnect,
}));

type Held = { enabled: boolean | string | null; disabled: unknown };

/** The one warning the store gives, when the host cannot be asked. */
const UNREAD = '[extensions] the extension switches could not be read';

/** What the host's snapshot says of the two settings: their value in effect, as the service sends it. */
const view = (held: Held): HostSnapshot => ({
  categories: {
    extensions: category('extensions', 'Extensions', '', 'LuPuzzle', [
      setting('enabled', 'toggle', 'Plugin extensions', '', held.enabled),
      setting('disabled', 'text', 'Turned-off extensions', '', held.disabled),
    ]),
  },
});

const flush = async (): Promise<void> => {
  for (let turn = 0; turn < 20; turn += 1) {
    await Promise.resolve();
  }
};

function fakeHost(held: Held = { enabled: true, disabled: '[]' }) {
  const changed = new Set<() => void>();
  const reconnected = new Set<() => void>();
  const snapshot = vi.fn(async (): Promise<HostSnapshot> => Promise.resolve(view(held)));
  /** What the host says of a write once it has saved it: it took it into effect, unless a test says that it did not. */
  const verdict = { applied: true, uncertain: false, message: '' };
  const commit = vi.fn(async (values: Readonly<Record<string, unknown>>): Promise<HostCommit> => {
    if ('extensions.enabled' in values) {
      held.enabled = values['extensions.enabled'] as boolean;
    }

    if ('extensions.disabled' in values) {
      held.disabled = values['extensions.disabled'];
    }

    return Promise.resolve({ snapshot: view(held), ...verdict });
  });
  const client: ExtensionSettingsClient = {
    snapshot,
    commit,
    onChanged: (listener) => {
      changed.add(listener);
      return () => {
        changed.delete(listener);
      };
    },
    onReconnect: (listener) => {
      reconnected.add(listener);
      return () => {
        reconnected.delete(listener);
      };
    },
  };
  const tell = () => {
    changed.forEach((listener) => {
      listener();
    });
  };

  return { client, held, snapshot, commit, changed, reconnected, tell, verdict };
}

const off = (...offers: readonly string[]) => ({ enabled: true, disabled: new Set(offers) });

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  runtime.snapshot.mockReset();
  runtime.commit.mockReset();
  runtime.on.mockReset();
  runtime.reconnect.mockReset();
});

describe('what the store reads of the host', () => {
  it('is nothing off until the host says otherwise, and tells its listeners what the host says once it has', async () => {
    const host = fakeHost({ enabled: false, disabled: '["peer/more","acme/tab"]' });
    const store = createExtensionSettings(host.client);
    expect(store.getSnapshot()).toEqual({ enabled: true, disabled: new Set() });
    const listener = vi.fn();
    store.subscribe(listener);
    expect(host.snapshot).toHaveBeenCalledOnce();
    await flush();
    expect(store.getSnapshot()).toEqual({
      enabled: false,
      disabled: new Set(['acme/tab', 'peer/more']),
    });
    expect(listener).toHaveBeenCalledOnce();
  });

  it('asks again when the host says a setting changed and when the events connection came back, and tells of what moved only', async () => {
    const host = fakeHost();
    const store = createExtensionSettings(host.client);
    const listener = vi.fn();
    store.subscribe(listener);
    await flush();
    const first = store.getSnapshot();
    expect(listener).not.toHaveBeenCalled();
    host.tell();
    await flush();
    expect(host.snapshot).toHaveBeenCalledTimes(2);
    expect(store.getSnapshot()).toBe(first);
    host.held.disabled = '["peer/more"]';
    host.tell();
    await flush();
    expect(store.getSnapshot()).toEqual(off('peer/more'));
    host.held.enabled = false;
    [...host.reconnected].forEach((reconnected) => {
      reconnected();
    });
    await flush();
    expect(store.getSnapshot()).toEqual({ enabled: false, disabled: new Set(['peer/more']) });
    expect(listener).toHaveBeenCalledTimes(2);
  });

  it('publishes the newest answer only: one that was asked for earlier and comes later is dropped', async () => {
    const host = fakeHost();
    const older = Promise.withResolvers<HostSnapshot>();
    const newer = Promise.withResolvers<HostSnapshot>();
    host.snapshot.mockReturnValueOnce(older.promise).mockReturnValueOnce(newer.promise);
    const store = createExtensionSettings(host.client);
    store.subscribe(() => undefined);
    host.tell();
    newer.resolve(view({ enabled: true, disabled: '["peer/more"]' }));
    await flush();
    older.resolve(view({ enabled: false, disabled: '[]' }));
    await flush();
    expect(store.getSnapshot()).toEqual(off('peer/more'));
  });

  it('takes what a write came back with as newer than any question asked before it, so that a late answer cannot take the switch back', async () => {
    const host = fakeHost();
    const late = Promise.withResolvers<HostSnapshot>();
    host.snapshot.mockReturnValueOnce(late.promise);
    const store = createExtensionSettings(host.client);
    store.subscribe(() => undefined);
    await store.setEnabled(false);
    late.resolve(view({ enabled: true, disabled: '[]' }));
    await flush();
    expect(store.getSnapshot().enabled).toBe(false);
  });

  it('listens to the host while somebody listens, and to nothing when nobody does', async () => {
    const host = fakeHost();
    const store = createExtensionSettings(host.client);
    const [stopOne, stopTwo] = [store.subscribe(() => undefined), store.subscribe(() => undefined)];
    await flush();
    expect([host.changed.size, host.reconnected.size, host.snapshot.mock.calls.length]).toEqual([
      1, 1, 1,
    ]);
    stopOne();
    expect(host.changed.size).toBe(1);
    stopTwo();
    expect([host.changed.size, host.reconnected.size]).toEqual([0, 0]);
    store.subscribe(() => undefined);
    expect([host.changed.size, host.reconnected.size, host.snapshot.mock.calls.length]).toEqual([
      1, 1, 2,
    ]);
  });

  it('is settled when the host has answered, when it could not, and after a deadline when it does not answer: and in every case nothing is off that was not said', async () => {
    const answered = createExtensionSettings(fakeHost({ enabled: false, disabled: '[]' }).client);
    await answered.settled();
    expect(answered.getSnapshot().enabled).toBe(false);

    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const refused = fakeHost();
    refused.snapshot.mockRejectedValueOnce(new Error('the host is not there'));
    const failed = createExtensionSettings(refused.client);
    await failed.settled();
    expect(failed.getSnapshot()).toEqual({ enabled: true, disabled: new Set() });
    expect(warn).toHaveBeenCalledOnce();
    expect(warn).toHaveBeenCalledWith(UNREAD, expect.any(Error));

    vi.useFakeTimers();
    const silent = fakeHost();
    silent.snapshot.mockReturnValueOnce(new Promise(() => undefined));
    const waiting = createExtensionSettings(silent.client);
    const settled = vi.fn();
    void waiting.settled().then(settled);
    await vi.advanceTimersByTimeAsync(1400);
    expect(settled).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(200);
    expect(settled).toHaveBeenCalledOnce();
    expect(waiting.getSnapshot()).toEqual({ enabled: true, disabled: new Set() });
  });

  it('is settled by the answer to the newest question, and not by one that was replaced: that answer is dropped, so that it says nothing of what is off', async () => {
    const host = fakeHost();
    const older = Promise.withResolvers<HostSnapshot>();
    const newer = Promise.withResolvers<HostSnapshot>();
    host.snapshot.mockReturnValueOnce(older.promise).mockReturnValueOnce(newer.promise);
    const store = createExtensionSettings(host.client);
    store.subscribe(() => undefined);
    const settled = vi.fn();
    void store.settled().then(settled);
    host.tell();
    older.resolve(view({ enabled: false, disabled: '[]' }));
    await flush();
    expect(settled).not.toHaveBeenCalled();
    newer.resolve(view({ enabled: true, disabled: '["peer/more"]' }));
    await flush();
    expect(settled).toHaveBeenCalledOnce();
    expect(store.getSnapshot()).toEqual(off('peer/more'));
  });

  it('reads only an explicit false as off, a list as the strings it holds and anything else as nothing', async () => {
    const reads: Array<[Held, { enabled: boolean; disabled: Set<string> }]> = [
      [{ enabled: 'false', disabled: '[1,"a/b",null,"c/d",{}]' }, off('a/b', 'c/d')],
      [{ enabled: null, disabled: '[]' }, off()],
      [{ enabled: true, disabled: 'not json' }, off()],
      [{ enabled: true, disabled: '{"a/b":true}' }, off()],
      [{ enabled: true, disabled: 7 }, off()],
      [
        { enabled: false, disabled: '[]' },
        { enabled: false, disabled: new Set() },
      ],
    ];
    for (const [held, expected] of reads) {
      const store = createExtensionSettings(fakeHost(held).client);
      await store.settled();
      expect(store.getSnapshot()).toEqual(expected);
    }
  });

  it('is nothing off, and says nothing, when the host declares no extensions category, as the host of the shipped shell does: it asks no more and tells nobody', async () => {
    vi.useFakeTimers();
    const warn = vi.spyOn(console, 'warn');
    const host = fakeHost();
    host.snapshot.mockResolvedValue({ categories: {} });
    const store = createExtensionSettings(host.client);
    const listener = vi.fn();
    store.subscribe(listener);
    await store.settled();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(store.getSnapshot()).toEqual({ enabled: true, disabled: new Set() });
    expect(host.snapshot).toHaveBeenCalledOnce();
    expect(listener).not.toHaveBeenCalled();
    expect(warn).not.toHaveBeenCalled();
  });
});

describe('a read that failed', () => {
  it('is asked again after 0.5 s and then 1 s, and the answer is taken, with one warning for the failures', async () => {
    vi.useFakeTimers();
    const warn = vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const host = fakeHost({ enabled: false, disabled: '["a/b"]' });
    host.snapshot.mockRejectedValueOnce(new Error('down')).mockRejectedValueOnce(new Error('down'));
    const store = createExtensionSettings(host.client);
    store.subscribe(() => undefined);
    await vi.advanceTimersByTimeAsync(499);
    expect(host.snapshot).toHaveBeenCalledTimes(1);
    expect(store.getSnapshot()).toEqual(off());
    await vi.advanceTimersByTimeAsync(1);
    expect(host.snapshot).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(1000);
    expect(host.snapshot).toHaveBeenCalledTimes(3);
    expect(store.getSnapshot()).toEqual({ enabled: false, disabled: new Set(['a/b']) });
    expect(warn).toHaveBeenCalledOnce();
    expect(warn).toHaveBeenCalledWith(UNREAD, expect.any(Error));
    await vi.advanceTimersByTimeAsync(60_000);
    expect(host.snapshot).toHaveBeenCalledTimes(3);
    // A failure after that is a fresh one: it is told again, and the host is asked again after 0.5 s, as at first.
    host.snapshot.mockRejectedValueOnce(new Error('down again'));
    host.tell();
    await vi.advanceTimersByTimeAsync(0);
    expect(warn).toHaveBeenCalledTimes(2);
    await vi.advanceTimersByTimeAsync(500);
    expect(host.snapshot).toHaveBeenCalledTimes(5);
  });

  it('is asked again five times and no more, and not at all once nobody listens, whether the last listener went while the question was on its way or while the next try waited', async () => {
    vi.useFakeTimers();
    vi.spyOn(console, 'warn').mockImplementation(() => undefined);
    const always = fakeHost();
    always.snapshot.mockRejectedValue(new Error('down'));
    const forever = createExtensionSettings(always.client);
    const stopAlways = forever.subscribe(() => undefined);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(always.snapshot).toHaveBeenCalledTimes(6);
    // Somebody who listens again after all had left starts the five tries afresh.
    stopAlways();
    forever.subscribe(() => undefined);
    await vi.advanceTimersByTimeAsync(60_000);
    expect(always.snapshot).toHaveBeenCalledTimes(12);

    const early = fakeHost();
    early.snapshot.mockRejectedValue(new Error('down'));
    createExtensionSettings(early.client).subscribe(() => undefined)();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(early.snapshot).toHaveBeenCalledTimes(1);

    const late = fakeHost();
    late.snapshot.mockRejectedValue(new Error('down'));
    const stop = createExtensionSettings(late.client).subscribe(() => undefined);
    await vi.advanceTimersByTimeAsync(0);
    stop();
    await vi.advanceTimersByTimeAsync(60_000);
    expect(late.snapshot).toHaveBeenCalledTimes(1);
  });
});

describe('what the store writes to the host', () => {
  it('turns every extension off and on through the one setting, and takes the answer at once, before any event of the host', async () => {
    const host = fakeHost();
    const store = createExtensionSettings(host.client);
    const listener = vi.fn();
    store.subscribe(listener);
    await flush();
    await store.setEnabled(false);
    expect(host.commit).toHaveBeenCalledWith({ 'extensions.enabled': false });
    expect(store.getSnapshot().enabled).toBe(false);
    await store.setEnabled(true);
    expect(host.commit).toHaveBeenLastCalledWith({ 'extensions.enabled': true });
    expect(store.getSnapshot().enabled).toBe(true);
    expect(listener).toHaveBeenCalledTimes(2);
  });

  /** The host's sentence when it saved a change and could not take it into effect. */
  const SAVED =
    'Settings were saved but could not be applied. Restart Omniview to load the saved configuration.';

  it('does not take a write that the host saved and did not take into effect for what is live: it says why, holds against the host\u2019s own event, and follows the host once the host says something else', async () => {
    const host = fakeHost();
    Object.assign(host.verdict, { applied: false, message: SAVED });
    const store = createExtensionSettings(host.client);
    const listener = vi.fn();
    store.subscribe(listener);
    await flush();
    await expect(store.setOfferOff('acme/one', true)).resolves.toEqual({
      applied: false,
      message: SAVED,
    });
    expect(host.held.disabled).toBe('["acme/one"]');
    expect(store.getSnapshot()).toEqual(off());
    // The host says that it changed, and what it holds is what it saved: that is not live.
    host.tell();
    await flush();
    expect(store.getSnapshot()).toEqual(off());
    expect(listener).not.toHaveBeenCalled();
    // Another window moves the host on: that is.
    host.held.disabled = '["acme/two"]';
    host.tell();
    await flush();
    expect(store.getSnapshot()).toEqual(off('acme/two'));
    expect(listener).toHaveBeenCalledOnce();
  });

  it('writes a change that was only saved again, and brings the whole saved list into effect with the next write that takes effect: that write is made of the host\u2019s list, not of what is live', async () => {
    const host = fakeHost();
    const store = createExtensionSettings(host.client);
    store.subscribe(() => undefined);
    await flush();
    Object.assign(host.verdict, { applied: false, message: SAVED });
    await store.setOfferOff('acme/one', true);
    expect(store.getSnapshot()).toEqual(off());
    // Asked for again, it is written again, and the host takes it into effect this time.
    Object.assign(host.verdict, { applied: true, message: '' });
    await expect(store.setOfferOff('acme/one', true)).resolves.toEqual({
      applied: true,
      message: '',
    });
    expect(host.commit).toHaveBeenCalledTimes(2);
    expect(store.getSnapshot()).toEqual(off('acme/one'));
    // A second change is only saved, and a third takes effect with it.
    Object.assign(host.verdict, { applied: false, message: SAVED });
    await store.setOfferOff('acme/two', true);
    expect(store.getSnapshot()).toEqual(off('acme/one'));
    Object.assign(host.verdict, { applied: true, message: '' });
    await store.setOfferOff('acme/three', true);
    expect(host.held.disabled).toBe('["acme/one","acme/three","acme/two"]');
    expect(store.getSnapshot()).toEqual(off('acme/one', 'acme/two', 'acme/three'));
    // What was saved is live now, and the host's reads follow it as any: another window that moves it back is heard.
    host.held.disabled = '["acme/one","acme/two"]';
    host.tell();
    await flush();
    expect(store.getSnapshot()).toEqual(off('acme/one', 'acme/two'));
  });

  it('treats a write that the host cannot vouch for as not in effect, with a sentence of its own when the host has none', async () => {
    const host = fakeHost();
    Object.assign(host.verdict, { uncertain: true });
    const store = createExtensionSettings(host.client);
    await expect(store.setEnabled(false)).resolves.toEqual({
      applied: false,
      message: 'The host did not say that the change took effect.',
    });
    expect(host.held.enabled).toBe(false);
    expect(store.getSnapshot().enabled).toBe(true);
  });

  it('writes the host\u2019s own list as it is now, not the one this window last heard: another window may have changed it, and a write replaces the whole list', async () => {
    const host = fakeHost({ enabled: true, disabled: '["zed/last"]' });
    const store = createExtensionSettings(host.client);
    store.subscribe(() => undefined);
    await flush();
    // Another window turns an offer off, and the event of it has not reached this one.
    host.held.disabled = '["zed/last","mid/other"]';
    await store.setOfferOff('acme/tab', true);
    expect(host.commit).toHaveBeenCalledWith({
      'extensions.disabled': '["acme/tab","mid/other","zed/last"]',
    });
    expect(store.getSnapshot()).toEqual(off('acme/tab', 'mid/other', 'zed/last'));
    await store.setOfferOff('mid/other', false);
    expect(host.commit).toHaveBeenLastCalledWith({
      'extensions.disabled': '["acme/tab","zed/last"]',
    });
  });

  it('keeps both of two changes made at once: each waits for the one before it', async () => {
    const host = fakeHost();
    const store = createExtensionSettings(host.client);
    await Promise.all([store.setOfferOff('acme/one', true), store.setOfferOff('acme/two', true)]);
    expect(host.held.disabled).toBe('["acme/one","acme/two"]');
    expect(store.getSnapshot()).toEqual(off('acme/one', 'acme/two'));
  });

  it('writes nothing for an offer that is already as it is asked to be, and takes what the host said of it as newer than any question asked before', async () => {
    const host = fakeHost({ enabled: true, disabled: '["acme/one"]' });
    const late = Promise.withResolvers<HostSnapshot>();
    host.snapshot.mockReturnValueOnce(late.promise);
    const store = createExtensionSettings(host.client);
    store.subscribe(() => undefined);
    await store.setOfferOff('acme/one', true);
    await store.setOfferOff('acme/two', false);
    expect(host.commit).not.toHaveBeenCalled();
    late.resolve(view({ enabled: true, disabled: '[]' }));
    await flush();
    expect(store.getSnapshot()).toEqual(off('acme/one'));
  });

  it('rejects with the host\u2019s refusal, leaves what was heard as it was, and does not hold back the writes after it', async () => {
    const host = fakeHost();
    const store = createExtensionSettings(host.client);
    const refusal = new Error('Settings could not be saved. Check the values and try again.');
    host.commit.mockRejectedValueOnce(refusal);
    await expect(store.setOfferOff('acme/one', true)).rejects.toBe(refusal);
    expect(store.getSnapshot()).toEqual(off());
    await store.setOfferOff('acme/two', true);
    expect(store.getSnapshot()).toEqual(off('acme/two'));
  });

  it('does not take a commit that came back with no snapshot for the host saying that everything is on', async () => {
    const host = fakeHost({ enabled: false, disabled: '["acme/one"]' });
    const store = createExtensionSettings(host.client);
    await store.settled();
    host.commit.mockResolvedValueOnce({
      snapshot: { categories: {} },
      applied: true,
      uncertain: false,
      message: 'Settings were saved, but the current settings view is unavailable.',
    });
    await store.setEnabled(true);
    expect(store.getSnapshot()).toEqual({ enabled: false, disabled: new Set(['acme/one']) });
  });
});

describe('the store of the app', () => {
  it('asks the host for its own settings, listens to the commits of its extensions category and to no plugin\u2019s nor any other category\u2019s, and writes in the host\u2019s scope', async () => {
    runtime.snapshot.mockResolvedValue(view({ enabled: false, disabled: '[]' }));
    runtime.commit.mockResolvedValue({
      snapshot: view({ enabled: true, disabled: '[]' }),
      applied: true,
      uncertain: false,
      message: '',
    });
    runtime.on.mockReturnValue(() => undefined);
    runtime.reconnect.mockReturnValue(() => undefined);
    const store = createHostExtensionSettings();
    store.subscribe(() => undefined);
    await flush();
    expect(runtime.snapshot).toHaveBeenCalledWith({ kind: 'host' });
    expect(store.getSnapshot().enabled).toBe(false);
    expect(runtime.reconnect).toHaveBeenCalledOnce();
    const [name, heard] = runtime.on.mock.calls[0];
    expect(name).toBe('settings/changed');
    runtime.snapshot.mockClear();
    for (const data of [
      { kind: 'plugin', pluginId: 'acme' },
      { kind: 'host', pluginId: 'acme', categories: ['extensions'] },
      { kind: 'other' },
      'host',
      null,
      undefined,
      { kind: 'host' },
      { kind: 'host', categories: [] },
      { kind: 'host', categories: ['layout', 'developer'] },
      { kind: 'host', categories: 'extensions' },
    ]) {
      heard({ data });
    }

    await flush();
    expect(runtime.snapshot).not.toHaveBeenCalled();
    heard({ data: { kind: 'host', categories: ['extensions'] } });
    heard({ data: { kind: 'host', pluginId: '', categories: ['layout', 'extensions'] } });
    await flush();
    expect(runtime.snapshot).toHaveBeenCalledTimes(2);
    await store.setEnabled(true);
    expect(runtime.commit).toHaveBeenCalledWith({ kind: 'host' }, { 'extensions.enabled': true });
  });
});
