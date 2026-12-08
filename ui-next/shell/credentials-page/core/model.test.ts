import { describe, expect, it } from 'vitest';
import { panelOf, rowsOf, rowsOfAll } from './model';
import { bindingsOf, credentialsOf } from './read';
import type { ConnectionName, ConnectionNames, PluginFacts, StoreStatus } from './types';
import { REASONS } from './words';

// What the page draws from what it holds: the panel of a store that cannot be used, and a row for every credential with the connections that use it.

const connected: ConnectionName['face'] = { role: 'healthy', word: 'Connected' };

/** The window's connections: the ones a test lists, by plugin and key. */
function names(listed: Readonly<Record<string, string>>, loaded = true): ConnectionNames {
  return { loaded, find: (plugin, key) => (Object.hasOwn(listed, `${plugin}/${key}`) ? { name: listed[`${plugin}/${key}`] ?? '', face: connected } : undefined) };
}

const credential = (over: Record<string, unknown>): Record<string, unknown> => ({ type: 'core.bearer/v1', label: over.id, created: '2026-12-01T09:30:00.000Z', updated: '2026-12-01T09:30:00.000Z', revision: 1, status: 'ready', kind: 'stored', ...over });
const lease = (state: string, over: Record<string, unknown> = {}): Record<string, unknown> => ({ issuerPlugin: 'delta', issuer: 'tokens', parameters: { candidate: 'renewable', maxLeaseSeconds: 0 }, lease: { state, failure: '', ...over } });
const issued = (id: string, state: string, over: Record<string, unknown> = {}): Record<string, unknown> => credential({ id, kind: 'issued', status: state === 'needs-attention' ? 'needs-attention' : 'ready', issued: lease(state, over) });
const binding = (connection: string, slot: string, credentialId: string, over: Record<string, unknown> = {}): Record<string, unknown> => ({ connection, slot, credential: credentialId, exists: true, status: 'ready', damaged: false, ...over });

function plugin(credentials: ReadonlyArray<Record<string, unknown>>, bindings: ReadonlyArray<Record<string, unknown>> = [], over: Partial<PluginFacts> = {}): PluginFacts {
  return { id: 'atlas', name: 'Atlas', running: true, credentials: credentialsOf(credentials), bindings: bindingsOf(bindings), damaged: [], problem: undefined, ...over };
}

describe('panelOf: the state of the store', () => {
  const status = (reason: string, recovery: StoreStatus['recovery']): StoreStatus => ({ usable: false, reason, recovery });

  it('draws nothing for a store that can be used', () => {
    expect(panelOf({ usable: true, reason: '', recovery: 'none' })).toBeUndefined();
  });

  it('says a locked keychain in a title and one line, as a warning that clears by itself', () => {
    expect(panelOf(status('custody-locked', 'retry'))).toEqual({ tone: 'warning', title: 'Keychain locked', line: 'Unlock it, then try again.', recovery: 'clears', reason: 'custody-locked', resettable: false });
  });

  it('tells the keychain that did not answer (which clears) from the build that has none (which only another build ends), by the one thing the host says: whether it clears', () => {
    expect(panelOf(status('no-custody', 'retry'))).toMatchObject({ tone: 'warning', title: 'No keychain answered', recovery: 'clears' });
    expect(panelOf(status('no-custody', 'user'))).toMatchObject({ tone: 'info', title: 'No keychain', recovery: 'build', line: 'This build can\'t keep credentials.' });
  });

  it('says a store that only a person ends as an error, and never that it clears by itself', () => {
    for (const reason of ['key-missing', 'kind-mismatch', 'damaged', 'owed-list-unreadable']) {
      const panel = panelOf(status(reason, 'user'));
      expect(panel).toMatchObject({ tone: 'error', recovery: 'person' });
      expect(panel?.line).toBe(REASONS[reason]?.line);
    }

    expect(panelOf(status('unsupported-version', 'user'))).toMatchObject({ tone: 'warning', recovery: 'person', title: 'Store from a newer version' });
  });

  it('marks as resettable exactly the states that only a reset ends: the ones the host says only a person ends, a build with no keychain included', () => {
    for (const reason of ['key-missing', 'kind-mismatch', 'damaged', 'unsupported-version', 'owed-list-unreadable', 'no-custody']) {
      expect({ reason, resettable: panelOf(status(reason, 'user'))?.resettable }).toEqual({ reason, resettable: true });
    }

    for (const [reason, recovery] of [['custody-locked', 'retry'], ['no-custody', 'retry'], ['io', 'retry'], ['unavailable', 'retry'], ['damaged', 'unknown']] as const) {
      expect({ reason, recovery, resettable: panelOf(status(reason, recovery))?.resettable }).toEqual({ reason, recovery, resettable: false });
    }
  });

  it('says the failures of the file system and of the store as warnings that clear', () => {
    expect(panelOf(status('io', 'retry'))).toMatchObject({ tone: 'warning', recovery: 'clears' });
    expect(panelOf(status('unavailable', 'retry'))).toMatchObject({ tone: 'warning', recovery: 'clears', line: 'Try again in a moment.' });
  });

  it('claims nothing of whether a reason this page has no words for clears, when the host says a word it does not know', () => {
    expect(panelOf(status('from-the-future', 'unknown'))).toMatchObject({ title: 'Store unavailable', recovery: 'unknown' });
    expect(panelOf(status('constructor', 'user'))).toMatchObject({ title: 'Store unavailable', recovery: 'person' });
  });
});

