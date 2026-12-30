import { describe, expect, it, vi } from 'vitest';
import type { HostRecord } from '@omniviewdev/runtime/ui/v2';
import type { UnionPart } from '../../../../packages/omniviewdev-runtime/src/viewdata/unionView';
import { createArrivals } from './arrivals';
import { createRows, type RowOwner } from './rows';

const record = (key: string, name: string): HostRecord =>
  ({ key, addressKey: name, displayName: name }) as unknown as HostRecord;
const records = (connection: string, names: readonly string[]): ReadonlyMap<string, HostRecord> =>
  new Map(names.map((name) => [`${connection}/${name}`, record(`${connection}/${name}`, name)]));
const owner = (connection: string, stale = false): RowOwner => ({
  connection,
  name: connection,
  identity: { visual: connection, name: connection },
  stale,
});
const part = (
  connection: string,
  names: readonly string[],
  over: Partial<UnionPart> = {},
): UnionPart => ({
  member: { connection, state: 'ready', rows: names.length },
  records: records(connection, names),
  arrived: true,
  arriving: 0,
  ...over,
});

const making = () =>
  createRows<{ readonly name: string }>({
    row: (record) => {
      if (record.displayName === 'bad') {
        throw new Error('no such field');
      }

      return { name: record.displayName ?? '' };
    },
    nameOf: ({ name }) => name,
  });

describe('the rows of several connections', () => {
  it('are in an order of their own, one connection after the other, and keep each row that did not change', () => {
    const rows = making();
    const eu = records('eu', ['b', 'a']);
    const first = rows.of([
      { records: eu, owner: owner('eu') },
      { records: records('us', ['a']), owner: owner('us') },
    ]);
    expect(first.rows.map(({ record }) => record.key)).toEqual(['eu/a', 'eu/b', 'us/a']);
    const next = new Map(eu);
    next.set('eu/b', { ...eu.get('eu/b')! });
    next.set('eu/aa', record('eu/aa', 'aa'));
    const second = rows.of([{ records: next, owner: owner('eu') }]);
    expect(second.rows.map(({ record }) => record.key)).toEqual(['eu/a', 'eu/aa', 'eu/b']);
    expect(second.rows[0]).toBe(first.rows[0]);
    expect(second.rows[2]).not.toBe(first.rows[1]);
  });

  it('are the same list while nothing changed, and new rows where their connection fell silent', () => {
    const rows = making();
    const eu = records('eu', ['a']);
    const first = rows.of([{ records: eu, owner: owner('eu') }]);
    expect(rows.of([{ records: eu, owner: owner('eu') }]).rows).toBe(first.rows);
    const silent = rows.of([{ records: eu, owner: owner('eu', true) }]);
    expect(silent.rows[0].owner.stale).toBe(true);
    expect(silent.rows[0].row).toBe(first.rows[0].row);
  });

  it('both stand for an object that two copied systems have with the same key, whatever key the plugin makes of it', () => {
    const rows = createRows({ row: () => ({ key: 'the uid of both' }), nameOf: () => 'web' }).of([
      { records: new Map([['same', record('same', 'web')]]), owner: owner('eu') },
      { records: new Map([['same', record('same', 'web')]]), owner: owner('eu-copy') },
    ]).rows;
    expect(rows.map((row) => row.owner.name)).toEqual(['eu', 'eu-copy']);
    expect(new Set(rows.map(({ key }) => key)).size).toBe(2);
  });

  it('are none of a connection whose rows cannot be made, and those of the others stay', () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const made = making().of([
      { records: records('eu', ['a', 'bad']), owner: owner('eu') },
      { records: records('us', ['a']), owner: owner('us') },
    ]);
    expect(made.rows.map(({ record }) => record.key)).toEqual(['us/a']);
    expect(made.broken.get('eu')).toBe('no such field');
    expect(error.mock.calls.map(([words]) => String(words))).toEqual([
      '[list] the rows of a connection could not be made: no such field',
    ]);
    error.mockRestore();
  });
});

describe('the rows that come', () => {
  const still = { engaged: false, touched: false };
  const inRows = { engaged: true, touched: true };
  const left = { engaged: false, touched: true };

  it('are shown whole, and wait while a person is in the rows, until they are asked for', () => {
    const arrivals = createArrivals();
    const eu = part('eu', ['a', 'b']);
    expect(arrivals.take([eu, part('us', [], { arrived: false })], inRows).held).toEqual([]);
    const us = part('us', ['c']);
    const waits = arrivals.take([eu, us], inRows);
    expect(waits.shown.get('us')).toBeUndefined();
    expect(waits.held).toEqual([{ connection: 'us', rows: 1 }]);
    // They do not come by themselves, so that the button that shows them does not go from under the pointer.
    expect(arrivals.take([eu, us], left).held).toHaveLength(1);
    arrivals.release();
    const shown = arrivals.take([eu, us], inRows);
    expect(shown.held).toEqual([]);
    expect(shown.shown.get('us')).toBe(us.records);
    expect(shown.came).toBeGreaterThan(waits.came);
  });

  it('are drawn from the first ones on while nothing was touched, and stand still from then on', () => {
    const arrivals = createArrivals();
    const some = part('eu', [], { arrived: false, arriving: 2, first: records('eu', ['a', 'b']) });
    const more = { ...some, arriving: 3, first: records('eu', ['a', 'b', 'c']) };
    expect(arrivals.take([some], still).early.get('eu')).toBe(2);
    expect(arrivals.take([more], left).shown.get('eu')?.size).toBe(2);
    const whole = part('eu', ['a', 'b', 'c', 'd']);
    expect(arrivals.take([whole], inRows).held).toEqual([{ connection: 'eu', rows: 2 }]);
  });

  it('go at once when their connection says so, whoever is in the rows, and come back as new ones', () => {
    const arrivals = createArrivals();
    const eu = part('eu', ['a']);
    const us = part('us', ['b']);
    arrivals.take([eu, us], still);
    const lost = part('us', [], {
      arrived: false,
      member: { connection: 'us', state: 'accessLost', rows: 0 },
    });
    expect(arrivals.take([eu, lost], inRows).shown.has('us')).toBe(false);
    expect(arrivals.take([eu, us], inRows).held).toHaveLength(1);
  });

  it('change as in any list once they are here', () => {
    const arrivals = createArrivals();
    const before = arrivals.take([part('eu', ['a'])], still);
    const next = part('eu', ['a', 'b']);
    const { shown, held, came } = arrivals.take([next], inRows);
    expect(shown.get('eu')).toBe(next.records);
    expect(held).toEqual([]);
    // A list that is scrolled is told to stand still, and only when there are other rows.
    expect(came).toBe(before.came + 1);
    expect(arrivals.take([next], inRows).came).toBe(came);
  });
});
