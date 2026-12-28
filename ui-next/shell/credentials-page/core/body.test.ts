import { describe, expect, it } from 'vitest';
import { bodyOf, type Body, type BodyFacts } from './body';
import { rowsOf } from './model';
import { bindingsOf, credentialsOf } from './read';
import { localOf } from './text';
import type { PluginFacts, Row, StorePanel } from './types';

// What the main area is: the list, its skeleton, or ONE panel in place of the list. A panel is never a banner over a list: a store that cannot be used, a read that waits, nothing yet and every read failed each take the main area.

const names = { loaded: true, find: () => undefined, of: () => [] };
const plugin = (over: Partial<PluginFacts> = {}): PluginFacts => ({
  id: 'atlas',
  name: 'Atlas',
  running: true,
  credentials: credentialsOf([
    {
      id: 'a',
      type: 'core.bearer/v1',
      label: 'ci-token',
      created: '2026-12-01T09:30:00.000Z',
      updated: '2026-12-01T09:30:00.000Z',
      revision: 1,
      status: 'ready',
      kind: 'stored',
    },
  ]),
  bindings: bindingsOf([]),
  damaged: [],
  problem: undefined,
  ...over,
});
const rowsFor = (...plugins: PluginFacts[]): readonly Row[] =>
  plugins.flatMap((one) => rowsOf(one, names));
const locked: StorePanel = {
  tone: 'warning',
  title: 'Keychain locked',
  line: 'Unlock it, then try again.',
  recovery: 'clears',
  reason: 'custody-locked',
  resettable: false,
};
const damaged: StorePanel = {
  tone: 'error',
  title: 'Store damaged',
  line: "It can't be used until it is reset.",
  recovery: 'person',
  reason: 'damaged',
  resettable: true,
};
const noKeychain: StorePanel = {
  tone: 'info',
  title: 'No keychain',
  line: "This build can't keep credentials.",
  recovery: 'build',
  reason: 'no-custody',
  resettable: true,
};

const facts = (over: Partial<BodyFacts> = {}): BodyFacts => ({
  loaded: true,
  inventory: 'ready',
  plugins: 1,
  store: undefined,
  statusFailed: false,
  waiting: false,
  cancelled: false,
  reset: undefined,
  resetLoss: undefined,
  rows: rowsFor(plugin()),
  ...over,
});

