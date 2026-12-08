import { describe, expect, it, vi, type Mock } from 'vitest';
import type { CredentialsSnapshot } from './store';
import { COALESCE_MS, createCredentialsStore, WAIT_MS, type CredentialsStore } from './store';
import { connection, createTwin, fakeConnections, filled, FILLED_CONNECTIONS, manualClock, refusal, unusable, USABLE, withLease, type FakeConnections, type ManualClock, type Twin, type World } from './testing';

// What the Credentials page holds and when it reads: the store over the in-memory service, with the page's two waits on a clock the test drives. It reads when it is shown, when a person asks and when the host says something changed; one call is
// pending at a time; it listens to nothing while nobody listens to it; and a read that waits on the keychain can be given up.

const NOW = Date.UTC(2026, 11, 7, 10, 0, 0);

type Setup = {
  readonly twin: Twin;
  readonly clock: ManualClock;
  readonly connections: FakeConnections;
  readonly store: CredentialsStore;
  readonly listener: Mock;
  readonly show: () => () => void;
};

function setup(world: World = filled(NOW), listed = FILLED_CONNECTIONS): Setup {
  const twin = createTwin(world);
  const clock = manualClock();
  const connections = fakeConnections(listed);
  const store = createCredentialsStore({ client: twin.client, connections: connections.source, schedule: clock.schedule });
  const listener = vi.fn();
  return { twin, clock, connections, store, listener, show: () => store.subscribe(listener) };
}

const snapshot = (store: CredentialsStore): CredentialsSnapshot => store.getSnapshot();

/** Lets every call that can finish finish: microtasks only, and a read that is held stays pending. */
async function turns(count = 80): Promise<void> {
  for (let turn = 0; turn < count; turn += 1) {
    await Promise.resolve();
  }
}

/** Waits until no read is pending, by yielding the microtask queue: a read the test held keeps this from ever ending, which is its failure. */
async function idle(store: CredentialsStore): Promise<void> {
  for (let turn = 0; turn < 400 && snapshot(store).reading; turn += 1) {
    await Promise.resolve();
  }

  expect(snapshot(store).reading).toBe(false);
}

const names = (twin: Twin): string[] => twin.calls.map((call) => `${call.name}${call.plugin === undefined ? '' : `:${call.plugin}`}${call.connection === undefined ? '' : `:${call.connection}`}`);

describe('what the store reads when it is shown', () => {
  it('reads nothing until somebody listens, and then the plugins, the status and, plugin by plugin in the order of their names, the credentials and the bindings', async () => {
    const { twin, store, show } = setup();
    expect(twin.calls).toEqual([]);
    expect(snapshot(store)).toMatchObject({ loaded: false, inventory: 'loading', status: undefined });
    show();
    await idle(store);
    // The damaged record of Atlas's bindings is named by asking each connection the window lists for it.
    expect(names(twin)).toEqual([
      'plugins', 'status',
      'credentials:atlas', 'bindings:atlas:', 'bindings:atlas:production', 'bindings:atlas:staging', 'bindings:atlas:review', 'bindings:atlas:sandbox',
      'credentials:borealis', 'bindings:borealis:',
      'credentials:cirrus', 'bindings:cirrus:',
      'credentials:delta-vault', 'bindings:delta-vault:',
    ]);
    expect(snapshot(store)).toMatchObject({ loaded: true, inventory: 'ready', plugins: 4, statusFailed: false, panel: undefined, body: { kind: 'list' } });
    expect(snapshot(store).rows).toHaveLength(16);
  });

  it('has one call pending at a time, however many plugins there are', async () => {
    const { twin, store, show } = setup();
    show();
    await idle(store);
    expect(twin.peak()).toBe(1);
    expect(twin.pending()).toBe(0);
  });

  it('shows a plugin that has not been read as it is read, not all at the end', async () => {
    const { twin, store, show } = setup();
    twin.hold('credentials', 'borealis');
    show();
    await turns();
    expect(snapshot(store).rows.map((row) => row.pluginName)).toContain('Atlas Deploy');
    expect(snapshot(store).rows.map((row) => row.pluginName)).not.toContain('Borealis Registry');
    expect(snapshot(store)).toMatchObject({ loaded: false, reading: true });
    twin.release();
    await idle(store);
    expect(snapshot(store).rows.map((row) => row.pluginName)).toContain('Borealis Registry');
  });

  it('lists the connections that use a credential by the names the window gives them, and follows the window when it renames one', async () => {
    const { store, connections, show } = setup();
    show();
    await idle(store);
    const used = () => snapshot(store).rows.find((row) => row.label === 'ci-token')?.usedBy.map((use) => use.name);
    expect(used()).toEqual(['Production', 'Staging']);
    connections.set(FILLED_CONNECTIONS.map((entry) => (entry.key === 'production' ? connection('atlas', 'production', 'Prod', 'connected') : entry)));
    expect(used()).toEqual(['Prod', 'Staging']);
  });

  it('says where each connection that uses a credential stands as the window says it and as that moves, with no read of the credentials', async () => {
    const { twin, store, connections, show } = setup();
    show();
    await idle(store);
    const stands = () => snapshot(store).rows.find((row) => row.label === 'ci-token')?.usedBy.map((use) => use.face?.word);
    expect(stands()).toEqual(['Connected', 'Disconnected']);
    const before = twin.calls.length;
    connections.set(FILLED_CONNECTIONS.map((entry) => (entry.key === 'production' ? connection('atlas', 'production', 'Production', 'unauthorized') : entry.key === 'staging' ? connection('atlas', 'staging', 'Staging', 'connected') : entry)));
    expect(stands()).toEqual(['Needs sign-in', 'Connected']);
    expect(twin.calls.length).toBe(before);
  });

  it('asks the window to read its connections when it is shown and when a person refreshes, and for nothing the host tells', async () => {
    const { twin, clock, store, connections, show } = setup();
    expect(connections.reads()).toBe(0);
    const stop = show();
    await idle(store);
    expect(connections.reads()).toBe(1);
    twin.emit({ kind: 'lease', plugin: 'atlas', credential: 'cr-active' });
    twin.emit({ kind: 'binding', plugin: 'atlas', connection: 'production', slot: 'api', change: 'set' });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(connections.reads()).toBe(1);
    await store.refresh();
    expect(connections.reads()).toBe(2);
    stop();
    show();
    expect(connections.reads()).toBe(3);
  });
});

