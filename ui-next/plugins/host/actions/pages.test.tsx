import type { ActionDescriptor, HostRecord, TypeActionTarget } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, renderHook } from '@testing-library/react';
import { afterEach, expect, it, vi } from 'vitest';
import { createTabsStore } from '../../../shell';
import type { DetailPageViewV1 } from '../../contract/v1';
import { acme } from '../../testing';
import { connection, connectionStore, pluginSource } from '../homeTesting';
import { createActionHost } from './host';
import { useDetailActionPage, useListActionPage } from './pages';

const readiness = vi.hoisted(() => ({
  generation: undefined as number | undefined,
  watch: vi.fn<(plugin: string, route: { connection: string }, invalidated: () => void) => () => void>(),
}));
vi.mock('../../../../packages/omniviewdev-runtime/src/connection/connectionReadiness', async (original) => ({
  ...await original<Record<string, unknown>>(),
  getConnectionReadinessGeneration: () => readiness.generation,
  isConnectionReadinessCurrent: (_plugin: string, _connection: string, expected: number | undefined) =>
    expected !== undefined && expected === readiness.generation,
}));
vi.mock('../../../../packages/omniviewdev-runtime/src/action/host', async (original) => ({
  ...await original<Record<string, unknown>>(),
  watchHostActionReadiness: readiness.watch,
}));

afterEach(() => {
  cleanup();
  readiness.generation = undefined;
  readiness.watch.mockReset();
});

const owner = { id: 'acme', name: 'Acme', phase: 'ready', contribution: acme() } as const;
const connectionID = 'north';
const row = { id: 'a' };
const type: TypeActionTarget = {
  provider: 'acme', authority: 'known', type: 'widgets',
  scope: [{ dimension: 'acquisition-only', match: 'oneOf', values: ['north'] }],
};
const restart: ActionDescriptor = { id: 'restart', label: 'Restart', description: '', icon: '', streaming: false, scope: 'instance', effect: 'write' };

function record(sourceRevision: string): HostRecord {
  return {
    key: 'a', addressKey: 'widgets/a', targetId: 'resolved', route: { connection: connectionID },
    record: {
      reference: { address: { provider: type.provider, authority: type.authority, type: type.type, scope: [], id: 'a' }, incarnation: 'original' },
      representation: { id: 'raw', revision: 'r1' },
      coverage: { kind: 'complete', paths: [] },
      body: { kind: 'map', value: {} },
      sourceRevision,
    },
  };
}

function windowHost() {
  const tabs = createTabsStore({ contributions: { describe: () => undefined } });
  const connections = connectionStore([connection(owner.id, connectionID, 'North')]);
  const load = vi.fn<NonNullable<Parameters<typeof createActionHost>[0]['load']>>(async (_id, _route, key) => key === type.type ? [restart] : []);
  const actions = createActionHost({ plugins: pluginSource([owner]), connections, tabs, load });
  tabs.open({ route: { plugin: owner.id, contribution: 'widgets', params: { connection: connectionID } } });
  const tabId = tabs.getSnapshot().active;
  if (tabId === null) {
    throw new Error('Expected an active tab');
  }

  const location = tabs.getSnapshot().tabs[tabId].location;
  const options = { actions, entry: owner, location, tabId, connection: connectionID, selection: undefined, chosen: undefined };
  return { actions, load, options, stop: actions.attach() };
}

it('warms acquisition-only scopes without reading rows and withdraws a revised focused record', async () => {
  const { actions, options, stop } = windowHost();
  let shown = record('1');
  let filterOK = true;
  const actionRecord = vi.fn(() => shown);
  try {
    const { result } = renderHook(() => useListActionPage({
      ...options,
      getRowKey: (value: typeof row) => value.id,
      view: { actionRecord, actionTypeTarget: type },
    }));
    await act(async () => {
      result.current.bind?.([row], 'applied', () => filterOK); 
    });
    expect(actionRecord).not.toHaveBeenCalled();
    act(() => {
      result.current.onRowFocus?.(row, row.id); 
    });
    const [focused] = actions.active();
    expect(focused?.ref.action).toBe('restart');
    expect(actions.current(focused)).toBe(true);
    filterOK = false;
    expect(actions.current(focused)).toBe(false);
    filterOK = true;
    shown = record('2');
    act(() => {
      result.current.bind?.([row], 'applied', () => true); 
    });
    expect(actions.active()).toEqual([]);
    expect(actions.current(focused)).toBe(false);
    act(() => {
      result.current.onRowFocus?.(row, row.id); 
    });
    expect(actions.active()[0]?.ref.action).toBe('restart');
    act(() => {
      result.current.bind?.([], 'filtered', () => true); 
    });
    expect(actions.active()).toEqual([]);
    act(() => {
      result.current.bind?.([row], 'applied', () => true); 
    });
    expect(actions.active()).toEqual([]);
  } finally {
    stop();
  }
});

