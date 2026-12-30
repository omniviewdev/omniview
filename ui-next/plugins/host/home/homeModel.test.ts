import { describe, expect, it } from 'vitest';
import type { LoadFailure } from '../../loader/failure';
import { asOfWords } from './asOf';
import type { HostConnection } from '../../../shell/connections/types';
import { homeEntriesOf, homeIdOf, homeModelOf, rowKeeper } from './homeModel';
import { connection, readyEntry, saidOf } from './homeTesting';
import type { SaidHome, SaidLast } from '../../../shell/organization/types';
import type { PluginEntry } from '../../loader/pluginStore';

// What Home draws (homeModel.ts): the blocks of the host, joined with the connections that the window holds. Nothing here draws or reads a store.

const acme = readyEntry('acme', 'Acme', { order: 1, icon: 'layers', accent: 'green' });
const beta = readyEntry('beta', 'Beta', { order: 2, icon: 'box' });
const NOW = new Date(2026, 11, 27, 12, 0);
const live = (
  connections: readonly HostConnection[],
  read = connections.map(({ plugin }) => plugin),
) => ({ connections, read: new Set(read), failed: false });
const names = (rows: ReadonlyArray<{ readonly name: string }>): string[] =>
  rows.map((row) => row.name);
const modelOf = (
  entries: readonly PluginEntry[],
  connections: readonly HostConnection[],
  said?: SaidHome,
) => homeModelOf(entries, live(connections), said, undefined, NOW);

