import type { ActionDescriptor } from '@omniviewdev/runtime/ui/v2';
import { expect, it, vi } from 'vitest';
import { createActionStore } from '../store';
import type { ActionItemV1, ActionTargetV1 } from '../types';
import { actionButtons, joinRowMenu, projectRowMenu } from './rowMenu';

const target: ActionTargetV1 = {
  pluginID: 'fixture',
  route: { connection: 'west' },
  reference: {
    address: {
      provider: 'fixture',
      authority: 'realm',
      type: 'fixture/item',
      scope: [],
      id: 'item-1',
    },
    incarnation: 'birth-1',
  },
};

it('projects a row’s warm catalog in display order and selects its exact target', async () => {
  const common = { description: '', icon: '', scope: 'instance', streaming: false } as const;
  const descriptors: readonly ActionDescriptor[] = [
    {
      ...common,
      id: 'remove',
      label: 'Remove',
      effect: 'destructive',
      order: 0,
      confirmation: { title: 'Remove item?', label: 'Remove' },
    },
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
    expect(menu.map((item) => (item.kind === 'action' ? item.label : item.kind))).toEqual([
      'Inspect',
      'Compare',
      'separator',
      'Remove',
    ]);
    expect(menu.map((item) => item.id)).toEqual([
      'omniview.menu:row:item:inspect',
      'omniview.menu:row:item:compare',
      'omniview.menu:row:danger',
      'omniview.menu:row:item:remove',
    ]);
    const inspect = menu[0];
    if (inspect.kind !== 'action') {
      throw new Error('The first entry must be the Inspect action.');
    }

    inspect.onSelect();
    expect(select).toHaveBeenCalledExactlyOnceWith(
      expect.objectContaining({ ref: { action: 'inspect', target } }),
    );
    expect(load).toHaveBeenCalledOnce();
  } finally {
    stop();
    store.dispose();
  }
});

it('offers "Preview <label>" beside an action that declares a dry run and takes no parameters, and nowhere else', () => {
  const common = {
    description: '',
    icon: '',
    scope: 'instance',
    streaming: false,
    effect: 'write',
  } as const;
  const noParameters = { type: 'object', additionalProperties: false } as const;
  const items: readonly ActionItemV1[] = [
    {
      ref: { action: 'restart', target },
      descriptor: {
        ...common,
        id: 'restart',
        label: 'Restart',
        preview: 'dryRun',
        paramsSchema: noParameters,
      },
    },
    {
      ref: { action: 'scale', target },
      descriptor: {
        ...common,
        id: 'scale',
        label: 'Scale',
        preview: 'dryRun',
        paramsSchema: { type: 'object', required: ['n'], properties: { n: { type: 'integer' } } },
      },
    },
    {
      ref: { action: 'pause', target },
      descriptor: { ...common, id: 'pause', label: 'Pause', paramsSchema: noParameters },
    },
  ];
  const select = vi.fn();
  const preview = vi.fn();
  const sections = projectRowMenu(items, select, preview);
  if (sections === undefined) {
    throw new Error('The items did not project a menu.');
  }

  const menu = joinRowMenu([], sections);
  expect(menu.map((entry) => (entry.kind === 'action' ? entry.label : entry.kind))).toEqual([
    'Pause',
    'Restart',
    'Preview Restart',
    'Scale…',
  ]);
  const entry = menu.find(
    (candidate) => candidate.kind === 'action' && candidate.label === 'Preview Restart',
  );
  if (entry?.kind !== 'action') {
    throw new Error('Preview Restart is missing.');
  }

  entry.onSelect();
  expect(preview).toHaveBeenCalledExactlyOnceWith(items[0]);
  expect(select).not.toHaveBeenCalled();
  expect(
    joinRowMenu([], projectRowMenu(items, select) ?? { regular: [], destructive: [] }).map(
      (candidate) => (candidate.kind === 'action' ? candidate.label : candidate.kind),
    ),
  ).toEqual(['Pause', 'Restart', 'Scale…']);
});

test('offers the instance actions of a type as row buttons, each with its item in the row menu', () => {
  const declared = new Map(
    [
      { id: 'restart', label: 'Restart', icon: 'refresh', scope: 'instance', effect: 'write' },
      {
        id: 'drain',
        label: 'Drain',
        icon: 'not-a-glyph',
        scope: 'instance',
        effect: 'destructive',
      },
      { id: 'import', label: 'Import', icon: '', scope: 'type', effect: 'write' },
      // What no menu shows is not offered either: hidden, for agents alone, presented by the plugin's own view, or a read that is asked about.
      { id: 'probe', label: 'Probe', icon: '', scope: 'instance', effect: 'read', hidden: true },
      {
        id: 'restart-once',
        label: 'Restart',
        icon: '',
        scope: 'instance',
        effect: 'write',
        presentation: { agentOnly: true },
      },
      { id: 'panel', label: 'Panel', icon: '', scope: 'instance', effect: 'open-ui' },
      {
        id: 'reveal',
        label: 'Reveal',
        icon: '',
        scope: 'instance',
        effect: 'read',
        confirmation: { title: 'Reveal?', label: 'Reveal' },
      },
    ].map((one) => [one.id, one]),
  );

  expect(actionButtons(declared as never)).toEqual([
    {
      id: 'action:restart',
      item: 'omniview.menu:row:item:restart',
      label: 'Restart',
      icon: 'refresh',
    },
    { id: 'action:drain', item: 'omniview.menu:row:item:drain', label: 'Drain', destructive: true },
  ]);
});
