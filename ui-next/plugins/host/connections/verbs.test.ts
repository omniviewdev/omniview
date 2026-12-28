import type { AppError } from '@omniviewdev/runtime/ui/v2';
import { describe, expect, it, vi } from 'vitest';
import { unusedVerbs } from '../home/homeTesting';
import type { ConnectionHistoryApi, ConnectionsApi, StartStatus, StateRecord } from './api';
import { createConnectionsStore } from './store';
import { createConnectionVerbs } from './verbs';

// The verbs of a plugin's page (verbs.ts) over the real store and the real question, with the host's calls as mocks the test settles: what each verb asks of the host, what the list says while it runs, what a second verb is told, and what
// the person is asked. No runtime, no host, no React: the dialog is the question's snapshot, answered by `confirm` and `cancel`.

const record = (id: string, readiness: string): StateRecord => ({ connection: { id, name: id, description: `${id} description` }, readiness });
const envelope = (detail: string): AppError => ({ type: 'omniview:internal', title: 'Operation failed', status: 500, detail });
const wails = (body: AppError): Error => Object.assign(new Error(JSON.stringify(body)), { cause: body });

async function build(reach = { tabs: 0, sessions: 0 }, history?: ConnectionHistoryApi) {
  let listed: StateRecord[] = [record('north', 'CONNECTED'), record('south', 'DISCONNECTED')];
  const api = {
    ...unusedVerbs,
    accept: vi.fn<ConnectionsApi['accept']>(),
    states: vi.fn(async () => Promise.resolve({ acme: listed })),
    start: vi.fn<ConnectionsApi['start']>(async () => Promise.resolve({ status: 'CONNECTED' })),
    check: vi.fn<ConnectionsApi['check']>(),
    stop: vi.fn<ConnectionsApi['stop']>(),
    remove: vi.fn<ConnectionsApi['remove']>(),
    rename: vi.fn<ConnectionsApi['rename']>(),
    onStatus: () => () => undefined,
    onSync: () => () => undefined,
    history,
  } satisfies ConnectionsApi;
  const store = createConnectionsStore(api);
  await store.refresh();
  const verbs = createConnectionVerbs({ store, api, reach: () => reach });
  return {
    api,
    store,
    verbs,
    /** What the host lists from now on. */
    list: (...next: StateRecord[]) => {
      listed = next;
    },
    busyOf: (key: string) => store.getSnapshot().connections.find((entry) => entry.key === key)?.busy,
  };
}

const BUSY_CHECKING = 'north is being checked. Try again when it has finished.';
const CONNECTING = 'south is connecting. Try again when it has finished.';

describe('check', () => {
  it('asks the plugin while the connection is marked busy, reads the list again, and answers ok for a healthy connection and the sentence for one that is not', async () => {
    const { api, store, verbs, busyOf } = await build();
    const answer = Promise.withResolvers<StartStatus>();
    api.check.mockReturnValueOnce(answer.promise);
    const reads = api.states.mock.calls.length;

    const checked = verbs.check('acme', 'north');

    expect(api.check).toHaveBeenCalledExactlyOnceWith('acme', 'north');
    expect(busyOf('north')).toBe('checking');
    answer.resolve({ status: 'CONNECTED' });
    await expect(checked).resolves.toEqual({ ok: true });
    expect(api.states.mock.calls.length).toBe(reads + 1);
    expect(busyOf('north')).toBeUndefined();
    expect(store.getSnapshot().connections[0]).toMatchObject({ key: 'north', state: 'connected' });

    api.check.mockResolvedValueOnce({ status: 'UNAUTHORIZED' });
    await expect(verbs.check('acme', 'north')).resolves.toEqual({ ok: false, reason: 'The connection needs you to sign in.' });
  });

  it('says the host\'s line when the check threw, and lets the connection go all the same', async () => {
    const { api, verbs, busyOf } = await build();
    api.check.mockRejectedValueOnce(wails(envelope('The plugin did not answer.')));

    await expect(verbs.check('acme', 'north')).resolves.toEqual({ ok: false, reason: 'The plugin did not answer.' });

    expect(busyOf('north')).toBeUndefined();
  });
});

