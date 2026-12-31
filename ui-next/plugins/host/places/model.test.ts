import { describe, expect, it } from 'vitest';
import { connectionArea } from '../../../shell/core/tabs';
import type { HostConnection } from '../../../shell/connections/types';
import type { SaidHome, SaidRow } from '../../../shell/organization/types';
import { placesOf, type PlacesInput } from './model';

const area = (key: string) => connectionArea('cloud', key);
const APP = '["app","cloud"]';
const row = (key: string, over: Partial<SaidRow> = {}): SaidRow => ({
  plugin: 'cloud',
  key,
  name: key,
  place: 'listed',
  ...over,
});

function home(
  rows: readonly SaidRow[],
  folders: Readonly<Record<string, readonly string[]>> = {},
  kept: readonly string[] = [],
): SaidHome {
  const at = (keys: readonly string[]) =>
    keys.map((key) => rows.findIndex((one) => one.key === key));
  return {
    rows,
    asks: [],
    favourites: { rows: at(kept) },
    folders: Object.entries(folders).map(([name, keys]) => ({ key: name, name, rows: at(keys) })),
    loose: { rows: [] },
    by: 'folder',
    headings: [],
    offers: [],
    look: undefined,
    recents: { rows: [] },
    apps: [{ plugin: 'cloud', name: 'Cloud', rows: rows.map((_, index) => index) }],
    unread: [],
  };
}

const seven = ['a', 'b', 'c', 'd', 'e', 'f', 'g'].map((key) => row(key));
const said = (over: Partial<PlacesInput>) => {
  const { units, chosen } = placesOf({
    home: undefined,
    connections: [],
    open: [],
    here: 'home',
    app: () => ({ name: 'Cloud', icon: 'cloud' }),
    markOf: () => undefined,
    ...over,
  });
  return {
    row: units.map(({ folder, places }) =>
      folder === undefined ? places[0].name : { [folder.name]: places.map(({ name }) => name) },
    ),
    chosen: chosen?.name,
  };
};
const opened = (key: string) => ({ area: area(key), plugin: 'cloud', key, name: key });

describe('the places of the row', () => {
  it('has all of six connections, and of seven only those that are kept or open', () => {
    expect(said({ home: home(seven.slice(0, 6)) }).row).toEqual(['a', 'b', 'c', 'd', 'e', 'f']);
    expect(said({ home: home(seven) }).row).toEqual([]);
    expect(said({ home: home(seven, {}, ['f']), open: [opened('c')] }).row).toEqual(['c', 'f']);
  });

  it('counts no connection that is not there now, and keeps one that the person keeps', () => {
    const gone = row('z', { place: 'appMissing' });
    expect(said({ home: home([...seven.slice(0, 6), gone]) }).row).toEqual([
      'a',
      'b',
      'c',
      'd',
      'e',
      'f',
    ]);
    expect(said({ home: home([...seven, gone], {}, ['z']) }).row).toEqual(['z']);
  });

  it('says of a connection that nobody can name that it has none', () => {
    const { row: names, chosen } = said({
      open: [{ ...opened('a'), name: undefined }],
      here: area('a'),
    });
    expect([names, chosen]).toEqual([['Unnamed connection'], 'Unnamed connection']);
  });

  it('puts a place that opens late in the spot that Home has for it', () => {
    const tree = home(seven, { Two: ['e', 'b'], One: ['a', 'd'] });
    const open = [opened('g'), opened('d'), opened('a'), opened('b')];
    expect(said({ home: tree, open }).row).toEqual([{ Two: ['b'] }, { One: ['a', 'd'] }, 'g']);
    expect(said({ home: tree, open: [...open, opened('e')] }).row).toEqual([
      { Two: ['e', 'b'] },
      { One: ['a', 'd'] },
      'g',
    ]);
  });

  it('draws a connection of two folders in the first', () => {
    const tree = home(seven, { One: ['a'], Two: ['a', 'b'] });
    expect(said({ home: tree, open: [opened('a'), opened('b')], here: area('a') })).toEqual({
      row: [{ One: ['a'] }, { Two: ['b'] }],
      chosen: 'a',
    });
  });

  it('has the place of an app last', () => {
    const open = [{ area: APP, plugin: 'cloud' }, opened('g')];
    expect(said({ home: home(seven), open, here: APP })).toEqual({
      row: ['g', 'Cloud'],
      chosen: 'Cloud',
    });
  });

  it('has the open places by the names of their tabs while the host cannot say its order', () => {
    const open = [opened('b'), opened('a')];
    expect(said({ open, here: area('a') })).toEqual({ row: ['b', 'a'], chosen: 'a' });
  });

  it('calls a connection what the window calls it', () => {
    const live: HostConnection = {
      plugin: 'cloud',
      key: 'a',
      name: 'main',
      label: 'main (eu)',
      state: 'connected',
      reason: undefined,
    };
    expect(said({ home: home([row('a')]), connections: [live] }).row).toEqual(['main (eu)']);
  });

  it('says the environment of a connection', () => {
    const { units } = placesOf({
      home: home([row('a', { word: 'Production' })]),
      connections: [],
      open: [],
      here: 'home',
      app: () => ({ name: 'Cloud' }),
      markOf: () => undefined,
    });
    expect(units[0].places[0].word).toBe('Production');
  });

  it('names a page of the window by no place', () => {
    expect(said({ home: home(seven), here: 'home' }).chosen).toBeUndefined();
  });
});
