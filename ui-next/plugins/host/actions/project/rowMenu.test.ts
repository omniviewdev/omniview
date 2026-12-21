import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { expect, it, vi } from 'vitest';
import { createActionStore } from '../store';
import type { ActionTargetV1 } from '../types';
import type { MenuItem } from '@omniviewdev/kit';
import { joinRowMenu, projectRowMenu } from './rowMenu';

const target: ActionTargetV1 = {
  pluginID: 'fixture', route: { connection: 'west' },
  reference: { address: { provider: 'fixture', authority: 'realm', type: 'fixture/item', scope: [], id: 'item-1' }, incarnation: 'birth-1' },
};

// A page's own `rowMenu` items carry ids the page chose. One that is in the host's menu namespace must not stand for a key the host draws, or the menu would hold two items of one key.
it('gives a page’s item that has a host menu key an id of its own, and leaves every other id as it was', async () => {
  const common = { description: '', icon: '', scope: 'instance', streaming: false } as const;
  const store = createActionStore(async () => [
    { ...common, id: 'remove', label: 'Remove', effect: 'destructive', confirmation: { title: 'Remove item?', label: 'Remove' } },
    { ...common, id: 'inspect', label: 'Inspect', effect: 'read' },
  ] satisfies readonly ActionDescriptor[]);
  const stop = store.retain(target);
  try {
    await Promise.resolve();
    const sections = projectRowMenu(store.items(target), vi.fn());
    if (sections === undefined) {
      throw new Error('The retained row catalog did not project a menu.');
    }

    const own = (id: string, destructive = false): MenuItem => ({ kind: 'action', id, label: id, destructive, onSelect: () => undefined });
    const pageItems: readonly MenuItem[] = [
      own('omniview.menu:row'), own('omniview.menu:row:item:inspect'), own('omniview.menu:row:item:remove', true),
      { kind: 'separator', id: 'omniview.menu:row:actions' }, own('omniview.menu:bulk:inspect'), own('copy'), own('extension:point:offer'),
    ];
    const menu = joinRowMenu(pageItems, sections);
    const ids = menu.map(item => item.id);
    expect(new Set(ids).size).toBe(ids.length);
    expect(ids).toEqual(expect.arrayContaining(['copy', 'extension:point:offer', 'omniview.menu:row:item:inspect', 'omniview.menu:row:item:remove']));
    const hostItem = (id: string) => menu.filter(item => item.id === id);
    expect(hostItem('omniview.menu:row:item:inspect')).toHaveLength(1);
    expect(hostItem('omniview.menu:row:item:inspect')[0]).toMatchObject({ label: 'Inspect' });
    expect(hostItem('omniview.menu:row:item:remove')[0]).toMatchObject({ label: 'Remove' });
    expect(menu.filter(item => item.id.startsWith('page:omniview.menu:'))).toHaveLength(5);
  } finally {
    stop();
    store.dispose();
  }
});

it('projects a row’s warm catalog in display order and selects its exact target', async () => {
  const common = { description: '', icon: '', scope: 'instance', streaming: false } as const;
  const descriptors: readonly ActionDescriptor[] = [
    { ...common, id: 'remove', label: 'Remove', effect: 'destructive', order: 0, confirmation: { title: 'Remove item?', label: 'Remove' } },
    { ...common, id: 'compare', label: 'Compare', effect: 'read', order: 20 },
    { ...common, id: 'inspect', label: 'Inspect', effect: 'read', order: 10 },
    { ...common, id: 'inventory', label: 'Inventory', effect: 'read', scope: 'type' },
  ];
  const load = vi.fn(async () => descriptors);
  const store = createActionStore(load);
  const stop = store.retain(target);
  try {
    await Promise.resolve();
    const select = vi.fn();
    const sections = projectRowMenu(store.items(target), select);
    if (sections === undefined) {
      throw new Error('The retained row catalog did not project a menu.');
    }

    const menu = joinRowMenu([], sections);
    expect(menu.map(item => item.kind === 'action' ? item.label : item.kind)).toEqual(['Inspect', 'Compare', 'separator', 'Remove']);
    expect(menu.map(item => item.id)).toEqual([
      'omniview.menu:row:item:inspect', 'omniview.menu:row:item:compare', 'omniview.menu:row:danger', 'omniview.menu:row:item:remove',
    ]);
    const inspect = menu[0];
    if (inspect.kind !== 'action') {
      throw new Error('The first entry must be the Inspect action.');
    }

    inspect.onSelect();
    expect(select).toHaveBeenCalledExactlyOnceWith(expect.objectContaining({ ref: { action: 'inspect', target } }));
    expect(load).toHaveBeenCalledOnce();
  } finally {
    stop();
    store.dispose();
  }
});