describe('a second verb', () => {
  it('is refused in a sentence while one runs on the connection, with no question asked and no call made; the other connections are free', async () => {
    const { api, verbs, busyOf } = await build();
    const answer = Promise.withResolvers<StartStatus>();
    api.check.mockReturnValueOnce(answer.promise);
    const first = verbs.check('acme', 'north');

    for (const verb of ['connect', 'check', 'disconnect', 'remove'] as const) {
      await expect(verbs[verb]('acme', 'north'), verb).resolves.toEqual({ ok: false, reason: BUSY_CHECKING });
    }

    expect(verbs.questions.getSnapshot()).toBeNull();
    expect(api.check).toHaveBeenCalledTimes(1);
    for (const call of [api.start, api.stop, api.remove]) {
      expect(call).not.toHaveBeenCalled();
    }

    api.check.mockResolvedValueOnce({ status: 'DISCONNECTED' });
    await expect(verbs.check('acme', 'south')).resolves.toEqual({ ok: false, reason: 'The connection is not connected.' });
    answer.resolve({ status: 'CONNECTED' });
    await expect(first).resolves.toEqual({ ok: true });
    expect(busyOf('north')).toBeUndefined();
  });

  it('is refused for a disconnect while the connection is connecting, whether this window started it or the host says it is running: nothing is asked, and the host\'s stop is not left waiting behind the start', async () => {
    const { api, verbs, store, list } = await build();
    const start = Promise.withResolvers<StartStatus>();
    api.start.mockReturnValueOnce(start.promise);
    const connecting = verbs.connect('acme', 'south');

    await expect(verbs.disconnect('acme', 'south')).resolves.toEqual({ ok: false, reason: CONNECTING });

    start.resolve({ status: 'CONNECTED' });
    await connecting;
    list(record('north', 'PENDING'), record('south', 'CONNECTED'));
    await store.refresh();
    await expect(verbs.disconnect('acme', 'north')).resolves.toEqual({ ok: false, reason: 'north is connecting. Try again when it has finished.' });
    expect(verbs.questions.getSnapshot()).toBeNull();
    expect(api.stop).not.toHaveBeenCalled();
  });
});

