import type { ActionDescriptor, HostRecord, TypeActionTarget } from '@omniviewdev/runtime/ui/v2';
import { act, cleanup, renderHook } from '@testing-library/react';
import { expect, it, vi } from 'vitest';
import { createTabsStore } from '../../../shell';
import { acme } from '../../testing';
import { connection, connectionStore, pluginSource } from '../homeTesting';
import { createActionHost } from './host';
import { useListActionPage } from './pages';

const owner = { id: 'acme', name: 'Acme', phase: 'ready', contribution: acme() } as const;
const connectionID = 'north';
const row = { id: 'a' };
const type: TypeActionTarget = { provider: 'acme', authority: 'known', type: 'widgets', scope: [] };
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

it('warms the type without reading a row and fences a focused row on live filter and record changes', async () => {
  const tabs = createTabsStore({ contributions: { describe: () => undefined } });
  const connections = connectionStore([connection(owner.id, connectionID, 'North')]);
  const actions = createActionHost({ plugins: pluginSource([owner]), connections, tabs, load: async (_id, _route, key) => key === type.type ? [restart] : [] });
  tabs.open({ route: { plugin: owner.id, contribution: 'widgets', params: { connection: connectionID } } });
  const tabId = tabs.getSnapshot().active;
  if (tabId === null) throw new Error('Expected an active tab');
  const route = tabs.getSnapshot().tabs[tabId]?.location.route;
  if (route === undefined || route.kind === 'extension-view') throw new Error('Expected a list route');
  let shown = record('1');
  let filterOK = true;
  const actionRecord = vi.fn(() => shown);
  const stop = actions.attach();
  try {
    const { result } = renderHook(() => useListActionPage({
      actions, entry: owner, route, tabId, connection: connectionID, selection: undefined, chosen: undefined,
      getRowKey: (value: typeof row) => value.id,
      view: { actionRecord, actionTypeTarget: type },
    }));
    await act(async () => { result.current.bind?.([row], 'applied', () => filterOK); });
    expect(actionRecord).not.toHaveBeenCalled();
    act(() => { result.current.onRowFocus?.(row, row.id); });
    const [focused] = actions.active();
    expect(focused?.ref.action).toBe('restart');
    expect(actions.current(focused)).toBe(true);
    filterOK = false;
    expect(actions.current(focused)).toBe(false);
    filterOK = true;
    shown = record('2');
    expect(actions.current(focused)).toBe(false);
    act(() => { result.current.bind?.([], 'filtered', () => true); });
    expect(actions.active()).toEqual([]);
    act(() => { result.current.bind?.([row], 'applied', () => true); });
    expect(actions.active()).toEqual([]);
  } finally {
    cleanup();
    stop();
  }
});