describe('the names the window gives the connections', () => {
  it('are cleaned and bounded like any text a plugin wrote before the store holds them, and the key of a connection is never a name', async () => {
    const hostile = connection('atlas', 'production', `\u202Eevil\u001b[31m${'x'.repeat(5000)}`, 'connected');
    const { store, show } = setup(filled(NOW), FILLED_CONNECTIONS.map((entry) => (entry.key === 'production' ? hostile : entry)));
    show();
    await idle(store);
    const [first] = snapshot(store).rows.find((row) => row.label === 'ci-token')?.usedBy ?? [];
    expect(first?.name).toMatch(/^evilx+…?$/);
    expect(first?.name.length).toBeLessThanOrEqual(200);
    expect(JSON.stringify(snapshot(store).rows.map((row) => row.usedBy.map((use) => use.name)))).not.toMatch(/[\u202E\u001b]/);
  });
});

describe('what the store holds while nobody listens', () => {
  it('listens to nothing and has no timer when the last listener goes, and what it read stays', async () => {
    const { twin, clock, connections, store, show } = setup();
    const stop = show();
    await idle(store);
    expect(twin.listeners()).toEqual({ events: 1, inventory: 1, reconnect: 1 });
    expect(connections.listeners()).toBe(1);
    twin.emit({ kind: 'lease', plugin: 'atlas', credential: 'x' });
    expect(clock.pending()).toBe(1);
    stop();
    expect(twin.listeners()).toEqual({ events: 0, inventory: 0, reconnect: 0 });
    expect(connections.listeners()).toBe(0);
    expect(clock.pending()).toBe(0);
    expect(snapshot(store).rows).toHaveLength(16);
  });

  it('reads again when it is shown again, and has its rows at once while it does', async () => {
    const { twin, store, show } = setup();
    const stop = show();
    await idle(store);
    stop();
    const before = twin.calls.length;
    show();
    expect(snapshot(store).rows).toHaveLength(16);
    expect(snapshot(store).loaded).toBe(true);
    await idle(store);
    expect(twin.calls.length).toBeGreaterThan(before);
    expect(names(twin).slice(before, before + 2)).toEqual(['plugins', 'status']);
  });

  it('gives up a read that is pending when the last listener goes, and what the read answers later changes nothing', async () => {
    const { twin, clock, store, show } = setup();
    twin.hold('credentials', 'atlas');
    const stop = show();
    await turns();
    expect(twin.pending()).toBe(1);
    stop();
    await turns();
    expect(twin.pending()).toBe(0);
    expect(clock.pending()).toBe(0);
    const held = snapshot(store);
    twin.release();
    await turns();
    expect(snapshot(store)).toBe(held);
    expect(names(twin).filter((call) => call.startsWith('credentials'))).toEqual(['credentials:atlas']);
  });

  it('gives the same snapshot until something in it changes', async () => {
    const { store, show } = setup();
    show();
    await idle(store);
    const first = snapshot(store);
    expect(snapshot(store)).toBe(first);
    store.select(first.rows[2]?.key);
    expect(snapshot(store)).not.toBe(first);
  });
});