describe('disconnect', () => {
  it('asks first, in the host\'s dialog, naming the connection and what it reaches: a no stops nothing and is answered cancelled, a yes stops it with the connection marked busy while it runs', async () => {
    const { api, verbs, busyOf } = await build({ tabs: 2, sessions: 1 });
    const stopped = Promise.withResolvers<unknown>();
    api.stop.mockReturnValueOnce(stopped.promise);

    const no = verbs.disconnect('acme', 'north');
    expect(verbs.questions.getSnapshot()).toMatchObject({
      title: 'Disconnect',
      confirmLabel: 'Disconnect',
      tone: 'danger',
      subject: { name: 'north', kind: 'Connection', meta: 'north description', status: { label: 'Connected' } },
      message: '2 open tabs and 1 session of north will lose the connection.',
      busy: false,
    });
    verbs.questions.cancel();

    await expect(no).resolves.toEqual({ ok: false, reason: 'Cancelled.', cancelled: true });
    expect(api.stop).not.toHaveBeenCalled();
    expect(verbs.questions.getSnapshot()).toBeNull();

    const yes = verbs.disconnect('acme', 'north');
    verbs.questions.confirm();
    expect(api.stop).toHaveBeenCalledExactlyOnceWith('acme', 'north');
    expect(verbs.questions.getSnapshot()?.busy).toBe(true);
    expect(busyOf('north')).toBe('disconnecting');
    stopped.resolve(undefined);

    await expect(yes).resolves.toEqual({ ok: true });
    expect(verbs.questions.getSnapshot()).toBeNull();
    expect(busyOf('north')).toBeUndefined();
  });

  it('names the terminals and port forwards the host says end with the connection, beside the tabs and sessions', async () => {
    const { api, store } = await build();
    const verbs = createConnectionVerbs({ store, api, reach: () => ({ tabs: 1, sessions: 1, also: '2 terminals, 1 port forward' }) });

    const asked = verbs.disconnect('acme', 'north');

    expect(verbs.questions.getSnapshot()?.message).toBe('1 open tab, 1 session, 2 terminals and 1 port forward of north will lose the connection.');
    verbs.questions.cancel();
    await expect(asked).resolves.toMatchObject({ ok: false });
  });

  it('says how many of the tabs hold unsaved changes, beside what it reaches', async () => {
    const { api, store } = await build();
    const verbs = createConnectionVerbs({ store, api, reach: () => ({ tabs: 3, unsaved: 2, sessions: 0 }) });

    const asked = verbs.disconnect('acme', 'north');

    expect(verbs.questions.getSnapshot()).toMatchObject({ message: '3 open tabs of north will lose the connection.', unsaved: 2 });
    verbs.questions.cancel();
    await expect(asked).resolves.toMatchObject({ ok: false });
  });

  it('asks once the other windows have said their tabs, and counts them', async () => {
    const { api, store } = await build();
    const counted = Promise.withResolvers<{ tabs: number; sessions: number }>();
    const verbs = createConnectionVerbs({ store, api, reach: async () => counted.promise });

    const asked = verbs.disconnect('acme', 'north');
    expect(verbs.questions.getSnapshot()).toBeNull();
    counted.resolve({ tabs: 3, sessions: 0 });
    await vi.waitFor(() => {
      expect(verbs.questions.getSnapshot()?.message).toBe('3 open tabs of north will lose the connection.');
    });
    verbs.questions.cancel();
    await expect(asked).resolves.toMatchObject({ ok: false });
  });

  it('keeps the dialog open with the host\'s line when the stop fails: the person tries again and it works, or leaves and the plugin is told what failed, not that they said no', async () => {
    const { api, verbs } = await build();
    const failed = { busy: false, error: 'The server did not stop in time.' };
    api.stop.mockRejectedValueOnce(wails(envelope('The server did not stop in time.'))).mockResolvedValueOnce(undefined).mockRejectedValueOnce(wails(envelope('The server did not stop in time.')));

    const retried = verbs.disconnect('acme', 'north');
    expect(verbs.questions.getSnapshot()?.message).toBe('Stops browsing north.');
    verbs.questions.confirm();
    await vi.waitFor(() => {
      expect(verbs.questions.getSnapshot()).toMatchObject(failed);
    });
    verbs.questions.confirm();
    await expect(retried).resolves.toEqual({ ok: true });
    expect(api.stop).toHaveBeenCalledTimes(2);

    const left = verbs.disconnect('acme', 'north');
    verbs.questions.confirm();
    await vi.waitFor(() => {
      expect(verbs.questions.getSnapshot()).toMatchObject(failed);
    });
    verbs.questions.cancel();
    await expect(left).resolves.toEqual({ ok: false, reason: 'The server did not stop in time.' });
  });

  it('leaves the question to the host where operations run on the connection, and asks its own where none do', async () => {
    const { api, verbs, busyOf } = await build();
    const answer = Promise.withResolvers<boolean>();
    const stopInUse = vi.fn(async () => answer.promise);
    Object.assign(api, { stopInUse });
    const asked = verbs.disconnect('acme', 'north');
    expect(busyOf('north')).toBe('disconnecting');
    expect(verbs.questions.getSnapshot()).toBeNull();
    answer.resolve(true);
    await expect(asked).resolves.toEqual({ ok: true });
    expect(verbs.questions.getSnapshot()).toBeNull();
    expect(api.stop).not.toHaveBeenCalled();

    stopInUse.mockRejectedValueOnce(wails({ type: 'omniview:action/declined', code: 'DECLINED', title: 'Declined', status: 499, detail: 'The request was not approved.' }));
    await expect(verbs.disconnect('acme', 'north')).resolves.toMatchObject({ ok: false, cancelled: true });
    expect(verbs.questions.getSnapshot()).toBeNull();

    stopInUse.mockResolvedValueOnce(false);
    const own = verbs.disconnect('acme', 'north');
    await vi.waitFor(() => {
      expect(verbs.questions.getSnapshot()?.title).toBe('Disconnect');
    });
    expect(api.stop).not.toHaveBeenCalled();
    verbs.questions.confirm();
    await expect(own).resolves.toEqual({ ok: true });
    expect(api.stop).toHaveBeenCalledOnce();
  });

  it('removes a connection that operations run on by the question of the host alone', async () => {
    const offer = vi.fn(async () => Promise.resolve(true));
    const { api, verbs, busyOf } = await build(undefined, { offer, clear: vi.fn() });
    const answer = Promise.withResolvers<boolean>();
    Object.assign(api, { removeInUse: vi.fn(async () => answer.promise) });
    const asked = verbs.remove('acme', 'north');
    expect(busyOf('north')).toBe('removing');
    answer.resolve(true);
    await expect(asked).resolves.toEqual({ ok: true });
    expect(verbs.questions.getSnapshot()).toBeNull();
    expect(api.remove).not.toHaveBeenCalled();
  });

  it('closes the dialog with nothing to say when the person keeps what runs on the connection', async () => {
    const { api, verbs } = await build();
    api.stop.mockRejectedValueOnce(wails({ type: 'omniview:action/declined', code: 'DECLINED', title: 'Declined', status: 499, detail: 'The request was not approved.' }));
    const kept = verbs.disconnect('acme', 'north');
    verbs.questions.confirm();
    await expect(kept).resolves.toMatchObject({ ok: false, cancelled: true });
    expect(verbs.questions.getSnapshot()).toBeNull();
  });

  it('leaves the stop running when the person leaves the dialog while it does, and answers what the stop comes to', async () => {
    const { api, verbs, busyOf } = await build();
    const stopped = Promise.withResolvers<unknown>();
    api.stop.mockReturnValueOnce(stopped.promise);
    const asked = verbs.disconnect('acme', 'north');
    verbs.questions.confirm();

    verbs.questions.cancel();

    expect(verbs.questions.getSnapshot()).toBeNull();
    expect(busyOf('north')).toBe('disconnecting');
    stopped.resolve(undefined);
    await expect(asked).resolves.toEqual({ ok: true });
    expect(busyOf('north')).toBeUndefined();
  });
});

