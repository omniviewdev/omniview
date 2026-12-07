import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ListFilterSource, ListSource } from './definition';
import {
  forgetOtherGenerations, forgetRetained, MAX_RETAINED_LISTS, MAX_RETAINED_ROWS, recallOffered, rememberOffered, retainedStats, useRetainedSource,
} from './retained';

type Row = { readonly key: string };
const rows = (count: number, prefix = 'r'): readonly Row[] => Array.from({ length: count }, (_, index) => ({ key: `${prefix}${String(index)}` }));
const refresh = async (): Promise<void> => undefined;
const ready = (list: readonly Row[]): ListSource<Row> => ({ state: { kind: 'ready' }, rows: list, complete: true, refreshing: false, refresh });
const loading: ListSource<Row> = { state: { kind: 'loading' }, rows: [], complete: false, refreshing: false, refresh };
type Evidence = Partial<ListFilterSource<Row>['filtering']>;
const filtered = (list: readonly Row[], state: ListSource<Row>['state'] = { kind: 'ready' }, evidence: Evidence = {}): ListFilterSource<Row> => ({
  state, rows: list, complete: true, refreshing: false, refresh,
  filtering: { contextKey: 'ctx', received: 'snapshot', enumeration: 'exhausted', access: 'readable', ...evidence },
});
const scope = (connection = 'c', generation = 'g1', plugin = 'p') => ({ plugin, generation, connection });

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  forgetRetained();
  vi.useRealTimers();
});

/** One visit of a list: every committed result, in order, as the host's page would draw them. */
function visit(connection: string | undefined, key: string | undefined, source: ListSource<Row>, generation = 'g1') {
  const seen: Array<ReturnType<typeof useRetainedSource<ListSource<Row>>>> = [];
  const hook = renderHook(({ current }) => {
    const result = useRetainedSource(connection === undefined ? undefined : scope(connection, generation), key, current);
    seen.push(result);
    return result;
  }, { initialProps: { current: source } });
  // The paint of the visit, and the frame after it.
  act(() => {
    vi.advanceTimersByTime(50);
  });
  return { ...hook, seen };
}