it('does not start discovery on a mixed-list row press', async () => {
  const { actions, load, options, stop } = windowHost();
  const actionRecord = vi.fn(() => record('1'));
  try {
    const { result } = renderHook(() => useListActionPage({ ...options, view: { actionRecord }, getRowKey: (value: typeof row) => value.id }));
    await act(async () => {
      result.current.bind?.([row], undefined, undefined); 
    });
    act(() => {
      result.current.onRowFocus?.(row, row.id); 
    });
    expect(load.mock.calls.map(([, , type]) => type)).toEqual(['', '']);
    expect(actionRecord).not.toHaveBeenCalled();
    expect(actions.active()).toEqual([]);
  } finally {
    stop();
  }
});

it('retains first readiness on live detail until the publication retires', async () => {
  const { actions, options, stop } = windowHost();
  const releaseFirst = vi.fn();
  const releaseNext = vi.fn();
  readiness.watch.mockReturnValueOnce(releaseFirst).mockReturnValueOnce(releaseNext);
  let shown = record('1');
  const resolve = vi.fn(() => shown);
  const detail: DetailPageViewV1 = {
    source: { state: { kind: 'ready' }, view: { tabs: {} }, refreshing: false, refresh: async () => undefined },
    actionRecord: resolve,
  };
  try {
    const { rerender } = renderHook(({ refreshing }) => {
      useDetailActionPage(options, { ...detail, source: { ...detail.source, refreshing } });
    }, { initialProps: { refreshing: true } });
    expect(resolve).not.toHaveBeenCalled();
    await act(async () => {
      rerender({ refreshing: false }); 
    });
    const [item] = actions.active();
    expect(item?.ref.action).toBe('restart');
    expect(readiness.watch).not.toHaveBeenCalled();
    readiness.generation = 1;
    expect(actions.current(item)).toBe(true);
    expect(readiness.watch).toHaveBeenCalledExactlyOnceWith(owner.id, { connection: connectionID }, expect.any(Function));
    expect(releaseFirst).not.toHaveBeenCalled();
    readiness.generation = 2;
    expect(actions.current(item)).toBe(false);
    act(() => {
      readiness.watch.mock.calls[0][2]();
    });
    expect(releaseFirst).toHaveBeenCalledExactlyOnceWith();
    expect(actions.active()).toEqual([]);
    expect(readiness.watch).toHaveBeenCalledTimes(1);
    act(() => {
      rerender({ refreshing: true });
    });
    expect(releaseFirst).toHaveBeenCalledExactlyOnceWith();

    await act(async () => {
      rerender({ refreshing: false });
    });
    expect(actions.active()).toEqual([]);
    expect(readiness.watch).toHaveBeenCalledTimes(1);

    shown = record('2');
    await act(async () => {
      rerender({ refreshing: false });
    });
    const [fresh] = actions.active();
    expect(fresh?.ref.action).toBe('restart');
    expect(actions.current(fresh)).toBe(true);
    expect(actions.current(item)).toBe(false);
    expect(readiness.watch).toHaveBeenCalledTimes(2);
    expect(releaseNext).not.toHaveBeenCalled();
    act(() => {
      rerender({ refreshing: true });
    });
    expect(releaseFirst).toHaveBeenCalledExactlyOnceWith();
    expect(releaseNext).toHaveBeenCalledExactlyOnceWith();
  } finally {
    stop();
  }
});