describe('the rows', () => {
  it("say a connection as a person reads it: its name, the plugin's secondary text, its state in the host's word and role and the reason it failed, whether a start is under way, and the plugin's glyph and colour", () => {
    const { groups } = modelOf(
      [acme, beta],
      [
        connection('acme', 'k1', 'staging', 'connected', { detail: 'managed · north-1' }),
        connection('acme', 'k2', 'edge', 'unreachable', { reason: 'The server did not answer' }),
        connection('acme', 'k3', 'sandbox', 'connecting'),
        connection('beta', 'k4', 'other', 'disconnected'),
      ],
    );

    const [first, second] = groups;
    expect(first?.rows[0]).toMatchObject({
      plugin: 'acme',
      key: 'k1',
      name: 'staging',
      detail: 'managed · north-1',
      identity: { visual: 'conn:acme/k1', name: 'staging' },
      role: 'healthy',
      word: 'Connected',
      busy: false,
    });
    expect(first?.rows[1]).toMatchObject({
      key: 'k2',
      role: 'error',
      word: 'Not responding',
      reason: 'The server did not answer',
      busy: false,
    });
    expect(first?.rows[2]).toMatchObject({
      key: 'k3',
      role: 'progress',
      word: 'Connecting…',
      busy: true,
    });
    // A plugin that declares no colour gets the neutral tile.
    expect(second?.rows[0]).toMatchObject({ plugin: 'beta', word: 'Disconnected' });
  });

  it('wear what a person said a connection means, and its tile is the one of its plugin and key', () => {
    const connections = [connection('acme', 'a', 'a'), connection('acme', 'b', 'b')];
    const { groups } = modelOf(
      [acme],
      connections,
      saidOf(connections, {
        rows: { 'acme/a': { word: 'Production', production: true }, 'acme/b': { unread: true } },
      }),
    );

    expect(groups[0]?.rows[0]).toMatchObject({
      environment: { word: 'Production', production: true },
      app: 'Acme',
      identity: { visual: 'conn:acme/a', name: 'a' },
    });
    expect(groups[0]?.rows[1]?.environment).toEqual({ word: 'Not known here', doubt: 'unread' });
  });

  it('stand under what is not known until the host has told of them, and never under what nobody set', () => {
    const connections = [connection('acme', 'a', 'a'), connection('acme', 'b', 'b')];
    const { sorted, untold } = modelOf([acme], connections, {
      ...saidOf([connections[0]]),
      offers: ['environment'],
      headings: [{ id: 'environment/unset', by: 'environment', rest: 'unset', rows: [0] }],
    });
    expect(sorted.map((one) => [one.name, names(one.rows)])).toEqual([
      ['Not set', ['a']],
      ['Not known', ['b']],
    ]);
    expect([...untold]).toEqual([homeIdOf('acme', 'b')]);
  });

  it('are drawn before the window holds them, as the host knew them last, and cannot be opened', () => {
    const connections = [connection('acme', 'a', 'a')];
    const said = saidOf(connections, {
      favourites: [['acme', 'a']],
      rows: { 'acme/a': { place: 'starting', asOf: new Date(2026, 11, 26, 18, 4).toISOString() } },
    });
    const waiting: PluginEntry = { id: 'acme', name: 'Acme', phase: 'loading' };

    const model = homeModelOf([waiting], live([]), said, undefined, NOW);
    expect(model.favourites.rows[0]).toMatchObject({
      name: 'a',
      detail: 'As of yesterday 18:04',
      word: 'Acme is starting',
      closed: true,
    });
    expect(model.groups[0]?.rows[0]).toBe(model.favourites.rows[0]);
    // The window has not heard of any plugin yet: the host says its name.
    expect(homeModelOf([], live([]), said, undefined, NOW).groups[0]).toMatchObject({
      label: 'acme',
    });
  });

  it('say where the host says that they stand, with the age, and nothing of what the window read before', () => {
    const connections = [connection('acme', 'a', 'a', 'connected', { detail: 'north-1' })];
    const word = (place: SaidHome['rows'][number]['place'], current = true) => {
      const [row] = homeModelOf(
        [acme],
        live(connections),
        saidOf(connections, {
          rows: { 'acme/a': { place, asOf: new Date(2026, 11, 26, 18, 4).toISOString() } },
        }),
        undefined,
        NOW,
        current,
      ).groups[0].rows;
      return [row.role, row.word, row.detail, row.closed === true, row.removable === true];
    };

    const age = 'As of yesterday 18:04';
    expect(word('listed')).toEqual(['healthy', 'Connected', 'north-1', false, false]);
    expect(word('starting')).toEqual(['progress', 'Acme is starting', age, true, false]);
    expect(word('notStarted')).toEqual(['stopped', 'Acme is not started', age, true, false]);
    expect(word('reading')).toEqual(['progress', 'Reading', age, true, false]);
    expect(word('unreadable')).toEqual(['error', 'Could not be read', age, true, false]);
    expect(word('turnedOff')).toEqual(['stopped', 'Acme is turned off', age, true, false]);
    expect(word('notListed')).toEqual(['info', 'Not listed now', age, true, true]);
    expect(word('appMissing')).toEqual(['info', 'App not installed', age, true, true]);
    // The host no longer tells what changes: what it said last closes nothing that the window reads.
    expect(word('turnedOff', false)).toEqual(['healthy', 'Connected', 'north-1', false, false]);
  });

  it('of an app whose list could not be read say so, and leave the others as they are', () => {
    const connections = [connection('acme', 'a', 'a'), connection('beta', 'b', 'b')];
    const { groups } = homeModelOf(
      [acme, beta],
      { connections: [connections[1]], read: new Set(['beta']), failed: true },
      saidOf(connections),
      undefined,
      NOW,
    );

    expect(groups.map((group) => group.rows.map((row) => [row.word, row.closed === true]))).toEqual(
      [[['Could not be read', true]], [['Connected', false]]],
    );
  });

  it('tell two of one name apart, also where neither is listed, and keep the name for copying', () => {
    const connections = [
      connection('acme', 'k1', 'prod'),
      connection('acme', 'k2', 'prod'),
      connection('acme', 'k3', 'prod'),
      connection('acme', 'k4', 'other'),
    ];
    const said = saidOf(connections, {
      rows: {
        'acme/k1': { place: 'notListed' },
        'acme/k2': { place: 'notListed' },
        'acme/k4': { place: 'notListed' },
      },
    });
    const rows = modelOf([acme], [connections[2]], said).groups[0].rows;

    expect(new Set(names(rows)).size).toBe(4);
    expect(rows[0]).toMatchObject({ given: 'prod' });
    expect(rows[0].name).toMatch(/^prod \([\da-f]{4}\)$/);
    expect(names(rows).slice(2)).toEqual(['prod', 'other']);
    expect(rows[3]).not.toHaveProperty('given');
  });

  it('are called as their tabs call them, also once they are gone from the list', () => {
    const connections = [connection('acme', 'k1', 'prod'), connection('acme', 'k2', 'prod')];
    const said = saidOf(connections, { rows: { 'acme/k1': { place: 'notListed' } } });
    const gone = [
      { plugin: 'acme', key: 'k1', name: 'prod', detail: 'north-1', label: 'prod (north-1)' },
    ];
    const { groups } = homeModelOf(
      [acme],
      { ...live([{ ...connections[1], label: 'prod (south-1)' }]), gone },
      said,
      undefined,
      NOW,
    );

    expect(names(groups[0].rows)).toEqual(['prod (north-1)', 'prod (south-1)']);
    expect(groups[0].rows.map((row) => row.given)).toEqual(['prod', 'prod']);
  });

  it('say of a start that waits for a login that alone, and not why the one before failed', () => {
    const waits = connection('acme', 'a', 'a', 'failed', {
      reason: 'The server did not answer.',
      loggingIn: true,
      face: { role: 'progress', word: 'Logging in' },
    });
    const [row] = modelOf([acme], [waits], saidOf([waits])).groups[0].rows;

    expect(row).toMatchObject({ word: 'Logging in', reason: undefined });
  });

  it('say why a start that waits for a login was not cancelled', () => {
    const waits = connection('acme', 'a', 'a', 'connecting', {
      reason: 'The connection was not cancelled.',
      busy: 'connecting',
      loggingIn: true,
      face: { role: 'progress', word: 'Logging in' },
    });
    const [row] = modelOf([acme], [waits], saidOf([waits])).groups[0].rows;

    expect(row).toMatchObject({ word: 'Logging in', reason: 'The connection was not cancelled.' });
  });

  it('say that the word was said of another system', () => {
    const connections = [connection('acme', 'a', 'a', 'connected', { detail: 'north-1' })];
    const [row] = modelOf(
      [acme],
      connections,
      saidOf(connections, { rows: { 'acme/a': { word: 'Production', doubt: 'replaced' } } }),
    ).groups[0].rows;

    expect(row).toMatchObject({
      environment: { word: 'Production', doubt: 'replaced' },
      detail: 'north-1 · Production: set before this connection was replaced',
    });
    const [other] = modelOf(
      [acme],
      connections,
      saidOf(connections, { rows: { 'acme/a': { word: 'Production', doubt: 'unconfirmed' } } }),
    ).groups[0].rows;
    expect(other).toMatchObject({
      environment: { doubt: 'unconfirmed' },
      detail: 'north-1 · Production: not confirmed since this connection changed',
    });
  });

  it('cannot be opened while the interface of their plugin is not there, and say why', () => {
    const failure: LoadFailure = {
      kind: 'missing',
      message: "The plugin's interface could not be read.",
    };
    const { groups } = modelOf(
      [{ id: 'delta', name: 'Delta', phase: 'failed', failure }],
      [connection('delta', 'd', 'd')],
    );

    expect(groups[0]?.rows[0]).toMatchObject({
      word: 'Delta: did not load',
      role: 'stopped',
      closed: true,
    });
  });

  it('say of one that is gone that it is not listed now, and of a plugin that is not installed that it is not', () => {
    const connections = [
      connection('acme', 'old', 'old'),
      connection('acme', 'left', 'left'),
      connection('gone', 'x', 'x'),
    ];
    const said = saidOf(connections, {
      favourites: [
        ['acme', 'old'],
        ['acme', 'left'],
        ['gone', 'x'],
      ],
      rows: { 'acme/old': { place: 'notListed' }, 'gone/x': { place: 'appMissing' } },
    });

    // The window has read a list without `left`, which the host lists: the window is behind, and `left` is not gone.
    const model = homeModelOf([acme], live([], ['acme']), said, undefined, NOW);
    expect(model.favourites.rows.map((row) => row.word)).toEqual([
      'Not listed now',
      'Reading',
      'App not installed',
    ]);
    expect(model.missed).toBe(true);
    expect(modelOf([acme], [connections[1]], saidOf([connections[1]])).missed).toBe(false);
    // Another mark than that of a connection that is not connected.
    expect(model.favourites.rows.map((row) => row.role)).toEqual(['info', 'progress', 'info']);
    expect(
      model.groups.find((group) => group.plugin === 'acme')?.rows.map((row) => row.name),
    ).toEqual(['old', 'left']);
  });
});