describe('what the host says changed', () => {
  it('reads a plugin\'s credentials once, 100 ms after the first event of a burst, however many events there were', async () => {
    const { twin, clock, store, show } = setup();
    show();
    await idle(store);
    const before = twin.calls.length;
    for (let at = 0; at < 20; at += 1) {
      twin.emit({ kind: 'lease', plugin: 'borealis', credential: `c${String(at)}` });
    }

    twin.emit({ kind: 'lease', plugin: 'cirrus', credential: 'c' });
    expect(clock.delays()).toEqual([COALESCE_MS]);
    await turns();
    expect(twin.calls).toHaveLength(before);
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(names(twin).slice(before)).toEqual(['credentials:borealis', 'credentials:cirrus']);
    expect(clock.pending()).toBe(0);
  });

  it('reads the bindings as well when a credential was deleted, and only the bindings when a binding changed', async () => {
    const { twin, clock, store, show } = setup();
    show();
    await idle(store);
    let before = twin.calls.length;
    twin.emit({ kind: 'changed', plugin: 'borealis', credential: 'cr-registry', change: 'deleted' });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(names(twin).slice(before)).toEqual(['credentials:borealis', 'bindings:borealis:']);
    before = twin.calls.length;
    twin.emit({ kind: 'binding', plugin: 'borealis', connection: 'registry', slot: 'login', change: 'cleared' });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(names(twin).slice(before)).toEqual(['bindings:borealis:']);
  });

  it('shows where a lease stands after the host said it moved, and the connections after a binding changed', async () => {
    const { twin, clock, store, show } = setup();
    show();
    await idle(store);
    const state = () => snapshot(store).rows.find((row) => row.label === 'deploy token')?.face.word;
    expect(state()).toBe('Active');
    twin.set(withLease(twin.world(), 'atlas', 'cr-active', { state: 'renewing' }));
    twin.emit({ kind: 'lease', plugin: 'atlas', credential: 'cr-active' });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(state()).toBe('Renewing');
  });

  it('does not read what the host did not say changed: no plugin is read for an event of another', async () => {
    const { twin, clock, store, show } = setup();
    show();
    await idle(store);
    const before = twin.calls.length;
    twin.emit({ kind: 'lease', plugin: 'not-listed', credential: 'c' });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(twin.calls).toHaveLength(before);
  });

  it('reads the plugins again when the inventory changed, and reads a plugin that is new and drops one that is gone', async () => {
    const { twin, clock, store, show } = setup();
    show();
    await idle(store);
    const world = twin.world();
    twin.set({ plugins: [...world.plugins.filter((plugin) => plugin.id !== 'cirrus'), { id: 'epsilon', name: 'Epsilon Jobs', running: true }], credentials: { ...world.credentials, epsilon: [] }, bindings: { ...world.bindings, epsilon: [] } });
    const before = twin.calls.length;
    twin.emitInventory();
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(names(twin).slice(before)).toEqual(['plugins', 'credentials:epsilon', 'bindings:epsilon:']);
    expect(snapshot(store).plugins).toBe(4);
  });

  it('drops every list and reads everything after a reset', async () => {
    const { twin, clock, store, show } = setup();
    show();
    await idle(store);
    const before = twin.calls.length;
    twin.set({ credentials: { atlas: [], borealis: [], cirrus: [], 'delta-vault': [] }, bindings: {} });
    twin.emit({ kind: 'reset' });
    expect(snapshot(store).rows).toHaveLength(16);
    clock.fire(COALESCE_MS);
    await turns(2);
    expect(snapshot(store).rows).toHaveLength(0);
    await idle(store);
    expect(names(twin).slice(before, before + 2)).toEqual(['status', 'credentials:atlas']);
    expect(snapshot(store).rows).toHaveLength(0);
  });

  it('reads the status, which never prompts, when the events connection came back, and says that what was told meanwhile may be missing until a person reads again', async () => {
    const { twin, clock, store, show } = setup();
    show();
    await idle(store);
    const before = twin.calls.length;
    twin.emitReconnect();
    expect(snapshot(store).stale).toBe(true);
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(names(twin).slice(before)).toEqual(['status']);
    expect(snapshot(store).stale).toBe(true);
    void store.refresh();
    await idle(store);
    expect(snapshot(store).stale).toBe(false);
  });
});