describe('remove', () => {
  it('asks first, in the danger tone, and removes the connection from the plugin\'s list once the person says yes: the list is read again and no longer has it', async () => {
    const { api, store, verbs, list } = await build();
    api.remove.mockImplementationOnce(async () => {
      list(record('south', 'DISCONNECTED'));
      return Promise.resolve();
    });

    const asked = verbs.remove('acme', 'north');
    expect(verbs.questions.getSnapshot()).toMatchObject({ title: 'Remove connection', confirmLabel: 'Remove', tone: 'danger', message: 'Nothing it points to is changed.' });
    verbs.questions.confirm();

    await expect(asked).resolves.toEqual({ ok: true });
    expect(api.remove).toHaveBeenCalledExactlyOnceWith('acme', 'north');
    expect(store.getSnapshot().connections.map((entry) => entry.key)).toEqual(['south']);
  });
});

/** A host that knows a history of the connection to offer to clear, or says it does not, or cannot say. */
const offering = (offered: boolean | Error = true) => ({
  offer: vi.fn<ConnectionHistoryApi['offer']>(async () => (offered instanceof Error ? Promise.reject(offered) : offered)),
  clear: vi.fn<ConnectionHistoryApi['clear']>(async () => undefined),
});
const OPTION = { label: 'Also clear its recorded history', detail: 'Deletes everything recorded in its history. This cannot be undone.' };

