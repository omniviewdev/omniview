import { describe, expect, it } from 'vitest';
import type { HostConnection } from '../../../plugins/host/connections/types';
import { keyOf, productsOf, type Keeper } from '../model';
import type { Routes, Snapshot } from '../reader';
import { source, TYPED } from '../testing';
import type { CatalogSignal } from '../types';
import { cellOf, groupsOf, KINDS, kindsOf, settled } from './model';

const PROVIDER = {
  pluginId: 'alpha',
  name: 'Alpha',
  connections: [{ connection: 'default', name: 'Built in' }],
};
const KEEPER: Keeper = {
  target: { plugin: 'alpha', connection: 'default' },
  name: 'Built in',
  provider: PROVIDER,
  fixed: true,
  connected: false,
};
const MAIN = { key: 'main', keeper: KEEPER, form: TYPED, datasource: source('ds-1', 'Main') };
const PRODUCTS = productsOf(KEEPER, TYPED);
const [METRICS, LOGS] = KINDS;

const listed = (state: HostConnection['state'] = 'connected'): HostConnection => ({
  plugin: 'beta',
  key: 'b-1',
  name: 'East',
  state,
  reason: undefined,
});
const claim = (kind: string, plugin = 'beta', uid = ''): CatalogSignal => ({
  id: `${kind}.${plugin}`,
  display: kind,
  kind,
  provider: { pluginId: plugin, connectionId: plugin === 'beta' ? 'b-1' : 'default' },
  source: { datasourceUid: uid },
  alternatives: [],
});
const routes = (over: Partial<Routes> = {}): Routes => ({
  bindings: [],
  preferences: [],
  signals: [],
  fills: [],
  read: true,
  ...over,
});
const BOUND = {
  provider: { pluginId: 'alpha', connection: 'default' },
  datasource: 'ds-1',
  values: [],
};

function snapshot(of: Routes | undefined, over: Partial<Snapshot> = {}): Snapshot {
  return {
    phase: 'ready',
    providers: [PROVIDER, { pluginId: 'beta', name: 'Beta', connections: [] }],
    idle: [],
    kept: new Map([
      [
        keyOf(KEEPER.target),
        { keeper: KEEPER, kind: 'ready', form: TYPED, sources: [MAIN], droppedValues: 0 },
      ],
    ]),
    health: [],
    routes: new Map(of === undefined ? [] : [[keyOf({ plugin: 'beta', connection: 'b-1' }), of]]),
    ...over,
  };
}

const cell = (
  of: Routes | undefined,
  kind = METRICS,
  state?: HostConnection['state'],
  over?: Partial<Snapshot>,
) => {
  const at = snapshot(of, over);
  const [row] = groupsOf(at, [listed(state)])[0].rows;
  const { level, why, offers, from } = cellOf(at, PRODUCTS, row, kind);
  return { level, why, offers, from: from.map(({ name }) => name) };
};

describe('a place of Coverage', () => {
  it('names the source that is shared and gives the kind, and offers none of a kind it does not give', () => {
    expect(cell(routes({ bindings: [BOUND], fills: ['series'] }))).toMatchObject({
      level: 'from',
      from: ['Main'],
    });
    expect(cell(routes({ bindings: [BOUND], fills: ['series', 'logs'] }), LOGS)).toMatchObject({
      level: 'closed',
      offers: false,
      from: [],
    });
  });

  it('leaves out a shared source that the connection is read to take nothing of', () => {
    expect(cell(routes({ bindings: [BOUND], signals: [claim('series')] }))).toMatchObject({
      level: 'own',
      from: [],
    });
  });

  it("offers a source only where an installed type can fill what the connection's plugin would read", () => {
    expect(cell(routes({ fills: ['series'] }))).toMatchObject({ level: 'empty', offers: true });
    // The plugin reads no source: none is offered, though a type gives the kind.
    expect(cell(routes())).toMatchObject({ level: 'closed', offers: false });
    // It would read one, but no installed type gives the kind.
    expect(cell(routes({ fills: ['logs'] }), LOGS)).toMatchObject({
      level: 'closed',
      offers: false,
    });
  });

  it('says what the connection gives itself, and that it has no history where a source would add it', () => {
    expect(cell(routes({ signals: [claim('numeric')], fills: ['series'] }))).toMatchObject({
      level: 'current',
      offers: true,
    });
    // The history is lacking whether or not something installed could give it.
    expect(cell(routes({ signals: [claim('numeric')] }))).toMatchObject({
      level: 'current',
      offers: false,
    });
    expect(cell(routes({ signals: [claim('series')], fills: ['series'] }))).toMatchObject({
      level: 'own',
    });
  });

  it('never says of what it does not know that there is nothing', () => {
    expect(cell(routes({ read: false, fills: [] }))).toMatchObject({
      level: 'unknown',
      why: 'checking',
      offers: false,
    });
    expect(cell(undefined)).toMatchObject({ level: 'unknown', why: 'checking' });
    expect(cell(routes({ unread: 'Could not be read.' }))).toMatchObject({
      level: 'unknown',
      why: 'unread',
    });
    expect(cell(routes({ signals: [claim('series')] }), METRICS, 'disconnected')).toMatchObject({
      level: 'unknown',
      why: 'disconnected',
    });
    expect(
      cell(undefined, METRICS, 'connected', {
        providers: [PROVIDER],
        idle: [{ plugin: 'beta', name: 'Beta' }],
      }),
    ).toMatchObject({ level: 'unknown', why: 'unready' });
    // Something is shared whose source cannot be looked at.
    expect(
      cell(
        routes({
          bindings: [{ ...BOUND, provider: { pluginId: 'gamma', connection: 'g' } }],
          fills: ['series'],
        }),
      ),
    ).toMatchObject({ level: 'unknown', why: 'unread' });
    // A form that is not read may be of a type that fills it.
    expect(
      cell(routes({ fills: ['logs'] }), LOGS, 'connected', {
        kept: new Map([['x', { keeper: KEEPER, kind: 'loading', sources: [], droppedValues: 0 }]]),
      }),
    ).toMatchObject({ level: 'unknown', why: 'checking' });
  });

  it('says what the connection gives itself though something shared with it cannot be looked at, and still that it lacks history', () => {
    const shared = { ...BOUND, provider: { pluginId: 'gamma', connection: 'g' } };
    expect(
      cell(routes({ bindings: [shared], signals: [claim('series')], fills: ['series'] })),
    ).toMatchObject({ level: 'own' });
    expect(
      cell(routes({ bindings: [shared], signals: [claim('numeric')], fills: ['series'] })),
    ).toMatchObject({ level: 'current' });
  });

  it('keeps what is shared of a connection that is not connected', () => {
    expect(cell(routes({ bindings: [BOUND] }), METRICS, 'disconnected')).toMatchObject({
      level: 'from',
      from: ['Main'],
    });
  });
});

describe('the columns of Coverage', () => {
  it('are the kinds that an installed type gives or a connection has, and are known once one connection of each plugin answered', () => {
    const groups = groupsOf(snapshot(routes({ signals: [claim('logs')] })), [listed()]);
    expect(
      kindsOf(snapshot(routes({ signals: [claim('logs')] })), groups, PRODUCTS).map(
        ({ label }) => label,
      ),
    ).toEqual(['Metrics', 'Logs']);
    expect(settled(snapshot(routes({ read: false })), groups)).toBe(false);
    expect(settled(snapshot(routes()), groups)).toBe(true);
  });
});