describe('useRetainedSource', () => {
  it('commits the plugin\'s own source first and the rows of the last read a frame after it, ready and refreshing', () => {
    const list = rows(3);
    visit('c', 'a', ready(list)).unmount();
    const { result, seen } = visit('c', 'a', loading);
    expect(seen[0]?.source).toBe(loading);
    expect(seen[0]?.retained).toBe(false);
    expect(result.current.retained).toBe(true);
    expect(result.current.source.rows).toBe(list);
    expect(result.current.source.state).toEqual({ kind: 'ready' });
    expect(result.current.source.refreshing).toBe(true);
    expect(result.current.source.refresh).toBe(refresh);
  });

  it('draws the new source as soon as it has anything of its own', () => {
    visit('c', 'a', ready(rows(3))).unmount();
    const { result, rerender } = visit('c', 'a', loading);
    const fresh = ready(rows(2, 'n'));
    rerender({ current: fresh });
    expect(result.current.source).toBe(fresh);
    expect(result.current.retained).toBe(false);
  });

  it('draws a list that was never read as it is', () => {
    visit('c', 'a', ready(rows(3))).unmount();
    expect(visit('c', 'b', loading).result.current.source).toBe(loading);
  });

  it('does not keep a failed read, an empty one, or one that is itself refreshing', () => {
    visit('c', 'a', { ...ready(rows(2)), state: { kind: 'failed' } }).unmount();
    visit('c', 'b', ready([])).unmount();
    visit('c', 'c', { ...ready(rows(2)), refreshing: true }).unmount();
    expect(retainedStats()).toEqual({ lists: 0, rows: 0 });
  });

  it('keeps a filter list only once its rows are authorised, and holds the rows, whether they are complete and the evidence: not the source', () => {
    visit('c', 'a', filtered(rows(2), { kind: 'ready' }, { received: 'none' })).unmount();
    expect(retainedStats().lists).toBe(0);
    visit('c', 'a', filtered(rows(2))).unmount();
    const { result } = visit('c', 'a', filtered([], { kind: 'loading' }, { received: 'none', access: 'readable', contextKey: 'pending' }));
    const shown = result.current.source as ListFilterSource<Row>;
    expect(shown.rows).toHaveLength(2);
    expect(shown.filtering).toEqual({ contextKey: 'ctx', received: 'snapshot', enumeration: 'exhausted', access: 'readable' });
    expect(shown.complete).toBe(true);
  });

  it('shows earlier rows only while the plugin\'s evidence allows it: not unavailable or denied access, and only a pending or the same context', () => {
    visit('c', 'a', filtered(rows(2))).unmount();
    for (const evidence of [{ access: 'unavailable' }, { access: 'denied' }, { received: 'snapshot', contextKey: 'other' }] as const) {
      const { result } = visit('c', 'a', filtered([], { kind: 'loading' }, { received: 'none', ...evidence }));
      expect(result.current.retained).toBe(false);
    }

    expect(visit('c', 'a', filtered([], { kind: 'loading' }, { received: 'none', access: 'stale', contextKey: 'ctx' })).result.current.retained).toBe(true);
    // Nothing received names no publication: a key resolved after the visit began does not hide the rows.
    expect(visit('c', 'a', filtered([], { kind: 'loading' }, { received: 'none', contextKey: 'sha256-v1:resolved:7' })).result.current.retained).toBe(true);
    // A list with evidence is never shown for one that has none, nor the reverse.
    expect(visit('c', 'a', loading).result.current.retained).toBe(false);
  });

  it('keeps nothing without a scope or a key', () => {
    visit(undefined, 'a', ready(rows(2))).unmount();
    visit('c', undefined, ready(rows(2))).unmount();
    expect(retainedStats().lists).toBe(0);
  });

  it('is fenced by the plugin generation: rows read by a generation that is gone are never shown, and are forgotten', () => {
    visit('c', 'a', ready(rows(2)), 'g1').unmount();
    expect(visit('c', 'a', loading, 'g2').result.current.retained).toBe(false);
    visit('c', 'a', ready(rows(2)), 'g1').unmount();
    forgetOtherGenerations('p', 'g2');
    expect(retainedStats().lists).toBe(0);
    visit('c', 'a', ready(rows(2)), 'g2').unmount();
    forgetOtherGenerations('p', 'g2');
    forgetOtherGenerations('other', 'x');
    expect(retainedStats().lists).toBe(1);
  });

  it('drops the lists of another connection when a list is kept in this one, and forgets a group', () => {
    visit('c1', 'a', ready(rows(2))).unmount();
    visit('c2', 'a', ready(rows(3))).unmount();
    expect(retainedStats()).toEqual({ lists: 1, rows: 3 });
    expect(visit('c1', 'a', loading).result.current.retained).toBe(false);
    forgetRetained(JSON.stringify(['p', 'g1', 'other']));
    expect(retainedStats().lists).toBe(1);
    forgetRetained(JSON.stringify(['p', 'g1', 'c2']));
    expect(retainedStats()).toEqual({ lists: 0, rows: 0 });
  });

  it('is bounded in lists: the oldest go first', () => {
    for (let index = 0; index < MAX_RETAINED_LISTS + 3; index++) {
      visit('c', `k${String(index)}`, ready(rows(1))).unmount();
    }

    expect(retainedStats().lists).toBe(MAX_RETAINED_LISTS);
    expect(visit('c', 'k0', loading).result.current.retained).toBe(false);
    expect(visit('c', `k${String(MAX_RETAINED_LISTS + 2)}`, loading).result.current.retained).toBe(true);
  });

  it('is bounded in rows: a list too large to keep is not kept, and the oldest lists go to make room', () => {
    visit('c', 'huge', ready(rows(MAX_RETAINED_ROWS + 1))).unmount();
    expect(retainedStats().lists).toBe(0);
    const half = MAX_RETAINED_ROWS / 2;
    visit('c', 'a', ready(rows(half, 'a'))).unmount();
    visit('c', 'b', ready(rows(half, 'b'))).unmount();
    visit('c', 'c', ready(rows(half, 'c'))).unmount();
    expect(retainedStats()).toEqual({ lists: 2, rows: MAX_RETAINED_ROWS });
    expect(visit('c', 'a', loading).result.current.retained).toBe(false);
  });

  it('counts a re-kept list once', () => {
    visit('c', 'a', ready(rows(5))).unmount();
    visit('c', 'a', ready(rows(2))).unmount();
    expect(retainedStats()).toEqual({ lists: 1, rows: 2 });
  });
});

describe('what a page offered', () => {
  it('is remembered for a list apart from its rows, so a list with nothing to show still keeps its place for the selection column', () => {
    expect(recallOffered('k')).toBeUndefined();
    rememberOffered('k', [{ id: 'delete', label: 'Delete selected' }]);
    expect(recallOffered('k')).toEqual([{ id: 'delete', label: 'Delete selected' }]);
    rememberOffered('k', []);
    expect(recallOffered('k')).toEqual([]);
    expect(recallOffered(undefined)).toBeUndefined();
    forgetRetained();
    expect(recallOffered('k')).toBeUndefined();
  });
});
