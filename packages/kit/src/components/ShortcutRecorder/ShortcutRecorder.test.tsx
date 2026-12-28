import { fireEvent, render, screen } from '@testing-library/react';
import { describe, expect, it, vi } from 'vitest';
import { ShortcutRecorder } from './index';

const press = (target: HTMLElement, init: KeyboardEventInit): void => {
  fireEvent.keyDown(target, init);
};

describe('ShortcutRecorder', () => {
  it('records a chord in the grammar, shows it as keycaps, and commits it only on Save', () => {
    const onCommit = vi.fn();
    render(
      <ShortcutRecorder
        label="New shortcut"
        value={undefined}
        onCommit={onCommit}
        platform="other"
      />,
    );
    const field = screen.getByRole('textbox', { name: 'New shortcut' });
    expect(
      screen.getByRole('button', { name: 'Save shortcut' }).hasAttribute('disabled') ||
        screen.getByRole('button', { name: 'Save shortcut' }).getAttribute('aria-disabled') ===
          'true',
    ).toBe(true);
    press(field, { key: 'k', code: 'KeyK', ctrlKey: true, shiftKey: true });
    expect(field.querySelector('kbd [aria-hidden="true"]')?.textContent).toBe('Ctrl+Shift+K');
    expect(onCommit).not.toHaveBeenCalled();
    fireEvent.click(screen.getByRole('button', { name: 'Save shortcut' }));
    expect(onCommit).toHaveBeenCalledWith('Mod+Shift+K');
  });

  it('writes the primary modifier as Command on a Mac', () => {
    const onCommit = vi.fn();
    render(
      <ShortcutRecorder
        label="New shortcut"
        value={undefined}
        onCommit={onCommit}
        platform="mac"
      />,
    );
    press(screen.getByRole('textbox'), { key: 'k', code: 'KeyK', metaKey: true });
    fireEvent.click(screen.getByRole('button', { name: 'Save shortcut' }));
    expect(onCommit).toHaveBeenCalledWith('Mod+K');
  });

  it('refuses a key without a modifier, with the words of the rule, and lets a function key through', () => {
    const onCommit = vi.fn();
    render(
      <ShortcutRecorder
        label="New shortcut"
        value={undefined}
        onCommit={onCommit}
        platform="other"
      />,
    );
    const field = screen.getByRole('textbox');
    press(field, { key: 'a', code: 'KeyA' });
    expect(screen.getByRole('alert').textContent).toBe(
      'Needs a modifier. Add Ctrl, Alt or ⌘, or use a function key.',
    );
    expect(field.getAttribute('aria-invalid')).toBe('true');
    press(field, { key: 'F5', code: 'F5' });
    expect(screen.queryByRole('alert')).toBeNull();
    fireEvent.click(screen.getByRole('button', { name: 'Save shortcut' }));
    expect(onCommit).toHaveBeenCalledWith('F5');
  });

  it('ignores a modifier alone, and Escape cancels without a chord', () => {
    const onCancel = vi.fn();
    render(
      <ShortcutRecorder
        label="New shortcut"
        value={undefined}
        onCommit={vi.fn()}
        onCancel={onCancel}
        platform="other"
      />,
    );
    const field = screen.getByRole('textbox');
    press(field, { key: 'Control', code: 'ControlLeft', ctrlKey: true });
    expect(field.querySelector('kbd')).toBeNull();
    press(field, { key: 'Escape', code: 'Escape' });
    expect(onCancel).toHaveBeenCalledTimes(1);
  });

  it('shows the message of validate, blocks Save while it holds, and leaves Tab to move focus', () => {
    const onCommit = vi.fn();
    render(
      <ShortcutRecorder
        label="New shortcut"
        value={undefined}
        onCommit={onCommit}
        platform="other"
        validate={(chord) =>
          chord === 'Mod+T' ? '`Ctrl+T` is already used by `New tab`. Choose another.' : undefined
        }
      />,
    );
    const field = screen.getByRole('textbox');
    const tab = fireEvent.keyDown(field, { key: 'Tab', code: 'Tab' });
    expect(tab).toBe(true);
    press(field, { key: 't', code: 'KeyT', ctrlKey: true });
    expect(screen.getByRole('alert').textContent).toBe(
      '`Ctrl+T` is already used by `New tab`. Choose another.',
    );
    expect(field.getAttribute('aria-describedby')).toBe(screen.getByRole('alert').id);
    fireEvent.click(screen.getByRole('button', { name: 'Save shortcut' }));
    expect(onCommit).not.toHaveBeenCalled();
  });

  it('in find mode commits every chord at once, with no modifier rule and no validation', () => {
    const onCommit = vi.fn();
    const validate = vi.fn(() => 'never');
    render(
      <ShortcutRecorder
        label="Find by shortcut"
        value={undefined}
        onCommit={onCommit}
        validate={validate}
        mode="find"
        platform="other"
      />,
    );
    const field = screen.getByRole('textbox', { name: 'Find by shortcut' });
    press(field, { key: 'a', code: 'KeyA' });
    press(field, { key: 'k', code: 'KeyK', ctrlKey: true });
    expect(onCommit.mock.calls).toEqual([['A'], ['Mod+K']]);
    expect(validate).not.toHaveBeenCalled();
    expect(screen.queryByRole('button', { name: 'Save shortcut' })).toBeNull();
    expect(screen.queryByRole('alert')).toBeNull();
  });

  it('starts from the current value as the shown chord', () => {
    render(
      <ShortcutRecorder label="New shortcut" value="Mod+K" onCommit={vi.fn()} platform="other" />,
    );
    expect(screen.getByRole('textbox').querySelector('kbd [aria-hidden="true"]')?.textContent).toBe(
      'Ctrl+K',
    );
  });
});
