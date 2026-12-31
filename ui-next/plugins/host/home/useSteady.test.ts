import { connectionIdentity } from '@omniviewdev/runtime/ui/v2';
import { expect, it } from 'vitest';
import type { HomeConnectionRow, HomeSorted } from './Home';
import { settle } from './useSteady';

const row = (key: string, account?: string): HomeConnectionRow => ({
  id: key,
  plugin: 'acme',
  key,
  app: 'Acme',
  name: key,
  identity: connectionIdentity({ plugin: 'acme', key, name: key }),
  role: 'stopped',
  word: 'Disconnected',
  account,
});
const heading = (id: string, ...rows: readonly HomeConnectionRow[]): HomeSorted => ({
  id: `account:aws/${id}`,
  by: 'account',
  name: id,
  rows,
  waiting: 0,
  unlisted: 0,
});
const drawn = (headings: readonly HomeSorted[]) =>
  headings.map(({ name, rows }) => `${name}: ${rows.map(({ id }) => id).join(' ')}`);

it('puts headings that are new at their places among those that stand', () => {
  const before = [heading('b', row('1', 'b')), heading('d', row('2', 'd'))];
  const now = ['a', 'b', 'c', 'c2', 'd', 'e'].map((id, at) =>
    heading(id, row(id === 'b' ? '1' : id === 'd' ? '2' : `n${String(at)}`, id)),
  );
  expect(drawn(settle(before, now, 'account'))).toEqual([
    'a: n0',
    'b: 1',
    'c: n2',
    'c2: n3',
    'd: 2',
    'e: n5',
  ]);
});

it('looks at each heading a few times, however many come at once', () => {
  let looks = 0;
  const many = Array.from({ length: 300 }, (_, at) => {
    const made = heading(String(at), row(`r${String(at)}`, String(at)));
    return Object.defineProperty({ ...made }, 'id', {
      enumerable: true,
      get: () => {
        looks += 1;
        return made.id;
      },
    });
  });
  expect(settle([heading('0', row('r0', '0'))], many, 'account')).toHaveLength(300);
  expect(looks).toBeLessThan(300 * 12);
});