describe('a store that cannot be used', () => {
  it('says why, in the host\'s words, and reads no list: a read nobody asked for must not raise the keychain\'s prompt', async () => {
    const { twin, store, show } = setup({ ...filled(NOW), status: unusable('custody-locked', 'retry') });
    show();
    await idle(store);
    expect(names(twin)).toEqual(['plugins', 'status']);
    expect(snapshot(store).panel).toMatchObject({ tone: 'warning', title: 'Keychain locked', recovery: 'clears' });
    expect(snapshot(store)).toMatchObject({ loaded: true, status: { usable: false, reason: 'custody-locked', recovery: 'retry' }, rows: [] });
  });

  it('tries a store that is locked when a person asks, which may raise the prompt, and shows what each plugin says of it in the host\'s sentence', async () => {
    const { twin, store, show } = setup({ ...filled(NOW), status: unusable('custody-locked', 'retry') });
    show();
    await idle(store);
    void store.refresh();
    await idle(store);
    expect(names(twin).filter((call) => call.startsWith('credentials'))).toEqual(['credentials:atlas', 'credentials:borealis', 'credentials:cirrus', 'credentials:delta-vault']);
    expect(snapshot(store).problems.map((problem) => [problem.pluginName, problem.problem.kind, problem.problem.text])).toEqual(
      ['Atlas Deploy', 'Borealis Registry', 'Cirrus Metrics', 'Delta Vault'].map((name) => [name, 'store', 'The system keychain is locked, so credentials cannot be read or saved. Unlock it, then try again.']),
    );
    // The status is read again after the attempt, and no loop follows it.
    expect(names(twin).at(-1)).toBe('status');
    await turns();
    expect(snapshot(store).reading).toBe(false);
  });

  it('shows the lists when the person unlocked the keychain and asked again', async () => {
    const { twin, store, show } = setup({ ...filled(NOW), status: unusable('custody-locked', 'retry') });
    show();
    await idle(store);
    twin.set({ status: USABLE });
    void store.refresh();
    await idle(store);
    expect(snapshot(store)).toMatchObject({ panel: undefined, problems: [] });
    expect(snapshot(store).rows).toHaveLength(16);
  });

  it('does not try a store that only a person ends, even when a person asks: trying again does not help', async () => {
    const { twin, store, show } = setup({ ...filled(NOW), status: unusable('damaged', 'user') });
    show();
    await idle(store);
    void store.refresh();
    await idle(store);
    expect(names(twin).filter((call) => call.startsWith('credentials'))).toEqual([]);
    expect(snapshot(store).panel).toMatchObject({ tone: 'error', recovery: 'person', title: 'Store damaged' });
  });

  it('reads everything when the host says the store became usable, and does not when it was usable from the start', async () => {
    const { twin, clock, store, show } = setup({ ...filled(NOW), status: unusable('custody-locked', 'retry') });
    show();
    await idle(store);
    twin.set({ status: USABLE });
    twin.emit({ kind: 'status', status: USABLE });
    expect(snapshot(store).panel).toBeUndefined();
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(snapshot(store).rows).toHaveLength(16);

    const second = setup();
    second.show();
    await idle(second.store);
    const before = second.twin.calls.length;
    second.twin.emit({ kind: 'status', status: USABLE });
    expect(second.clock.pending()).toBe(0);
    await turns();
    expect(second.twin.calls).toHaveLength(before);
  });

  it('shows the new state of the store at once, from the event, and keeps the rows it has for when it can be used again', async () => {
    const { twin, store, show } = setup();
    show();
    await idle(store);
    twin.emit({ kind: 'status', status: unusable('damaged', 'user') });
    expect(snapshot(store).panel).toMatchObject({ title: 'Store damaged', recovery: 'person' });
    expect(snapshot(store).body).toMatchObject({ kind: 'panel', panel: { id: 'store', reason: 'damaged' } });
    expect(snapshot(store).rows).toHaveLength(16);
  });

  it('says a build with no keychain as information, which reads no list and clears by no means of its own', async () => {
    const { twin, store, show } = setup({ ...filled(NOW), status: unusable('no-custody', 'user') });
    show();
    await idle(store);
    expect(names(twin)).toEqual(['plugins', 'status']);
    expect(snapshot(store).panel).toMatchObject({ tone: 'info', title: 'No keychain', recovery: 'build' });
  });

  it('says the state of the store could not be read when the host did not answer, and keeps what it had', async () => {
    const { twin, store, show } = setup();
    show();
    await idle(store);
    twin.fail('status', undefined, refusal('omniview:internal', 'CREDENTIAL_OPERATION_FAILED', 500, 'The credential operation could not be completed. Try again.'));
    void store.refresh();
    await idle(store);
    expect(snapshot(store)).toMatchObject({ statusFailed: true });
    expect(snapshot(store).rows).toHaveLength(16);
    twin.fail('status', undefined, undefined);
    void store.refresh();
    await idle(store);
    expect(snapshot(store).statusFailed).toBe(false);
  });
});

