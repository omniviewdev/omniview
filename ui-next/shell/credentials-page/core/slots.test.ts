import { describe, expect, it } from 'vitest';
import type { SlotDeclaration } from './entry';
import { rowsOf } from './model';
import { bindingsOf, credentialsOf } from './read';
import { slotRowsOf, standingOf, type SlotRow } from './slots';
import type { ConnectionChoice, ConnectionName, ConnectionNames, PluginFacts } from './types';
import { CONNECTION_UNLISTED, SLOTS } from './words';

// The connection-first view: a row for each slot of each connection, bound or not. What is bound comes from the credential rows, and what is not is every slot a running plugin declares for a connection the window lists, so a slot that nothing is bound to
// is found, and a binding the credential list shows under its credential is found under its connection.

const connected: ConnectionName['face'] = { role: 'healthy', word: 'Connected' };

const LISTED: readonly ConnectionChoice[] = [
  { key: 'production', name: 'Production', connected: true },
  { key: 'staging', name: 'Staging', connected: false },
];

function names(listed: readonly ConnectionChoice[] = LISTED): ConnectionNames {
  return {
    loaded: true,
    find: (plugin, key) => {
      const choice =
        plugin === 'atlas' ? listed.find((candidate) => candidate.key === key) : undefined;
      return choice === undefined
        ? undefined
        : { name: choice.name, face: connected, connected: choice.connected };
    },
    of: (plugin) => (plugin === 'atlas' ? listed : []),
  };
}

const credential = (over: Record<string, unknown>): Record<string, unknown> => ({
  type: 'core.bearer/v1',
  label: over.id,
  created: '2026-12-01T09:30:00.000Z',
  updated: '2026-12-01T09:30:00.000Z',
  revision: 1,
  status: 'ready',
  kind: 'stored',
  ...over,
});
const binding = (
  connection: string,
  slot: string,
  credentialId: string,
  over: Record<string, unknown> = {},
): Record<string, unknown> => ({
  connection,
  slot,
  credential: credentialId,
  exists: true,
  status: 'ready',
  damaged: false,
  ...over,
});

function plugin(
  credentials: ReadonlyArray<Record<string, unknown>>,
  bindings: ReadonlyArray<Record<string, unknown>> = [],
  over: Partial<PluginFacts> = {},
): PluginFacts {
  return {
    id: 'atlas',
    name: 'Atlas',
    running: true,
    credentials: credentialsOf(credentials),
    bindings: bindingsOf(bindings),
    damaged: [],
    problem: undefined,
    ...over,
  };
}

const SLOT_DECLARATIONS: readonly SlotDeclaration[] = [
  { name: 'api', accepts: ['core.bearer/v1', 'core.basic/v1'], title: 'api', description: '' },
  { name: 'deploy', accepts: ['core.bearer/v1'], title: 'deploy', description: '' },
];
const OFFERING = [{ id: 'atlas', name: 'Atlas' }];

const slotsOf = (id: string): readonly SlotDeclaration[] =>
  id === 'atlas' ? SLOT_DECLARATIONS : [];
const connectionsOf = (id: string): readonly ConnectionChoice[] => (id === 'atlas' ? LISTED : []);

const rowsFor = (facts: PluginFacts, listed: ConnectionNames = names()) =>
  slotRowsOf(rowsOf(facts, listed), OFFERING, connectionsOf, slotsOf);
const summary = (rows: readonly SlotRow[]) =>
  rows.map((row) => `${row.name}/${row.slot}: ${row.label}`);

