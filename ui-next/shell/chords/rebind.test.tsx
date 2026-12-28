import { cleanup, fireEvent, renderHook } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { actionChordKey, useActionChords } from '../../plugins/host/actions/project/chords';
import { provideKeymapBindings } from './windowBindings';
import type { ActionRunner } from '../../plugins/host/actions/run';
import type { ActionItemV1 } from '../../plugins/host/actions/types';
import { staticPanel } from '../panel/testing';
import { usePanelChords } from '../panel/usePanelChords';
import { boot } from '../core/tabs/testing';
import { useTabChords } from '../tabs/useTabChords';
import { memoryBindings, useWindowKeymap } from './testing';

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
    descriptor: {
      id,
      label: id,
      icon: '',
      description: '',
      effect: 'write',
      scope: 'plugin',
      streaming: false,
      keybinding,
    },
  };
}

function runnerOf() {
  return {
    runAction: vi.fn<ActionRunner['runAction']>().mockResolvedValue(undefined),
    runBulk: vi.fn<ActionRunner['runBulk']>(),
    runDelete: vi.fn<ActionRunner['runDelete']>(),
    askPage: vi.fn<ActionRunner['askPage']>(),
    subscribe: () => () => undefined,
    getSnapshot: () => null,
    getPending: () => undefined,
    pending: () => false,
    busy: () => false,
    front: () => false,
    raise: () => false,
    dispose: () => undefined,
  } satisfies ActionRunner;
}

