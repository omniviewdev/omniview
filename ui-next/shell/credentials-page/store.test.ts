import { afterEach, describe, expect, it, vi, type Mock } from 'vitest';
import { boundTo } from './core/bindings';
import type { IssuerFacts } from './core/issuers';
import { localOf } from './core/text';
import type { ChangeOutcome } from './core/types';
import type { CredentialsSnapshot } from './store';
import {
  COALESCE_MS,
  createCredentialsStore,
  END_SLACK_MS,
  WAIT_MS,
  type CredentialsStore,
  type Shown,
} from './store';
import {
  connection,
  createTwin,
  fakeConnections,
  filled,
  FILLED_CONNECTIONS,
  issued,
  manualClock,
  refusal,
  revocation,
  revoking,
  stored,
  storeError,
  unusable,
  USABLE,
  withLease,
  type FakeConnections,
  type ManualClock,
  type Twin,
  type World,
} from './testing';

// What the Credentials page holds and when it reads: the store over the in-memory service, with the page's two waits on a clock the test drives. It reads when it is shown, when a person asks and when the host says something changed; one call is
// pending at a time; it listens to nothing while nobody listens to it; and a read that waits on the keychain can be given up.

const NOW = Date.UTC(2026, 11, 7, 10, 0, 0);

/** The window's visibility, which a test drives: `again` is the window being shown again, and `listening` is how many are told of it. */
type Visible = {
  readonly source: Shown;
  readonly again: () => void;
  readonly listening: () => number;
};

function fakeVisibility(): Visible {
  const told = new Set<() => void>();
  return {
    source: (listener) => {
      told.add(listener);
      return () => {
        told.delete(listener);
      };
    },
    again: () => {
      for (const listener of [...told]) {
        listener();
      }
    },
    listening: () => told.size,
  };
}

type Setup = {
  readonly twin: Twin;
  readonly clock: ManualClock;
  readonly connections: FakeConnections;
  readonly store: CredentialsStore;
  readonly listener: Mock;
  /** What the store told the window of each change that ended (its short confirmation); a refusal is the answer of the call and tells the window nothing. */
  readonly said: ChangeOutcome[];
  readonly show: () => () => void;
  readonly visible: Visible;
};

/** After the end of every lease of the worlds below, so that a store whose test says nothing of time has no lease that ends later: a test about the end of a lease gives the instant it means. */
const LATER = NOW + 24 * 60 * 60_000;

/** The stores that tests listen to, which stop with their test: a store that goes on reading after a test failed (a read that is asked for again and again) would starve the tests after it. */
const listened: Array<() => void> = [];

afterEach(() => {
  for (const stop of listened.splice(0)) {
    stop();
  }
});

