import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { createDrawnRows, ROWS_MOST_MS, ROWS_REST_MS } from './drawnRows';

type Row = { readonly name: string };
const rows: readonly Row[] = [{ name: 'a' }, { name: 'b' }, { name: 'c' }];

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

it('looks the drawn rows up once for all who read them, when the table has rested', () => {
  const key = vi.fn((row: Row) => row.name);
  const drawn = createDrawnRows(key);
  drawn.list(rows, undefined);
  const menus = vi.fn(() => drawn.rows());
  const columns = vi.fn(() => drawn.rows());
  drawn.subscribe(menus);
  drawn.subscribe(columns);

  drawn.report(['a']);
  vi.advanceTimersByTime(ROWS_REST_MS - 1);
  drawn.report(['b', 'c']);
  vi.advanceTimersByTime(ROWS_REST_MS - 1);
  expect(menus).not.toHaveBeenCalled();
  vi.advanceTimersByTime(1);

  expect(menus).toHaveBeenCalledOnce();
  expect(columns.mock.results[0]?.value).toBe(menus.mock.results[0]?.value);
  expect(menus.mock.results[0]?.value).toEqual([rows[1], rows[2]]);
  expect(key).toHaveBeenCalledTimes(3);
});

it('looks nothing up and waits for nothing where nobody reads', () => {
  const key = vi.fn((row: Row) => row.name);
  const drawn = createDrawnRows(key);
  drawn.report(['a']);
  drawn.list(rows, undefined);

  expect(vi.getTimerCount()).toBe(0);
  expect(key).not.toHaveBeenCalled();
});

it('wakes nobody for a row that changed and is not drawn, and tells of a drawn one', () => {
  const drawn = createDrawnRows((row: Row) => row.name);
  drawn.list(rows, undefined);
  drawn.report(['a']);
  const read = vi.fn();
  drawn.subscribe(read);
  drawn.rows();

  drawn.list([rows[0], rows[1], { name: 'c' }], undefined);
  vi.advanceTimersByTime(ROWS_REST_MS);
  expect(read).not.toHaveBeenCalled();

  drawn.list([{ name: 'a' }, rows[1], rows[2]], undefined);
  vi.advanceTimersByTime(ROWS_REST_MS);
  expect(read).toHaveBeenCalledOnce();
});

it('tells of a list that never rests, no later than the longest wait', () => {
  const drawn = createDrawnRows((row: Row) => row.name);
  drawn.list(rows, undefined);
  const read = vi.fn();
  drawn.subscribe(read);

  // The list reorders, and the table says other rows, more often than it rests.
  for (let at = 0; at < ROWS_MOST_MS; at += ROWS_REST_MS - 20) {
    drawn.list([...rows], undefined);
    drawn.report([rows[(at / (ROWS_REST_MS - 20)) % 2].name]);
    vi.advanceTimersByTime(ROWS_REST_MS - 20);
  }

  expect(read).toHaveBeenCalledOnce();
});

it('tells at once that no row is drawn any more', () => {
  const drawn = createDrawnRows((row: Row) => row.name);
  drawn.list(rows, undefined);
  drawn.report(['a']);
  const read = vi.fn(() => drawn.rows());
  drawn.subscribe(read);

  drawn.report([]);

  expect(read).toHaveBeenCalledOnce();
  expect(read.mock.results[0]?.value).toEqual([]);
});

it('tells nothing of rows that a scroll passes, however long it goes on, until the table rests', () => {
  const drawn = createDrawnRows((row: Row) => row.name);
  drawn.list(rows, undefined);
  const read = vi.fn();
  drawn.subscribe(read);

  for (let at = 0; at < 3 * ROWS_MOST_MS; at += ROWS_REST_MS - 20) {
    drawn.report([rows[(at / (ROWS_REST_MS - 20)) % 3].name]);
    vi.advanceTimersByTime(ROWS_REST_MS - 20);
  }

  expect(read).not.toHaveBeenCalled();
  vi.advanceTimersByTime(ROWS_REST_MS);
  expect(read).toHaveBeenCalledOnce();
});