describe('remove with a history to clear', () => {
  it('offers to clear the history in the dialog, unchecked, sends nothing before the person checks it and says yes, clears first and then removes, and ignores a change of the option while it runs', async () => {
    const history = offering();
    const order: string[] = [];
    const clearing = Promise.withResolvers<unknown>();
    history.clear.mockImplementationOnce(async () => {
      order.push('clear');
      return clearing.promise;
    });
    const { api, verbs } = await build(undefined, history);
    api.remove.mockImplementationOnce(async () => {
      order.push('remove');
    });

    const asked = verbs.remove('acme', 'north');
    await vi.waitFor(() => {
      expect(verbs.questions.getSnapshot()).not.toBeNull();
    });

    expect(history.offer).toHaveBeenCalledExactlyOnceWith('acme', 'north');
    expect(verbs.questions.getSnapshot()).toMatchObject({ title: 'Remove connection', confirmLabel: 'Remove', option: OPTION, checked: false });
    expect(history.clear).not.toHaveBeenCalled();
    expect(api.remove).not.toHaveBeenCalled();
    verbs.questions.setChecked(true);
    verbs.questions.confirm();
    expect(verbs.questions.getSnapshot()?.busy).toBe(true);
    verbs.questions.setChecked(false);
    expect(verbs.questions.getSnapshot()?.checked, 'the option is not changed while the operation the person confirmed runs').toBe(true);
    await vi.waitFor(() => {
      expect(history.clear).toHaveBeenCalledExactlyOnceWith('acme', 'north');
    });
    expect(api.remove, 'the connection stays in the list until the history was taken').not.toHaveBeenCalled();
    clearing.resolve(undefined);

    await expect(asked).resolves.toEqual({ ok: true });
    expect(order).toEqual(['clear', 'remove']);
  });

  it('removes the connection and leaves its history when the person leaves the option as it comes, unchecked', async () => {
    const history = offering();
    const { api, verbs } = await build(undefined, history);

    const asked = verbs.remove('acme', 'north');
    await vi.waitFor(() => {
      expect(verbs.questions.getSnapshot()?.option).toEqual(OPTION);
    });
    expect(verbs.questions.getSnapshot()?.checked, 'a deletion that cannot be undone is a choice, so it is not made by pressing Remove alone').toBe(false);
    verbs.questions.confirm();

    await expect(asked).resolves.toEqual({ ok: true });
    expect(history.clear).not.toHaveBeenCalled();
    expect(api.remove).toHaveBeenCalledExactlyOnceWith('acme', 'north');
  });

  it('offers nothing, and clears nothing, when the host knows no history of the connection or another connection has it', async () => {
    const history = offering(false);
    const { api, verbs } = await build(undefined, history);

    const asked = verbs.remove('acme', 'north');
    await vi.waitFor(() => {
      expect(verbs.questions.getSnapshot()).not.toBeNull();
    });

    expect(verbs.questions.getSnapshot()?.option, 'the question is the one it always was').toBeUndefined();
    verbs.questions.confirm();
    await expect(asked).resolves.toEqual({ ok: true });
    expect(history.clear).not.toHaveBeenCalled();
    expect(api.remove).toHaveBeenCalledExactlyOnceWith('acme', 'north');
  });

  it('asks the question without the offer when the host cannot say what it knows, and never holds the removal back', async () => {
    const history = offering(new Error('UNAVAILABLE'));
    const { api, verbs } = await build(undefined, history);

    const asked = verbs.remove('acme', 'north');
    await vi.waitFor(() => {
      expect(verbs.questions.getSnapshot()).not.toBeNull();
    });

    expect(verbs.questions.getSnapshot()?.option).toBeUndefined();
    verbs.questions.confirm();
    await expect(asked).resolves.toEqual({ ok: true });
    expect(history.clear).not.toHaveBeenCalled();
    expect(api.remove).toHaveBeenCalledTimes(1);
  });

  it('leaves the connection and its history as they were when the host refuses the clearing: the dialog stays open with the host\'s line, nothing is removed, and the person tries again or leaves', async () => {
    const history = offering();
    history.clear.mockRejectedValueOnce(wails(envelope('The choice could not be saved.')));
    const { api, verbs, busyOf } = await build(undefined, history);

    const asked = verbs.remove('acme', 'north');
    await vi.waitFor(() => {
      expect(verbs.questions.getSnapshot()).not.toBeNull();
    });
    verbs.questions.setChecked(true);
    verbs.questions.confirm();

    await vi.waitFor(() => {
      expect(verbs.questions.getSnapshot()).toMatchObject({ busy: false, error: 'The choice could not be saved.', checked: true });
    });
    expect(api.remove).not.toHaveBeenCalled();
    expect(busyOf('north'), 'the connection is free again').toBeUndefined();

    verbs.questions.confirm();
    await expect(asked).resolves.toEqual({ ok: true });
    expect(history.clear).toHaveBeenCalledTimes(2);
    expect(api.remove).toHaveBeenCalledExactlyOnceWith('acme', 'north');

    history.clear.mockRejectedValueOnce(wails(envelope('The choice could not be saved.')));
    const left = verbs.remove('acme', 'south');
    await vi.waitFor(() => {
      expect(verbs.questions.getSnapshot()).not.toBeNull();
    });
    verbs.questions.setChecked(true);
    verbs.questions.confirm();
    await vi.waitFor(() => {
      expect(verbs.questions.getSnapshot()?.error).toBe('The choice could not be saved.');
    });
    verbs.questions.cancel();
    await expect(left).resolves.toEqual({ ok: false, reason: 'The choice could not be saved.' });
    expect(api.remove).toHaveBeenCalledTimes(1);
  });

  it('asks the host to clear the history once, however many times the removal is tried: a yes after a removal that failed goes to the removal alone', async () => {
    const history = offering();
    const { api, verbs } = await build(undefined, history);
    api.remove.mockRejectedValueOnce(wails(envelope('The connection was not removed.')));

    const asked = verbs.remove('acme', 'north');
    await vi.waitFor(() => {
      expect(verbs.questions.getSnapshot()).not.toBeNull();
    });
    verbs.questions.setChecked(true);
    verbs.questions.confirm();
    await vi.waitFor(() => {
      expect(verbs.questions.getSnapshot()).toMatchObject({ busy: false, error: 'The connection was not removed.' });
    });
    expect(history.clear).toHaveBeenCalledTimes(1);

    verbs.questions.confirm();
    await expect(asked).resolves.toEqual({ ok: true });
    expect(history.clear, 'the history was taken at the first yes: a second choice about it has nothing to choose').toHaveBeenCalledTimes(1);
    expect(api.remove).toHaveBeenCalledTimes(2);
  });
});

