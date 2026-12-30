import { describe, expect, it } from 'vitest';
import { hostDeleteEntry } from '../hostCatalogTesting';
import type { ActionItemV1 } from '../types';
import { projectShortcutSettings } from './shortcutSettings';

const type = { provider: 'fixture', authority: 'origin', type: 'fixture/item', scope: [] };
const plugin: ActionItemV1 = {
  ref: {
    action: 'restart',
    target: { pluginID: 'fixture', route: { connection: 'west' }, typeTarget: type },
  },
  descriptor: {
    id: 'restart',
    label: 'Restart',
    description: '',
    icon: '',
    scope: 'type',
    effect: 'write',
    streaming: false,
    keybinding: 'Mod+R',
  },
};
const instance: ActionItemV1 = {
  ref: {
    action: 'inspect',
    target: {
      pluginID: 'fixture',
      route: { connection: 'west' },
      reference: { address: { ...type, id: 'one' }, incarnation: 'a' },
    },
  },
  descriptor: {
    id: 'inspect',
    label: 'Inspect',
    description: '',
    icon: '',
    scope: 'instance',
    effect: 'read',
    streaming: false,
  },
};
// What the window lists beside the page's items: the host's delete, with no resource it could run on.
const hostDelete: ActionItemV1 = {
  ref: { action: hostDeleteEntry.id, target: { pluginID: 'omniview', route: { connection: '' } } },
  descriptor: hostDeleteEntry,
};

describe('shortcut settings', () => {
  it('lists no row for a host entry: no chord can run one, so the list is the one the page alone gives', () => {
    const page = [plugin, instance];
    expect(JSON.stringify(projectShortcutSettings([...page, hostDelete], []))).toBe(
      JSON.stringify(projectShortcutSettings(page, [])),
    );
    expect(projectShortcutSettings([hostDelete], [])).toEqual([]);
  });
});
