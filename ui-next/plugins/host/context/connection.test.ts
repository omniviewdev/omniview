import { describe, expect, it } from 'vitest';
import type { TabRoute } from '../../../shell/core/tabs';
import type { CustomPageV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { acme } from '../../testing';
import type { ConnectionsState } from '../connections/store';
import { connectionOf, panelConnectionOf } from './contributions';
import { connection } from '../home/homeTesting';
import type { PluginEntry } from '../../loader/pluginStore';
import { connectionComing, sidebarScope } from '../pages/sidebarMount';
import { choiceOfList, pageConnection } from './connection';

// The resolver answers what three rules answered in three places, once for the page on screen: `readIn` is `panelConnectionOf`, `verified` is `sidebarScope`, `named` is `connectionOf`, and `connected` is the test the search's ranking made.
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
): ConnectionsState => ({ loaded: true, failed: false, connections, ...over });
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
    connected: true,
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
      expect(answer.named).toBe(connectionOf(route));
      expect(answer.readIn).toBe(panelConnectionOf(route, choiceOfList(known, route.plugin)));
      expect(answer.verified).toBe(
        entry?.phase === 'ready' && entry.id === route.plugin
          ? sidebarScope(entry, route, known)
          : undefined,
      );
      expect(answer.connected).toBe(connected);
    },
  );

  it('reads the only connection of a plugin whose list is read, and no other, as the panel does', () => {
    expect(pageConnection(scoped, page('acme', 'widgets'), list([north])).readIn).toBe('north');
    expect(
      pageConnection(scoped, page('acme', 'widgets'), list([north, south])).readIn,
    ).toBeUndefined();
    expect(
      pageConnection(scoped, page('acme', 'widgets'), list([north], { loaded: false })).readIn,
    ).toBeUndefined();
    expect(
      pageConnection(scoped, page('acme', 'widgets'), list([], { failed: true })).readIn,
    ).toBeUndefined();
    expect(
      pageConnection(scoped, page('acme', 'widgets'), list([connection('other', 'main', 'Main')]))
        .readIn,
    ).toBeUndefined();
  });

  it('proves nothing for an unscoped workspace but that it names no connection, and nothing for one that names one', () => {
    expect(pageConnection(unscoped, page('tools', 'board'), list([])).verified).toBeNull();
    expect(
      pageConnection(unscoped, page('tools', 'board', 'main'), list([])).verified,
    ).toBeUndefined();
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
});