describe('the question', () => {
  it('is one at a time: a verb that needs an answer while the dialog is open is refused', async () => {
    const { verbs } = await build();
    const first = verbs.disconnect('acme', 'north');

    await expect(verbs.remove('acme', 'south')).resolves.toEqual({ ok: false, reason: 'Another question is waiting for an answer.' });

    verbs.questions.cancel();
    await first;
  });
});

describe('connect', () => {
  it('starts the connection and opens nothing: ok when it is connected, and the host\'s line when the start failed', async () => {
    const { api, verbs } = await build();

    await expect(verbs.connect('acme', 'south')).resolves.toEqual({ ok: true });
    expect(api.start).toHaveBeenCalledExactlyOnceWith('acme', 'south');

    api.start.mockRejectedValueOnce(wails(envelope('The server refused the connection.')));
    await expect(verbs.connect('acme', 'south')).resolves.toEqual({ ok: false, reason: 'The server refused the connection.' });
  });

  it('has nothing to tell of a start that a person took back', async () => {
    const { api, verbs } = await build();
    api.start.mockRejectedValueOnce({ type: 'omniview:cancelled', title: 'Cancelled', status: 499, detail: 'The operation was cancelled.', code: 'CANCELLED' });

    await expect(verbs.connect('acme', 'south')).resolves.toMatchObject({ ok: false, cancelled: true });
  });
});