describe('a read that fails', () => {
  it('shows the other plugins and says what could not be read, with the host\'s sentence, and Retry reads that plugin alone', async () => {
    const { twin, store, show } = setup();
    twin.fail('credentials', 'borealis', refusal('omniview:resource/timeout', 'CREDENTIAL_TIMEOUT', 408, 'The credential operation took too long. Try again.'));
    show();
    await idle(store);
    expect(snapshot(store).problems).toEqual([{ plugin: 'borealis', pluginName: 'Borealis Registry', problem: { kind: 'timeout', text: 'The credential operation took too long. Try again.' } }]);
    expect(snapshot(store).rows.map((row) => row.pluginName)).toContain('Atlas Deploy');
    twin.fail('credentials', 'borealis', undefined);
    const before = twin.calls.length;
    store.retry('borealis');
    await idle(store);
    expect(names(twin).slice(before)).toEqual(['credentials:borealis', 'bindings:borealis:']);
    expect(snapshot(store).problems).toEqual([]);
    expect(snapshot(store).rows.map((row) => row.pluginName)).toContain('Borealis Registry');
  });

  it('keeps what it had of a plugin whose read failed, and says it failed', async () => {
    const { twin, clock, store, show } = setup();
    show();
    await idle(store);
    twin.fail('credentials', 'atlas', refusal('omniview:internal', 'CREDENTIAL_OPERATION_FAILED', 500, 'The credential operation could not be completed. Try again.'));
    twin.emit({ kind: 'lease', plugin: 'atlas', credential: 'x' });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(snapshot(store).problems.map((problem) => problem.problem.kind)).toEqual(['other']);
    // The credentials it had stay, and one row says the plugin could not be read.
    expect(snapshot(store).rows.filter((row) => row.pluginName === 'Atlas Deploy')).toHaveLength(15);
    expect(snapshot(store).rows.filter((row) => row.form === 'problem').map((row) => [row.pluginName, row.note])).toEqual([['Atlas Deploy', 'The credential operation could not be completed. Try again.']]);
  });

  it('reads the status again when the store refused a read, once, and does not read the lists because of it', async () => {
    const { twin, clock, store, show } = setup();
    show();
    await idle(store);
    twin.set({ status: unusable('io', 'retry') });
    const before = twin.calls.length;
    twin.emit({ kind: 'lease', plugin: 'borealis', credential: 'c' });
    clock.fire(COALESCE_MS);
    await idle(store);
    // The list that was asked for failed with the store's code; the status says why; nothing else is read.
    expect(names(twin).slice(before)).toEqual(['credentials:borealis', 'status']);
    expect(snapshot(store).panel).toMatchObject({ title: 'Store not readable' });
    expect(snapshot(store).problems[0]?.problem.kind).toBe('store');
  });

  it('says the list of plugins could not be read, with no plugin to show', async () => {
    const { twin, store, show } = setup();
    twin.fail('plugins', undefined, refusal('omniview:internal', 'CREDENTIAL_OPERATION_FAILED', 500, 'The credential operation could not be completed. Try again.'));
    show();
    await idle(store);
    expect(snapshot(store)).toMatchObject({ inventory: 'failed', plugins: 0, loaded: true });
  });
});

