import { cleanup, fireEvent, renderHook, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createActionRunner, type ActionRunner } from '../run';
import { createActionStore } from '../store';
import type { ActionItemV1 } from '../types';
import {
  ACTION_CHORD_STORAGE_KEY,
  actionChordKey,
  createActionChordBindings,
  projectChords,
  useActionChordBindings,
  useActionChords,
  type ActionChordLock,
} from './chords';

const suggested = 'Mod+Alt+R';
const custom = 'Mod+Shift+G';

function action(type = 'fixture/a', incarnation = 'one'): ActionItemV1 {
  return {
    ref: {
      action: 'restart',
      target: {
        pluginID: 'fixture', route: { connection: 'one' },
        reference: { address: { provider: 'fixture', authority: 'one', type, scope: [], id: 'one' }, incarnation },
      },
    },
    descriptor: { id: 'restart', label: 'Restart', icon: '', description: '', effect: 'write', scope: 'instance', streaming: false, keybinding: suggested },
  };
}

function memory() {
  const values = new Map<string, string>();
  return { getItem: (key: string) => values.get(key) ?? null, setItem: (key: string, value: string) => {
    values.set(key, value); 
  } };
}

const immediateLock: ActionChordLock = async apply => apply();

function holdWrites() {
  const pending: Array<() => void> = [];
  const lock: ActionChordLock = async <T>(apply: () => T) => {
    const { promise, resolve } = Promise.withResolvers<T>();
    pending.push(() => {
      resolve(apply());
    });
    return promise;
  };

  return {
    lock,
    release: () => {
      for (const admit of pending) {
        admit();
      }

      pending.length = 0;
    },
  };
}

