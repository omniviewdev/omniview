import { describe, expect, it, vi } from 'vitest';
import { admit } from '../../contract/admit';
import type { ScopeSelectionV1 } from '../../contract/v1';
import { itemsOf } from './connection-pages';
import { contributionV1 } from './entry-scopes';
import { scopedFrame, zoneItemsOf, ZONE_OF, ZONES } from './scope-pages';

// The build writes the rail entry into the bundle (`define`, build.mjs) and the bundle's module reads it when it is evaluated: a test says what the build would, before the imports above are.
vi.hoisted(() => {
  Reflect.set(globalThis, 'FIXTURE_RAIL', { label: 'Seam Connections', order: 30 });
});

// The scope fixture (SC1, `writeConnectionsPlugin(…, { scopes: true })`): the connections plugin with ONE dimension, zones, whose face is placed on its list of items, and whose rows depend on what the host tells the page (`context.scope`). The backend lists
// no zone (`../connections-process` implements no `ScopeValues`), so the picker of the face takes a typed name, and the zone of each item is the page's own data.

const names = (scope: readonly ScopeSelectionV1[] | undefined, connection = 'north'): string[] => zoneItemsOf(itemsOf(connection), scope).map((row) => row.name);
const chosen = (...values: string[]): readonly ScopeSelectionV1[] => [{ dimension: 'zone', match: 'oneOf', values }];

describe('the scope fixture', () => {
  it('is admitted, and declares one dimension, zones, in neutral words', () => {
    expect(admit({ contributionV1 }).ok).toBe(true);
    expect(contributionV1.scopes).toEqual([ZONES]);
    expect(ZONES).toEqual({ dimension: 'zone', label: 'Zones', icon: 'layers', words: { all: 'All zones', other: 'zones', search: 'Search zones', empty: 'No zones' } });
  });

  it('is the connections plugin otherwise: an overview, which is its home, and the list of items', () => {
    expect(Object.keys(contributionV1.pages).sort()).toEqual(['items', 'overview']);
    expect(contributionV1.home).toBe('overview');
  });

  it('places the face of the dimension on the list of items, with the plugin\'s own text and a cue, beside the face that says the connection', () => {
    const lane = scopedFrame({ named: 'north', pending: false }).scope;

    expect(lane).toEqual([
      { label: 'Connection', icon: 'server', text: 'north', role: 'connection' },
      { label: 'Zones', icon: 'layers', text: 'All zones', dimension: 'zone', cue: 'Narrows this list, not the Overview page' },
    ]);
    expect(scopedFrame({ named: undefined, pending: true }).scope?.at(-1)).toMatchObject({ dimension: 'zone' });
  });

  it('puts every item of every connection in a zone, so that a choice narrows each', () => {
    for (const row of [...itemsOf('north'), ...itemsOf('south')]) {
      expect(['inner', 'outer'], row.name).toContain(ZONE_OF[row.name]);
    }
  });

  it('lists every row of the connection while nothing is chosen, and when the host tells a page nothing: a host that predates the scope', () => {
    expect(names(undefined)).toEqual(['orders-api', 'ledger-sync', 'billing-sync']);
    expect(names([{ dimension: 'zone', match: 'any' }])).toEqual(['orders-api', 'ledger-sync', 'billing-sync']);
    expect(names([])).toEqual(['orders-api', 'ledger-sync', 'billing-sync']);
  });

  it('lists only the rows of the zones that are chosen, in the connection the page is read in, and none for a zone with no row', () => {
    expect(names(chosen('inner'))).toEqual(['orders-api', 'ledger-sync']);
    expect(names(chosen('outer'))).toEqual(['billing-sync']);
    expect(names(chosen('inner', 'outer'))).toEqual(['orders-api', 'ledger-sync', 'billing-sync']);
    expect(names(chosen('inner'), 'south')).toEqual(['tide-table']);
    expect(names(chosen('nowhere'))).toEqual([]);
  });

  it('says the zone of each row it lists, and reads the dimension by its name: the choice of another dimension narrows nothing', () => {
    expect(zoneItemsOf(itemsOf('north'), chosen('outer')).map((row) => row.zone)).toEqual(['outer']);
    expect(names([{ dimension: 'band', match: 'oneOf', values: ['inner'] }])).toEqual(['orders-api', 'ledger-sync', 'billing-sync']);
  });
});