describe('rename', () => {
  it('asks the host to keep the name for this plugin\'s connection, as it was typed, and reads the list again so that the view says it before the page is answered: an empty name goes to the host as it is, for the source\'s own name', async () => {
    const { api, store, verbs, list } = await build();
    const named = (name: string): StateRecord => ({ connection: { id: 'north', name, description: 'north description' }, readiness: 'CONNECTED' });
    const reads = api.states.mock.calls.length;
    api.rename.mockImplementationOnce(async () => {
      list(named('North prod'), record('south', 'DISCONNECTED'));
      return Promise.resolve();
    });

    await expect(verbs.rename('acme', 'north', ' North prod ')).resolves.toEqual({ ok: true });

    expect(api.rename).toHaveBeenCalledExactlyOnceWith('acme', 'north', ' North prod ');
    expect(api.states.mock.calls.length).toBe(reads + 1);
    expect(store.getSnapshot().connections.map((entry) => [entry.key, entry.name])).toEqual([['north', 'North prod'], ['south', 'south']]);

    api.rename.mockImplementationOnce(async () => {
      list(named('north'), record('south', 'DISCONNECTED'));
      return Promise.resolve();
    });
    await expect(verbs.rename('acme', 'north', '')).resolves.toEqual({ ok: true });

    expect(api.rename).toHaveBeenLastCalledWith('acme', 'north', '');
    expect(store.getSnapshot().connections[0]?.name).toBe('north');
  });

  it('answers once the list was read again and not before, and answers ok all the same when that read fails: the host kept the name and the view is what it was', async () => {
    const { api, store, verbs } = await build();
    const read = Promise.withResolvers<{ acme: StateRecord[] }>();
    api.states.mockReturnValueOnce(read.promise);
    api.rename.mockResolvedValueOnce(undefined);
    let isAnswered = false;

    const answer = verbs.rename('acme', 'north', 'North prod').then((result) => {
      isAnswered = true;
      return result;
    });
    await vi.waitFor(() => {
      expect(api.states).toHaveBeenCalledTimes(2);
    });
    expect(isAnswered).toBe(false);

    read.resolve({ acme: [{ connection: { id: 'north', name: 'North prod' }, readiness: 'CONNECTED' }, record('south', 'DISCONNECTED')] });
    await expect(answer).resolves.toEqual({ ok: true });
    expect(store.getSnapshot().connections[0]?.name).toBe('North prod');

    api.rename.mockResolvedValueOnce(undefined);
    api.states.mockRejectedValueOnce(new Error('the host is gone'));
    await expect(verbs.rename('acme', 'north', 'North')).resolves.toEqual({ ok: true });
    expect(store.getSnapshot()).toMatchObject({ failed: true });
    expect(store.getSnapshot().connections[0]?.name).toBe('North prod');
  });

  it('does not answer from a read that began before the rename: that read is not shared, the list the page waits for saw the name, and the older answer, when it comes, takes nothing back', async () => {
    const { api, store, verbs, list } = await build();
    const old = Promise.withResolvers<{ acme: StateRecord[] }>();
    api.states.mockReturnValueOnce(old.promise);
    const inFlight = store.refresh();
    api.rename.mockImplementationOnce(async () => {
      list({ connection: { id: 'north', name: 'North prod' }, readiness: 'CONNECTED' }, record('south', 'DISCONNECTED'));
      return Promise.resolve();
    });

    await expect(verbs.rename('acme', 'north', 'North prod')).resolves.toEqual({ ok: true });

    expect(store.getSnapshot().connections[0]?.name).toBe('North prod');
    old.resolve({ acme: [record('north', 'CONNECTED'), record('south', 'DISCONNECTED')] });
    await inFlight;
    expect(store.getSnapshot().connections[0]?.name).toBe('North prod');
  });

  it.each([
    ['a name that is not accepted', { type: 'omniview:resource/invalid-request', title: 'Name not accepted', status: 422, code: 'INVALID_REQUEST', detail: 'A connection name is 120 characters at most.' }],
    ['a plugin that is restarting', { type: 'omniview:resource/unavailable', title: 'Plugin is restarting', status: 503, code: 'UNAVAILABLE', recovery: 'reconnect', detail: 'acme is restarting; try again in a moment.' }],
    ['a name that could not be saved', { type: 'omniview:resource/unavailable', title: 'The name could not be saved', status: 503, code: 'UNAVAILABLE', recovery: 'reconnect', detail: 'Omniview could not save the name in its data folder. Check that the disk has room and that the folder can be written to, then try again.' }],
  ] satisfies ReadonlyArray<readonly [string, AppError]>)('tells the page the host\'s own sentence for %s, and not the words of a server that does not answer', async (_what, refusal) => {
    const { api, verbs } = await build();
    api.rename.mockRejectedValueOnce(wails(refusal));

    await expect(verbs.rename('acme', 'north', 'x')).resolves.toEqual({ ok: false, reason: refusal.detail });
  });

  it('says what did not happen when the host\'s line is not one to show, and keeps the text of what it threw to itself', async () => {
    const { api, verbs } = await build();
    api.rename.mockRejectedValueOnce(wails(envelope('goroutine 7 [running]:\npanic: a name')));
    await expect(verbs.rename('acme', 'north', 'x')).resolves.toEqual({ ok: false, reason: 'The connection was not renamed.' });

    api.rename.mockRejectedValueOnce(new Error('goroutine 7 [running]: panic: a name'));
    await expect(verbs.rename('acme', 'north', 'x')).resolves.toEqual({ ok: false, reason: 'The connection was not renamed.' });
  });
});