describe('the blocks', () => {
  const connections = [
    connection('beta', 'b1', 'sandbox'),
    connection('acme', 'a2', 'two'),
    connection('acme', 'a1', 'one'),
  ];

  it("are the host's, in its order, and a connection is one object wherever it stands", () => {
    const model = modelOf(
      [acme, beta],
      connections,
      saidOf(connections, {
        favourites: [
          ['acme', 'a1'],
          ['beta', 'b1'],
        ],
        recents: [
          ['acme', 'a2'],
          ['acme', 'a1'],
        ],
        folders: [
          {
            key: 'f',
            name: 'Europe',
            colour: 'red',
            icon: 'globe',
            keeper: 'acme',
            count: 4,
            rule: 'unreadable',
            unlisted: 2,
            of: [['acme', 'a1']],
          },
        ],
      }),
    );

    expect(names(model.favourites.rows)).toEqual(['one', 'sandbox']);
    expect(names(model.recent)).toEqual(['two', 'one']);
    expect(model.folders).toMatchObject([
      {
        name: 'Europe',
        colour: 'red',
        icon: 'globe',
        count: 4,
        note: "Its rule can't be read here, so it adds no connections.",
        unlisted: 2,
      },
    ]);
    expect(model.folders[0]?.rows[0]).toBe(model.favourites.rows[0]);
    expect(model.groups.map((group) => [group.label, names(group.rows)])).toEqual([
      ['Acme', ['two', 'one']],
      ['Beta', ['sandbox']],
    ]);
    expect(model.rows.size).toBe(3);
  });

  it('have every connection under its plugin in the order of the rail, those too that the host has not told of', () => {
    const { groups } = modelOf(
      [beta, acme, readyEntry('quiet', 'Quiet', { order: 3 })],
      [...connections, connection('acme', 'new', 'new')],
      saidOf(connections),
    );

    expect(groups.map((group) => [group.label, group.named, names(group.rows)])).toEqual([
      ['Acme', true, ['two', 'one', 'new']],
      ['Beta', true, ['sandbox']],
    ]);
    expect(modelOf([acme], [connections[1]]).groups.map((group) => group.named)).toEqual([false]);
  });

  it('say what could not be read of what a plugin keeps', () => {
    const { notes } = modelOf(
      [acme],
      [],
      saidOf([], {
        unread: [
          { plugin: 'acme', kind: 'folders', count: 1 },
          { plugin: 'acme', kind: 'favourites' },
        ],
      }),
    );

    expect(notes).toEqual([
      "Acme: 1 saved folder can't be read here.",
      "Acme: The favorites can't be read here.",
    ]);
  });
});