describe('bodyOf', () => {
  it('is the list when there are credentials, and the skeleton until the first read has ended', () => {
    expect(bodyOf(facts())).toEqual({ kind: 'list' });
    expect(bodyOf(facts({ loaded: false, rows: [] }))).toEqual({ kind: 'loading' });
  });

  it('is one panel in place of the list when the store cannot be used, with the action only where trying again can help', () => {
    expect(bodyOf(facts({ store: locked }))).toEqual({
      kind: 'panel',
      panel: {
        id: 'store',
        tone: 'warning',
        title: 'Keychain locked',
        line: 'Unlock it, then try again.',
        action: 'retry',
        reason: 'custody-locked',
        recovery: 'clears',
        commands: false,
      },
    });
    expect(
      bodyOf(facts({ store: { ...locked, recovery: 'unknown', reason: 'from-the-future' } })),
    ).toMatchObject({
      kind: 'panel',
      panel: { id: 'store', action: undefined, recovery: 'unknown' },
    });
  });

  it('offers the reset, and nothing that reads again, for a store that only a reset ends, a build with no keychain included', () => {
    expect(bodyOf(facts({ store: damaged }))).toMatchObject({
      kind: 'panel',
      panel: { id: 'store', tone: 'error', action: 'reset', recovery: 'person' },
    });
    expect(bodyOf(facts({ store: noKeychain, rows: [] }))).toMatchObject({
      kind: 'panel',
      panel: { id: 'store', tone: 'info', action: 'reset', recovery: 'build' },
    });
  });

  it("says a reset that ended while there is nothing to list and the store is usable or has no keychain, and the store's own state otherwise", () => {
    expect(bodyOf(facts({ reset: 'done', rows: [] }))).toMatchObject({
      kind: 'panel',
      panel: { id: 'reset', tone: 'info', title: 'Store reset', action: undefined },
    });
    expect(bodyOf(facts({ reset: 'done', store: noKeychain, rows: [] }))).toMatchObject({
      kind: 'panel',
      panel: { id: 'reset' },
    });
    // Still a state only a reset ends: the store's panel, with the reset offered again.
    expect(bodyOf(facts({ reset: 'done', store: damaged, rows: [] }))).toMatchObject({
      kind: 'panel',
      panel: { id: 'store', action: 'reset' },
    });
    expect(bodyOf(facts({ reset: 'done', store: locked, rows: [] }))).toMatchObject({
      kind: 'panel',
      panel: { id: 'store', action: 'retry' },
    });
    // A credential that is there says more than the reset did, and a status that could not be read after it is the page's panel of that, with its way to read again.
    expect(bodyOf(facts({ reset: 'done' }))).toEqual({ kind: 'list' });
    expect(bodyOf(facts({ reset: 'done', statusFailed: true, rows: [] }))).toMatchObject({
      kind: 'panel',
      panel: { id: 'unreachable', action: 'retry' },
    });
  });

  it('says in the panel of a reset what it could not revoke, as a warning, and keeps the panel as it was where it says none', () => {
    const lost = {
      count: 2,
      until: Date.UTC(2031, 3, 5, 6, 7, 8),
      unrevocable: 0,
      unrevocableUntil: undefined,
    };
    expect(bodyOf(facts({ reset: 'done', resetLoss: lost, rows: [] }))).toEqual({
      kind: 'panel',
      panel: {
        id: 'reset',
        tone: 'warning',
        title: 'Store reset',
        line: `Every stored credential is erased. 2 leases could not be confirmed revoked before the store was erased, and nothing records them any more. They may stay valid until ${localOf(lost.until)} at the latest.`,
        action: undefined,
        reason: '',
        recovery: 'none',
        commands: true,
      },
    });
    expect(bodyOf(facts({ reset: 'done', resetLoss: undefined, rows: [] }))).toMatchObject({
      kind: 'panel',
      panel: { id: 'reset', tone: 'info', line: 'Every stored credential is erased.' },
    });
    // A reset that lost no revocation says the leases that could never be revoked all the same.
    expect(
      bodyOf(
        facts({
          reset: 'done',
          resetLoss: { count: 0, until: undefined, unrevocable: 1, unrevocableUntil: undefined },
          rows: [],
        }),
      ),
    ).toMatchObject({
      kind: 'panel',
      panel: {
        id: 'reset',
        tone: 'warning',
        line: 'Every stored credential is erased. 1 lease that could never be revoked (the issuer cannot revoke it, or Omniview gave up on it) is not counted as lost, and may stay valid until it expires.',
      },
    });
    // Said of a reset that is done: what a credential that is there, or the store's own state, says takes the place of the panel.
    expect(bodyOf(facts({ reset: 'done', resetLoss: lost }))).toEqual({ kind: 'list' });
    expect(
      bodyOf(facts({ reset: 'failed', resetLoss: lost, store: damaged, rows: [] })),
    ).toMatchObject({ kind: 'panel', panel: { id: 'resetFailed' } });
  });

  it('says a reset that failed, with the way to make it again whatever the status says now: a failed reset may be owed still, though the store reads as usable', () => {
    expect(bodyOf(facts({ reset: 'failed', store: damaged, rows: [] }))).toMatchObject({
      kind: 'panel',
      panel: {
        id: 'resetFailed',
        tone: 'error',
        title: "Couldn't reset the store",
        line: 'You can try again.',
        action: 'reset',
      },
    });
    expect(bodyOf(facts({ reset: 'failed', store: noKeychain, rows: [] }))).toMatchObject({
      kind: 'panel',
      panel: { id: 'resetFailed', action: 'reset' },
    });
    expect(bodyOf(facts({ reset: 'failed', rows: [] }))).toMatchObject({
      kind: 'panel',
      panel: { id: 'resetFailed', action: 'reset' },
    });
    expect(bodyOf(facts({ reset: 'failed', store: locked, rows: [] }))).toMatchObject({
      kind: 'panel',
      panel: { id: 'resetFailed', action: 'reset' },
    });
  });

  it('says a read that waits on the keychain, with the way to stop waiting, only while there is nothing to list', () => {
    expect(bodyOf(facts({ loaded: false, waiting: true, rows: [] }))).toMatchObject({
      kind: 'panel',
      panel: { id: 'waiting', action: 'stop' },
    });
    expect(bodyOf(facts({ waiting: true }))).toEqual({ kind: 'list' });
  });

  it('says a read a person stopped, with the way to try again, only while there is nothing to list', () => {
    expect(bodyOf(facts({ cancelled: true, rows: [] }))).toMatchObject({
      kind: 'panel',
      panel: { id: 'stopped', action: 'retry' },
    });
    expect(bodyOf(facts({ cancelled: true }))).toEqual({ kind: 'list' });
  });

  it('says that the plugins could not be listed, that the state of the store could not be read, and that no plugin offers credentials, each as a panel', () => {
    expect(bodyOf(facts({ inventory: 'failed', plugins: 0, rows: [] }))).toMatchObject({
      kind: 'panel',
      panel: { id: 'unlisted', action: 'retry' },
    });
    expect(bodyOf(facts({ statusFailed: true, rows: [] }))).toMatchObject({
      kind: 'panel',
      panel: { id: 'unreachable', action: 'retry' },
    });
    expect(bodyOf(facts({ statusFailed: true }))).toEqual({ kind: 'list' });
    expect(bodyOf(facts({ plugins: 0, rows: [] }))).toMatchObject({
      kind: 'panel',
      panel: { id: 'plugins', action: undefined },
    });
  });

  it("says nothing to list as a panel, and every plugin that failed with the host's line for the first", () => {
    // The panel of a store with nothing in it is where the first credential is made.
    expect(bodyOf(facts({ rows: [] }))).toMatchObject({
      kind: 'panel',
      panel: { id: 'empty', action: 'new', commands: true },
    });
    const failed = rowsFor(
      plugin({
        credentials: undefined,
        problem: { kind: 'timeout', text: 'The credential operation took too long. Try again.' },
      }),
    );
    expect(bodyOf(facts({ rows: failed }))).toMatchObject({
      kind: 'panel',
      panel: {
        id: 'failed',
        tone: 'error',
        line: 'The credential operation took too long. Try again.',
        action: 'retry',
      },
    });
  });

  it("keeps the header's commands beside the panels of a store that can be used and has something to do (nothing in it, no plugin, a reset that ended), and beside no other", () => {
    const kept = (body: Body): boolean | undefined =>
      body.kind === 'panel' ? body.panel.commands : undefined;
    expect(kept(bodyOf(facts({ rows: [] })))).toBe(true);
    expect(kept(bodyOf(facts({ plugins: 0, rows: [] })))).toBe(true);
    expect(kept(bodyOf(facts({ reset: 'done', rows: [] })))).toBe(true);
    // Not while the store waits on the keychain, was damaged or locked, has no keychain, could not be read, or a read was stopped or failed.
    expect(kept(bodyOf(facts({ loaded: false, waiting: true, rows: [] })))).toBe(false);
    expect(kept(bodyOf(facts({ store: locked, rows: [] })))).toBe(false);
    expect(kept(bodyOf(facts({ store: damaged, rows: [] })))).toBe(false);
    expect(kept(bodyOf(facts({ store: noKeychain, rows: [] })))).toBe(false);
    expect(kept(bodyOf(facts({ reset: 'failed', rows: [] })))).toBe(false);
    expect(kept(bodyOf(facts({ statusFailed: true, rows: [] })))).toBe(false);
    expect(kept(bodyOf(facts({ cancelled: true, rows: [] })))).toBe(false);
    expect(kept(bodyOf(facts({ inventory: 'failed', plugins: 0, rows: [] })))).toBe(false);
  });

  it('keeps the list when only some plugins failed: a row says which, and the rest are listed', () => {
    const failed = plugin({
      credentials: undefined,
      problem: { kind: 'other', text: 'The operation could not be completed.' },
    });
    const other = { ...plugin(), id: 'borealis', name: 'Borealis' };
    expect(bodyOf(facts({ plugins: 2, rows: rowsFor(failed, other) }))).toEqual({ kind: 'list' });
    // One failed and the other holds nothing: the list says the failure, in its row.
    expect(
      bodyOf(facts({ plugins: 2, rows: rowsFor(failed, { ...other, credentials: [] }) })),
    ).toEqual({ kind: 'list' });
  });
});
