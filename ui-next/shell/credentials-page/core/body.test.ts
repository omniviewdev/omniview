import { describe, expect, it } from 'vitest';
import { bodyOf, type BodyFacts } from './body';
import { rowsOf } from './model';
import { bindingsOf, credentialsOf } from './read';
import type { PluginFacts, Row, StorePanel } from './types';

// What the main area is: the list, its skeleton, or ONE panel in place of the list. A panel is never a banner over a list: a store that cannot be used, a read that waits, nothing yet and every read failed each take the main area.

const names = { loaded: true, find: () => undefined };
const plugin = (over: Partial<PluginFacts> = {}): PluginFacts => ({
  id: 'atlas', name: 'Atlas', running: true, credentials: credentialsOf([{ id: 'a', type: 'core.bearer/v1', label: 'ci-token', created: '2026-12-01T09:30:00.000Z', updated: '2026-12-01T09:30:00.000Z', revision: 1, status: 'ready', kind: 'stored' }]), bindings: bindingsOf([]), damaged: [], problem: undefined, ...over,
});
const rowsFor = (...plugins: PluginFacts[]): readonly Row[] => plugins.flatMap((one) => rowsOf(one, names));
const locked: StorePanel = { tone: 'warning', title: 'Keychain locked', line: 'Unlock it, then try again.', recovery: 'clears', reason: 'custody-locked' };

const facts = (over: Partial<BodyFacts> = {}): BodyFacts => ({ loaded: true, inventory: 'ready', plugins: 1, store: undefined, statusFailed: false, waiting: false, cancelled: false, rows: rowsFor(plugin()), ...over });

describe('bodyOf', () => {
  it('is the list when there are credentials, and the skeleton until the first read has ended', () => {
    expect(bodyOf(facts())).toEqual({ kind: 'list' });
    expect(bodyOf(facts({ loaded: false, rows: [] }))).toEqual({ kind: 'loading' });
  });

  it('is one panel in place of the list when the store cannot be used, with the action only where trying again can help', () => {
    expect(bodyOf(facts({ store: locked }))).toEqual({ kind: 'panel', panel: { id: 'store', tone: 'warning', title: 'Keychain locked', line: 'Unlock it, then try again.', action: 'retry', reason: 'custody-locked', recovery: 'clears' } });
    expect(bodyOf(facts({ store: { ...locked, tone: 'error', title: 'Store damaged', recovery: 'person', reason: 'damaged' } }))).toMatchObject({ kind: 'panel', panel: { id: 'store', action: undefined, recovery: 'person' } });
    expect(bodyOf(facts({ store: { ...locked, tone: 'info', title: 'No keychain', recovery: 'build', reason: 'no-custody' }, rows: [] }))).toMatchObject({ kind: 'panel', panel: { tone: 'info', action: undefined, recovery: 'build' } });
  });

  it('says a read that waits on the keychain, with the way to stop waiting, only while there is nothing to list', () => {
    expect(bodyOf(facts({ loaded: false, waiting: true, rows: [] }))).toMatchObject({ kind: 'panel', panel: { id: 'waiting', action: 'stop' } });
    expect(bodyOf(facts({ waiting: true }))).toEqual({ kind: 'list' });
  });

  it('says a read a person stopped, with the way to try again, only while there is nothing to list', () => {
    expect(bodyOf(facts({ cancelled: true, rows: [] }))).toMatchObject({ kind: 'panel', panel: { id: 'stopped', action: 'retry' } });
    expect(bodyOf(facts({ cancelled: true }))).toEqual({ kind: 'list' });
  });

  it('says that the plugins could not be listed, that the state of the store could not be read, and that no plugin offers credentials, each as a panel', () => {
    expect(bodyOf(facts({ inventory: 'failed', plugins: 0, rows: [] }))).toMatchObject({ kind: 'panel', panel: { id: 'unlisted', action: 'retry' } });
    expect(bodyOf(facts({ statusFailed: true, rows: [] }))).toMatchObject({ kind: 'panel', panel: { id: 'unreachable', action: 'retry' } });
    expect(bodyOf(facts({ statusFailed: true }))).toEqual({ kind: 'list' });
    expect(bodyOf(facts({ plugins: 0, rows: [] }))).toMatchObject({ kind: 'panel', panel: { id: 'plugins', action: undefined } });
  });

  it('says nothing to list as a panel, and every plugin that failed with the host\'s line for the first', () => {
    expect(bodyOf(facts({ rows: [] }))).toMatchObject({ kind: 'panel', panel: { id: 'empty', action: undefined } });
    const failed = rowsFor(plugin({ credentials: undefined, problem: { kind: 'timeout', text: 'The credential operation took too long. Try again.' } }));
    expect(bodyOf(facts({ rows: failed }))).toMatchObject({ kind: 'panel', panel: { id: 'failed', tone: 'error', line: 'The credential operation took too long. Try again.', action: 'retry' } });
  });

  it('keeps the list when only some plugins failed: a row says which, and the rest are listed', () => {
    const failed = plugin({ credentials: undefined, problem: { kind: 'other', text: 'The operation could not be completed.' } });
    const other = { ...plugin(), id: 'borealis', name: 'Borealis' };
    expect(bodyOf(facts({ plugins: 2, rows: rowsFor(failed, other) }))).toEqual({ kind: 'list' });
    // One failed and the other holds nothing: the list says the failure, in its row.
    expect(bodyOf(facts({ plugins: 2, rows: rowsFor(failed, { ...other, credentials: [] }) }))).toEqual({ kind: 'list' });
  });
});
