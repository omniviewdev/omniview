import { describe, expect, it } from 'vitest';
import type { TabRoute } from '../../../shell/core/tabs';
import type { CustomPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { acme } from '../../testing';
import type { ConnectionsState } from '../../../shell/connections/types';
import { connectionOf } from './contributions';
import { connection } from '../home/homeTesting';
import type { PluginEntry } from '../../loader/pluginStore';
import { connectionComing, sidebarScope } from '../pages/sidebarMount';
import { choiceOfList, pageConnection, resolveConnection, sameResolved } from './connection';

// The resolver answers what three rules answered in three places, once for the page on screen: `readIn` is `connectionOf`, `verified` is `sidebarScope`, and `connected` is the test the search's ranking made.
// Each case below is compared with the rule it is named for, so a change to a rule that the resolver does not follow fails here.

const Body: CustomPageV1['Body'] = () => null;
const ready = (id: string, contribution = acme()): Extract<PluginEntry, { phase: 'ready' }> => ({
  id,
  name: id,
  phase: 'ready',
  generation: 'first',
  contribution,
});
const scoped = ready('acme');
const unscoped = ready(
  'tools',
  acme({
    pages: { board: { kind: 'custom', scope: 'plugin', title: 'Board', icon: 'box', Body } },
    home: 'board',
  }),
);
const north = connection('acme', 'north', 'North');
const south = connection('acme', 'south', 'South');
const list = (
  connections: ConnectionsState['connections'],
  over: Partial<Pick<ConnectionsState, 'loaded' | 'failed' | 'reading'>> = {},
): ConnectionsState => ({
  loaded: true,
  read: new Set(
    over.loaded === false || (over.failed === true && connections.length === 0)
      ? []
      : ['acme', 'other', 'tools', 'host'].filter((id) => over.reading?.includes(id) !== true),
  ),
  failed: false,
  connections,
  ...over,
});
const page = (plugin: string, contribution: string, connection?: string): TabRoute => ({
  plugin,
  contribution,
  params: connection === undefined ? {} : { connection },
});
const view = (connection?: string): TabRoute => ({
  kind: 'extension-view',
  plugin: 'acme',
  point: 'sidebar',
  offer: 'summary',
  connection,
});

type Row = {
  readonly name: string;
  readonly entry: PluginEntry | undefined;
  readonly route: TabRoute;
  readonly known: ConnectionsState | undefined;
  readonly connected: boolean;
};

const table: readonly Row[] = [
  {
    name: 'a route that names a connection of a list of two',
    entry: scoped,
    route: page('acme', 'widgets', 'north'),
    known: list([north, south]),
    connected: true,
  },
  {
    name: 'a route that names none, with one connection',
    entry: scoped,
    route: page('acme', 'widgets'),
    known: list([north]),
    connected: false,
  },
  {
    name: 'a route that names none, with two',
    entry: scoped,
    route: page('acme', 'widgets'),
    known: list([north, south]),
    connected: false,
  },
  {
    name: 'a route that names none, with none',
    entry: scoped,
    route: page('acme', 'widgets'),
    known: list([]),
    connected: false,
  },
  {
    name: 'a route that names a connection that is not listed',
    entry: scoped,
    route: page('acme', 'widgets', 'west'),
    known: list([north]),
    connected: false,
  },
  {
    name: 'a route that names a connection that is not connected',
    entry: scoped,
    route: page('acme', 'widgets', 'north'),
    known: list([connection('acme', 'north', 'North', 'disconnected')]),
    connected: false,
  },
  {
    name: 'a list that is not read yet',
    entry: scoped,
    route: page('acme', 'widgets', 'north'),
    known: list([], { loaded: false }),
    connected: true,
  },
  {
    name: 'a list that is not read yet and a route that names none',
    entry: scoped,
    route: page('acme', 'widgets'),
    known: list([], { loaded: false }),
    connected: false,
  },
  {
    name: 'a plugin the host is still reading, and a route that names a connection',
    entry: scoped,
    route: page('acme', 'widgets', 'north'),
    known: list([], { reading: ['acme'] }),
    connected: true,
  },
  {
    name: 'a list whose first read failed',
    entry: scoped,
    route: page('acme', 'widgets', 'north'),
    known: list([], { failed: true }),
    connected: false,
  },
  {
    name: 'a list that failed after one that worked',
    entry: scoped,
    route: page('acme', 'widgets', 'north'),
    known: list([north], { failed: true }),
    connected: true,
  },
  {
    name: 'a window with no connection data',
    entry: scoped,
    route: page('acme', 'widgets', 'north'),
    known: undefined,
    connected: true,
  },
  {
    name: 'a connection that is busy',
    entry: scoped,
    route: page('acme', 'widgets', 'north'),
    known: list([connection('acme', 'north', 'North', 'connected', { busy: 'checking' })]),
    connected: true,
  },
  {
    name: 'an unscoped workspace',
    entry: unscoped,
    route: page('tools', 'board'),
    known: list([connection('tools', 'main', 'Main')]),
    connected: false,
  },
  {
    name: 'a page of no connection with one connection to read it in',
    entry: ready(
      'acme',
      acme({
        pages: {
          board: { kind: 'custom', scope: 'plugin', title: 'Board', icon: 'box', Body },
          ...acme().pages,
        },
        home: 'board',
      }),
    ),
    route: page('acme', 'board'),
    known: list([north]),
    connected: false,
  },
  {
    name: 'an extension view that names a connection',
    entry: scoped,
    route: view('north'),
    known: list([north, south]),
    connected: true,
  },
  {
    name: 'an extension view that names none',
    entry: scoped,
    route: view(),
    known: list([north]),
    connected: false,
  },
  {
    name: 'an extension view of a connection that is busy',
    entry: scoped,
    route: view('north'),
    known: list([connection('acme', 'north', 'North', 'connected', { busy: 'checking' })]),
    connected: false,
  },
  {
    name: 'a page of a plugin that is not ready',
    entry: { id: 'acme', name: 'Acme', phase: 'loading' },
    route: page('acme', 'widgets', 'north'),
    known: list([north]),
    connected: false,
  },
  {
    name: 'a page of a plugin the window does not hold',
    entry: undefined,
    route: page('acme', 'widgets', 'north'),
    known: list([north]),
    connected: false,
  },
  {
    name: 'a page of the host that names a connection',
    entry: undefined,
    route: page('host', 'graph', 'north'),
    known: list([north]),
    connected: false,
  },
];

describe('pageConnection', () => {
  it.each(table)(
    'answers what the three rules answer, for $name',
    ({ entry, route, known, connected }) => {
      const answer = pageConnection(entry, route, known);
      expect(answer.readIn).toBe(connectionOf(route));
      expect(answer.verified).toBe(
        entry?.phase === 'ready' && entry.id === route.plugin
          ? sidebarScope(entry, route, known)
          : undefined,
      );
      expect(answer.connected).toBe(connected);
    },
  );

  it('reads no connection that its route does not name, also with only one', () => {
    expect(pageConnection(scoped, page('acme', 'widgets'), list([north])).readIn).toBeUndefined();
  });

  it('proves nothing for an unscoped workspace but that it names no connection, and nothing for one that names one', () => {
    expect(pageConnection(unscoped, page('tools', 'board'), list([])).verified).toBeNull();
    expect(
      pageConnection(unscoped, page('tools', 'board', 'main'), list([])).verified,
    ).toBeUndefined();
  });
});

describe('resolveConnection', () => {
  const board: CustomPageV1 = {
    kind: 'custom',
    scope: 'plugin',
    title: 'Board',
    icon: 'box',
    Body,
  };
  const none = list([]);
  const unsaid = { ...list([connection('other', 'main', 'Main')]), read: new Set(['other']) };

  it.each([
    [
      'names a listed connection',
      page('acme', 'widgets', 'north'),
      list([north, south]),
      { kind: 'listed', key: 'north' },
    ],
    [
      'names one of a list that a later read could not renew',
      page('acme', 'widgets', 'north'),
      list([north], { failed: true }),
      { kind: 'listed', key: 'north' },
    ],
    [
      'names one that is not listed, beside others',
      page('acme', 'widgets', 'west'),
      list([north]),
      { kind: 'gone', key: 'west', others: true },
    ],
    [
      'names one that is not listed, and a later read failed',
      page('acme', 'widgets', 'west'),
      list([north], { failed: true }),
      { kind: 'gone', key: 'west', others: true },
    ],
    [
      'names one where none is listed',
      page('acme', 'widgets', 'west'),
      none,
      { kind: 'gone', key: 'west', others: false },
    ],
    [
      'names one before the list is read',
      page('acme', 'widgets', 'west'),
      list([], { loaded: false }),
      { kind: 'reading', key: 'west' },
    ],
    [
      'names one, and the first read failed',
      page('acme', 'widgets', 'west'),
      list([], { failed: true }),
      { kind: 'reading', key: 'west' },
    ],
    [
      'names one of a plugin that the host said nothing of',
      page('acme', 'widgets', 'west'),
      unsaid,
      { kind: 'reading', key: 'west' },
    ],
    [
      'names one in a window with no connection data',
      page('acme', 'widgets', 'west'),
      undefined,
      { kind: 'reading', key: 'west' },
    ],
    [
      'names none, with one',
      page('acme', 'widgets'),
      list([north, connection('other', 'main', 'Main')]),
      { kind: 'unchosen' },
    ],
    [
      'names none, with several',
      page('acme', 'widgets'),
      list([north, south]),
      { kind: 'unchosen' },
    ],
    [
      'names one of a plugin whose first list the host is at',
      page('acme', 'widgets', 'west'),
      list([], { reading: ['acme'] }),
      { kind: 'reading', key: 'west', coming: true },
    ],
    ['names none, with none', page('acme', 'widgets'), none, { kind: 'none' }],
    [
      'is a view that names one that is not listed',
      view('west'),
      list([north]),
      { kind: 'gone', key: 'west', others: true },
    ],
    ['is a view that names none, which takes no other', view(), list([north]), { kind: 'none' }],
  ] as const)('answers for a route that %s', (_name, route, known, answer) => {
    expect(resolveConnection(route, undefined, known)).toEqual(answer);
  });

  it('is none for a page that is read in none, whatever its route names', () => {
    expect(resolveConnection(page('acme', 'board', 'west'), board, list([north]))).toEqual({
      kind: 'none',
    });
  });

  it('never answers with a connection that the route does not name, nor calls one gone that the host lists or said nothing of', () => {
    const subsets = [[], [north], [south], [north, south]];
    for (const known of [
      undefined,
      unsaid,
      ...subsets.flatMap((rows) => [false, true].map((failed) => list(rows, { failed }))),
    ]) {
      for (const key of ['north', 'south', 'west']) {
        const answer = resolveConnection(page('acme', 'widgets', key), undefined, known);
        const said = known?.read.has('acme') === true;
        expect(answer.key).toBe(key);
        expect(answer.kind).toBe(
          !said
            ? 'reading'
            : known.connections.some((row) => row.plugin === 'acme' && row.key === key)
              ? 'listed'
              : 'gone',
        );
      }
    }
  });

  it('is the same answer while it says the same', () => {
    const west = page('acme', 'widgets', 'west');
    expect(
      sameResolved(
        resolveConnection(west, undefined, none),
        resolveConnection(west, undefined, none),
      ),
    ).toBe(true);
    expect(
      sameResolved(
        resolveConnection(west, undefined, none),
        resolveConnection(west, undefined, list([north])),
      ),
    ).toBe(false);
  });
});

it('has not read the list of a plugin the host is still reading, and has read that of every other', () => {
  const known = list([connection('other', 'east', 'East')], { reading: ['acme'] });
  expect(choiceOfList(known, 'acme')).toEqual({ state: 'unread', keys: [] });
  expect(choiceOfList(known, 'other')).toEqual({ state: 'ready', keys: ['east'] });
});

it('counts a connection of a plugin the host is still reading as coming, not as gone', () => {
  const route = {
    kind: 'extension-view',
    plugin: 'acme',
    point: 'sidebar',
    offer: 'summary',
    connection: 'north',
  } as const;
  expect(connectionComing(route, list([], { reading: ['acme'] }))).toBe(true);
  expect(connectionComing(route, list([]))).toBe(false);
  // The host gave up on the first list: it has none, and is at none.
  expect(connectionComing(route, { ...list([]), read: new Set(['other']) })).toBe(false);
});