function observingRunner() {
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

function allowWindowWrites(): void {
  Object.defineProperty(window.navigator, 'locks', {
    configurable: true,
    value: { request: async (_name: string, apply: () => unknown) => Promise.resolve(apply()) },
  });
}

afterEach(() => {
  cleanup();
  window.localStorage.removeItem(ACTION_CHORD_STORAGE_KEY);
  Reflect.deleteProperty(window.navigator, 'locks');
  vi.restoreAllMocks();
});

describe('accepted action shortcuts', () => {
  it('needs acceptance, then persists a rebind instead of the descriptor suggestion', async () => {
    const item = action();
    const storage = memory();
    const bindings = createActionChordBindings(storage, immediateLock);
    const key = actionChordKey(item);
    expect(projectChords([item], bindings.snapshot(), 'mac')).toEqual([]);

    expect(await bindings.set(key, suggested, undefined)).toBeUndefined();
    expect(projectChords([item], bindings.snapshot(), 'mac')).toEqual([{ item, chord: suggested }]);
    expect(await bindings.set(key, custom, bindings.snapshot()[0]?.revision)).toBeUndefined();

    const restored = createActionChordBindings(storage, immediateLock);
    expect(projectChords([item], restored.snapshot(), 'mac')).toEqual([{ item, chord: custom }]);
    expect(await restored.remove(key, restored.snapshot()[0]?.revision)).toBeUndefined();
    expect(projectChords([item], bindings.snapshot(), 'mac')).toEqual([]);
  });

  it('resolves concurrent claims using the latest bindings and rejects a stale edit or removal', async () => {
    const storage = memory();
    const { lock, release } = holdWrites();
    const first = createActionChordBindings(storage, lock);
    const second = createActionChordBindings(storage, lock);
    const one = action();
    const two = action('fixture/b');
    const firstKey = actionChordKey(one);
    const secondKey = actionChordKey(two);

    const winning = first.set(firstKey, custom, undefined);
    const colliding = second.set(secondKey, 'Shift+Meta+G', undefined);
    const staleEdit = second.set(firstKey, suggested, undefined);
    const staleRemove = second.remove(firstKey, undefined);
    const reserved = second.set(secondKey, 'Mod+K', undefined);
    const independent = second.set(secondKey, suggested, undefined);
    expect(first.snapshot()).toEqual([]);
    release();

    expect(await Promise.all([winning, colliding, staleEdit, staleRemove, reserved, independent]))
      .toEqual([undefined, 'collision', 'changed', 'changed', 'reserved', undefined]);
    expect(projectChords([two], second.snapshot(), 'mac')).toEqual([{ item: two, chord: suggested }]);
    expect(projectChords([one, two], first.snapshot(), 'mac')).toEqual([{ item: one, chord: custom }, { item: two, chord: suggested }]);
  });

  it.each(['rebind', 'clear'] as const)('rejects stale saves and clears after another window restores an assignment after %s', async (change) => {
    const storage = memory();
    const remote = createActionChordBindings(storage, immediateLock);
    const { lock, release } = holdWrites();
    const editor = createActionChordBindings(storage, lock);
    const key = actionChordKey(action());
    expect(await remote.set(key, suggested, undefined)).toBeUndefined();
    const revision = editor.snapshot()[0]?.revision;
    const staleSave = editor.set(key, 'Control+Shift+Y', revision);
    const staleClear = editor.remove(key, revision);

    if (change === 'rebind') {
      expect(await remote.set(key, custom, revision)).toBeUndefined();
    } else {
      expect(await remote.remove(key, revision)).toBeUndefined();
    }

    expect(await remote.set(key, suggested, remote.snapshot()[0]?.revision)).toBeUndefined();
    release();

    expect(await Promise.all([staleSave, staleClear])).toEqual(['changed', 'changed']);
    expect(remote.get(key)).toBe(suggested);
  });

  it('does not write when a window cannot acquire the cross-window lock', async () => {
    Object.defineProperty(window.navigator, 'locks', { configurable: true, value: undefined });
    const { result } = renderHook(useActionChordBindings);
    expect(await result.current.set(actionChordKey(action()), custom, undefined)).toBe('storage');
    expect(result.current.snapshot()).toEqual([]);
  });

  it('does not advertise a chord that has two foreground targets or a disabled target', async () => {
    const item = action();
    const other = action('fixture/a', 'two');
    const bindings = createActionChordBindings(memory(), immediateLock);
    await bindings.set(actionChordKey(item), custom, undefined);
    expect(projectChords([item, other], bindings.snapshot(), 'mac')).toEqual([]);
    expect(projectChords([{ ...item, disabledReason: 'No longer ready' }], bindings.snapshot(), 'mac')).toEqual([]);
  });
});

describe('running a shortcut in the host', () => {
  it('tracks active action evidence and invalidates a deferred run after replacement or rebind', async () => {
    vi.spyOn(navigator, 'platform', 'get').mockReturnValue('MacIntel');
    allowWindowWrites();
    const first = action();
    const replacement = action('fixture/a', 'two');
    let active: readonly ActionItemV1[] = [];
    let allowed = true;
    const runner = observingRunner();
    const { runAction } = runner;
    const host = {
      active: vi.fn(() => active),
      current: (item: ActionItemV1) => allowed && active.includes(item),
      runner,
    };
    const { result } = renderHook(() => {
      useActionChords(host);
      return useActionChordBindings();
    });
    const key = actionChordKey(first);
    const button = document.body.appendChild(document.createElement('button'));
    button.focus();
    const press = () => fireEvent.keyDown(button, { code: 'KeyR', key: '®', metaKey: true, altKey: true });

    active = [first];
    expect(press()).toBe(true);
    expect(host.active).not.toHaveBeenCalled();
    await result.current.set(key, suggested, undefined);
    expect(fireEvent.keyDown(button, { code: 'KeyT', key: '†', metaKey: true, altKey: true })).toBe(true);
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
    const supplied = runAction.mock.calls[0]?.[1]?.current;
    expect(supplied?.()).toBe(true);

    active = [replacement];
    expect(supplied?.()).toBe(false);
    expect(press()).toBe(false);
    expect(runAction.mock.calls[1]?.[0]).toBe(replacement);
    const current = runAction.mock.calls[1]?.[1]?.current;
    await result.current.set(key, custom, result.current.snapshot()[0]?.revision);
    expect(current?.()).toBe(false);
    expect(press()).toBe(true);
    expect(runAction).toHaveBeenCalledTimes(2);
    button.remove();
  });

  it('retires a draft if another window restores the same shortcut before its notification arrives', async () => {
    vi.spyOn(navigator, 'platform', 'get').mockReturnValue('MacIntel');
    allowWindowWrites();
    const { ref: { target }, descriptor } = action();
    const store = createActionStore(async () => [{ ...descriptor, paramsSchema: { type: 'object' } }]);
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
      const { result } = renderHook(() => {
        useActionChords({ active: () => items, current: store.current, runner });
        return useActionChordBindings();
      });
      const remote = createActionChordBindings(window.localStorage, immediateLock);
      const storageEvent = () => fireEvent(window, new StorageEvent('storage', { key: ACTION_CHORD_STORAGE_KEY }));
      expect(await result.current.set(key, suggested, undefined)).toBeUndefined();

      control.focus();
      const press = () => fireEvent.keyDown(control, { code: 'KeyR', key: '®', metaKey: true, altKey: true });
      expect(press()).toBe(false);
      const draft = runner.getSnapshot();
      expect(draft?.kind).toBe('parameters');

      expect(await remote.set(otherKey, 'Control+Shift+Y', undefined)).toBeUndefined();
      storageEvent();
      expect(runner.getSnapshot()).toBe(draft);

      const assignedRevision = () => remote.snapshot().find(binding => binding.resourceType === key.resourceType)?.revision;
      expect(await remote.set(key, custom, assignedRevision())).toBeUndefined();
      expect(await remote.set(key, suggested, assignedRevision())).toBeUndefined();
      expect(result.current.get(key)).toBe(suggested);
      storageEvent();
      await waitFor(() => {
        expect(runner.getSnapshot()).toMatchObject({
          kind: 'failure', message: 'This action is no longer available for the current target.',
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
    allowWindowWrites();
    const item = action();
    const runner = observingRunner();
    const { runAction } = runner;
    const { result } = renderHook(() => {
      useActionChords({ active: () => [item], current: () => true, runner });
      return useActionChordBindings();
    });
    await result.current.set(actionChordKey(item), suggested, undefined);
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
    control.addEventListener('keydown', event => {
      event.preventDefault(); 
    }, { once: true });
    press();
    fireEvent.keyDown(control, { ...init, isComposing: true });
    fireEvent.keyDown(control, { ...init, modifierAltGraph: true });
    fireEvent.keyDown(control, { ...init, repeat: true });
    const next = area.appendChild(document.createElement('button'));
    control.addEventListener('keydown', () => {
      next.focus(); 
    }, { once: true });
    expect(press()).toBe(true);
    expect(next).toHaveFocus();
    expect(runAction).not.toHaveBeenCalled();
    slotted.focus();
    expect(press(slotted)).toBe(false);
    expect(runAction).toHaveBeenCalledOnce();
    area.remove();
  });
});
