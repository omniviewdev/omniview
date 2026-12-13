import { act, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import type { PropsWithChildren } from 'react';
import { afterEach, describe, expect, it } from 'vitest';
import { ActionShortcutSettings } from '../../../plugins/host/actions/ActionShortcutSettings';
import { actionChordKey, createActionChordBindings, type ActionChordLock } from '../../../plugins/host/actions/project/chords';
import type { ActionItemV1 } from '../../../plugins/host/actions/types';
import { deferred } from '../../core/fields/testing';
import { ActionShortcutSettingsContext } from '../context';
import { mount, teardown } from '../testing';

afterEach(teardown);

function action(id: string, label: string, keybinding: string): ActionItemV1 {
  return {
    ref: { action: id, target: { pluginID: 'example', route: { connection: '' } } },
    descriptor: { id, label, keybinding, description: '', icon: '', scope: 'plugin', streaming: false, effect: 'write' },
  };
}

const first = action('first', 'First action', 'Mod+Shift+D');
const second = action('second', 'Second action', 'Mod+Shift+D');
const reserved = action('reserved', 'Reserved action', 'Mod+K');
const group = (name: string) => within(screen.getByRole('group', { name }));
const immediateLock: ActionChordLock = async (task) => task();

function rig(items: readonly ActionItemV1[], lock: ActionChordLock = immediateLock) {
  const values = new Map<string, string>();
  const storage = {
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => {
      values.set(key, value);
    },
  };
  const bindings = createActionChordBindings(storage, lock);
  const source = { active: () => items, subscribe: () => () => undefined };
  const view = <ActionShortcutSettings source={source} bindings={bindings} platform="other" />;
  return { view, bindings, storage };
}

function setup(items: readonly ActionItemV1[] = [first, second, reserved], lock?: ActionChordLock) {
  const { view, bindings, storage } = rig(items, lock);
  return { ...render(view), view, bindings, user: userEvent.setup(), storage };
}

function chord(input: HTMLElement, key: string, shiftKey = false) {
  fireEvent.keyDown(input, { code: `Key${key.toUpperCase()}`, key, ctrlKey: true, shiftKey });
}

describe('Action Shortcuts settings', () => {
  it('opens the action editor from Settings navigation', async () => {
    const { view, bindings } = rig([first]);
    const { user } = await mount({
      wrapper: ({ children }: PropsWithChildren) => (
        <ActionShortcutSettingsContext value={view}>{children}</ActionShortcutSettingsContext>
      ),
    });
    await user.click(screen.getByRole('treeitem', { name: 'Action Shortcuts' }));
    const settings = within(screen.getByRole('region', { name: 'Action Shortcuts' }));
    await user.click(settings.getByRole('button', { name: 'Use suggested shortcut' }));
    expect(settings.getByRole('button', { name: 'Change shortcut' })).toHaveFocus();
    expect(bindings.get(actionChordKey(first))).toBe('Mod+Shift+D');
  });

  it('keeps suggestions inactive, saves only an explicit acceptance, and offers a cleared suggestion without reactivating it', async () => {
    const { user, bindings, storage, unmount } = setup();
    const firstRow = group('First action');
    expect(firstRow.getByText('No shortcut set.')).toBeVisible();
    expect(bindings.get(actionChordKey(first))).toBeUndefined();

    await user.click(firstRow.getByRole('button', { name: 'Use suggested shortcut' }));
    expect(firstRow.getByRole('button', { name: 'Change shortcut' })).toHaveFocus();
    expect(createActionChordBindings(storage, immediateLock).get(actionChordKey(first))).toBe('Mod+Shift+D');
    const secondRow = group('Second action');
    const conflict = 'Already assigned to First action (example).';
    expect(secondRow.getByRole('button', { name: 'Use suggested shortcut' })).toHaveAccessibleDescription(conflict);
    expect(secondRow.getByText(conflict, { selector: ':not([hidden])' })).toBeVisible();

    const reservedRow = group('Reserved action');
    const reservedButton = reservedRow.getByRole('button', { name: 'Use suggested shortcut' });
    const reservedReason = 'This shortcut is reserved by Omniview or your platform.';
    expect(reservedButton).toHaveAttribute('aria-disabled', 'true');
    expect(reservedButton).toHaveAccessibleDescription(reservedReason);
    expect(reservedRow.getByText(reservedReason, { selector: ':not([hidden])' })).toBeVisible();

    await user.click(firstRow.getByRole('button', { name: 'Clear shortcut' }));
    expect(firstRow.getByRole('button', { name: 'Set shortcut' })).toHaveFocus();
    expect(firstRow.getByRole('button', { name: 'Use suggested shortcut' })).not.toHaveAttribute('aria-disabled');
    unmount();
    expect(createActionChordBindings(storage, immediateLock).get(actionChordKey(first))).toBeUndefined();
  });

  it('identifies actions with duplicate or empty labels in the editor and conflict text', async () => {
    const cascade = action('cascade', 'Merge', 'Mod+Shift+D');
    const squash = action('squash', 'Merge', 'Mod+Shift+D');
    const sync = action('sync', ' ', 'Mod+Shift+G');
    const { user, bindings } = setup([cascade, squash, sync]);

    const cascadeRow = group('Merge (cascade)');
    const squashRow = group('Merge (squash)');
    expect(group('sync').getByRole('button', { name: 'Use suggested shortcut' })).not.toHaveAttribute('aria-disabled');

    await user.click(squashRow.getByRole('button', { name: 'Use suggested shortcut' }));
    const conflict = 'Already assigned to Merge (example · squash).';
    expect(cascadeRow.getByRole('button', { name: 'Use suggested shortcut' })).toHaveAccessibleDescription(conflict);
    expect(cascadeRow.getByText(conflict, { selector: ':not([hidden])' })).toBeVisible();
    expect(bindings.get(actionChordKey(cascade))).toBeUndefined();
    expect(bindings.get(actionChordKey(squash))).toBe('Mod+Shift+D');
  });

  it('keeps the old shortcut during capture, rejects conflicts, and only changes it on Save', async () => {
    const { user, bindings } = setup([first, second]);
    const firstRow = group('First action');
    const secondRow = group('Second action');
    await user.click(firstRow.getByRole('button', { name: 'Use suggested shortcut' }));
    await user.click(secondRow.getByRole('button', { name: 'Set shortcut' }));
    const input = secondRow.getByRole('textbox', { name: 'New shortcut' });
    expect(input).toHaveFocus();

    chord(input, 'd', true);
    expect(secondRow.getByRole('button', { name: 'Save shortcut' })).toHaveAttribute('aria-disabled', 'true');
    expect(secondRow.getByRole('alert')).toHaveTextContent('Already assigned to First action (example).');
    expect(bindings.get(actionChordKey(first))).toBe('Mod+Shift+D');
    expect(bindings.get(actionChordKey(second))).toBeUndefined();

    chord(input, 'g', true);
    expect(bindings.get(actionChordKey(second))).toBeUndefined();
    await user.click(secondRow.getByRole('button', { name: 'Save shortcut' }));
    expect(bindings.get(actionChordKey(second))).toBe('Mod+Shift+G');
    expect(secondRow.getByRole('button', { name: 'Change shortcut' })).toHaveFocus();

    await user.click(secondRow.getByRole('button', { name: 'Change shortcut' }));
    chord(secondRow.getByRole('textbox', { name: 'New shortcut' }), 'y', true);
    expect(bindings.get(actionChordKey(second))).toBe('Mod+Shift+G');
    await user.keyboard('{Escape}');
    expect(secondRow.queryByRole('textbox')).not.toBeInTheDocument();
    expect(secondRow.getByRole('button', { name: 'Change shortcut' })).toHaveFocus();
    expect(bindings.get(actionChordKey(second))).toBe('Mod+Shift+G');
  });

  it('does not replace a more recent binding while an older edit is open', async () => {
    const { user, bindings } = setup([first]);
    const row = group('First action');
    await user.click(row.getByRole('button', { name: 'Set shortcut' }));
    chord(row.getByRole('textbox', { name: 'New shortcut' }), 'g', true);

    await act(async () => {
      await bindings.set(actionChordKey(first), 'Mod+Shift+D', undefined); 
    });
    expect(row.getByRole('alert')).toHaveTextContent('This shortcut changed.');
    const save = row.getByRole('button', { name: 'Save shortcut' });
    expect(save).toHaveAttribute('aria-disabled', 'true');
    await user.click(save);
    expect(bindings.get(actionChordKey(first))).toBe('Mod+Shift+D');
  });

  it('keeps the newer binding and reports the conflict if another window saves while Save is pending', async () => {
    const gate = deferred<void>();
    const lock: ActionChordLock = async (task) => {
      await gate.promise;
      return task();
    };

    const { user, storage } = setup([first], lock);
    const key = actionChordKey(first);
    const row = group('First action');
    await user.click(row.getByRole('button', { name: 'Set shortcut' }));
    chord(row.getByRole('textbox', { name: 'New shortcut' }), 'g', true);
    const save = row.getByRole('button', { name: 'Save shortcut' });
    await user.click(save);
    expect(save).toHaveAttribute('aria-busy', 'true');

    const other = createActionChordBindings(storage, immediateLock);
    await other.set(key, 'Mod+Shift+D', undefined);
    await act(async () => {
      gate.resolve(); 
    });

    expect(row.getByRole('alert')).toHaveTextContent('This shortcut changed.');
    expect(other.get(key)).toBe('Mod+Shift+D');
    expect(row.getByRole('textbox', { name: 'New shortcut' })).toBeVisible();
  });

  it.each(['save', 'clear'] as const)('rejects a pending %s after another window replaces a binding and restores the same chord', async (operation) => {
    const gate = deferred<void>();
    let delay = false;
    const lock: ActionChordLock = async (task) => {
      if (delay) {
        await gate.promise;
      }

      return task();
    };

    const { user, storage } = setup([first], lock);
    const key = actionChordKey(first);
    const row = group('First action');
    await user.click(row.getByRole('button', { name: 'Use suggested shortcut' }));
    delay = true;
    if (operation === 'save') {
      await user.click(row.getByRole('button', { name: 'Change shortcut' }));
      chord(row.getByRole('textbox', { name: 'New shortcut' }), 'g', true);
      await user.click(row.getByRole('button', { name: 'Save shortcut' }));
    } else {
      await user.click(row.getByRole('button', { name: 'Clear shortcut' }));
    }

    const other = createActionChordBindings(storage, immediateLock);
    expect(await other.set(key, 'Mod+Shift+Y', other.snapshot()[0]?.revision)).toBeUndefined();
    expect(other.get(key)).toBe('Mod+Shift+Y');
    expect(await other.set(key, 'Mod+Shift+D', other.snapshot()[0]?.revision)).toBeUndefined();
    await act(async () => {
      gate.resolve();
    });

    const warning = operation === 'save' ? row.getByRole('alert') : screen.getByRole('status');
    expect(warning).toHaveTextContent('This shortcut changed.');
    expect(other.get(key)).toBe('Mod+Shift+D');
  });

  it('does not close or steal focus from another action’s editor when a pending write finishes', async () => {
    const gate = deferred<void>();
    const { user, bindings } = setup([first, second], async (task) => {
      await gate.promise;
      return task();
    });

    await user.click(group('First action').getByRole('button', { name: 'Use suggested shortcut' }));
    await user.click(group('Second action').getByRole('button', { name: 'Set shortcut' }));
    const input = group('Second action').getByRole('textbox', { name: 'New shortcut' });
    expect(input).toHaveFocus();
    await act(async () => {
      gate.resolve(); 
    });

    expect(bindings.get(actionChordKey(first))).toBe('Mod+Shift+D');
    expect(input).toHaveFocus();
  });

  it('keeps shortcut choices for different resource types with the same action ID separate', async () => {
    const widget: ActionItemV1 = {
      ...first,
      descriptor: { ...first.descriptor, scope: 'instance', label: 'Edit widget' },
      ref: {
        ...first.ref,
        target: {
          ...first.ref.target,
          reference: { address: { provider: 'example', authority: 'one', type: 'widget', scope: [], id: 'one' } },
        },
      },
    };
    const gadget: ActionItemV1 = {
      ...widget,
      descriptor: { ...widget.descriptor, label: 'Edit gadget', keybinding: 'Mod+Shift+G' },
      ref: {
        ...widget.ref,
        target: {
          ...widget.ref.target,
          reference: { address: { provider: 'example', authority: 'one', type: 'gadget', scope: [], id: 'one' } },
        },
      },
    };
    const { user, bindings } = setup([widget, gadget]);
    await user.click(group('Edit widget').getByRole('button', { name: 'Use suggested shortcut' }));
    expect(group('Edit gadget').getByText('No shortcut set.')).toBeVisible();
    await user.click(group('Edit gadget').getByRole('button', { name: 'Use suggested shortcut' }));
    expect(bindings.get(actionChordKey(widget))).toBe('Mod+Shift+D');
    expect(bindings.get(actionChordKey(gadget))).toBe('Mod+Shift+G');
  });

  it('closes a draft and restores focus if its action leaves the current context', async () => {
    const { user, bindings, rerender, view } = setup([first]);
    await user.click(group('First action').getByRole('button', { name: 'Set shortcut' }));
    chord(group('First action').getByRole('textbox', { name: 'New shortcut' }), 'g', true);

    rerender(<ActionShortcutSettings source={undefined} bindings={bindings} platform="other" />);
    expect(screen.getByText('Open a plugin page to find available actions.').closest('p')).toHaveFocus();
    rerender(view);
    expect(group('First action').queryByRole('textbox')).not.toBeInTheDocument();
    expect(bindings.get(actionChordKey(first))).toBeUndefined();
  });

  it('lets the user remove a saved binding after its action leaves the current context', async () => {
    const { user, bindings, rerender } = setup([first]);
    await user.click(group('First action').getByRole('button', { name: 'Use suggested shortcut' }));
    rerender(<ActionShortcutSettings source={undefined} bindings={bindings} platform="other" />);
    const inactive = group('first');
    expect(inactive.getByText('Not available in the current context.')).toBeVisible();
    await user.click(inactive.getByRole('button', { name: 'Clear shortcut' }));
    expect(screen.getByText('Open a plugin page to find available actions.').closest('p')).toHaveFocus();
    expect(bindings.get(actionChordKey(first))).toBeUndefined();
  });
});