describe('a read that waits', () => {
  it('says it is waiting only when a read has been pending for the wait, and a quick read never says it', async () => {
    const { clock, store, show } = setup();
    show();
    await idle(store);
    expect(clock.pending()).toBe(0);
    expect(snapshot(store).waiting).toBe(false);

    const slow = setup();
    slow.twin.hold('credentials', 'atlas');
    slow.show();
    await turns();
    expect(slow.clock.delays()).toEqual([WAIT_MS]);
    expect(snapshot(slow.store).waiting).toBe(false);
    slow.clock.fire(WAIT_MS);
    expect(snapshot(slow.store)).toMatchObject({ waiting: true, reading: true });
    slow.twin.release();
    await idle(slow.store);
    expect(snapshot(slow.store).waiting).toBe(false);
  });

  it('gives up the read when a person stops waiting: the call ends, nothing is read after it, nothing is retried and no timer is left', async () => {
    const { twin, clock, store, show } = setup();
    twin.hold('credentials', 'atlas');
    show();
    await turns();
    clock.fire(WAIT_MS);
    expect(snapshot(store).waiting).toBe(true);
    store.cancel();
    await turns();
    expect(snapshot(store)).toMatchObject({ waiting: false, reading: false, cancelled: true, problems: [] });
    expect(twin.pending()).toBe(0);
    expect(clock.pending()).toBe(0);
    expect(names(twin)).toEqual(['plugins', 'status', 'credentials:atlas']);
    await turns();
    expect(twin.calls).toHaveLength(3);
  });

  it('reads again when a person asks after stopping, and the notice of the stop goes', async () => {
    const { twin, store, show } = setup();
    twin.hold('credentials', 'atlas');
    show();
    await turns();
    store.cancel();
    await turns();
    twin.release();
    void store.refresh();
    await idle(store);
    expect(snapshot(store)).toMatchObject({ cancelled: false });
    expect(snapshot(store).rows).toHaveLength(16);
  });

  it('forgets what was wanted behind the read it gave up', async () => {
    const { twin, clock, store, show } = setup();
    twin.hold('credentials', 'atlas');
    show();
    await turns();
    twin.emit({ kind: 'lease', plugin: 'borealis', credential: 'c' });
    store.cancel();
    await turns();
    clock.fire(COALESCE_MS);
    await turns();
    expect(names(twin).filter((call) => call.includes('borealis'))).toEqual([]);
  });
});

describe('what a person chose to see', () => {
  it('shows the first row until a person chooses another, follows the choice while the row is listed and the first again when it is not', async () => {
    const { twin, clock, store, show } = setup();
    show();
    await idle(store);
    const rows = snapshot(store).rows;
    expect(snapshot(store).selected).toBe(rows[0]);
    const chosen = rows.find((row) => row.label === 'ci-token');
    store.select(chosen?.key ?? '');
    expect(snapshot(store).selected?.label).toBe('ci-token');
    // The chosen credential is gone: its plugin lists no more of it.
    const world = twin.world();
    twin.set({ credentials: { ...world.credentials, atlas: (world.credentials.atlas ?? []).filter((entry) => entry.id !== 'cr-ci-token') } });
    twin.emit({ kind: 'changed', plugin: 'atlas', credential: 'cr-ci-token', change: 'deleted' });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(snapshot(store).rows.some((row) => row.label === 'ci-token')).toBe(false);
    expect(snapshot(store).selected?.key).toBe(snapshot(store).rows[0]?.key);
  });

  it('shows nothing once the person closed the detail, until another credential is chosen', async () => {
    const { store, show } = setup();
    show();
    await idle(store);
    store.dismiss();
    expect(snapshot(store).selected).toBeUndefined();
    const second = snapshot(store).rows[1];
    store.select(second?.key ?? '');
    expect(snapshot(store).selected?.key).toBe(second?.key);
  });
});

describe('what a person asks for', () => {
  it('resolves a refresh when the read it asked for is over, and not before', async () => {
    const { twin, store, show } = setup();
    show();
    await idle(store);
    twin.hold('credentials', 'atlas');
    let over = false;
    const done = store.refresh().then(() => {
      over = true;
    });
    await turns();
    expect(over).toBe(false);
    expect(snapshot(store).reading).toBe(true);
    twin.release();
    await done;
    expect(over).toBe(true);
    expect(snapshot(store).reading).toBe(false);
  });

  it('resolves a refresh that is waiting when nobody listens any more', async () => {
    const { twin, store, show } = setup();
    const stop = show();
    await idle(store);
    twin.hold('credentials', 'atlas');
    const done = store.refresh();
    await turns();
    stop();
    await done;
    expect(snapshot(store).reading).toBe(false);
  });
});

