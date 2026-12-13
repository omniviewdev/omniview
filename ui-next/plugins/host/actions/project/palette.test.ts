import { describe, expect, it } from 'vitest';
import type { ActionItemV1, ActionTargetV1 } from '../types';
import type { PaletteScope } from '../../../../shell';
import { projectPalette } from './palette';

const everywhere: PaletteScope = { kind: 'all', plugin: null, chips: [], scope: null };
const firstReceipt = { get: () => 1 };
const plugin = { pluginID: 'fixture', route: { connection: '' } };
const connection = { ...plugin, route: { connection: 'west' } };
const type = { ...connection, typeTarget: { provider: 'fixture', authority: 'origin', type: 'fixture/item', scope: [] } };
const instance = { ...connection, reference: { address: { ...type.typeTarget, id: 'sample' }, incarnation: 'one' } };

function item(scope: ActionItemV1['descriptor']['scope'], target: ActionTargetV1, changes: Partial<ActionItemV1['descriptor']> = {}): ActionItemV1 {
  return {
    ref: { action: 'inspect', target },
    descriptor: { id: 'inspect', label: 'Inspect', description: '', icon: '', effect: 'read', streaming: false, scope, ...changes },
  };
}

const scopeOf = (...keys: Array<[kind: 'scope' | 'type' | 'resource', id: string]>): PaletteScope => {
  const chips = keys.map(([kind, id]) => ({ kind, id, label: id, plugin: plugin.pluginID, noun: kind, icon: '' }));
  return { ...everywhere, plugin: plugin.pluginID, scope: chips[0] ?? null, chips };
};

function scopedItems(): ActionItemV1[] {
  const opts = { presentation: { palette: true } };
  return [item('plugin', plugin, opts), item('connection', connection), item('type', type), item('instance', instance, opts)];
}

describe('action palette projection', () => {
  it('defaults only type and connection actions into discovery, and displays disabled actions without a competing chord', () => {
    const reason = 'This target is not ready.';
    const rows = projectPalette([
      item('plugin', plugin),
      item('instance', instance),
      item('type', type, { presentation: { palette: false } }),
      item('plugin', plugin, { effect: 'read', confirmation: { title: 'Read', label: 'Read' }, presentation: { palette: true } }),
      item('connection', connection, { hidden: true, presentation: { palette: true } }),
      { ...item('connection', connection, { keybinding: 'Mod+K' }), disabledReason: reason },
    ], everywhere, firstReceipt);
    expect(rows).toEqual([expect.objectContaining({ kind: 'command', title: 'Inspect', unavailable: reason })]);
    expect(rows[0]?.shortcut).toBeUndefined();
  });

  it('narrows actions with plugin, connection, type and resource chips without treating one as another', () => {
    const items = scopedItems();
    const ids = (scope: PaletteScope) => projectPalette(items, scope, firstReceipt).map(row => row.id);
    const [p, c, t, i] = ids(everywhere);
    expect(ids(scopeOf())).toEqual([p, c, t, i]);
    expect(ids({ ...scopeOf(), plugin: 'other' })).toEqual([]);
    expect(ids(scopeOf(['scope', 'east']))).toEqual([]);
    expect(ids(scopeOf(['scope', 'west']))).toEqual([c, t, i]);
    expect(ids(scopeOf(['type', 'fixture/item']))).toEqual([t, i]);
    expect(ids(scopeOf(['scope', 'west'], ['type', 'fixture/item'], ['resource', 'sample']))).toEqual([i]);
    expect(ids(scopeOf(['resource', 'another']))).toEqual([]);
  });

  it('distinguishes equal action IDs by scope, connection, plugin and incarnation while retaining row identity across refreshes', () => {
    const items = [...scopedItems(),
      item('connection', { ...connection, route: { connection: 'east' } }),
      item('connection', { ...connection, pluginID: 'other' }),
      item('instance', { ...instance, reference: { ...instance.reference, incarnation: 'two' } }, { presentation: { palette: true } }),
    ];
    const first = projectPalette(items, everywhere, firstReceipt);
    const refreshed = projectPalette(items, everywhere, { get: () => 2 });
    expect(new Set(first.map(row => row.id)).size).toBe(items.length);
    expect(refreshed.map(row => row.id)).toEqual(first.map(row => row.id));
    expect(refreshed[0]?.command).not.toEqual(first[0]?.command);
  });
});
