import { cleanup, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it } from 'vitest';
import type { ListFilterSource, ListSource } from './definition';
import { forgetRetained, MAX_RETAINED_LISTS, MAX_RETAINED_ROWS, retainedStats, useRetainedSource } from './retained';

type Row = { readonly key: string };
const rows = (count: number, prefix = 'r'): readonly Row[] => Array.from({ length: count }, (_, index) => ({ key: `${prefix}${String(index)}` }));
const refresh = async (): Promise<void> => undefined;
const ready = (list: readonly Row[]): ListSource<Row> => ({ state: { kind: 'ready' }, rows: list, complete: true, refreshing: false, refresh });
const loading: ListSource<Row> = { state: { kind: 'loading' }, rows: [], complete: false, refreshing: false, refresh };
const filtered = (received: 'none' | 'snapshot', list: readonly Row[], state: ListSource<Row>['state'] = { kind: 'ready' }): ListFilterSource<Row> => ({
  state, rows: list, complete: received === 'snapshot', refreshing: false, refresh, filtering: { contextKey: 'c', received, enumeration: 'exhausted', access: 'readable' },
});

afterEach(() => {
  cleanup();
  forgetRetained();
});

/** One visit of a list: mount it with a source, as the host does, and let its effects run. */
function visit(group: string | undefined, key: string | undefined, source: ListSource<Row>) {
  return renderHook(({ current }) => useRetainedSource(group, key, current), { initialProps: { current: source } });
}

describe('useRetainedSource', () => {
  it('draws the rows of the last read, ready and refreshing, while a revisited list is loading', () => {
    const list = rows(3);
    visit('g', 'first', ready(list)).unmount();
    const { result } = visit('g', 'first', loading);
    expect(result.current.rows).toBe(list);
    expect(result.current.state).toEqual({ kind: 'ready' });
    expect(result.current.refreshing).toBe(true);
    expect(result.current.refresh).toBe(refresh);
  });

  it('draws the new source as soon as it has anything of its own', () => {
    visit('g', 'first', ready(rows(3))).unmount();
    const { result, rerender } = visit('g', 'first', loading);
    const fresh = ready(rows(2, 'n'));
    rerender({ current: fresh });
    expect(result.current).toBe(fresh);
  });

  it('draws a list that was never read as it is: loading, with no rows', () => {
    visit('g', 'first', ready(rows(3))).unmount();
    const { result } = visit('g', 'second', loading);
    expect(result.current).toBe(loading);
  });

  it('does not keep a failed read, an empty one, or one that is itself refreshing', () => {
    visit('g', 'a', { ...ready(rows(2)), state: { kind: 'failed' } }).unmount();
    visit('g', 'b', ready([])).unmount();
    visit('g', 'c', { ...ready(rows(2)), refreshing: true }).unmount();
    expect(retainedStats()).toEqual({ lists: 0, rows: 0 });
  });

  it('keeps a filter list only once its rows are authorised: not one with nothing received', () => {
    visit('g', 'a', filtered('none', rows(2))).unmount();
    expect(retainedStats().lists).toBe(0);
    visit('g', 'a', filtered('snapshot', rows(2))).unmount();
    const { result } = visit('g', 'a', filtered('none', [], { kind: 'loading' }));
    expect(result.current.rows).toHaveLength(2);
    expect((result.current as ListFilterSource<Row>).filtering.received).toBe('snapshot');
  });

  it('keeps nothing without a key or a group', () => {
    visit(undefined, 'a', ready(rows(2))).unmount();
    visit('g', undefined, ready(rows(2))).unmount();
    expect(retainedStats().lists).toBe(0);
  });

  it('drops the lists of another connection when a list is kept in this one', () => {
    visit('g1', 'a', ready(rows(2))).unmount();
    visit('g2', 'a', ready(rows(3))).unmount();
    expect(retainedStats()).toEqual({ lists: 1, rows: 3 });
    const { result } = visit('g1', 'a', loading);
    expect(result.current).toBe(loading);
  });

  it('is bounded in lists: the oldest go first', () => {
    for (let index = 0; index < MAX_RETAINED_LISTS + 3; index++) {
      visit('g', `k${String(index)}`, ready(rows(1))).unmount();
    }

    expect(retainedStats().lists).toBe(MAX_RETAINED_LISTS);
    expect(visit('g', 'k0', loading).result.current).toBe(loading);
    expect(visit('g', `k${String(MAX_RETAINED_LISTS + 2)}`, loading).result.current.refreshing).toBe(true);
  });

  it('is bounded in rows: a list too large to keep is not kept, and the oldest lists go to make room', () => {
    visit('g', 'huge', ready(rows(MAX_RETAINED_ROWS + 1))).unmount();
    expect(retainedStats().lists).toBe(0);
    const half = MAX_RETAINED_ROWS / 2;
    visit('g', 'a', ready(rows(half, 'a'))).unmount();
    visit('g', 'b', ready(rows(half, 'b'))).unmount();
    visit('g', 'c', ready(rows(half, 'c'))).unmount();
    expect(retainedStats()).toEqual({ lists: 2, rows: MAX_RETAINED_ROWS });
    expect(visit('g', 'a', loading).result.current).toBe(loading);
  });

  it('keeps the rows of a kept list the latest read, and counts them once', () => {
    visit('g', 'a', ready(rows(5))).unmount();
    visit('g', 'a', ready(rows(2))).unmount();
    expect(retainedStats()).toEqual({ lists: 1, rows: 2 });
  });

  it('forgets one group, or everything', () => {
    visit('g', 'a', ready(rows(2))).unmount();
    forgetRetained('other');
    expect(retainedStats().lists).toBe(1);
    forgetRetained('g');
    expect(retainedStats()).toEqual({ lists: 0, rows: 0 });
  });
});