describe('a connection\'s damaged record of bindings', () => {
  it('asks each connection of the plugin only when the list of every connection shows a damaged record, and names the connection whose record is damaged', async () => {
    const { twin, store, show } = setup();
    show();
    await idle(store);
    const asked = names(twin).filter((call) => /^bindings:[a-z-]+:.+/.test(call));
    expect(asked).toEqual(['bindings:atlas:production', 'bindings:atlas:staging', 'bindings:atlas:review', 'bindings:atlas:sandbox']);
    const record = snapshot(store).rows.find((row) => row.form === 'record');
    expect(record?.usedBy.map((use) => use.name)).toEqual(['Sandbox']);
  });
});

describe('the reset of the credential store', () => {
  const damaged = (): World => ({ ...filled(NOW), status: unusable('damaged', 'user') });
  const resets = (twin: Twin): number => twin.calls.filter((call) => call.name === 'reset').length;

  it('calls the host once, says it is running, and then reads the status and the lists again: the store is usable and holds nothing', async () => {
    const { twin, store, show } = setup(damaged());
    show();
    await idle(store);
    expect(snapshot(store)).toMatchObject({ resetting: false, reset: undefined, panel: { resettable: true } });
    twin.hold('reset');
    const done = store.reset();
    await turns();
    expect(snapshot(store)).toMatchObject({ resetting: true, reset: undefined });
    // Asked again while it runs: nothing more is sent.
    await store.reset();
    expect(resets(twin)).toBe(1);
    const before = twin.calls.length;
    twin.release('reset');
    await done;
    expect(snapshot(store)).toMatchObject({ resetting: false, reset: 'done', status: { usable: true } });
    await idle(store);
    expect(names(twin).slice(before)).toEqual(['plugins', 'status', 'credentials:atlas', 'bindings:atlas:', 'credentials:borealis', 'bindings:borealis:', 'credentials:cirrus', 'bindings:cirrus:', 'credentials:delta-vault', 'bindings:delta-vault:']);
    expect(snapshot(store)).toMatchObject({ reset: 'done', rows: [], body: { kind: 'panel', panel: { id: 'reset' } } });
  });

  it('says a build with no keychain was reset, though its status is what it was, and shows that status again once a person reads', async () => {
    const { store, show } = setup({ ...filled(NOW), status: unusable('no-custody', 'user') });
    show();
    await idle(store);
    await store.reset();
    await idle(store);
    expect(snapshot(store)).toMatchObject({ reset: 'done', status: { usable: false, reason: 'no-custody' }, body: { kind: 'panel', panel: { id: 'reset' } } });
    await store.refresh();
    expect(snapshot(store)).toMatchObject({ reset: undefined, body: { kind: 'panel', panel: { id: 'store', action: 'reset' } } });
  });

  it('says it failed when the host rejects with the error alone, and reads the status afterwards, which is where the store stands', async () => {
    const { twin, store, show } = setup(damaged());
    show();
    await idle(store);
    twin.fail('reset', undefined, refusal('omniview:credential/store-unavailable', 'CREDENTIAL_STORE_IO', 424, 'Omniview could not read or write the credential store.'));
    const before = twin.calls.length;
    await store.reset();
    expect(snapshot(store)).toMatchObject({ resetting: false, reset: 'failed' });
    await idle(store);
    expect(names(twin).slice(before)).toEqual(['reset', 'status']);
    expect(snapshot(store)).toMatchObject({ reset: 'failed', body: { kind: 'panel', panel: { id: 'resetFailed', action: 'reset' } } });
    // It is made again, which finishes it.
    twin.fail('reset', undefined, undefined);
    await store.reset();
    expect(snapshot(store)).toMatchObject({ reset: 'done' });
  });

  it('is not sent for a store that can be used, for one that clears by itself, before the host has said, or while nobody listens', async () => {
    for (const world of [filled(NOW), { ...filled(NOW), status: unusable('custody-locked', 'retry') }, { ...filled(NOW), status: unusable('io', 'retry') }]) {
      const { twin, store, show } = setup(world);
      show();
      await idle(store);
      await store.reset();
      expect(resets(twin)).toBe(0);
      expect(snapshot(store)).toMatchObject({ resetting: false, reset: undefined });
    }

    const early = setup(damaged());
    await early.store.reset();
    expect(resets(early.twin)).toBe(0);
    const stopped = setup(damaged());
    stopped.show()();
    await stopped.store.reset();
    expect(resets(stopped.twin)).toBe(0);
  });

  it('lets a person make a reset that failed again though the status now says the store can be used, because the failure may have left the reset owed', async () => {
    const { twin, store, show } = setup(damaged());
    show();
    await idle(store);
    twin.fail('reset', undefined, refusal('omniview:credential/store-unavailable', 'CREDENTIAL_STORE_IO', 424, 'Omniview could not read or write the credential store.'));
    // The host erased the store's files before it failed: afterwards the store reads as one that is usable and empty.
    twin.set({ status: USABLE, credentials: {}, bindings: {} });
    await store.reset();
    await idle(store);
    expect(snapshot(store)).toMatchObject({ reset: 'failed', status: { usable: true }, canReset: true, body: { kind: 'panel', panel: { id: 'resetFailed', action: 'reset' } } });
    twin.fail('reset', undefined, undefined);
    await store.reset();
    expect(resets(twin)).toBe(2);
    expect(snapshot(store)).toMatchObject({ reset: 'done', canReset: false });
  });

  it('refuses a reset on a store that can be used, once the one that failed was ended or read past by a person', async () => {
    const { twin, store, show } = setup(damaged());
    show();
    await idle(store);
    twin.fail('reset', undefined, new Error('x'));
    twin.set({ status: USABLE, credentials: {}, bindings: {} });
    await store.reset();
    await idle(store);
    expect(snapshot(store).canReset).toBe(true);
    // A person reads again: the failure is forgotten, and the status is what says whether to reset.
    await store.refresh();
    expect(snapshot(store)).toMatchObject({ reset: undefined, canReset: false });
    await store.reset();
    expect(resets(twin)).toBe(1);
  });

  it('is never sent by what the host tells, by a read a person asks, by a retry or by the connection coming back', async () => {
    const { twin, clock, store, show } = setup(damaged());
    show();
    await idle(store);
    for (const event of [{ kind: 'reset' }, { kind: 'status', status: unusable('damaged', 'user') }, { kind: 'changed', plugin: 'atlas', credential: 'cr-ci-token', change: 'deleted' }, { kind: 'lease', plugin: 'atlas', credential: 'cr-active' }, { kind: 'binding', plugin: 'atlas', connection: 'production', slot: 'api', change: 'set' }] as const) {
      twin.emit(event);
    }

    twin.emitInventory();
    twin.emitReconnect();
    clock.fire(COALESCE_MS);
    await store.refresh();
    store.retry('atlas');
    await idle(store);
    expect(resets(twin)).toBe(0);
  });

  it('forgets how a reset ended when a person reads again, and when the page is shown again', async () => {
    const { twin, store, show } = setup(damaged());
    const stop = show();
    await idle(store);
    await store.reset();
    await idle(store);
    expect(snapshot(store).reset).toBe('done');
    await store.refresh();
    expect(snapshot(store).reset).toBeUndefined();
    twin.set({ status: unusable('damaged', 'user') });
    await store.refresh();
    await store.reset();
    await idle(store);
    expect(snapshot(store).reset).toBe('done');
    stop();
    show();
    await idle(store);
    expect(snapshot(store).reset).toBeUndefined();
  });

  it('changes nothing of a page that went away while the reset ran: its outcome is nobody\'s, and nothing is read for it', async () => {
    const { twin, store, show } = setup(damaged());
    const stop = show();
    await idle(store);
    twin.hold('reset');
    const done = store.reset();
    await turns();
    stop();
    const before = twin.calls.length;
    twin.release('reset');
    await done;
    expect(snapshot(store)).toMatchObject({ resetting: false, reset: undefined });
    expect(twin.calls.length).toBe(before);
  });

  it('drops the lists it holds when the host says a reset began, and reads everything again', async () => {
    const { twin, clock, store, show } = setup();
    show();
    await idle(store);
    expect(snapshot(store).rows).toHaveLength(16);
    twin.set({ credentials: {}, bindings: {} });
    twin.emit({ kind: 'reset' });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(snapshot(store).rows).toEqual([]);
  });
});