describe('the identity of a record', () => {
  it("is its plugin and its key together: two plugins' connections with the same key are two records, and keys that run into the plugin's id are not mistaken for it", () => {
    expect(homeIdOf('acme', 'north')).not.toBe(homeIdOf('beta', 'north'));
    expect(homeIdOf('a', 'b/c')).not.toBe(homeIdOf('a/b', 'c'));
    expect(homeIdOf('a', 'b\u0000c')).not.toBe(homeIdOf('a\u0000b', 'c'));
    const { rows } = modelOf(
      [acme, beta],
      [connection('acme', 'same', 'north'), connection('beta', 'same', 'north')],
    );
    expect([...rows.keys()]).toEqual([homeIdOf('acme', 'same'), homeIdOf('beta', 'same')]);
  });
});

describe('what a change keeps', () => {
  it('is every row of which nothing that is drawn changed: one card that changes is one other row', () => {
    const connections = [
      connection('acme', 'a1', 'staging'),
      connection('acme', 'a2', 'production'),
      connection('beta', 'b1', 'sandbox'),
    ];
    const keep = rowKeeper();
    const drawn = (said: SaidHome) =>
      homeModelOf([acme, beta], live([...connections]), said, keep, NOW).groups.flatMap(
        (group) => group.rows,
      );

    const before = drawn(saidOf(connections));
    const after = drawn(saidOf(connections, { rows: { 'acme/a2': { word: 'Production' } } }));
    expect(after.map((row, at) => row === before[at])).toEqual([true, false, true]);
    expect(after[1]).toMatchObject({ environment: { word: 'Production' } });
    const again = drawn(saidOf(connections, { rows: { 'acme/a2': { word: 'Production' } } }));
    expect(again[1], 'the same is said again').toBe(after[1]);
    // And back: what is no longer said is no longer drawn.
    expect(drawn(saidOf(connections))[1]).not.toHaveProperty('mark');
  });
});

