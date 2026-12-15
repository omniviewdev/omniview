import { cleanup, fireEvent, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { provideKeymapBindings, useActionChords, useKeymapBindings } from '../../plugins/host/actions/project/chords';
import { actionChordKey } from '../../plugins/host/actions/project/chords';
import type { ActionRunner } from '../../plugins/host/actions/run';
import type { ActionItemV1 } from '../../plugins/host/actions/types';
import { staticPanel } from '../panel/testing';
import { usePanelChords } from '../panel/usePanelChords';
import { memoryBindings } from './testing';

// A person rebinds a host command and an accepted action, through the router that exists: the command runs on the new chord and not on the old, a chord that conflicts is refused, a reset gives the
// defaults back, a suggestion does nothing until it is accepted, and a composition or AltGr press is not a chord.

afterEach(() => {
  cleanup();
  provideKeymapBindings(window, undefined);
  document.body.replaceChildren();
  vi.restoreAllMocks();
});

function setup(platform = 'MacIntel') {
  vi.spyOn(navigator, 'platform', 'get').mockReturnValue(platform);
  const button = document.body.appendChild(document.createElement('button'));
  button.focus();
  return button;
}

function actionItem(id: string, keybinding: string, plugin = 'fixture'): ActionItemV1 {
  return {
    ref: { action: id, target: { pluginID: plugin, route: { connection: 'one' } } },
    descriptor: { id, label: id, icon: '', description: '', effect: 'write', scope: 'plugin', streaming: false, keybinding },
  };
}

function runnerOf() {
  return {
    runAction: vi.fn<ActionRunner['runAction']>().mockResolvedValue(undefined),
    runBulk: vi.fn<ActionRunner['runBulk']>(),
    runDelete: vi.fn<ActionRunner['runDelete']>(),
    subscribe: () => () => undefined,
    getSnapshot: () => null,
    getPending: () => undefined,
    pending: () => false,
    busy: () => false,
    dispose: () => undefined,
  } satisfies ActionRunner;
}

describe('a host command', () => {
  async function mounted() {
    const button = setup();
    const { bindings } = await memoryBindings({ platform: 'mac' });
    provideKeymapBindings(window, bindings);
    const panel = staticPanel();
    renderHook(() => {
      useKeymapBindings();
      usePanelChords(panel.store);
    });
    const open = () => panel.store.getSnapshot().open;
    const press = (init: KeyboardEventInit) => fireEvent.keyDown(button, init);
    return { bindings, open, press, panel };
  }

  const old = { code: 'KeyJ', key: 'j', metaKey: true };
  const next = { code: 'KeyY', key: 'y', metaKey: true, shiftKey: true };

  it('runs on the chord a person gave it, and the old chord stops', async () => {
    const { bindings, open, press } = await mounted();
    expect(open()).toBe(false);
    expect(press(old)).toBe(false);
    expect(open()).toBe(true);
    press(old);
    expect(open()).toBe(false);

    expect(await bindings.setCommand('host.panel.toggle', 'Mod+Shift+Y')).toBeUndefined();
    expect(press(old)).toBe(true);
    expect(open()).toBe(false);
    expect(press(next)).toBe(false);
    expect(open()).toBe(true);
  });

  it('refuses a chord that another command holds, or that is the owners\'', async () => {
    const { bindings } = await mounted();
    expect(await bindings.setCommand('host.panel.maximize', 'Mod+J')).toBe('collision');
    expect(await bindings.setCommand('host.panel.toggle', 'Mod+C')).toBe('reserved');
    expect(await bindings.setCommand('host.panel.toggle', 'Mod+Shift')).toBe('invalid');
    // A person who frees a chord may then give it to another command.
    expect(await bindings.clearCommand('host.panel.toggle')).toBeUndefined();
    expect(await bindings.setCommand('host.panel.maximize', 'Mod+J')).toBeUndefined();
  });

  it('gives its default back on reset, one command or all of them', async () => {
    const { bindings, open, press } = await mounted();
    await bindings.setCommand('host.panel.toggle', 'Mod+Shift+Y');
    await bindings.setCommand('host.panel.maximize', 'Mod+Shift+U');
    expect(await bindings.resetCommand('host.panel.toggle')).toBeUndefined();
    press(old);
    expect(open()).toBe(true);
    expect(bindings.getSnapshot().commands.has('host.panel.maximize')).toBe(true);
    expect(await bindings.resetAll()).toBeUndefined();
    expect(bindings.getSnapshot().commands.size).toBe(0);
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.maximize')).toBe('Mod+Shift+J');
  });

  it('is not run by a composition, an input method key or AltGr', async () => {
    const { bindings, open, press } = await mounted();
    await bindings.setCommand('host.panel.toggle', 'Mod+Shift+Y');
    expect(press({ ...next, isComposing: true })).toBe(true);
    expect(press({ ...next, keyCode: 229 })).toBe(true);
    expect(press({ ...next, modifierAltGraph: true })).toBe(true);
    expect(open()).toBe(false);
    expect(press(next)).toBe(false);
    expect(open()).toBe(true);
  });
});

describe('an action suggestion', () => {
  const suggested = 'Mod+Alt+R';

  async function mounted(items: readonly ActionItemV1[]) {
    const button = setup();
    const { bindings } = await memoryBindings({ platform: 'mac' });
    provideKeymapBindings(window, bindings);
    const runner = runnerOf();
    renderHook(() => {
      useActionChords({ active: () => items, current: () => true, runner });
    });
    return { bindings, runner, press: () => fireEvent.keyDown(button, { code: 'KeyR', key: '®', metaKey: true, altKey: true }) };
  }

  it('does nothing until the person accepts it, and then runs', async () => {
    const item = actionItem('restart', suggested);
    const { bindings, runner, press } = await mounted([item]);
    expect(press()).toBe(true);
    expect(runner.runAction).not.toHaveBeenCalled();
    expect(await bindings.setAction(actionChordKey(item), suggested, undefined)).toBeUndefined();
    expect(press()).toBe(false);
    expect(runner.runAction).toHaveBeenCalledOnce();
  });

  it('is accepted all together for a plugin, except the ones that conflict', async () => {
    const [one, two, three] = [actionItem('one', 'Mod+Shift+G'), actionItem('two', 'Mod+Shift+G'), actionItem('three', 'Mod+Shift+H')];
    const { bindings } = await mounted([one, two, three]);
    const answer = await bindings.acceptActions([one, two, three].map((item) => ({ identity: actionChordKey(item), chord: item.descriptor.keybinding ?? '' })));
    expect(answer.saved.map(({ action }) => action)).toEqual(['one', 'three']);
    expect(answer.skipped).toEqual([{ identity: actionChordKey(two), problem: 'collision' }]);
    expect(bindings.getSnapshot().actions.map(({ action }) => action)).toEqual(['one', 'three']);
  });

  it('is refused the chord of a host command a person gave, and that command is named by the conflict', async () => {
    const item = actionItem('restart', 'Mod+Shift+Y');
    const { bindings } = await mounted([item]);
    await bindings.setCommand('host.panel.toggle', 'Mod+Shift+Y');
    expect(bindings.validateAction(actionChordKey(item), 'Mod+Shift+Y')).toBe('collision');
    expect(bindings.getSnapshot().keymap.conflict('action:x', ['global'], 'Mod+Shift+Y')?.command).toBe('host.panel.toggle');
  });
});