describe('rowsOf: a credential', () => {
  it('says an entered credential in its status, with its type in the host\'s word and what it is used by', () => {
    const [row] = rowsOf(plugin([credential({ id: 'a', label: 'ci-token' })], [binding('production', 'api', 'a'), binding('staging', 'api', 'a')]), names({ 'atlas/production': 'Production', 'atlas/staging': 'Staging' }));
    expect(row).toMatchObject({ form: 'credential', label: 'ci-token', typeWord: 'Bearer token', type: 'core.bearer/v1', kind: 'stored', kindWord: 'Entered', face: { role: 'healthy', word: 'Ready' }, attention: false, pluginName: 'Atlas' });
    expect(row?.usedBy.map((use) => [use.name, use.slot, use.known])).toEqual([['Production', 'api', 'listed'], ['Staging', 'api', 'listed']]);
  });

  it('says an issued credential in the state of its lease, with a line only where the state has something to explain, and not in its status', () => {
    const rows = rowsOf(plugin(['idle', 'issuing', 'active', 'renewing', 'expired', 'needs-attention', 'issuer-unavailable'].map((state) => issued(`c-${state}`, state))), names({}));
    expect(rows.map((row) => [row.face.word, row.face.role, row.attention])).toEqual([
      ['Idle', 'stopped', false], ['Requesting', 'progress', false], ['Active', 'healthy', false], ['Renewing', 'progress', false], ['Expired', 'error', true], ['Needs attention', 'attention', true], ['Issuer unavailable', 'attention', true],
    ]);
    expect(rows.every((row) => row.kind === 'issued' && row.kindWord === 'Issued')).toBe(true);
    expect(rows.map((row) => row.note !== '')).toEqual([false, false, false, false, true, true, true]);
  });

  it('falls back to the status of an issued credential whose lease state this version does not know', () => {
    const [row] = rowsOf(plugin([issued('a', 'dreaming')]), names({}));
    expect(row?.face).toEqual({ role: 'healthy', word: 'Ready' });
  });

  it('says a credential that needs attention, and what is wrong in one line', () => {
    const [row] = rowsOf(plugin([credential({ id: 'a', status: 'needs-attention' })]), names({}));
    expect(row).toMatchObject({ face: { role: 'attention', word: 'Needs attention' }, attention: true });
    expect(row?.note).toBe('Its target rejected it.');
  });

  it('names the plugin that issues a credential by its manifest\'s name where the page lists it, and by its cleaned id where not', () => {
    const rows = rowsOf(plugin([issued('a', 'idle'), issued('b', 'idle')]), names({}), new Map([['delta', 'Delta Vault']]));
    expect(rows.map((row) => row.issuerName)).toEqual(['Delta Vault', 'Delta Vault']);
    expect(rowsOf(plugin([issued('a', 'idle')]), names({}))[0]?.issuerName).toBe('delta');
  });
});