describe('when something was last so', () => {
  it('is said by the day', () => {
    const said = (at: Date | undefined) => asOfWords(at?.toISOString(), NOW);

    expect(said(new Date(2026, 11, 27, 9, 5))).toBe('today 09:05');
    expect(said(new Date(2026, 11, 26, 23, 59))).toBe('yesterday 23:59');
    expect(said(new Date(2026, 11, 20, 10, 0))).toBe('2026-12-20');
    expect(said(undefined)).toBeUndefined();
  });
});

describe('a member of a folder that nobody can name', () => {
  it('is a row that says its app and the code of its key, and is taken out like any other', () => {
    const said = saidOf([connection('acme', 'k1', ''), connection('zeta', 'secret/k2', '')], {
      rows: { 'acme/k1': { place: 'notListed' }, 'zeta/secret/k2': { place: 'appMissing' } },
      folders: [
        {
          key: 'g',
          name: 'Lab',
          of: [
            ['acme', 'k1'],
            ['zeta', 'secret/k2'],
          ],
        },
      ],
    });
    const { folders } = modelOf([acme], [], { ...said, apps: [] });
    const [first, second] = folders[0].rows;
    expect(first).toMatchObject({ plugin: 'acme', key: 'k1', app: 'Acme', word: 'Not listed now' });
    expect(first.name).toMatch(/^Unnamed connection \([0-9a-f]{4}\)$/);
    expect(second).toMatchObject({ app: 'zeta', word: 'App not installed' });
    expect(second.name).toMatch(/^Unnamed connection \([0-9a-f]{4}\)$/);
    expect(second.name).not.toBe(first.name);
    expect(second).not.toHaveProperty('given');
  });
});