function setup(
  world: World = filled(NOW),
  listed = FILLED_CONNECTIONS,
  now: () => number = () => LATER,
): Setup {
  const twin = createTwin(world);
  const clock = manualClock();
  const connections = fakeConnections(listed);
  const said: ChangeOutcome[] = [];
  const visible = fakeVisibility();
  const store = createCredentialsStore({
    client: twin.client,
    connections: connections.source,
    schedule: clock.schedule,
    shown: visible.source,
    now,
    announce: (outcome) => {
      said.push(outcome);
    },
  });
  const listener = vi.fn();
  return {
    twin,
    clock,
    connections,
    store,
    listener,
    said,
    visible,
    show: () => {
      const stop = store.subscribe(listener);
      listened.push(stop);
      return stop;
    },
  };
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

const names = (twin: Twin): string[] =>
  twin.calls.map(
    (call) =>
      `${call.name}${call.plugin === undefined ? '' : `:${call.plugin}`}${call.connection === undefined ? '' : `:${call.connection}`}`,
  );

describe('what the store reads when it is shown', () => {
  it('reads nothing until somebody listens, and then the plugins, the status and, plugin by plugin in the order of their names, the credentials and the bindings', async () => {
    const { twin, store, show } = setup();
    expect(twin.calls).toEqual([]);
    expect(snapshot(store)).toMatchObject({
      loaded: false,
      inventory: 'loading',
      status: undefined,
    });
    show();
    await idle(store);
    // The damaged record of Atlas's bindings is named by asking each connection the window lists for it.
    expect(names(twin)).toEqual([
      'plugins',
      'status',
      'declarations:atlas',
      'declarations:borealis',
      'declarations:delta-vault',
      'issuers',
      'credentials:atlas',
      'bindings:atlas:',
      'bindings:atlas:production',
      'bindings:atlas:staging',
      'bindings:atlas:review',
      'bindings:atlas:sandbox',
      'credentials:borealis',
      'bindings:borealis:',
      'credentials:cirrus',
      'bindings:cirrus:',
      'credentials:delta-vault',
      'bindings:delta-vault:',
      'revocations',
    ]);
    expect(snapshot(store)).toMatchObject({
      loaded: true,
      inventory: 'ready',
      plugins: 4,
      statusFailed: false,
      panel: undefined,
      body: { kind: 'list' },
    });
    expect(snapshot(store).rows).toHaveLength(16);
  });

  it('reads what each plugin that runs declares, and the issuers, with the inventory, and says a type, a slot, an issuer and an input by the words they declare', async () => {
    const declared = {
      reason: '',
      maxLabelBytes: 256,
      types: [{ id: 'core.bearer/v1', title: 'Deploy token', fields: [] }],
      slots: [
        {
          name: 'api',
          accepts: ['core.bearer/v1'],
          title: 'API access',
          description: 'Reaches the deploy API.',
        },
      ],
    };
    const { store, show } = setup({
      ...filled(NOW),
      declarations: { atlas: declared },
      issuers: [
        {
          plugin: 'delta-vault',
          issuer: 'tokens',
          produces: 'core.bearer/v1',
          serving: true,
          reason: '',
          title: 'Short-lived tokens',
          parameters: [],
          inputs: [{ name: 'login', accepts: ['delta.login/v1'], title: 'Vault login' }],
        },
      ],
    });
    show();
    await idle(store);
    const { words, declared: read, declaredAll } = snapshot(store);
    expect(read('atlas')?.slots).toEqual([
      {
        name: 'api',
        accepts: ['core.bearer/v1'],
        title: 'API access',
        description: 'Reaches the deploy API.',
      },
    ]);
    expect(declaredAll).toBe(true);
    expect(words.typeTitle('core.bearer/v1')).toBe('Deploy token');
    expect(words.slotTitle('atlas', 'api')).toBe('API access');
    expect(words.issuerTitle('delta-vault', 'tokens')).toBe('Short-lived tokens');
    expect(words.inputTitle('delta-vault', 'tokens', 'login')).toBe('Vault login');
    // What no plugin declared words for is the page's own, or the name it is asked by.
    expect(words.slotTitle('atlas', 'other')).toBe('other');
    expect(words.issuerTitle('delta-vault', 'other')).toBe('other');
  });

  it('asks again only for what has not answered: a read that comes again reads the status and the lists, and a plugin whose declarations failed is asked once more', async () => {
    const { twin, store, show } = setup();
    twin.fail('declarations', 'borealis', new Error('not loaded'));
    show();
    await idle(store);
    expect(snapshot(store).declared('borealis')).toBeUndefined();
    expect(snapshot(store).declared('atlas')).toBeDefined();
    // The page does not tell a person that a plugin's words were not read: they are the page's own, or the id. A plugin that could not say is not counted as one that declares nothing.
    expect(snapshot(store)).toMatchObject({ declaredAll: false, problems: [] });
    const before = twin.calls.length;
    await store.refresh();
    expect(
      names(twin)
        .slice(before)
        .filter((call) => call.startsWith('declarations') || call === 'issuers'),
    ).toEqual(['declarations:borealis', 'issuers']);
    twin.fail('declarations', 'borealis', undefined);
    const again = twin.calls.length;
    await store.refresh();
    expect(
      names(twin)
        .slice(again)
        .filter((call) => call.startsWith('declarations') || call === 'issuers'),
    ).toEqual(['declarations:borealis', 'issuers']);
    expect(snapshot(store).declared('borealis')).toBeDefined();
    expect(snapshot(store).declaredAll).toBe(true);
    const last = twin.calls.length;
    await store.refresh();
    expect(
      names(twin)
        .slice(last)
        .filter((call) => call.startsWith('declarations') || call === 'issuers'),
    ).toEqual([]);
  });

  it('asks a plugin again that could not say what it declares when a sheet that needs it asks, by the read of the inventory and no more, and asks nothing once every plugin has answered', async () => {
    const { twin, store, show } = setup();
    twin.fail('declarations', 'borealis', new Error('not loaded'));
    show();
    await idle(store);
    twin.fail('declarations', 'borealis', undefined);
    const before = twin.calls.length;
    await store.declareMissing();
    // The read of the inventory: the plugins, what the plugins that did not answer declare, the issuers, and the lists of a plugin that holds an issued credential.
    expect(names(twin).slice(before)).toEqual([
      'plugins',
      'declarations:borealis',
      'issuers',
      'credentials:atlas',
    ]);
    expect(snapshot(store)).toMatchObject({ declaredAll: true, reading: false });
    expect(snapshot(store).declared('borealis')).toBeDefined();
    const last = twin.calls.length;
    await store.declareMissing();
    expect(twin.calls.length).toBe(last);
  });

  it('asks a plugin again that runs again after it was seen stopped, keeps what it declared while it is stopped, and asks no more once it has answered', async () => {
    const { twin, store, show } = setup();
    show();
    await idle(store);
    const first = snapshot(store).declared('atlas');
    expect(first).toBeDefined();
    const atlas = (running: boolean) =>
      twin
        .world()
        .plugins.map((plugin) => (plugin.id === 'atlas' ? { ...plugin, running } : plugin));
    twin.set({ plugins: atlas(false) });
    await store.refresh();
    expect(snapshot(store).declared('atlas')).toBe(first);
    const stopped = twin.calls.length;
    twin.set({
      plugins: atlas(true),
      declarations: {
        ...twin.world().declarations,
        atlas: {
          reason: '',
          maxLabelBytes: 256,
          types: [],
          slots: [{ name: 'fresh', accepts: [], title: 'Fresh' }],
        },
      },
    });
    await store.refresh();
    expect(
      names(twin)
        .slice(stopped)
        .filter((call) => call.startsWith('declarations')),
    ).toEqual(['declarations:atlas']);
    expect(
      snapshot(store)
        .declared('atlas')
        ?.slots.map((slot) => slot.name),
    ).toEqual(['fresh']);
    const again = twin.calls.length;
    await store.refresh();
    expect(
      names(twin)
        .slice(again)
        .filter((call) => call.startsWith('declarations')),
    ).toEqual([]);
  });

  it('says that the page is waiting when what the plugins declare takes long, and says no more when they answer', async () => {
    const { twin, clock, store, show } = setup();
    twin.hold('declarations', 'atlas');
    show();
    await turns();
    clock.fire(WAIT_MS);
    expect(snapshot(store)).toMatchObject({ waiting: true, reading: true });
    twin.release();
    await idle(store);
    expect(snapshot(store)).toMatchObject({ waiting: false, reading: false });
  });

  it('keeps a stop that comes while what the plugins declare or the issuers are asked: the read is stopped, with its way to ask again, and is not taken for an empty store', async () => {
    for (const held of ['declarations', 'issuers'] as const) {
      const { twin, store, show } = setup();
      twin.hold(held);
      show();
      await turns();
      store.cancel();
      await idle(store);
      expect(snapshot(store)).toMatchObject({
        cancelled: true,
        reading: false,
        loaded: true,
        problems: [],
      });
      expect(snapshot(store).rows).toHaveLength(0);
      expect(twin.pending()).toBe(0);
    }
  });

  it('keeps the words of an issuer whose plugin stopped: a read that comes for another plugin lists the issuers of the plugins that run, and a recipe of the stopped one is still told by its titles', async () => {
    const { twin, store, show } = setup({
      ...filled(NOW),
      issuers: [
        {
          plugin: 'delta-vault',
          issuer: 'tokens',
          produces: 'core.bearer/v1',
          serving: true,
          reason: '',
          title: 'Short-lived tokens',
          parameters: [],
          inputs: [{ name: 'login', accepts: ['delta.login/v1'], title: 'Vault login' }],
        },
      ],
    });
    show();
    await idle(store);
    expect(snapshot(store).words.issuerTitle('delta-vault', 'tokens')).toBe('Short-lived tokens');
    // Delta Vault stops and a new plugin runs: the issuers are read again, and the host omits the stopped one.
    const world = twin.world();
    twin.set({
      plugins: [
        ...world.plugins.map((plugin) =>
          plugin.id === 'delta-vault' ? { ...plugin, running: false } : plugin,
        ),
        { id: 'epsilon', name: 'Epsilon Jobs', running: true },
      ],
      credentials: { ...world.credentials, epsilon: [] },
      bindings: { ...world.bindings, epsilon: [] },
    });
    const before = twin.calls.length;
    await store.refresh();
    expect(names(twin).slice(before)).toContain('issuers');
    expect(snapshot(store).words.issuerTitle('delta-vault', 'tokens')).toBe('Short-lived tokens');
    expect(snapshot(store).words.inputTitle('delta-vault', 'tokens', 'login')).toBe('Vault login');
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
    const used = () =>
      snapshot(store)
        .rows.find((row) => row.label === 'ci-token')
        ?.usedBy.map((use) => use.name);
    expect(used()).toEqual(['Production', 'Staging']);
    connections.set(
      FILLED_CONNECTIONS.map((entry) =>
        entry.key === 'production' ? connection('atlas', 'production', 'Prod', 'connected') : entry,
      ),
    );
    expect(used()).toEqual(['Prod', 'Staging']);
  });

  it('says where each connection that uses a credential stands as the window says it and as that moves, with no read of the credentials', async () => {
    const { twin, store, connections, show } = setup();
    show();
    await idle(store);
    const stands = () =>
      snapshot(store)
        .rows.find((row) => row.label === 'ci-token')
        ?.usedBy.map((use) => use.face?.word);
    expect(stands()).toEqual(['Connected', 'Disconnected']);
    const before = twin.calls.length;
    connections.set(
      FILLED_CONNECTIONS.map((entry) =>
        entry.key === 'production'
          ? connection('atlas', 'production', 'Production', 'unauthorized')
          : entry.key === 'staging'
            ? connection('atlas', 'staging', 'Staging', 'connected')
            : entry,
      ),
    );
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
    twin.emit({
      kind: 'binding',
      plugin: 'atlas',
      connection: 'production',
      slot: 'api',
      change: 'set',
    });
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
    const hostile = connection(
      'atlas',
      'production',
      `\u202Eevil\u001b[31m${'x'.repeat(5000)}`,
      'connected',
    );
    const { store, show } = setup(
      filled(NOW),
      FILLED_CONNECTIONS.map((entry) => (entry.key === 'production' ? hostile : entry)),
    );
    show();
    await idle(store);
    const [first] = snapshot(store).rows.find((row) => row.label === 'ci-token')?.usedBy ?? [];
    expect(first?.name).toMatch(/^evilx+…?$/);
    expect(first?.name.length).toBeLessThanOrEqual(200);
    expect(
      JSON.stringify(snapshot(store).rows.map((row) => row.usedBy.map((use) => use.name))),
    ).not.toMatch(/[\u202E\u001b]/);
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
    expect(names(twin).filter((call) => call.startsWith('credentials'))).toEqual([
      'credentials:atlas',
    ]);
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
  it("reads a plugin's credentials once, 100 ms after the first event of a burst, however many events there were", async () => {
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

  it("reads everything when a credential changed, which is the host's and may be in any plugin's list, and only the bindings of the plugin when a binding changed", async () => {
    const { twin, clock, store, show } = setup();
    show();
    await idle(store);
    let before = twin.calls.length;
    twin.emit({ kind: 'changed', credential: 'cr-registry', change: 'deleted' });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(names(twin).slice(before)).toEqual([
      'status',
      'credentials:atlas',
      'bindings:atlas:',
      'bindings:atlas:production',
      'bindings:atlas:staging',
      'bindings:atlas:review',
      'bindings:atlas:sandbox',
      'credentials:borealis',
      'bindings:borealis:',
      'credentials:cirrus',
      'bindings:cirrus:',
      'credentials:delta-vault',
      'bindings:delta-vault:',
      'revocations',
    ]);
    before = twin.calls.length;
    twin.emit({
      kind: 'binding',
      plugin: 'borealis',
      connection: 'registry',
      slot: 'login',
      change: 'cleared',
    });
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
    twin.set({
      plugins: [
        ...world.plugins.filter((plugin) => plugin.id !== 'cirrus'),
        { id: 'epsilon', name: 'Epsilon Jobs', running: true },
      ],
      credentials: { ...world.credentials, epsilon: [] },
      bindings: { ...world.bindings, epsilon: [] },
    });
    const before = twin.calls.length;
    twin.emitInventory();
    clock.fire(COALESCE_MS);
    await idle(store);
    // Atlas holds issued credentials, which are read again as well (the next test says why).
    expect(names(twin).slice(before)).toEqual([
      'plugins',
      'declarations:epsilon',
      'issuers',
      'credentials:atlas',
      'credentials:epsilon',
      'bindings:epsilon:',
    ]);
    expect(snapshot(store).plugins).toBe(4);
  });

  it('reads the credentials of the plugins that hold an issued credential, and no other list, when the inventory changed: where one stands depends on whether its issuer runs, and no credential event says that', async () => {
    const { twin, clock, store, show } = setup();
    show();
    await idle(store);
    const before = twin.calls.length;
    twin.emitInventory();
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(names(twin).slice(before)).toEqual(['plugins', 'credentials:atlas']);
  });

  it('shows an issued credential as it stands once the plugin that issues it began to run, though it was read before it did and no lease moved', async () => {
    // The first read of a window that opens while the plugins are still starting: the issuer is not running, so the host says its recipes cannot be asked.
    const away: World = {
      ...withLease(filled(NOW), 'atlas', 'cr-active', {
        state: 'issuer-unavailable',
        expires: undefined,
      }),
      plugins: filled(NOW).plugins.map((plugin) =>
        plugin.id === 'delta-vault' ? { ...plugin, running: false } : plugin,
      ),
    };
    const { twin, clock, store, show } = setup(away);
    show();
    await idle(store);
    const state = () => snapshot(store).rows.find((row) => row.label === 'deploy token')?.face.word;
    expect(state()).toBe('Issuer unavailable');
    // It began to run: the host says so by the inventory, and has no lease event for a recipe that nothing asked a lease of.
    twin.set({
      ...withLease(twin.world(), 'atlas', 'cr-active', { state: 'idle' }),
      plugins: filled(NOW).plugins,
    });
    twin.emitInventory();
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(state()).toBe('Idle');
  });

  it("reads no list for an inventory that moved while the store cannot be used: a read nobody asked for must not raise the keychain's prompt", async () => {
    const { twin, clock, store, show } = setup();
    show();
    await idle(store);
    // The keychain locked after the lists were read: the host says so, and the credentials that were read stay on the screen.
    twin.emit({ kind: 'status', status: unusable('custody-locked', 'retry') });
    const before = twin.calls.length;
    twin.emitInventory();
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(names(twin).slice(before)).toEqual(['plugins']);
  });

  it('drops every list and reads everything after a reset', async () => {
    const { twin, clock, store, show } = setup();
    show();
    await idle(store);
    const before = twin.calls.length;
    twin.set({
      credentials: { atlas: [], borealis: [], cirrus: [], 'delta-vault': [] },
      bindings: {},
    });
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

describe('a lease that ends', () => {
  const MINUTE = 60_000;
  const at = (minutes: number): string => new Date(NOW + minutes * MINUTE).toISOString();

  /** A store whose window tells the time a test says: the world has the build token ending in 7 minutes and the deploy token in 42. */
  function clocked(world: World = filled(NOW)) {
    let time = NOW;
    const made = setup(world, FILLED_CONNECTIONS, () => time);
    const move = (instant: number): void => {
      time = instant;
    };

    return { ...made, now: () => time, move };
  }

  const word = (store: CredentialsStore, label: string) =>
    snapshot(store).rows.find((row) => row.label === label)?.face.word;

  it('asks the host once, a moment after the nearest lease it shows ends, and for no other', async () => {
    const { clock, store, show } = clocked();
    show();
    await idle(store);
    expect(clock.delays()).toEqual([7 * MINUTE + END_SLACK_MS]);
  });

  it('reads the plugin that holds the lease when it ends and shows what the host says: a lease that was made again, which nobody told', async () => {
    const { twin, clock, store, show, move } = clocked();
    show();
    await idle(store);
    const before = twin.calls.length;
    twin.set(withLease(twin.world(), 'atlas', 'cr-renewing', { state: 'active', expires: at(19) }));
    move(NOW + 7 * MINUTE + END_SLACK_MS);
    clock.fire(7 * MINUTE + END_SLACK_MS);
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(names(twin).slice(before)).toEqual(['credentials:atlas']);
    expect(word(store, 'build token')).toBe('Active');
    expect(
      snapshot(store).rows.find((row) => row.label === 'build token')?.issued?.lease.expires,
    ).toBe(NOW + 19 * MINUTE);
  });

  it('shows that the lease ended when the host says so, though it never said it', async () => {
    const { twin, clock, store, show, move } = clocked();
    show();
    await idle(store);
    expect(word(store, 'build token')).toBe('Renewing');
    twin.set(
      withLease(twin.world(), 'atlas', 'cr-renewing', { state: 'expired', expires: undefined }),
    );
    move(NOW + 7 * MINUTE + END_SLACK_MS);
    clock.fire(7 * MINUTE + END_SLACK_MS);
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(word(store, 'build token')).toBe('Expired');
  });

  it('asks again for the next end, and never for one that has passed: a lease the host still says is served after its end is not read in a loop', async () => {
    const { twin, clock, store, show, move, now } = clocked();
    show();
    await idle(store);
    // The host's answer does not change: the build token still ends at the instant it ended.
    move(NOW + 7 * MINUTE + END_SLACK_MS);
    clock.fire(7 * MINUTE + END_SLACK_MS);
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(clock.delays()).toEqual([NOW + 42 * MINUTE - now() + END_SLACK_MS]);
    const before = twin.calls.length;
    await turns();
    expect(twin.calls).toHaveLength(before);
  });

  it('reads the plugin whose lease ended while another plugin was being read, which no timer was set for', async () => {
    const base = filled(NOW);
    const world: World = {
      ...base,
      credentials: {
        ...base.credentials,
        borealis: [
          issued({
            id: 'cr-borealis',
            label: 'borealis recipe',
            lease: { state: 'active', expires: new Date(NOW + 7 * MINUTE + 5_000).toISOString() },
            inputs: {},
          }),
        ],
      },
    };
    const { twin, clock, store, show, move } = clocked(world);
    show();
    await idle(store);
    const before = twin.calls.length;
    twin.hold('credentials', 'atlas');
    twin.set(withLease(twin.world(), 'atlas', 'cr-renewing', { state: 'active', expires: at(19) }));
    move(NOW + 7 * MINUTE + END_SLACK_MS);
    clock.fire(7 * MINUTE + END_SLACK_MS);
    clock.fire(COALESCE_MS);
    await turns();
    // Borealis's lease ends while Atlas's list is still being read.
    move(NOW + 7 * MINUTE + 10_000);
    twin.release();
    await idle(store);
    expect(clock.delays()).toEqual([END_SLACK_MS]);
    clock.fire(END_SLACK_MS);
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(names(twin).slice(before)).toEqual(['credentials:atlas', 'credentials:borealis']);
  });

  it('keeps the timer for the next end when the read that an end asked for fails, and does not set it for the end it read for', async () => {
    const { twin, clock, store, show, move } = clocked();
    show();
    await idle(store);
    twin.fail('credentials', 'atlas', new Error('the host did not answer'));
    move(NOW + 7 * MINUTE + END_SLACK_MS);
    clock.fire(7 * MINUTE + END_SLACK_MS);
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(clock.delays()).toEqual([35 * MINUTE]);
  });

  it('leaves no timer for an end when a person stops waiting for a read, so that nothing is read after the stop', async () => {
    const { twin, clock, store, show } = clocked();
    show();
    await idle(store);
    expect(clock.delays()).toEqual([7 * MINUTE + END_SLACK_MS]);
    twin.hold('credentials', 'atlas');
    void store.refresh();
    await turns();
    clock.fire(WAIT_MS);
    store.cancel();
    await turns();
    expect(twin.pending()).toBe(0);
    expect(clock.pending()).toBe(0);
  });

  it('moves the instant when a read says a lease ends later, and holds one timer', async () => {
    const { twin, clock, store, show } = clocked();
    show();
    await idle(store);
    twin.set(withLease(twin.world(), 'atlas', 'cr-renewing', { expires: at(90) }));
    twin.emit({ kind: 'lease', plugin: 'atlas', credential: 'cr-renewing' });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(clock.delays()).toEqual([42 * MINUTE + END_SLACK_MS]);
  });

  it('holds no timer once nobody listens, or when the host shows no lease that ends later', async () => {
    const { clock, store, show } = clocked();
    const stop = show();
    await idle(store);
    expect(clock.pending()).toBe(1);
    stop();
    expect(clock.pending()).toBe(0);
    const none = setup(
      { ...filled(NOW), credentials: { ...filled(NOW).credentials, atlas: [] } },
      FILLED_CONNECTIONS,
      () => NOW,
    );
    none.show();
    await idle(none.store);
    expect(none.clock.pending()).toBe(0);
  });
});

describe('a store that cannot be used', () => {
  it("says why, in the host's words, and reads no list: a read nobody asked for must not raise the keychain's prompt", async () => {
    const { twin, store, show } = setup({
      ...filled(NOW),
      status: unusable('custody-locked', 'retry'),
    });
    show();
    await idle(store);
    expect(names(twin)).toEqual(['plugins', 'status']);
    expect(snapshot(store).panel).toMatchObject({
      tone: 'warning',
      title: 'Keychain locked',
      recovery: 'clears',
    });
    expect(snapshot(store)).toMatchObject({
      loaded: true,
      status: { usable: false, reason: 'custody-locked', recovery: 'retry' },
      rows: [],
    });
  });

  it("tries a store that is locked when a person asks, which may raise the prompt, and shows what each plugin says of it in the host's sentence", async () => {
    const { twin, store, show } = setup({
      ...filled(NOW),
      status: unusable('custody-locked', 'retry'),
    });
    show();
    await idle(store);
    void store.refresh();
    await idle(store);
    expect(names(twin).filter((call) => call.startsWith('credentials'))).toEqual([
      'credentials:atlas',
      'credentials:borealis',
      'credentials:cirrus',
      'credentials:delta-vault',
    ]);
    expect(
      snapshot(store).problems.map((problem) => [
        problem.pluginName,
        problem.problem.kind,
        problem.problem.text,
      ]),
    ).toEqual(
      ['Atlas Deploy', 'Borealis Registry', 'Cirrus Metrics', 'Delta Vault'].map((name) => [
        name,
        'store',
        'The system keychain is locked, so credentials cannot be read or saved. Unlock it, then try again.',
      ]),
    );
    // The status is read again after the attempt, and no loop follows it.
    expect(names(twin).at(-1)).toBe('status');
    await turns();
    expect(snapshot(store).reading).toBe(false);
  });

  it('shows the lists when the person unlocked the keychain and asked again', async () => {
    const { twin, store, show } = setup({
      ...filled(NOW),
      status: unusable('custody-locked', 'retry'),
    });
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
    expect(snapshot(store).panel).toMatchObject({
      tone: 'error',
      recovery: 'person',
      title: 'Store damaged',
    });
  });

  it('reads everything when the host says the store became usable, and does not when it was usable from the start', async () => {
    const { twin, clock, store, show } = setup({
      ...filled(NOW),
      status: unusable('custody-locked', 'retry'),
    });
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
    expect(snapshot(store).body).toMatchObject({
      kind: 'panel',
      panel: { id: 'store', reason: 'damaged' },
    });
    expect(snapshot(store).rows).toHaveLength(16);
  });

  it('says a build with no keychain as information, which reads no list and clears by no means of its own', async () => {
    const { twin, store, show } = setup({ ...filled(NOW), status: unusable('no-custody', 'user') });
    show();
    await idle(store);
    expect(names(twin)).toEqual(['plugins', 'status']);
    expect(snapshot(store).panel).toMatchObject({
      tone: 'info',
      title: 'No keychain',
      recovery: 'build',
    });
  });

  it('says the state of the store could not be read when the host did not answer, and keeps what it had', async () => {
    const { twin, store, show } = setup();
    show();
    await idle(store);
    twin.fail(
      'status',
      undefined,
      refusal(
        'omniview:internal',
        'CREDENTIAL_OPERATION_FAILED',
        500,
        'The credential operation could not be completed. Try again.',
      ),
    );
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
  it("shows the other plugins and says what could not be read, with the host's sentence, and Retry reads that plugin alone", async () => {
    const { twin, store, show } = setup();
    twin.fail(
      'credentials',
      'borealis',
      refusal(
        'omniview:resource/timeout',
        'CREDENTIAL_TIMEOUT',
        408,
        'The credential operation took too long. Try again.',
      ),
    );
    show();
    await idle(store);
    expect(snapshot(store).problems).toEqual([
      {
        plugin: 'borealis',
        pluginName: 'Borealis Registry',
        problem: { kind: 'timeout', text: 'The credential operation took too long. Try again.' },
      },
    ]);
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
    twin.fail(
      'credentials',
      'atlas',
      refusal(
        'omniview:internal',
        'CREDENTIAL_OPERATION_FAILED',
        500,
        'The credential operation could not be completed. Try again.',
      ),
    );
    twin.emit({ kind: 'lease', plugin: 'atlas', credential: 'x' });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(snapshot(store).problems.map((problem) => problem.problem.kind)).toEqual(['other']);
    // The credentials it had stay, and one row says the plugin could not be read.
    expect(snapshot(store).rows.filter((row) => row.pluginName === 'Atlas Deploy')).toHaveLength(
      15,
    );
    expect(
      snapshot(store)
        .rows.filter((row) => row.form === 'problem')
        .map((row) => [row.pluginName, row.note]),
    ).toEqual([['Atlas Deploy', 'The credential operation could not be completed. Try again.']]);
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
    twin.fail(
      'plugins',
      undefined,
      refusal(
        'omniview:internal',
        'CREDENTIAL_OPERATION_FAILED',
        500,
        'The credential operation could not be completed. Try again.',
      ),
    );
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
    expect(snapshot(store)).toMatchObject({
      waiting: false,
      reading: false,
      cancelled: true,
      problems: [],
    });
    expect(twin.pending()).toBe(0);
    expect(clock.pending()).toBe(0);
    expect(names(twin)).toEqual([
      'plugins',
      'status',
      'declarations:atlas',
      'declarations:borealis',
      'declarations:delta-vault',
      'issuers',
      'credentials:atlas',
    ]);
    await turns();
    expect(twin.calls).toHaveLength(7);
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
    expect(
      names(twin).filter((call) => call.includes('borealis') && !call.startsWith('declarations')),
    ).toEqual([]);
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
    twin.set({
      credentials: {
        ...world.credentials,
        atlas: (world.credentials.atlas ?? []).filter((entry) => entry.id !== 'cr-ci-token'),
      },
    });
    twin.emit({ kind: 'changed', credential: 'cr-ci-token', change: 'deleted' });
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

describe("a connection's damaged record of bindings", () => {
  it('asks each connection of the plugin only when the list of every connection shows a damaged record, and names the connection whose record is damaged', async () => {
    const { twin, store, show } = setup();
    show();
    await idle(store);
    const asked = names(twin).filter((call) => /^bindings:[a-z-]+:.+/.test(call));
    expect(asked).toEqual([
      'bindings:atlas:production',
      'bindings:atlas:staging',
      'bindings:atlas:review',
      'bindings:atlas:sandbox',
    ]);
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
    expect(snapshot(store)).toMatchObject({
      resetting: false,
      reset: undefined,
      panel: { resettable: true },
    });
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
    expect(snapshot(store)).toMatchObject({
      resetting: false,
      reset: 'done',
      status: { usable: true },
    });
    await idle(store);
    expect(names(twin).slice(before)).toEqual([
      'plugins',
      'declarations:atlas',
      'declarations:borealis',
      'declarations:delta-vault',
      'issuers',
      'status',
      'credentials:atlas',
      'bindings:atlas:',
      'credentials:borealis',
      'bindings:borealis:',
      'credentials:cirrus',
      'bindings:cirrus:',
      'credentials:delta-vault',
      'bindings:delta-vault:',
      'revocations',
    ]);
    expect(snapshot(store)).toMatchObject({
      reset: 'done',
      rows: [],
      body: { kind: 'panel', panel: { id: 'reset' } },
    });
  });

  it('says what the host could not revoke before it erased the store, in the panel of the reset, until a person reads again', async () => {
    const until = new Date(NOW + 47 * 60_000).toISOString();
    const { store, show } = setup({
      ...damaged(),
      resetLoss: { unrevoked: 2, unrevokedUntil: until },
    });
    show();
    await idle(store);
    await store.reset();
    await idle(store);
    expect(snapshot(store)).toMatchObject({
      reset: 'done',
      body: {
        kind: 'panel',
        panel: {
          id: 'reset',
          tone: 'warning',
          line: `Every stored credential is erased. 2 leases could not be confirmed revoked before the store was erased, and nothing records them any more. They may stay valid until ${localOf(NOW + 47 * 60_000)} at the latest.`,
        },
      },
    });
    await store.refresh();
    expect(snapshot(store)).toMatchObject({ reset: undefined });
    expect(snapshot(store).body).not.toMatchObject({ kind: 'panel', panel: { id: 'reset' } });
  });

  it('says the leases that could never be revoked in the panel of a reset that lost no revocation, so that nothing is not read as nothing that stays valid', async () => {
    const { store, show } = setup({ ...damaged(), resetLoss: { unrevocable: 2 } });
    show();
    await idle(store);
    await store.reset();
    await idle(store);
    expect(snapshot(store)).toMatchObject({
      reset: 'done',
      body: {
        kind: 'panel',
        panel: {
          id: 'reset',
          tone: 'warning',
          line: 'Every stored credential is erased. 2 leases that could never be revoked (the issuer cannot revoke them, or Omniview gave up on them) are not counted as lost, and may stay valid until they expire.',
        },
      },
    });
  });

  it('says a build with no keychain was reset, though its status is what it was, and shows that status again once a person reads', async () => {
    const { store, show } = setup({ ...filled(NOW), status: unusable('no-custody', 'user') });
    show();
    await idle(store);
    await store.reset();
    await idle(store);
    expect(snapshot(store)).toMatchObject({
      reset: 'done',
      status: { usable: false, reason: 'no-custody' },
      body: { kind: 'panel', panel: { id: 'reset' } },
    });
    await store.refresh();
    expect(snapshot(store)).toMatchObject({
      reset: undefined,
      body: { kind: 'panel', panel: { id: 'store', action: 'reset' } },
    });
  });

  it('says it failed when the host rejects with the error alone, and reads the status afterwards, which is where the store stands', async () => {
    const { twin, store, show } = setup(damaged());
    show();
    await idle(store);
    twin.fail(
      'reset',
      undefined,
      refusal(
        'omniview:credential/store-unavailable',
        'CREDENTIAL_STORE_IO',
        424,
        'Omniview could not read or write the credential store.',
      ),
    );
    const before = twin.calls.length;
    await store.reset();
    expect(snapshot(store)).toMatchObject({ resetting: false, reset: 'failed' });
    await idle(store);
    expect(names(twin).slice(before)).toEqual(['reset', 'status']);
    expect(snapshot(store)).toMatchObject({
      reset: 'failed',
      body: { kind: 'panel', panel: { id: 'resetFailed', action: 'reset' } },
    });
    // It is made again, which finishes it.
    twin.fail('reset', undefined, undefined);
    await store.reset();
    expect(snapshot(store)).toMatchObject({ reset: 'done' });
  });

  it('is not sent for a store that can be used, for one that clears by itself, before the host has said, or while nobody listens', async () => {
    for (const world of [
      filled(NOW),
      { ...filled(NOW), status: unusable('custody-locked', 'retry') },
      { ...filled(NOW), status: unusable('io', 'retry') },
    ]) {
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
    twin.fail(
      'reset',
      undefined,
      refusal(
        'omniview:credential/store-unavailable',
        'CREDENTIAL_STORE_IO',
        424,
        'Omniview could not read or write the credential store.',
      ),
    );
    // The host erased the store's files before it failed: afterwards the store reads as one that is usable and empty.
    twin.set({ status: USABLE, credentials: {}, bindings: {} });
    await store.reset();
    await idle(store);
    expect(snapshot(store)).toMatchObject({
      reset: 'failed',
      status: { usable: true },
      canReset: true,
      body: { kind: 'panel', panel: { id: 'resetFailed', action: 'reset' } },
    });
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
    for (const event of [
      { kind: 'reset' },
      { kind: 'status', status: unusable('damaged', 'user') },
      { kind: 'changed', credential: 'cr-ci-token', change: 'deleted' },
      { kind: 'lease', plugin: 'atlas', credential: 'cr-active' },
      { kind: 'binding', plugin: 'atlas', connection: 'production', slot: 'api', change: 'set' },
    ] as const) {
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

  it("changes nothing of a page that went away while the reset ran: its outcome is nobody's, and nothing is read for it", async () => {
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

describe('a change of a binding a person confirmed', () => {
  const asked = (twin: Twin, name: 'bind' | 'unbind') =>
    twin.calls.filter((call) => call.name === name);
  const heldBy = (store: CredentialsStore, connection: string, slot: string): string | undefined =>
    boundTo(snapshot(store).rows, 'atlas', connection, slot)?.row.label;

  it('asks the host once with what was chosen, says how it ended in a short confirmation and leaves the list in the main area, and reads the plugin again so that the connection is among those that use the credential', async () => {
    const { twin, store, said, show } = setup();
    show();
    await idle(store);
    expect(await store.bind('atlas', 'review', 'deploy', 'cr-ci-token', 'next-start', '')).toEqual({
      kind: 'done',
    });
    await idle(store);
    expect(asked(twin, 'bind')).toMatchObject([
      {
        plugin: 'atlas',
        connection: 'review',
        slot: 'deploy',
        credential: 'cr-ci-token',
        apply: 'next-start',
      },
    ]);
    expect(said).toEqual([
      { severity: 'success', title: 'Bound', line: 'The connection uses it from its next start.' },
    ]);
    expect(snapshot(store).body).toEqual({ kind: 'list' });
    expect(
      snapshot(store)
        .rows.find((row) => row.label === 'ci-token')
        ?.usedBy.map((use) => `${use.name}:${use.slot}`),
    ).toContain('Review apps:deploy');
  });

  it('names both credentials when a bind takes a slot off another one, in every way the connection can end up, and keeps each line to 80 characters whatever the names are', async () => {
    const { twin, store, said, show } = setup();
    twin.set({ running: [['atlas', 'production']], restarts: {} });
    show();
    await idle(store);
    await store.bind('atlas', 'staging', 'api', 'cr-dev-login', 'next-start', 'cr-ci-token');
    expect(said.at(-1)).toEqual({
      severity: 'success',
      title: 'Replaced',
      line: 'dev-login replaces ci-token from its next start.',
    });
    await store.refresh();
    await store.bind('atlas', 'production', 'api', 'cr-dev-login', 'now', 'cr-ci-token');
    expect(said.at(-1)).toEqual({
      severity: 'success',
      title: 'Restarted',
      line: 'dev-login replaced ci-token. The connection restarted.',
    });
    twin.set({ restarts: { 'atlas/production': 'CREDENTIAL_TARGET_MISMATCH' } });
    await store.refresh();
    await store.bind('atlas', 'production', 'api', 'cr-ci-token', 'now', 'cr-dev-login');
    expect(said.at(-1)).toEqual({
      severity: 'warning',
      title: "Saved, but it didn't start",
      line: 'Approved for another server. ci-token replaced dev-login.',
    });
    for (const outcome of said) {
      expect(outcome.line.length).toBeLessThanOrEqual(80);
    }

    expect(asked(twin, 'bind')).toHaveLength(3);
  });

  it("says a restart that was asked for and made, and one the host could not make: saved, but it did not start, with the page's words for the host's code", async () => {
    const { twin, store, said, show } = setup();
    twin.set({ running: [['atlas', 'review']], restarts: {} });
    show();
    await idle(store);
    await store.bind('atlas', 'review', 'deploy', 'cr-ci-token', 'now', '');
    expect(asked(twin, 'bind')).toMatchObject([{ apply: 'now' }]);
    expect(said.at(-1)).toEqual({
      severity: 'success',
      title: 'Restarted',
      line: 'The connection restarted on this credential.',
    });
    twin.set({ restarts: { 'atlas/review': 'CREDENTIAL_TARGET_MISMATCH' } });
    await store.unbind('atlas', 'review', 'deploy', 'next-start', 'cr-ci-token');
    await store.bind('atlas', 'review', 'deploy', 'cr-ci-token', 'now', '');
    expect(said.at(-1)).toEqual({
      severity: 'warning',
      title: "Saved, but it didn't start",
      line: 'Approved for another server',
    });
  });

  it("says a clear, one that found nothing to clear, a dangling binding that was removed and the damaged record of a connection's bindings that was removed", async () => {
    const { twin, store, said, show } = setup();
    show();
    await idle(store);
    await store.unbind('atlas', 'staging', 'api', 'next-start', 'cr-ci-token');
    expect(said.at(-1)).toMatchObject({ title: 'Cleared' });
    await store.unbind('atlas', 'staging', 'api', 'next-start', '');
    expect(said.at(-1)).toEqual({
      severity: 'info',
      title: 'Nothing changed',
      line: 'Nothing was bound there.',
    });
    await store.unbind('atlas', 'legacy', 'api', 'next-start', 'cr-removed');
    expect(twin.world().bindings.atlas?.some((entry) => entry.connection === 'legacy')).toBe(false);
    await store.unbind('atlas', 'sandbox', '', 'next-start', undefined);
    expect(twin.world().damaged?.atlas).toEqual([]);
    expect(asked(twin, 'unbind')).toHaveLength(4);
  });

  it("says the host's refusal to the one who asked, in its own sentence, tells the window nothing, and reads the plugin again all the same", async () => {
    const { twin, store, said, show } = setup();
    show();
    await idle(store);
    expect(
      await store.bind('atlas', 'production', 'deploy', 'cr-dev-login', 'next-start', 'cr-active'),
    ).toEqual({ kind: 'refused', text: 'The slot does not take a credential of this type.' });
    expect(said).toEqual([]);
    await idle(store);
    expect(names(twin).filter((call) => call === 'credentials:atlas')).toHaveLength(2);
  });

  it("gives way to the store when it is the store that refused: the status is read, no list is, and a store that cannot be used is the main area's state", async () => {
    const { twin, store, said, show } = setup();
    show();
    await idle(store);
    twin.set({ status: unusable('custody-locked', 'retry') });
    const before = twin.calls.length;
    await store.bind('atlas', 'review', 'deploy', 'cr-ci-token', 'next-start', '');
    await idle(store);
    // The host is asked what the slot holds first, and the store refuses that: nothing is bound, and the status is what is read.
    expect(names(twin).slice(before)).toEqual(['bindings:atlas:review', 'status']);
    expect(asked(twin, 'bind')).toEqual([]);
    expect(said).toEqual([]);
    expect(snapshot(store)).toMatchObject({
      body: { kind: 'panel', panel: { id: 'store', reason: 'custody-locked' } },
    });
  });

  it('asks one change at a time, and says how each ended once', async () => {
    const { twin, store, said, show } = setup();
    show();
    await idle(store);
    twin.hold('bind', 'atlas');
    const first = store.bind('atlas', 'review', 'deploy', 'cr-ci-token', 'next-start', '');
    void store.bind('atlas', 'staging', 'deploy', 'cr-ci-token', 'next-start', '');
    await turns();
    expect(asked(twin, 'bind')).toHaveLength(1);
    twin.release();
    await first;
    await idle(store);
    expect(said).toEqual([
      { severity: 'success', title: 'Bound', line: 'The connection uses it from its next start.' },
    ]);
    expect(snapshot(store).body).toEqual({ kind: 'list' });
    await store.bind('atlas', 'review', 'deploy', 'cr-ci-token', 'next-start', 'cr-ci-token');
    expect(said.at(-1)).toMatchObject({ severity: 'info', title: 'Nothing changed' });
    await store.refresh();
    expect(snapshot(store).body).toEqual({ kind: 'list' });
  });

  it('asks the host for nothing while nobody listens to the store', async () => {
    const { twin, store } = setup();
    await store.bind('atlas', 'review', 'deploy', 'cr-ci-token', 'next-start', '');
    await store.unbind('atlas', 'review', 'deploy', 'next-start', '');
    expect(twin.calls).toEqual([]);
  });

  describe("a slot that another window changed, which is the host's word and not what this window last heard", () => {
    it('is not changed over when the host says, as the person confirms, that the slot holds another credential than the sheet showed: nothing is asked of the host but what it holds, the answer says what it holds now, the main area says nothing, and the plugin is read again', async () => {
      const { twin, store, said, show } = setup();
      show();
      await idle(store);
      // Another window bound the slot, and the host's event has not reached this window yet: the host is asked, and it says.
      twin.set({
        bindings: {
          ...twin.world().bindings,
          atlas: [
            ...(twin.world().bindings.atlas ?? []).filter(
              (entry) => !(entry.connection === 'staging' && entry.slot === 'api'),
            ),
            {
              connection: 'staging',
              slot: 'api',
              credential: 'cr-dev-login',
              exists: true,
              status: 'ready',
              damaged: false,
            },
          ],
        },
      });
      expect(heldBy(store, 'staging', 'api')).toBe('ci-token');
      const before = twin.calls.length;
      expect(
        await store.bind('atlas', 'staging', 'api', 'cr-active', 'next-start', 'cr-ci-token'),
      ).toEqual({ kind: 'moved', now: 'dev-login' });
      expect(await store.unbind('atlas', 'staging', 'api', 'next-start', 'cr-ci-token')).toEqual({
        kind: 'moved',
        now: 'dev-login',
      });
      // Each was answered by the one read of what the connection's slots hold; the plugin is read again after.
      const after = names(twin).slice(before);
      expect(after.filter((call) => call === 'bindings:atlas:staging')).toHaveLength(2);
      expect(after).toContain('credentials:atlas');
      expect(asked(twin, 'bind')).toEqual([]);
      expect(asked(twin, 'unbind')).toEqual([]);
      expect(said).toEqual([]);
      await idle(store);
      expect(heldBy(store, 'staging', 'api')).toBe('dev-login');
      expect(
        twin
          .world()
          .bindings.atlas?.find((entry) => entry.connection === 'staging' && entry.slot === 'api')
          ?.credential,
      ).toBe('cr-dev-login');
    });

    it('says nothing is bound when the other window cleared the slot, and changes nothing', async () => {
      const { twin, store, show } = setup();
      show();
      await idle(store);
      await twin.client.unbind('atlas', 'staging', 'api', 'next-start');
      expect(
        await store.bind('atlas', 'staging', 'api', 'cr-dev-login', 'next-start', 'cr-ci-token'),
      ).toEqual({ kind: 'moved', now: undefined });
      expect(asked(twin, 'bind')).toEqual([]);
    });

    it("reaches this window by the host's event: the rows say what the other window bound, so that what a sheet says is current", async () => {
      const { twin, clock, store, show } = setup();
      show();
      await idle(store);
      expect(heldBy(store, 'production', 'api')).toBe('ci-token');
      // Another window's change: the host tells every window, this one reads the plugin's bindings after the burst.
      await twin.client.bind('atlas', 'production', 'api', 'cr-dev-login', 'next-start');
      expect(heldBy(store, 'production', 'api')).toBe('ci-token');
      clock.fire(COALESCE_MS);
      await idle(store);
      expect(heldBy(store, 'production', 'api')).toBe('dev-login');
      expect(
        snapshot(store)
          .rows.find((row) => row.label === 'ci-token')
          ?.usedBy.map((use) => `${use.name}:${use.slot}`),
      ).not.toContain('Production:api');
    });

    it('goes on when the slot holds what the sheet showed, and a slot nothing was bound to is one whose expected credential is none', async () => {
      const { twin, store, show } = setup();
      show();
      await idle(store);
      expect(
        await store.bind('atlas', 'production', 'api', 'cr-dev-login', 'next-start', 'cr-ci-token'),
      ).toEqual({ kind: 'done' });
      expect(
        await store.bind('atlas', 'review', 'deploy', 'cr-ci-token', 'next-start', ''),
      ).toEqual({ kind: 'done' });
      expect(asked(twin, 'bind')).toHaveLength(2);
    });

    it("says the host's refusal of the read that asks what the slot holds as it says any refusal, and changes nothing", async () => {
      const { twin, store, said, show } = setup();
      show();
      await idle(store);
      twin.fail(
        'bindings',
        'atlas',
        refusal(
          'omniview:credential/timeout',
          'CREDENTIAL_TIMEOUT',
          504,
          'The credential store did not answer in time. Try again.',
        ),
      );
      expect(
        await store.bind('atlas', 'review', 'deploy', 'cr-ci-token', 'next-start', ''),
      ).toEqual({
        kind: 'refused',
        text: 'The credential store did not answer in time. Try again.',
      });
      expect(said).toEqual([]);
      expect(asked(twin, 'bind')).toEqual([]);
    });
  });
});

describe('the issued credentials a person makes, and asking an issuer again', () => {
  const REQUEST = {
    issuerPlugin: 'delta-vault',
    issuer: 'tokens',
    parameters: { candidate: 'renewable', maxLeaseSeconds: 900 },
    issuerParameters: { audience: 'https://deploy.example' },
    inputs: { login: 'cr-vault-login' },
    label: 'ci robot',
  };
  const asked = (twin: Twin, name: 'createIssued' | 'resetRecipe' | 'issuers' | 'candidates') =>
    twin.calls.filter((call) => call.name === name);
  const first = async (store: CredentialsStore): Promise<IssuerFacts> => {
    const issuer = (await store.issuers())?.[0];
    if (issuer === undefined) {
      throw new Error('The twin lists no issuer.');
    }

    return issuer;
  };

  it('lists the issuers of the plugins that run, with the ones the host does not serve and why, and nothing for a host that cannot say or a plugin that does not run', async () => {
    const { twin, store } = setup();
    const issuers = await store.issuers();
    expect(
      issuers?.map((issuer) => `${issuer.issuer}:${issuer.serving ? 'served' : issuer.reason}`),
    ).toEqual(['tokens:served', 'certs:served', 'sso:asks-a-person', 'burst:revokes']);
    expect(issuers?.[0]).toMatchObject({
      plugin: 'delta-vault',
      produces: 'core.bearer/v1',
      parameters: [
        { name: 'audience', required: true },
        { name: 'scope', required: false },
      ],
      inputs: [{ name: 'login', accepts: ['delta.login/v1'] }],
    });
    twin.fail('issuers', undefined, new Error('down'));
    expect(await store.issuers()).toBeUndefined();
    twin.fail('issuers', undefined, undefined);
    twin.set({
      plugins: filled(NOW).plugins.map((plugin) =>
        plugin.id === 'delta-vault' ? { ...plugin, running: false } : plugin,
      ),
    });
    expect(await store.issuers()).toEqual([]);
  });

  it("asks an issuer for its candidates in the order a person reads them, says a failure in the host's own words and nothing the issuer said, and gives an ask up", async () => {
    const { twin, store } = setup();
    const tokens = await first(store);
    const answer = await store.candidates(tokens, new AbortController().signal);
    expect(
      answer.kind === 'ok' ? answer.candidates.map((candidate) => candidate.label) : answer,
    ).toEqual(['Read-only auditor', 'Deploy robot', 'Ad hoc token']);
    expect(asked(twin, 'candidates')).toMatchObject([{ plugin: 'delta-vault', issuer: 'tokens' }]);
    twin.fail(
      'candidates',
      'delta-vault',
      refusal(
        'omniview:credential/issuer',
        'CREDENTIAL_ISSUER_FAILED',
        502,
        'The issuer did not answer. Try again.',
      ),
    );
    expect(await store.candidates(tokens, new AbortController().signal)).toEqual({
      kind: 'failed',
      text: 'The issuer did not answer. Try again.',
    });
    twin.fail('candidates', 'delta-vault', undefined);
    twin.hold('candidates', 'delta-vault');
    const controller = new AbortController();
    const pending = store.candidates(tokens, controller.signal);
    await turns();
    controller.abort();
    expect(await pending).toEqual({ kind: 'cancelled' });
  });

  it('keeps a recipe once: the host gets what was chosen, a short confirmation says nothing is issued yet, the new credential is the one on screen, and the plugin is read again', async () => {
    const { twin, store, said, show } = setup();
    show();
    await idle(store);
    expect(await store.createIssued('atlas', REQUEST)).toBeUndefined();
    await idle(store);
    expect(asked(twin, 'createIssued')).toMatchObject([
      {
        plugin: 'atlas',
        issuer: 'tokens',
        candidate: 'renewable',
        label: 'ci robot',
        seconds: 900,
        parameters: { audience: 'https://deploy.example' },
        inputs: { login: 'cr-vault-login' },
      },
    ]);
    expect(said).toEqual([
      {
        severity: 'success',
        title: 'Created',
        line: "Nothing is issued yet. The issuer is asked at a connection's start.",
      },
    ]);
    expect(snapshot(store)).toMatchObject({
      body: { kind: 'list' },
      selected: { label: 'ci robot', kind: 'issued', typeWord: 'Bearer token' },
    });
    expect(snapshot(store).rows.map((row) => row.label)).toContain('ci robot');
  });

  it('says why the host refused in its own sentence, keeps nothing, and leaves the main area as it was', async () => {
    const { twin, store, said, show } = setup();
    show();
    await idle(store);
    expect(
      await store.createIssued('atlas', {
        ...REQUEST,
        parameters: { candidate: 'not-offered', maxLeaseSeconds: 0 },
      }),
    ).toBe(
      'The issuer does not offer that candidate. Reload its candidates and choose one of them.',
    );
    expect(await store.createIssued('borealis', REQUEST)).toBe(
      'That plugin does not offer that issuer, or Omniview does not serve it. Choose one of the issuers that the list shows as served.',
    );
    expect(await store.createIssued('atlas', { ...REQUEST, issuerParameters: {} })).toBe(
      'The parameter "audience" is required. Enter a value for it.',
    );
    expect(
      await store.createIssued('atlas', {
        ...REQUEST,
        parameters: { candidate: 'renewable', maxLeaseSeconds: 1 },
      }),
    ).toBe(
      'The longest lease must be 0, for the default, or from 2 to 86400 seconds. Enter another number of seconds.',
    );
    expect(asked(twin, 'createIssued')).toHaveLength(4);
    await idle(store);
    expect(said).toEqual([]);
    expect(snapshot(store)).toMatchObject({ body: { kind: 'list' } });
    expect(snapshot(store).rows.map((row) => row.label)).not.toContain('ci robot');
  });

  it('asks the issuer again for a credential it stopped asking for, and says what the host answered: it had stopped, or it had not, or it refused', async () => {
    const { twin, store, said, show } = setup();
    show();
    await idle(store);
    expect(await store.askAgain('atlas', 'issue-7QK3XD2MPL9ZVT4HRW8B5NC6EA')).toBeUndefined();
    expect(said.at(-1)).toEqual({
      severity: 'info',
      title: 'Asking again',
      line: 'The issuer is asked for a lease again.',
    });
    await store.refresh();
    expect(await store.askAgain('atlas', 'cr-active')).toBeUndefined();
    expect(said.at(-1)).toEqual({
      severity: 'info',
      title: 'Nothing changed',
      line: 'Omniview had not stopped asking.',
    });
    await store.refresh();
    // The refusal is the answer of the call, for the detail that asked, and the window says it in a toast as well.
    expect(await store.askAgain('atlas', 'cr-nothing-like-it')).toBe(
      'The credential was not found.',
    );
    expect(said.at(-1)).toEqual({
      severity: 'error',
      title: "Couldn't ask again",
      line: 'The credential was not found.',
    });
    expect(asked(twin, 'resetRecipe')).toHaveLength(3);
  });

  it('asks the host for nothing while nobody listens to the store', async () => {
    const { twin, store } = setup();
    await store.askAgain('atlas', 'issue-7QK3XD2MPL9ZVT4HRW8B5NC6EA');
    expect(asked(twin, 'resetRecipe')).toEqual([]);
  });
});

describe('the window being shown again', () => {
  const deployToken = (store: CredentialsStore) =>
    snapshot(store).rows.find((row) => row.label === 'deploy token')?.issued?.lease.expires;

  it('reads the status and every plugin once, as when the page is shown, and shows a lease that renewed while nobody told it', async () => {
    const { twin, clock, store, visible, show } = setup();
    show();
    await idle(store);
    const first = names(twin).filter(
      (call) => call !== 'plugins' && !call.startsWith('declarations:') && call !== 'issuers',
    );
    const before = twin.calls.length;
    twin.set(
      withLease(twin.world(), 'atlas', 'cr-active', {
        state: 'active',
        expires: new Date(NOW + 90 * 60_000).toISOString(),
      }),
    );
    expect(deployToken(store)).toBe(NOW + 42 * 60_000);
    visible.again();
    expect(twin.calls.length).toBe(before);
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(names(twin).slice(before)).toEqual(first);
    expect(deployToken(store)).toBe(NOW + 90 * 60_000);
  });

  it('makes one read of it and of an event that was already waiting, however many times it is told', async () => {
    const { twin, clock, store, visible, show } = setup();
    show();
    await idle(store);
    const first = names(twin).filter(
      (call) => call !== 'plugins' && !call.startsWith('declarations:') && call !== 'issuers',
    );
    const before = twin.calls.length;
    twin.emit({ kind: 'lease', plugin: 'atlas', credential: 'cr-active' });
    visible.again();
    visible.again();
    expect(clock.pending()).toBe(1);
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(names(twin).slice(before)).toEqual(first);
  });

  it('puts away the notice of a stop once every list is read again, and keeps it where only the status of a store that cannot be used was read', async () => {
    const { twin, clock, store, visible, show } = setup();
    twin.hold('credentials', 'atlas');
    show();
    await turns();
    store.cancel();
    await turns();
    expect(snapshot(store)).toMatchObject({ cancelled: true });
    twin.release();
    twin.set({ status: unusable('custody-locked', 'retry') });
    visible.again();
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(snapshot(store)).toMatchObject({ cancelled: true });
    twin.set({ status: USABLE });
    visible.again();
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(snapshot(store)).toMatchObject({ cancelled: false });
    expect(snapshot(store).rows).toHaveLength(16);
  });

  it("reads only the status of a store that cannot be used, which never raises the keychain's prompt, and nothing once nobody listens", async () => {
    const { twin, clock, store, visible, show } = setup();
    const stop = show();
    await idle(store);
    expect(visible.listening()).toBe(1);
    twin.set({ status: unusable('custody-locked', 'retry') });
    const before = twin.calls.length;
    visible.again();
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(names(twin).slice(before)).toEqual(['status']);
    stop();
    expect(visible.listening()).toBe(0);
    const after = twin.calls.length;
    visible.again();
    expect(clock.pending()).toBe(0);
    expect(twin.calls.length).toBe(after);
  });
});

describe('an issued credential whose input was deleted, which nothing asked the host for a lease of', () => {
  const base = filled(NOW);
  const world: World = {
    ...base,
    credentials: {
      ...base.credentials,
      atlas: [
        ...(base.credentials.atlas ?? []),
        issued({
          id: 'cr-never',
          label: 'never asked',
          lease: { state: 'idle' },
          inputs: { login: 'cr-vault-deleted' },
        }),
        issued({
          id: 'cr-fine',
          label: 'never asked, input there',
          lease: { state: 'idle' },
          inputs: { login: 'cr-vault-login' },
        }),
        issued({
          id: 'cr-held',
          label: 'lease held',
          lease: { state: 'active', expires: new Date(NOW + 42 * 60_000).toISOString() },
          inputs: { login: 'cr-vault-deleted' },
        }),
        issued({
          id: 'cr-away-never',
          label: 'never asked, issuer away',
          lease: { state: 'issuer-unavailable' },
          inputs: { login: 'cr-vault-deleted' },
        }),
      ],
    },
  };

  it("says that the input is deleted and that it needs attention, as the host does once something asks, because the list of its issuer's plugin was read after the recipe and does not hold it, and says nothing of a recipe whose input is there or whose lease the host holds", async () => {
    const { store, show } = setup(world);
    show();
    await idle(store);
    const row = (label: string) =>
      snapshot(store).rows.find((candidate) => candidate.label === label);
    expect(row('never asked')).toMatchObject({
      face: { word: 'Needs attention' },
      attention: true,
      issued: { lease: { state: 'needs-attention', failure: 'input-gone', input: 'login' } },
      failure: { label: 'Input deleted' },
    });
    expect(row('never asked, issuer away')).toMatchObject({
      face: { word: 'Needs attention' },
      issued: { lease: { failure: 'input-gone' } },
    });
    expect(row('never asked, input there')).toMatchObject({
      face: { word: 'Idle' },
      issued: { lease: { state: 'idle', failure: 'none' } },
    });
    expect(row('lease held')).toMatchObject({
      face: { word: 'Active' },
      issued: { lease: { state: 'active' } },
    });
  });
});

describe("an input that the list of its issuer's plugin does not hold: deleted, or not made when the list was read", () => {
  const before = filled(NOW);
  /** What another window made: a login of Delta Vault, and a recipe of Atlas that reads it. */
  const after: World = {
    ...before,
    credentials: {
      ...before.credentials,
      atlas: [
        ...(before.credentials.atlas ?? []),
        issued({
          id: 'cr-made',
          label: 'made elsewhere',
          lease: { state: 'idle' },
          inputs: { login: 'cr-made-login' },
        }),
      ],
      'delta-vault': [
        ...(before.credentials['delta-vault'] ?? []),
        stored({ id: 'cr-made-login', label: 'made login', type: 'delta.login/v1' }),
      ],
    },
  };
  const madeElsewhere = (twin: Twin): void => {
    twin.set(after);
    twin.emit({ kind: 'changed', credential: 'cr-made-login', change: 'created' });
    twin.emit({ kind: 'changed', credential: 'cr-made', change: 'created' });
  };

  const rowOf = (store: CredentialsStore, label: string) =>
    snapshot(store).rows.find((row) => row.label === label);
  const reads = (twin: Twin) =>
    names(twin).filter((call) => call === 'credentials:delta-vault').length;
  /** A recipe that nothing asked a lease of, which reads a login that Delta Vault does not hold, and Delta Vault sorts before the plugin that holds the recipe. */
  const never: World = {
    ...before,
    plugins: before.plugins.map((plugin) =>
      plugin.id === 'delta-vault' ? { ...plugin, name: 'Aardvark Vault' } : plugin,
    ),
    credentials: {
      ...before.credentials,
      atlas: [
        ...(before.credentials.atlas ?? []),
        issued({
          id: 'cr-never',
          label: 'never asked',
          lease: { state: 'idle' },
          inputs: { login: 'cr-vault-deleted' },
        }),
      ],
    },
  };

  it('does not say the input is deleted from the list that was read before the recipe: Atlas is read first, and the list of Delta Vault, which is still being read, does not hold the login yet', async () => {
    const { twin, clock, store, show } = setup(before);
    show();
    await idle(store);
    twin.hold('credentials', 'delta-vault');
    madeElsewhere(twin);
    clock.fire(COALESCE_MS);
    await turns();
    expect(rowOf(store, 'made elsewhere')?.face.word).toBe('Idle');
    twin.release();
    await idle(store);
    expect(rowOf(store, 'made elsewhere')).toMatchObject({
      face: { word: 'Idle' },
      inputs: [{ name: 'login', known: 'listed' }],
    });
  });

  it('does not say it from that list when the read that would replace it failed, and asks for nothing more of the plugin that failed: the page says it could not read it', async () => {
    const { twin, clock, store, show } = setup(before);
    show();
    await idle(store);
    twin.fail('credentials', 'delta-vault', new Error('Delta Vault did not answer'));
    madeElsewhere(twin);
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(rowOf(store, 'made elsewhere')?.face.word).toBe('Idle');
    expect(snapshot(store).problems.map((problem) => problem.plugin)).toEqual(['delta-vault']);
    expect(reads(twin)).toBe(2);
    await turns();
    expect(reads(twin)).toBe(2);
  });

  it("says it once a list that was read after the recipe does not hold the input, and keeps saying it through a read of the recipe's plugin and a read of the issuer's that failed: an id is never made again", async () => {
    const { twin, clock, store, show } = setup(after);
    show();
    await idle(store);
    expect(rowOf(store, 'made elsewhere')?.face.word).toBe('Idle');
    twin.set({
      ...after,
      credentials: {
        ...after.credentials,
        'delta-vault': (after.credentials['delta-vault'] ?? []).filter(
          (credential) => credential.id !== 'cr-made-login',
        ),
      },
    });
    twin.emit({ kind: 'changed', credential: 'cr-made-login', change: 'deleted' });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(rowOf(store, 'made elsewhere')).toMatchObject({
      face: { word: 'Needs attention' },
      failure: { label: 'Input deleted' },
      issued: { lease: { failure: 'input-gone', input: 'login' } },
    });
    twin.fail('credentials', 'delta-vault', new Error('Delta Vault did not answer'));
    twin.emit({ kind: 'lease', plugin: 'atlas', credential: 'cr-active' });
    twin.emit({ kind: 'changed', credential: 'cr-vault-login', change: 'renamed' });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(snapshot(store).problems.map((problem) => problem.plugin)).toEqual(['delta-vault']);
    expect(rowOf(store, 'made elsewhere')?.face.word).toBe('Needs attention');
  });

  it("reads the list of the issuer's plugin once more when it was read before the recipe, and then says the input is deleted: the plugin sorts before the one that holds the recipe", async () => {
    const { twin, store, show } = setup(never);
    show();
    await idle(store);
    expect(rowOf(store, 'never asked')).toMatchObject({
      face: { word: 'Needs attention' },
      failure: { label: 'Input deleted' },
    });
    expect(reads(twin)).toBe(2);
    expect(names(twin).at(-1)).toBe('credentials:delta-vault');
    // What is known to be deleted is not asked again: a read of everything asks the list once.
    void store.refresh();
    await idle(store);
    expect(reads(twin)).toBe(3);
    expect(rowOf(store, 'never asked')?.face.word).toBe('Needs attention');
  });

  it('asks for nothing more of a store that cannot be read: the keychain locked while the lists were being read, and the plugin of the issuer is not read again for a recipe', async () => {
    const { twin, store, show } = setup(never);
    twin.hold('credentials', 'atlas');
    show();
    await turns();
    twin.emit({ kind: 'status', status: unusable('custody-locked', 'retry') });
    twin.release();
    await idle(store);
    expect(reads(twin)).toBe(1);
    expect(rowOf(store, 'never asked')?.face.word).toBe('Idle');
  });
});

describe('the leases of the issuers that revoke', () => {
  const idsOf = (store: CredentialsStore): string[] =>
    snapshot(store).revocations.entries.map((entry) => entry.id);

  it('are read once with the lists when the page is shown, after the last plugin, and are none before they were read', async () => {
    const { twin, store, show } = setup(revoking(NOW));
    expect(snapshot(store).revocations).toMatchObject({ entries: [], read: false, failed: false });
    show();
    await idle(store);
    expect(names(twin).filter((name) => name === 'revocations')).toHaveLength(1);
    expect(names(twin).at(-1)).toBe('revocations');
    expect(snapshot(store).revocations).toMatchObject({ read: true, failed: false });
    expect(idsOf(store).slice(0, 3)).toEqual(['op-active-7', 'op-active-6', 'op-active-5']);
    expect(snapshot(store).revocations.entries[1]).toMatchObject({
      id: 'op-active-6',
      credential: 'cr-active',
      label: 'deploy token',
      state: 'owed',
      reason: 'unreachable',
      attempts: 3,
    });
  });

  it('are read again, and only they, when the host says an entry moved, and a burst of such events is one read', async () => {
    const { twin, clock, store, show } = setup(revoking(NOW));
    show();
    await idle(store);
    const before = twin.calls.length;
    twin.set({
      revocations: [
        revocation({
          id: 'op-new',
          credentialID: 'cr-active',
          label: 'deploy token',
          state: 'owed',
        }),
        ...(twin.world().revocations ?? []),
      ],
    });
    for (let event = 0; event < 20; event += 1) {
      twin.emit({ kind: 'revocation', id: `op-${String(event)}` });
    }

    clock.fire(COALESCE_MS);
    await idle(store);
    expect(names(twin).slice(before)).toEqual(['revocations']);
    expect(idsOf(store)[0]).toBe('op-new');
  });

  it('are read again with everything when a credential changed, and are not read for an event of a binding or of a lease', async () => {
    const { twin, clock, store, show } = setup(revoking(NOW));
    show();
    await idle(store);
    let before = twin.calls.length;
    twin.emit({ kind: 'lease', plugin: 'atlas', credential: 'cr-active' });
    twin.emit({
      kind: 'binding',
      plugin: 'borealis',
      connection: 'registry',
      slot: 'login',
      change: 'cleared',
    });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(names(twin).slice(before)).not.toContain('revocations');
    before = twin.calls.length;
    twin.emit({ kind: 'changed', credential: 'cr-active', change: 'deleted' });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(
      names(twin)
        .slice(before)
        .filter((name) => name === 'revocations'),
    ).toHaveLength(1);
  });

  it('are not asked of a store that cannot be used, which seals them, and are read once it can be', async () => {
    const world: World = { ...revoking(NOW), status: unusable('custody-locked', 'retry') };
    const { twin, store, show } = setup(world);
    show();
    await idle(store);
    expect(names(twin)).not.toContain('revocations');
    expect(snapshot(store).revocations).toMatchObject({ entries: [], read: false, failed: false });
    twin.set({ status: USABLE });
    twin.emit({ kind: 'status', status: USABLE });
    await store.refresh();
    expect(names(twin)).toContain('revocations');
    expect(snapshot(store).revocations.read).toBe(true);
    expect(idsOf(store)).toHaveLength(12);
  });

  it('are not asked for an event that came while the store cannot be used', async () => {
    const { twin, clock, store, show } = setup(revoking(NOW));
    show();
    await idle(store);
    twin.set({ status: unusable('custody-locked', 'retry') });
    twin.emit({ kind: 'status', status: unusable('custody-locked', 'retry') });
    const before = twin.calls.length;
    twin.emit({ kind: 'revocation', id: 'op-1' });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(names(twin).slice(before)).toEqual([]);
  });

  it('say that a read failed and keep what the page had, which a card that drew nothing would hide, and read well again once the host answers', async () => {
    const { twin, clock, store, show } = setup(revoking(NOW));
    show();
    await idle(store);
    twin.fail('revocations', undefined, new Error('the host failed'));
    twin.emit({ kind: 'revocation', id: 'op-1' });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(snapshot(store).revocations).toMatchObject({ read: true, failed: true });
    expect(idsOf(store)).toHaveLength(12);
    expect(snapshot(store)).toMatchObject({ loaded: true, body: { kind: 'list' }, problems: [] });
    twin.fail('revocations', undefined, undefined);
    twin.emit({ kind: 'revocation', id: 'op-2' });
    clock.fire(COALESCE_MS);
    await idle(store);
    expect(snapshot(store).revocations).toMatchObject({ read: true, failed: false });
  });

  it('say that a read failed where the first never ended well, and read the status where the store refused it', async () => {
    const { twin, store, show } = setup(revoking(NOW));
    twin.fail('revocations', undefined, storeError('io'));
    show();
    await idle(store);
    expect(snapshot(store).revocations).toMatchObject({ entries: [], read: false, failed: true });
    // The status is read once for the show and once more for the refusal, after the list that was refused.
    expect(names(twin).filter((name) => name === 'status')).toHaveLength(2);
    expect(names(twin).lastIndexOf('status')).toBeGreaterThan(names(twin).indexOf('revocations'));
  });

  it('are dropped when the host says the store was reset, so that the list never says what the erased store held, and are read again', async () => {
    const { twin, clock, store, show } = setup(revoking(NOW));
    show();
    await idle(store);
    expect(idsOf(store)).toHaveLength(12);
    twin.hold('revocations');
    twin.set({ revocations: [revocation({ id: 'op-after', state: 'owed' })] });
    twin.emit({ kind: 'reset' });
    clock.fire(COALESCE_MS);
    await turns();
    expect(snapshot(store).revocations).toMatchObject({ entries: [], read: false });
    twin.release('revocations');
    await idle(store);
    expect(snapshot(store).revocations).toMatchObject({ read: true, failed: false });
    expect(idsOf(store)).toEqual(['op-after']);
  });

  it("carry the window's clock, which a dialog counts what can still be valid against", () => {
    const { store } = setup(revoking(NOW), FILLED_CONNECTIONS, () => NOW + 5);
    expect(snapshot(store).revocations.now()).toBe(NOW + 5);
  });
});
