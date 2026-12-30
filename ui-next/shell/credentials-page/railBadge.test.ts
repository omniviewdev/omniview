import { afterEach, describe, expect, it, vi } from 'vitest';
import { createRailBadge, MAX_WAIT_MS } from './railBadge';
import { COALESCE_MS } from './store';
import {
  connection,
  createTwin,
  fakeConnections,
  filled,
  manualClock,
  record,
  revoking,
  unusable,
  withLease,
  type World,
} from './testing';

// The count of the rail's entry is the window's: it reads three things when a burst of the host's events ends, nothing while nobody listens, and never what the page reads for a plugin.

const NOW = Date.UTC(2026, 11, 7, 10, 0, 0);
const stops: Array<() => void> = [];
afterEach(() => {
  for (const stop of stops.splice(0)) {
    stop();
  }
});

function setup(
  world: World = filled(NOW),
  listed = [connection('atlas', 'mirror', 'Mirror', 'failed')],
) {
  const twin = createTwin(world);
  const clock = manualClock();
  const connections = fakeConnections(listed);
  const badge = createRailBadge({
    client: twin.client,
    connections: connections.source,
    schedule: clock.schedule,
  });
  const told = vi.fn();
  const show = () => {
    const stop = badge.subscribe(told);
    stops.push(stop);
    return stop;
  };

  return { twin, clock, connections, badge, told, show };
}

const settle = async (): Promise<void> => {
  for (let turn = 0; turn < 200; turn += 1) {
    await Promise.resolve();
  }
};

const calls = (twin: ReturnType<typeof setup>['twin']): string[] =>
  twin.calls.map((call) => call.name);

describe("the count of the rail's entry", () => {
  it("reads nothing until the window listens, then the status, the host's credentials in one call and the journal of the revoked leases, and never a plugin's credentials or its declarations", async () => {
    const { twin, badge, show } = setup();
    expect(twin.calls).toEqual([]);
    show();
    await settle();
    expect(calls(twin)).toEqual(['status', 'allCredentials', 'revocations', 'allBindings']);
    // The filled world: the rejected certificate, the lease the host stopped asking for, the two leases that wait for a sign-in or an access, the unreadable and the damaged record and the vault login the target rejected, each once, and the page\'s two rows of bindings: the credential a binding names and the host no longer has, and the damaged record of a connection\'s bindings.
    expect(badge.getSnapshot()).toEqual({ count: 9, label: '9 need your action' });
  });

  it('counts a record that several plugins show once', async () => {
    const world = filled(NOW);
    const torn = record('cr-record-damaged', 'damaged');
    const { badge, show } = setup({
      ...world,
      credentials: {
        ...world.credentials,
        borealis: [...(world.credentials.borealis ?? []), torn],
      },
    });
    show();
    await settle();
    expect(badge.getSnapshot()?.count).toBe(9);
  });

  it('adds the leases the host gave up revoking and the connections refused for a server that was not approved', async () => {
    const { badge, show } = setup(revoking(NOW), [
      connection('atlas', 'mirror', 'Mirror', 'failed', 'CREDENTIAL_TARGET_MISMATCH'),
      connection('atlas', 'other', 'Other', 'failed', 'CREDENTIAL_AUDIENCE_MISMATCH'),
    ]);
    show();
    await settle();
    expect(badge.getSnapshot()?.count).toBe(9 + 2 + 1);
  });

  it('follows the host after a burst of events with one read, and keeps no badge for none', async () => {
    const { twin, clock, badge, show, told } = setup();
    show();
    await settle();
    twin.set(
      withLease(
        withLease(twin.world(), 'atlas', 'cr-idle', { state: 'active', failure: 'none' }),
        'atlas',
        'cr-issuing',
        { state: 'active', failure: 'none' },
      ),
    );
    twin.emit({ kind: 'lease', plugin: 'atlas', credential: 'cr-idle' });
    twin.emit({ kind: 'lease', plugin: 'atlas', credential: 'cr-issuing' });
    expect(clock.delays().sort((a, b) => a - b)).toEqual([COALESCE_MS, MAX_WAIT_MS]);
    clock.fire(COALESCE_MS);
    await settle();
    // The read ended the burst: the longer wait goes with it, and does not read again.
    expect(clock.pending()).toBe(0);
    expect(calls(twin).filter((name) => name === 'allCredentials')).toHaveLength(2);
    expect(badge.getSnapshot()?.count).toBe(7);
    expect(told).toHaveBeenCalledTimes(2);
  });

  it('is nothing for a store that cannot be used, and reads no list of it; a store only a reset ends counts once', async () => {
    const locked = setup({ ...filled(NOW), status: unusable('custody-locked', 'retry') });
    locked.show();
    await settle();
    expect(calls(locked.twin)).toEqual(['status']);
    expect(locked.badge.getSnapshot()).toBeUndefined();
    const damaged = setup({ ...filled(NOW), status: unusable('damaged', 'user') });
    damaged.show();
    await settle();
    expect(damaged.badge.getSnapshot()?.count).toBe(1);
  });

  it('says what was counted when a read fails, and listens to nothing once nobody listens', async () => {
    const { twin, clock, badge, show } = setup();
    const stop = show();
    await settle();
    twin.fail('allCredentials', undefined, new Error('locked between the two calls'));
    twin.emit({ kind: 'changed', credential: 'x', change: 'created' });
    clock.fire(COALESCE_MS);
    await settle();
    expect(badge.getSnapshot()?.count).toBe(9);
    stop();
    expect(twin.listeners()).toEqual({ events: 0, inventory: 0, reconnect: 0 });
    expect(clock.pending()).toBe(0);
  });

  it('reads again when a binding changes: clearing a binding whose credential is gone moves the count', async () => {
    const world = filled(NOW);
    const { twin, clock, badge, show } = setup(world);
    show();
    await settle();
    const before = badge.getSnapshot()?.count ?? 0;
    twin.set({
      bindings: {
        ...world.bindings,
        atlas: (world.bindings.atlas ?? []).filter((binding) => binding.exists || binding.damaged),
      },
    });
    twin.emit({
      kind: 'binding',
      plugin: 'atlas',
      connection: 'legacy',
      slot: 'api',
      change: 'cleared',
    });
    expect(clock.delays()).toContain(COALESCE_MS);
    clock.fire(COALESCE_MS);
    await settle();
    expect(badge.getSnapshot()?.count).toBe(before - 1);
  });

  it('reads at the latest MAX_WAIT_MS after the first event of a burst that never pauses for COALESCE_MS: the read is not starved', async () => {
    const { twin, clock, show } = setup();
    show();
    await settle();
    const reads = () => calls(twin).filter((name) => name === 'allCredentials').length;
    expect(reads()).toBe(1);
    // Events every moment, each one putting the short wait off.
    for (let event = 0; event < 20; event += 1) {
      twin.emit({ kind: 'lease', plugin: 'atlas', credential: `c${String(event)}` });
    }

    expect(clock.delays().sort((a, b) => a - b)).toEqual([COALESCE_MS, MAX_WAIT_MS]);
    clock.fire(MAX_WAIT_MS);
    await settle();
    expect(reads()).toBe(2);
    // The read ended the burst: nothing is pending, and the next event starts the waits again.
    expect(clock.pending()).toBe(0);
    twin.emit({ kind: 'lease', plugin: 'atlas', credential: 'later' });
    expect(clock.delays().sort((a, b) => a - b)).toEqual([COALESCE_MS, MAX_WAIT_MS]);
  });
});