describe('what the next undo takes back', () => {
  const words = (last: SaidLast) => modelOf([acme], [], { ...saidOf([]), last }).undo?.label;
  it.each<[Partial<SaidLast>, string]>([
    [{ verb: 'added', count: 4, name: 'Pay' }, 'Undo "Added 4 to Pay"'],
    [{ verb: 'added', count: 1, name: 'Pay', called: 'prod' }, 'Undo "Added prod to Pay"'],
    [{ verb: 'removed', count: 1, name: 'Lab' }, 'Undo "Removed 1 from Lab"'],
    [{ verb: 'created', name: 'Lab' }, 'Undo "Created Lab"'],
    [{ verb: 'renamed', name: 'Lab' }, 'Undo "Renamed Lab"'],
    [{ verb: 'changed', name: 'Lab' }, 'Undo "Changed Lab"'],
    [{ verb: 'moved', name: 'Lab' }, 'Undo "Moved Lab"'],
    [{ verb: 'deleted', count: 1, name: 'Lab' }, 'Undo "Deleted Lab"'],
    [{ verb: 'details', count: 1, called: 'prod' }, 'Undo "Changed details of prod"'],
    [{ verb: 'details', count: 3 }, 'Undo "Changed details of 3 connections"'],
    [{ verb: 'favourite', count: 1, called: 'prod' }, 'Undo "Added prod to favorites"'],
    [{ verb: 'unfavourite', count: 1, called: 'prod' }, 'Undo "Removed prod from favorites"'],
    [{}, 'Undo last change'],
    [{ verb: 'refiled', count: 3, name: 'Lab' }, 'Undo "Moved 3 to Lab"'],
    [{ verb: 'details', count: 1 }, 'Undo last change'],
  ])('is said of %j', (last, label) => {
    expect(words({ revision: 1, ...last })).toBe(label);
  });

  it('is nothing when the host names nothing', () => {
    expect(modelOf([acme], [], saidOf([])).undo).toBeUndefined();
  });
});

describe('the plugins Home offers', () => {
  it('lists the plugins that contribute first, in the order of the rail, and the others after them by name, with the word that says why they cannot open to their page', () => {
    const loading: PluginEntry = { id: 'zeta', name: 'Zeta', phase: 'loading' };
    const failure: LoadFailure = {
      kind: 'missing',
      message: "The plugin's interface could not be read.",
    };
    const failed: PluginEntry = { id: 'delta', name: 'Delta', phase: 'failed', failure };

    expect(
      homeEntriesOf([loading, beta, failed, acme]).map((entry) => [
        entry.id,
        entry.label,
        entry.state,
      ]),
    ).toEqual([
      ['acme', 'Acme', undefined],
      ['beta', 'Beta', undefined],
      ['delta', 'Delta', 'Did not load'],
      ['zeta', 'Zeta', 'Loading'],
    ]);
  });

  it("gives a plugin that contributes its own glyph and colour, and the others the host's glyph and none", () => {
    const [first, second] = homeEntriesOf([acme, { id: 'zeta', name: 'Zeta', phase: 'loading' }]);

    expect(first).toMatchObject({ icon: 'layers', tone: 'green' });
    expect(second).toMatchObject({ icon: 'package', tone: 'neutral' });
  });

  it("draws a plugin that has not loaded by the glyph of its category, and the host's generic one when it names none", () => {
    const [categorised, plain] = homeEntriesOf([
      { id: 'vault', name: 'Vault', phase: 'loading', categoryGlyph: 'key-round' },
      { id: 'zeta', name: 'Zeta', phase: 'loading' },
    ]);
    expect(categorised).toMatchObject({ id: 'vault', icon: 'key-round' });
    expect(plain).toMatchObject({ id: 'zeta', icon: 'package' });
  });

  it('says the brand a plugin is the product of, whether it contributes or is still loading, and none for the rest', () => {
    const [ready, plain, waiting] = homeEntriesOf([
      { ...acme, brand: 'postgresql' },
      { id: 'zeta', name: 'Zeta', phase: 'loading', brand: 'postgresql' },
      beta,
    ]);

    expect(ready).toMatchObject({ id: 'acme', brand: 'postgresql' });
    expect(plain).toMatchObject({ id: 'beta' });
    expect(plain).not.toHaveProperty('brand');
    expect(waiting).toMatchObject({ id: 'zeta', brand: 'postgresql' });
  });
});
