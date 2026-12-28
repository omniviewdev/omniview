import { describe, expect, it, vi } from 'vitest';
import type { ActionItemV1, ActionTargetV1 } from '../types';
import { projectBulk } from './bulk';
import { actionChordKey, projectChords } from './chords';
import { projectExtensionAction } from './extension';
import { projectHeader } from './header';
import { projectPalette } from './palette';
import { projectProblemFixes } from './problems';
import { actionButtons, projectRowMenu } from './rowMenu';
import { projectShortcutSettings } from './shortcutSettings';

const route = { connection: 'north' };
const reference = {
  address: { provider: 'acme', authority: 'workshop', type: 'acme/widget', scope: [], id: 'one' },
  incarnation: '1',
};
const instance: ActionTargetV1 = { pluginID: 'acme', route, reference };
const plugin: ActionTargetV1 = { pluginID: 'acme', route: { connection: '' } };

type Changes = Partial<ActionItemV1['descriptor']>;

function item(target: ActionTargetV1, changes: Changes): ActionItemV1 {
  return {
    ref: { action: 'restart', target },
    descriptor: {
      id: 'restart',
      label: 'Restart',
      icon: 'refresh',
      description: '',
      scope: target.reference === undefined ? 'plugin' : 'instance',
      effect: 'write',
      streaming: false,
      bulk: true,
      preview: 'dryRun',
      keybinding: 'Mod+Alt+R',
      paramsSchema: { type: 'object', additionalProperties: false },
      ...changes,
      presentation: { palette: true, primary: true, ...changes.presentation },
    },
  };
}

/** How many entries each surface has for the action. */
const surfaces: Readonly<Record<string, (changes: Changes) => number>> = {
  'row menu, with its preview': (changes) =>
    projectRowMenu([item(instance, changes)], vi.fn(), vi.fn())?.regular.length ?? 0,
  'row buttons': (changes) =>
    actionButtons(new Map([['restart', item(instance, changes).descriptor]])).length,
  'page header': (changes) =>
    projectHeader(undefined, [item(instance, changes)], 'instance', vi.fn()) === undefined ? 0 : 1,
  'palette, with its preview': (changes) =>
    projectPalette(
      [item(instance, changes)],
      { kind: 'all', plugin: null, chips: [], scope: null },
      { get: () => 1 },
    ).length,
  'a batch': (changes) => (projectBulk(item(instance, changes).descriptor) === undefined ? 0 : 1),
  'an accepted shortcut': (changes) => {
    const one = item(instance, changes);
    return projectChords(
      [one],
      [{ ...actionChordKey(one), chord: 'Mod+Shift+G', revision: '1' }],
      'mac',
    ).length;
  },
  'the list of shortcuts': (changes) =>
    projectShortcutSettings([item(instance, changes)], []).length,
  'a place of an extension': (changes) =>
    projectExtensionAction([item(plugin, changes)], 'acme', 'restart') === undefined ? 0 : 1,
  'the fixes of a problem': (changes) => {
    return projectProblemFixes(
      { target: { ...instance, reference }, actions: new Set(['restart']) },
      [item(instance, changes)],
    ).length;
  },
};

describe.each(Object.entries(surfaces))('%s', (_, entries) => {
  it('offers a person an action, and neither a hidden one nor one for agents alone', () => {
    expect(entries({})).toBeGreaterThan(0);
    expect(entries({ presentation: { agentOnly: false } })).toBe(entries({}));
    expect(entries({ hidden: true })).toBe(0);
    expect(entries({ presentation: { agentOnly: true } })).toBe(0);
  });
});