describe('rowsOf: what the host cannot read', () => {
  it('says an unreadable record and a damaged one by their words, with the id and nothing else known, no type and no kind', () => {
    const rows = rowsOf(plugin([credential({ id: 'cr-u', status: 'unreadable', kind: '', type: '', label: '' }), credential({ id: 'cr-d', status: 'damaged', kind: '', type: '', label: '' })]), names({}));
    expect(rows).toMatchObject([
      { form: 'unreadable', label: 'Unreadable credential', id: 'cr-u', type: '', typeWord: '', kind: 'none', kindWord: 'Unreadable', face: { role: 'error', word: 'Unreadable' }, attention: true },
      { form: 'damaged', label: 'Damaged credential', id: 'cr-d', face: { role: 'error', word: 'Damaged' }, attention: true },
    ]);
    expect(rows[0]?.note).toBe('This version can\'t read the record.');
    expect(rows[1]?.note).toBe('The record failed authentication.');
  });

  it('names the connections that use a damaged credential, when the bindings say so', () => {
    const [row] = rowsOf(plugin([credential({ id: 'cr-d', status: 'damaged', kind: '', label: '' })], [binding('sandbox', 'api', 'cr-d', { status: 'damaged' })]), names({ 'atlas/sandbox': 'Sandbox' }));
    expect(row?.usedBy.map((use) => use.name)).toEqual(['Sandbox']);
  });
});

describe('rowsOf: what is bound to a credential that is not there', () => {
  it('says a binding whose credential the plugin no longer has as a row of its own, with the connections that name it', () => {
    const rows = rowsOf(plugin([credential({ id: 'a' })], [binding('legacy', 'api', 'gone', { exists: false, status: '' }), binding('old', 'api', 'gone', { exists: false, status: '' })]), names({ 'atlas/legacy': 'Legacy' }));
    expect(rows).toHaveLength(2);
    expect(rows[1]).toMatchObject({ form: 'missing', label: 'Missing credential', id: 'gone', face: { role: 'attention', word: 'Missing' }, attention: true, kindWord: '' });
    expect(rows[1]?.note).toBe('The credential was deleted.');
    expect(rows[1]?.usedBy.map((use) => [use.name, use.known])).toEqual([['Legacy', 'listed'], ['Unlisted connection', 'unlisted']]);
  });

  it('does not take a binding for dangling when its credential is listed or the plugin says it exists (a credential made after the list was read)', () => {
    const rows = rowsOf(plugin([credential({ id: 'a' })], [binding('k', 's', 'a', { exists: false }), binding('k', 't', 'late', { exists: true })]), names({}));
    expect(rows.map((row) => row.form)).toEqual(['credential']);
  });
});

describe('rowsOf: the connections that use a credential', () => {
  it('names a connection the window does not list by a word, never by its key, and one it has not read yet by another', () => {
    const [row] = rowsOf(plugin([credential({ id: 'a' })], [binding('kind-kind-57a082bd74', 'api', 'a')]), names({}));
    expect(row?.usedBy).toMatchObject([{ name: 'Unlisted connection', known: 'unlisted', connection: 'kind-kind-57a082bd74' }]);
    expect(JSON.stringify(row?.usedBy.map((use) => use.name))).not.toContain('57a082bd74');
    const [early] = rowsOf(plugin([credential({ id: 'a' })], [binding('k', 'api', 'a')]), names({}, false));
    expect(early?.usedBy).toMatchObject([{ name: 'Connection', known: 'unread' }]);
  });

  it('orders the connections by name as plain text, then slot', () => {
    const [row] = rowsOf(plugin([credential({ id: 'a' })], [binding('3', 'z', 'a'), binding('2', 'a', 'a'), binding('1', 'a', 'a')]), names({ 'atlas/1': 'beta', 'atlas/2': 'Alpha', 'atlas/3': 'Alpha' }));
    expect(row?.usedBy.map((use) => [use.name, use.slot])).toEqual([['Alpha', 'a'], ['Alpha', 'z'], ['beta', 'a']]);
  });

  it('reads a connection of another plugin with the same key as another connection', () => {
    const [row] = rowsOf(plugin([credential({ id: 'a' })], [binding('prod', 'api', 'a')]), names({ 'other/prod': 'Not this plugin\'s' }));
    expect(row?.usedBy[0]?.known).toBe('unlisted');
  });
});

