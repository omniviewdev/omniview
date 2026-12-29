import { cleanup, fireEvent, renderHook, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import {
  customDocument,
  memoryBindings,
  memoryHost,
  useWindowKeymap,
} from '../../../../shell/chords/testing';
import { createActionRunner, type ActionRunner } from '../run';
import { createActionStore } from '../store';
import type { ActionItemV1 } from '../types';
import { provideKeymapBindings } from '../../../../shell/chords/windowBindings';
import { actionChordKey, projectChords, useActionChords } from './chords';

const suggested = 'Mod+Alt+R';
const custom = 'Mod+Shift+G';

function action(type = 'fixture/a', incarnation = 'one'): ActionItemV1 {
  return {
    ref: {
      action: 'restart',
      target: {
        pluginID: 'fixture',
        route: { connection: 'one' },
        reference: {
          address: { provider: 'fixture', authority: 'one', type, scope: [], id: 'one' },
          incarnation,
        },
      },
    },
    descriptor: {
      id: 'restart',
      label: 'Restart',
      icon: '',
      description: '',
      effect: 'write',
      scope: 'instance',
      streaming: false,
      keybinding: suggested,
    },
  };
}

function observingRunner() {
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

afterEach(() => {
  cleanup();
  provideKeymapBindings(window, undefined);
  vi.restoreAllMocks();
});

describe('accepted action shortcuts', () => {
  it('needs acceptance, then persists a rebind instead of the descriptor suggestion', async () => {
    const item = action();
    const { bindings, host } = await memoryBindings();
    const key = actionChordKey(item);
    expect(projectChords([item], bindings.getSnapshot().actions, 'mac')).toEqual([]);

    expect(await bindings.setAction(key, suggested, undefined)).toBeUndefined();
    expect(projectChords([item], bindings.getSnapshot().actions, 'mac')).toMatchObject([
      { item, chord: suggested },
    ]);
    expect(
      await bindings.setAction(key, custom, bindings.getSnapshot().actions[0]?.revision),
    ).toBeUndefined();

    const restored = (await memoryBindings({ host })).bindings;
    expect(projectChords([item], restored.getSnapshot().actions, 'mac')).toMatchObject([
      { item, chord: custom },
    ]);
    expect(
      await restored.removeAction(key, restored.getSnapshot().actions[0]?.revision),
    ).toBeUndefined();
    expect(projectChords([item], restored.getSnapshot().actions, 'mac')).toEqual([]);
  });

  it('resolves concurrent claims against the latest document and rejects a stale edit or removal', async () => {
    const host = memoryHost();
    const first = (await memoryBindings({ host })).bindings;
    const second = (await memoryBindings({ host })).bindings;
    const one = action();
    const two = action('fixture/b');
    const [firstKey, secondKey] = [actionChordKey(one), actionChordKey(two)];

    const winning = first.setAction(firstKey, custom, undefined);
    const colliding = second.setAction(secondKey, 'Shift+Meta+G', undefined);
    const staleEdit = second.setAction(firstKey, suggested, undefined);
    const staleRemove = second.removeAction(firstKey, undefined);
    const reserved = second.setAction(secondKey, 'Mod+K', undefined);
    const independent = second.setAction(secondKey, suggested, undefined);
    expect(
      await Promise.all([winning, colliding, staleEdit, staleRemove, reserved, independent]),
    ).toEqual([undefined, 'collision', 'changed', 'changed', 'reserved', undefined]);
    expect(projectChords([one, two], second.getSnapshot().actions, 'mac')).toMatchObject([
      { item: one, chord: custom },
      { item: two, chord: suggested },
    ]);
  });

  it.each(['rebind', 'clear'] as const)(
    'rejects stale saves and clears after another window restores an assignment after %s',
    async (change) => {
      const host = memoryHost();
      const remote = (await memoryBindings({ host })).bindings;
      const { bindings: editor, document: editing } = await memoryBindings({ host });
      const key = actionChordKey(action());
      expect(await remote.setAction(key, suggested, undefined)).toBeUndefined();
      await editing.read();
      const revision = remote.getSnapshot().actions[0]?.revision;
      if (change === 'rebind') {
        expect(await remote.setAction(key, custom, revision)).toBeUndefined();
      } else {
        expect(await remote.removeAction(key, revision)).toBeUndefined();
      }

      expect(
        await remote.setAction(key, suggested, remote.getSnapshot().actions[0]?.revision),
      ).toBeUndefined();
      expect(await editor.setAction(key, 'Control+Shift+Y', revision)).toBe('changed');
      expect(await editor.removeAction(key, revision)).toBe('changed');
      expect(remote.getSnapshot().actions[0]?.chord).toBe(suggested);
    },
  );

  it('does not write when the host cannot be asked, and keeps nothing', async () => {
    const { createKeymapBindings } = await import('../../../../shell/chords/bindings');
    const bindings = createKeymapBindings(undefined, { platform: 'mac', nativeWindow: true });
    expect(await bindings.setAction(actionChordKey(action()), custom, undefined)).toBe('storage');
    expect(bindings.getSnapshot().actions).toEqual([]);
  });

  it('does not advertise a chord that has two foreground targets or a disabled target', async () => {
    const item = action();
    const other = action('fixture/a', 'two');
    const { bindings } = await memoryBindings();
    await bindings.setAction(actionChordKey(item), custom, undefined);
    expect(projectChords([item, other], bindings.getSnapshot().actions, 'mac')).toEqual([]);
    expect(
      projectChords(
        [{ ...item, disabledReason: 'No longer ready' }],
        bindings.getSnapshot().actions,
        'mac',
      ),
    ).toEqual([]);
  });
});

describe('running a shortcut in the host', () => {
  it('tracks active action evidence and invalidates a deferred run after replacement or rebind', async () => {
    vi.spyOn(navigator, 'platform', 'get').mockReturnValue('MacIntel');
    const { bindings } = await memoryBindings();
    provideKeymapBindings(window, bindings);
    const first = action();
    const replacement = action('fixture/a', 'two');
    let active: readonly ActionItemV1[] = [];
    let allowed = true;
    const runner = observingRunner();
    const { runAction } = runner;
    const host = {
      active: vi.fn(() => active),
      current: (item: ActionItemV1) => allowed && active.includes(item),
      gone: () => false,
      pin: () => () => true,
      runner,
    };
    renderHook(() => {
      useWindowKeymap(bindings);
      useActionChords(host);
    });
    const key = actionChordKey(first);
    const button = document.body.appendChild(document.createElement('button'));
    button.focus();
    const press = () =>
      fireEvent.keyDown(button, { code: 'KeyR', key: '®', metaKey: true, altKey: true });

    active = [first];
    expect(press()).toBe(true);
    expect(host.active).not.toHaveBeenCalled();
    await bindings.setAction(key, suggested, undefined);
    expect(fireEvent.keyDown(button, { code: 'KeyT', key: '†', metaKey: true, altKey: true })).toBe(
      true,
    );
    expect(host.active).not.toHaveBeenCalled();

    active = [];
    expect(press()).toBe(true);
    expect(host.active).toHaveBeenCalledOnce();
    active = [first];
    allowed = false;
    expect(press()).toBe(true);
    allowed = true;
    expect(press()).toBe(false);
    expect(runAction).toHaveBeenCalledTimes(1);
    expect(runAction.mock.calls[0]?.[0]).toBe(first);
    const follow = runAction.mock.calls[0]?.[1]?.follow;
    expect(follow?.()).toBe(first);

    // Another object in its place is not the one the shortcut ran on.
    active = [replacement];
    expect(follow?.()).not.toBe(replacement);
    expect(press()).toBe(false);
    expect(runAction.mock.calls[1]?.[0]).toBe(replacement);
    const current = runAction.mock.calls[1]?.[1]?.current;
    expect(current?.()).toBe(true);
    await bindings.setAction(key, custom, bindings.getSnapshot().actions[0]?.revision);
    expect(current?.()).toBe(false);
    expect(press()).toBe(true);
    expect(runAction).toHaveBeenCalledTimes(2);
    button.remove();
  });

  it('gives a key back to the tabs when the plugin of the action that has it is not there any more', async () => {
    vi.spyOn(navigator, 'platform', 'get').mockReturnValue('MacIntel');
    const host = memoryHost();
    host.write(() =>
      customDocument({
        kind: 'action',
        ...actionChordKey(action()),
        chord: 'Mod+[',
        revision: 'one',
      }),
    );
    const { bindings } = await memoryBindings({ host });
    provideKeymapBindings(window, bindings);
    const run = vi.fn();
    const runner = observingRunner();
    let active: readonly ActionItemV1[] = [];
    let gone = false;
    renderHook(() => {
      useWindowKeymap(bindings);
      useActionChords(
        {
          active: () => active,
          current: () => true,
          gone: () => false,
          pin: () => () => true,
          runner,
        },
        run,
        () => gone,
      );
    });
    const button = document.body.appendChild(document.createElement('button'));
    button.focus();
    const press = () => fireEvent.keyDown(button, { code: 'BracketLeft', key: '[', metaKey: true });

    // The plugin is there and has no such action on this page: the key is still the person's choice for it.
    expect(press()).toBe(true);
    expect(run).not.toHaveBeenCalled();
    gone = true;
    expect(press()).toBe(false);
    expect(run).toHaveBeenCalledExactlyOnceWith('host.tab.back');

    // An action that the page offers runs, whatever is said of its plugin.
    active = [action()];
    expect(press()).toBe(false);
    expect(runner.runAction).toHaveBeenCalledOnce();
    expect(run).toHaveBeenCalledOnce();
    button.remove();
  });

  it('retires a draft if another window restores the same shortcut before its notification arrives', async () => {
    vi.spyOn(navigator, 'platform', 'get').mockReturnValue('MacIntel');
    const { bindings, host: memory, document: held } = await memoryBindings();
    provideKeymapBindings(window, bindings);
    const {
      ref: { target },
      descriptor,
    } = action();
    const store = createActionStore(async () => [
      { ...descriptor, paramsSchema: { type: 'object' } },
    ]);
    store.retain(target);
    const runner = createActionRunner(store);
    const control = document.body.appendChild(document.createElement('button'));
    try {
      await waitFor(() => {
        expect(store.items(target)).toHaveLength(1);
      });
      const items = store.items(target);
      const key = actionChordKey(items[0]);
      const otherKey = actionChordKey(action('fixture/b'));
      renderHook(() => {
        useWindowKeymap(bindings);
        useActionChords({
          active: () => items,
          current: store.current,
          gone: () => false,
          pin: () => () => true,
          runner,
        });
      });
      const { bindings: remote, document: remoteHeld } = await memoryBindings({ host: memory });
      expect(await bindings.setAction(key, suggested, undefined)).toBeUndefined();

      control.focus();
      const press = () =>
        fireEvent.keyDown(control, { code: 'KeyR', key: '®', metaKey: true, altKey: true });
      expect(press()).toBe(false);
      const draft = runner.getSnapshot();
      expect(draft?.kind).toBe('parameters');

      expect(await remote.setAction(otherKey, 'Control+Shift+Y', undefined)).toBeUndefined();
      await held.read();
      expect(runner.getSnapshot()).toBe(draft);

      const assignedRevision = () =>
        remote.getSnapshot().actions.find((binding) => binding.resourceType === key.resourceType)
          ?.revision;
      await remoteHeld.read();
      expect(await remote.setAction(key, custom, assignedRevision())).toBeUndefined();
      expect(await remote.setAction(key, suggested, assignedRevision())).toBeUndefined();
      await held.read();
      await waitFor(() => {
        expect(runner.getSnapshot()).toMatchObject({
          kind: 'failure',
          message: 'This action is no longer available for the current target.',
        });
      });
      expect(press()).toBe(false);
      expect(runner.getSnapshot()).toMatchObject({ kind: 'parameters' });
    } finally {
      control.remove();
      runner.dispose();
      store.dispose();
    }
  });

  it('does not take keyboard input from a field, editor, terminal, recorder, modal or descendant handler', async () => {
    vi.spyOn(navigator, 'platform', 'get').mockReturnValue('Win32');
    const { bindings } = await memoryBindings({ platform: 'other' });
    provideKeymapBindings(window, bindings);
    const item = action();
    const runner = observingRunner();
    const { runAction } = runner;
    renderHook(() => {
      useWindowKeymap(bindings);
      useActionChords({
        active: () => [item],
        current: () => true,
        gone: () => false,
        pin: () => () => true,
        runner,
      });
    });
    await bindings.setAction(actionChordKey(item), suggested, undefined);
    const area = document.body.appendChild(document.createElement('div'));
    const control = area.appendChild(document.createElement('button'));
    control.focus();
    const init = { code: 'KeyR', key: 'r', ctrlKey: true, altKey: true, composed: true };
    const press = (target: Element = control) => fireEvent.keyDown(target, init);
    for (const attr of ['data-ov-editor-input', 'data-shell-chord-capture', 'contenteditable']) {
      area.setAttribute(attr, '');
      expect(press()).toBe(true);
      area.removeAttribute(attr);
    }

    area.setAttribute('data-shell-part', 'terminalScreen');
    expect(press()).toBe(true);
    area.removeAttribute('data-shell-part');
    expect(press(area.appendChild(document.createElement('input')))).toBe(true);
    const shadowHost = area.appendChild(document.createElement('div'));
    const shadow = shadowHost.attachShadow({ mode: 'open' });
    for (const root of [area, shadow]) {
      const dialog = root.appendChild(document.createElement('dialog'));
      const inside = dialog.appendChild(document.createElement('button'));
      dialog.open = true;
      inside.focus();
      expect(press(inside)).toBe(true);
      expect(runAction).not.toHaveBeenCalled();
      dialog.remove();
    }

    const slottedDialog = shadow.appendChild(document.createElement('dialog'));
    slottedDialog.open = true;
    const slot = slottedDialog.appendChild(document.createElement('slot'));
    const slotted = shadowHost.appendChild(document.createElement('button'));
    slotted.focus();
    expect(slotted).toHaveFocus();
    expect(press(slotted)).toBe(true);
    expect(runAction).not.toHaveBeenCalled();
    slottedDialog.replaceWith(slot);

    control.focus();
    control.addEventListener(
      'keydown',
      (event) => {
        event.preventDefault();
      },
      { once: true },
    );
    press();
    fireEvent.keyDown(control, { ...init, isComposing: true });
    fireEvent.keyDown(control, { ...init, modifierAltGraph: true });
    fireEvent.keyDown(control, { ...init, repeat: true });
    const next = area.appendChild(document.createElement('button'));
    control.addEventListener(
      'keydown',
      () => {
        next.focus();
      },
      { once: true },
    );
    expect(press()).toBe(true);
    expect(next).toHaveFocus();
    expect(runAction).not.toHaveBeenCalled();
    slotted.focus();
    expect(press(slotted)).toBe(false);
    expect(runAction).toHaveBeenCalledOnce();
    area.remove();
  });
});
