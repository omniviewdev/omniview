import { expect, it } from 'vitest';
import { connection, saidOf } from '../home/homeTesting';
import { inFolder, markOf, membersOf, setName } from './words';

const all = ['a', 'b', 'c', 'd'].map((key) => connection('cloud', key, key));
const other = connection('other', 'x', 'x');
const home = saidOf([...all, other], {
  folders: [
    {
      key: 'store',
      name: 'Store',
      of: [
        ['cloud', 'a'],
        ['other', 'x'],
      ],
    },
    {
      key: 'west',
      name: 'West',
      of: [
        ['cloud', 'b'],
        ['cloud', 'a'],
      ],
      parent: 'store',
    },
    { key: 'deep', name: 'Deep', of: [['cloud', 'c']], parent: 'west' },
    { key: 'away', name: 'Away', of: [['cloud', 'd']] },
  ],
});
const keys = (folder: string) => inFolder(home, folder, 'cloud')?.map(({ key }) => key);

it('counts in a folder what the host opens of it: those of every folder below, each once', () => {
  expect(keys('store')).toEqual(['a', 'b', 'c']);
  expect(keys('west')).toEqual(['b', 'a', 'c']);
  expect(keys('away')).toEqual(['d']);
  expect(keys('gone')).toBeUndefined();
});

it('has nobody of a folder that was emptied, and the last ones of a folder that is gone', () => {
  const of = (key: string) =>
    membersOf({ id: 's', plugin: 'cloud', connections: ['a'], folder: { key, name: '' } }, home);
  expect(of('gone')).toEqual(['a']);
  const empty = saidOf(all, { folders: [{ key: 'store', name: 'Store', of: [] }] });
  expect(
    membersOf(
      { id: 's', plugin: 'cloud', connections: ['a'], folder: { key: 'store', name: '' } },
      empty,
    ),
  ).toEqual([]);
});

it('names a set so that its first member is told from the others, however long they are', () => {
  const set = (...connections: string[]) => ({
    id: 's',
    plugin: 'acme',
    connections,
    scope: null,
    from: undefined,
  });
  const west = 'harbor-production-payments-west-primary';
  const east = 'harbor-production-payments-east-primary';
  const said = (...names: string[]) =>
    setName(set(...names) as unknown as Parameters<typeof setName>[0], names, undefined);
  expect(said('prod-eu', 'prod-us')).toBe('prod-eu + prod-us');
  expect(said(west, east)).toBe('…west-primary + 1 more');
  expect(said(east, west, 'lab')).toBe('…east-primary + 2 more');
  // One gap in the name, wherever they differ, and never a second name that is cut.
  const central = (at: number) => `payments-platform-central-${String(at)}-with-a-very-long-name`;
  const first = said(central(1), central(2));
  expect(first).toMatch(/^[^…]*1[^…]*… \+ 1 more$/);
  expect(said(central(2), central(1))).not.toBe(first);
  const ending = (at: number) => `warehouse-of-the-northern-region-${String(at)}`;
  expect(said(ending(1), ending(2))).toMatch(/^…[^…]*1 \+ 1 more$/);
  expect(said('shop-prod', 'billing-in-production')).toBe('shop-prod + 1 more');
  expect(said('warehouse-of-the-northern-region', 'lab')).toMatch(/^wareh[^…]*… \+ 1 more$/);
});

it('says of a set how many are production, and never leaves out that a word may not hold', () => {
  const sure = { word: 'production', production: true };
  const staging = { word: 'staging', production: false };
  expect(markOf([staging, undefined])).toBeUndefined();
  // Nobody said that it is harmless.
  expect(markOf([staging, { word: 'live', production: undefined }])).toEqual({
    environment: { word: 'live', production: undefined, doubt: undefined },
    count: 1,
  });
  expect(markOf([sure, staging, sure])).toEqual({
    environment: { word: 'production', production: true, doubt: undefined },
    count: 2,
  });
  // Whether it is two or three is not known where the third may be another system.
  expect(markOf([sure, { ...staging, doubt: 'replaced' as const }])).toEqual({
    environment: { word: 'production', production: true, doubt: 'replaced' },
    count: 1,
  });
  expect(markOf([staging, { ...staging, doubt: 'replaced' as const }])).toEqual({
    environment: { word: 'staging', production: false, doubt: 'replaced' },
    count: 1,
  });
});