describe('rowsOf: a connection\'s damaged record of bindings', () => {
  it('names the connection whose record fails authentication, when the page asked each connection, and says so of the rest as unnamed', () => {
    const damagedRecord = { connection: '', slot: '', credential: '', exists: false, status: '', damaged: true };
    const rows = rowsOf(plugin([credential({ id: 'a' })], [damagedRecord, damagedRecord], { damaged: ['sandbox'] }), names({ 'atlas/sandbox': 'Sandbox' }));
    expect(rows.map((row) => [row.form, row.usedBy.map((use) => use.name), row.face.word])).toEqual([['credential', [], 'Ready'], ['record', ['Sandbox'], 'Damaged'], ['record', [], 'Damaged']]);
    expect(rows[1]?.note).toBe('The record failed authentication.');
    expect(rows[2]?.note).toBe('Its connection is not known.');
    expect(new Set(rows.map((row) => row.key)).size).toBe(3);
  });
});

describe('rowsOfAll: the rows of every plugin', () => {
  const facts: PluginFacts[] = [
    plugin(
      [credential({ id: 'a', label: 'ci-token' }), credential({ id: 'b', label: 'Dev-login', status: 'needs-attention' }), issued('c', 'active'), credential({ id: 'e', status: 'damaged', kind: '', label: '' })],
      [binding('p', 'api', 'a'), binding('x', 'api', 'gone', { exists: false })],
    ),
    { ...plugin([credential({ id: 'a', label: 'registry key' })]), id: 'borealis', name: 'Borealis' },
  ];

  it('lists them by label as plain text, whatever the case, then by plugin: the order the list opens in', () => {
    expect(rowsOfAll(facts, names({ 'atlas/p': 'Production' })).map((row) => [row.pluginName, row.label])).toEqual([
      ['Atlas', 'c'], ['Atlas', 'ci-token'], ['Atlas', 'Damaged credential'], ['Atlas', 'Dev-login'], ['Atlas', 'Missing credential'], ['Borealis', 'registry key'],
    ]);
  });

  it('names an issued credential\'s issuer by the manifest\'s name of the plugin it is made by, where the page lists it', () => {
    const rows = rowsOfAll([plugin([issued('a', 'idle')]), { ...plugin([]), id: 'delta', name: 'Delta Vault' }], names({}));
    expect(rows.map((row) => row.issuerName)).toEqual(['Delta Vault']);
  });

  it('says a plugin whose credentials could not be read in a row of its own, in the host\'s line, and keeps the rows it had', () => {
    const failed: PluginFacts = { ...plugin([credential({ id: 'a', label: 'ci-token' })]), problem: { kind: 'timeout', text: 'The credential operation took too long. Try again.' } };
    const rows = rowsOfAll([failed], names({}));
    expect(rows.map((row) => row.form)).toEqual(['credential', 'problem']);
    expect(rows[0]).toMatchObject({ label: 'ci-token' });
    expect(rows[1]).toMatchObject({ form: 'problem', label: 'Couldn\'t read credentials', face: { role: 'error', word: 'Failed' }, note: 'The credential operation took too long. Try again.', attention: true, usedBy: [], pluginName: 'Atlas' });
  });
});