describe('slotRowsOf: a row for each slot of each connection', () => {
  it('lists every slot the plugin declares for every connection the window lists, by connection and slot, with what each is bound to and nothing for what is not', () => {
    const rows = rowsFor(
      plugin([credential({ id: 'a', label: 'ci-token' })], [binding('production', 'api', 'a')]),
    );
    expect(summary(rows)).toEqual([
      'Production/api: ci-token',
      'Production/deploy: Not bound',
      'Staging/api: Not bound',
      'Staging/deploy: Not bound',
    ]);
    expect(rows.map((row) => standingOf(row))).toEqual([
      'ready',
      'needs-binding',
      'needs-binding',
      'needs-binding',
    ]);
    const [bound, unbound] = rows;
    expect(bound).toMatchObject({
      plugin: 'atlas',
      pluginName: 'Atlas',
      running: true,
      connected: true,
      accepts: ['core.bearer/v1', 'core.basic/v1'],
      needsBinding: false,
      problem: false,
      face: { word: 'Ready' },
    });
    expect(bound?.bound?.id).toBe('a');
    expect(unbound).toMatchObject({
      connected: true,
      accepts: ['core.bearer/v1'],
      bound: undefined,
      needsBinding: true,
      problem: false,
      face: SLOTS.none.face,
    });
  });

  it("makes one row of a slot, whatever the credential rows say of it, and keeps each connection's key out of what it names the row by", () => {
    const rows = rowsFor(
      plugin(
        [credential({ id: 'a' }), credential({ id: 'b' })],
        [binding('production', 'api', 'a'), binding('staging', 'api', 'b')],
      ),
    );
    expect(rows.filter((row) => row.slot === 'api')).toHaveLength(2);
    expect(new Set(rows.map((row) => row.key)).size).toBe(rows.length);
    expect(rows.map((row) => row.name)).not.toContain('production');
  });

  it('says a problem where what is bound needs attention, is gone, cannot be read, or the host refused to start the connection on it', () => {
    const facts = plugin(
      [
        credential({ id: 'ok' }),
        credential({ id: 'sick', status: 'needs-attention' }),
        credential({ id: 'dead', status: 'unreadable', type: '', label: '', kind: '' }),
      ],
      [
        binding('production', 'api', 'ok'),
        binding('staging', 'api', 'sick'),
        binding('production', 'deploy', 'dead', { status: 'unreadable' }),
        binding('staging', 'deploy', 'gone', { exists: false, status: '' }),
      ],
    );
    const rows = rowsFor(facts);
    const standing = Object.fromEntries(
      rows.map((row) => [`${row.name}/${row.slot}`, standingOf(row)]),
    );
    expect(standing).toEqual({
      'Production/api': 'ready',
      'Production/deploy': 'problem',
      'Staging/api': 'problem',
      'Staging/deploy': 'problem',
    });
    expect(rows.find((row) => row.name === 'Staging' && row.slot === 'deploy')).toMatchObject({
      label: 'Missing credential',
      bound: { form: 'missing' },
    });
  });

  it("says what the host refused to start a connection on, in the page's words, and counts it a problem even where the credential is ready", () => {
    const listed: ConnectionNames = {
      ...names(),
      find: (id, key) =>
        id === 'atlas' && key === 'production'
          ? {
              name: 'Production',
              face: { role: 'error', word: 'Failed' },
              connected: false,
              code: 'CREDENTIAL_TARGET_MISMATCH',
            }
          : names().find(id, key),
    };
    const rows = rowsFor(
      plugin([credential({ id: 'a' })], [binding('production', 'api', 'a')]),
      listed,
    );
    const refused = rows.find((row) => row.name === 'Production' && row.slot === 'api');
    expect(refused?.refusal).toBeDefined();
    expect(refused?.problem).toBe(true);
    expect(refused && standingOf(refused)).toBe('problem');
  });

  it("lists a connection's damaged record of bindings with no slot and no types, and a binding of a connection the window does not list under its own words", () => {
    const facts = plugin([credential({ id: 'a' })], [binding('legacy', 'api', 'a')], {
      damaged: ['staging'],
    });
    const rows = rowsFor(facts);
    expect(rows.find((row) => row.slot === '' && row.name === 'Staging')).toMatchObject({
      accepts: [],
      needsBinding: false,
      problem: true,
      bound: { form: 'record' },
    });
    expect(rows.find((row) => row.name === CONNECTION_UNLISTED)).toMatchObject({
      slot: 'api',
      label: 'a',
      running: true,
      needsBinding: false,
    });
  });

  it('has no unbound row for a plugin that is not offered (it does not run, or its declarations are not known), only the rows of what is bound', () => {
    const facts = plugin([credential({ id: 'a' })], [binding('production', 'api', 'a')], {
      running: false,
    });
    const rows = slotRowsOf(rowsOf(facts, names()), [], connectionsOf, slotsOf);
    expect(summary(rows)).toEqual(['Production/api: a']);
    expect(rows[0]?.running).toBe(false);
    expect(
      slotRowsOf(
        rowsOf(plugin([credential({ id: 'a' })], [binding('production', 'api', 'a')]), names()),
        OFFERING,
        connectionsOf,
        () => [],
      ),
    ).toHaveLength(1);
  });

  it("is in the order the list opens in: the connection's name as plain text, then the plugin, then the slot, whatever the order of the lists", () => {
    const listed: readonly ConnectionChoice[] = [
      { key: 'z', name: 'zeta', connected: false },
      { key: 'a', name: 'Alpha', connected: false },
      { key: 'b', name: 'alpha', connected: false },
    ];
    const rows = slotRowsOf(
      [],
      OFFERING,
      () => listed,
      () => [
        { name: 'two', accepts: [], title: 'two', description: '' },
        { name: 'one', accepts: [], title: 'one', description: '' },
      ],
    );
    expect(summary(rows)).toEqual([
      'Alpha/one: Not bound',
      'Alpha/two: Not bound',
      'alpha/one: Not bound',
      'alpha/two: Not bound',
      'zeta/one: Not bound',
      'zeta/two: Not bound',
    ]);
  });
});