describe('a host command', () => {
  async function mounted() {
    const button = setup();
    const { bindings } = await memoryBindings({ platform: 'mac' });
    const panel = staticPanel();
    renderHook(() => {
      useWindowKeymap(bindings);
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

  it("refuses a chord that another command holds, or that is the owners'", async () => {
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

  it('runs on a chord with no Control or Command that the person chose, and leaves a key that nothing binds alone', async () => {
    const { bindings, open, press } = await mounted();
    expect(await bindings.setCommand('host.panel.toggle', 'F8')).toBeUndefined();
    expect(press({ code: 'F8', key: 'F8' })).toBe(false);
    expect(open()).toBe(true);
    expect(await bindings.setCommand('host.panel.toggle', 'Alt+Shift+P')).toBeUndefined();
    expect(press({ code: 'KeyP', key: 'P', altKey: true, shiftKey: true })).toBe(false);
    expect(open()).toBe(false);
    expect(await bindings.setCommand('host.panel.toggle', 'Alt+]')).toBeUndefined();
    expect(press({ code: 'BracketRight', key: ']', altKey: true })).toBe(false);
    expect(open()).toBe(true);
    expect(press({ code: 'F9', key: 'F9' })).toBe(true);
    expect(press({ code: 'KeyC', key: 'c', metaKey: true })).toBe(true);
    expect(open()).toBe(true);
  });

  it("leaves a terminal, an editor and a text field every key but the host's own", async () => {
    const { bindings, open } = await mounted();
    expect(await bindings.setCommand('host.panel.toggle', 'Control+D')).toBeUndefined();
    const control = { code: 'KeyD', key: 'd', ctrlKey: true };
    const terminal = document.body.appendChild(document.createElement('div'));
    terminal.className = 'xterm';
    const screen = terminal.appendChild(document.createElement('textarea'));
    const field = document.body.appendChild(document.createElement('input'));
    const editor = document.body.appendChild(document.createElement('div'));
    editor.setAttribute('data-ov-editor-input', '');
    const inEditor = editor.appendChild(document.createElement('button'));
    for (const target of [screen, field, inEditor]) {
      expect(fireEvent.keyDown(target, control)).toBe(true);
    }

    expect(open()).toBe(false);
    // Anywhere else the chord is the shell's.
    expect(
      fireEvent.keyDown(document.body.appendChild(document.createElement('button')), control),
    ).toBe(false);
    expect(open()).toBe(true);

    // What the host keeps for itself stays the window's wherever the focus is: Toggle Panel on its own chord again, in the same field.
    expect(await bindings.resetCommand('host.panel.toggle')).toBeUndefined();
    expect(fireEvent.keyDown(field, { code: 'KeyJ', key: 'j', metaKey: true })).toBe(false);
    expect(open()).toBe(false);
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

describe('a host command bound to a key that types', () => {
  // Next Tab on J and on Alt+N: a route that runs in the bubble phase is asked as much as one in the capture phase, and the window answers the key where a person is not typing.
  async function mounted() {
    const button = setup('Win32');
    const { bindings } = await memoryBindings({ platform: 'other' });
    const fixture = boot({ home: false });
    fixture.openAll(['first', 'second']);
    renderHook(() => {
      useWindowKeymap(bindings);
      useTabChords(fixture.store, undefined);
    });
    return { bindings, fixture, button };
  }

  /** What a person types in: a text field, and the editable part of a CodeMirror editor. */
  function fields(): readonly Element[] {
    const field = document.body.appendChild(document.createElement('input'));
    const editor = document.body.appendChild(document.createElement('div'));
    editor.className = 'cm-editor';
    const content = editor.appendChild(document.createElement('div'));
    content.setAttribute('contenteditable', 'true');
    return [field, content];
  }

  it.each([
    ['J', { code: 'KeyJ', key: 'j' }],
    ['Alt+N', { code: 'KeyN', key: 'n', altKey: true }],
  ] as const)(
    'leaves %s to a field and an editor, and answers it anywhere else',
    async (chord, press) => {
      const { bindings, fixture, button } = await mounted();
      expect(await bindings.setCommand('host.tab.next', chord)).toBeUndefined();
      const before = fixture.active();
      for (const target of fields()) {
        expect(fireEvent.keyDown(target, press)).toBe(true);
        expect(fixture.active()).toBe(before);
      }

      expect(fireEvent.keyDown(button, press)).toBe(false);
      expect(fixture.active()).not.toBe(before);
    },
  );

  it("still answers a chord of the host's own in a field", async () => {
    const { fixture } = await mounted();
    const [field] = fields();
    const before = fixture.active();
    // Control Shift Tab is Previous Tab: a host chord, which stays the window's wherever the focus is.
    expect(
      fireEvent.keyDown(field, { code: 'Tab', key: 'Tab', ctrlKey: true, shiftKey: true }),
    ).toBe(false);
    expect(fixture.active()).not.toBe(before);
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
      useWindowKeymap(bindings);
      useActionChords({
        active: () => items,
        current: () => true,
        gone: () => false,
        pin: () => () => true,
        runner,
      });
    });
    return {
      bindings,
      runner,
      press: () =>
        fireEvent.keyDown(button, { code: 'KeyR', key: '®', metaKey: true, altKey: true }),
    };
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
    const [one, two, three] = [
      actionItem('one', 'Mod+Shift+G'),
      actionItem('two', 'Mod+Shift+G'),
      actionItem('three', 'Mod+Shift+H'),
    ];
    const { bindings } = await mounted([one, two, three]);
    const answer = await bindings.acceptActions(
      [one, two, three].map((item) => ({
        identity: actionChordKey(item),
        chord: item.descriptor.keybinding ?? '',
      })),
    );
    expect(answer.saved.map(({ action }) => action)).toEqual(['one', 'three']);
    expect(answer.skipped).toEqual([{ identity: actionChordKey(two), problem: 'collision' }]);
    expect(bindings.getSnapshot().actions.map(({ action }) => action)).toEqual(['one', 'three']);
  });

  it('is refused the chord of a host command a person gave, and that command is named by the conflict', async () => {
    const item = actionItem('restart', 'Mod+Shift+Y');
    const { bindings } = await mounted([item]);
    await bindings.setCommand('host.panel.toggle', 'Mod+Shift+Y');
    expect(bindings.validateAction(actionChordKey(item), 'Mod+Shift+Y')).toBe('collision');
    expect(
      bindings.getSnapshot().keymap.conflict('action:x', ['global'], 'Mod+Shift+Y')?.command,
    ).toBe('host.panel.toggle');
  });
});
