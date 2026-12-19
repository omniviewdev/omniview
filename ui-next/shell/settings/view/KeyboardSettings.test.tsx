import { act, fireEvent, render, renderHook, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { expectNoProse } from '@omniviewdev/runtime/ui/testing';
import type { PropsWithChildren } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ActionHostContext } from '../../../plugins/host/actions/context';
import type { ActionHost } from '../../../plugins/host/actions/host';
import { createActionRunner } from '../../../plugins/host/actions/run';
import { createActionStore } from '../../../plugins/host/actions/store';
import { KeyboardSettings, KEYBOARD_REASONS } from '../../../plugins/host/actions/KeyboardSettings';
import { HostCommandsContext } from '../../../plugins/host/actions/hostCommands';
import { actionChordKey } from '../../../plugins/host/actions/project/chords';
import { provideKeymapBindings } from '../../chords/windowBindings';
import type { ActionItemV1 } from '../../../plugins/host/actions/types';
import { keymapOf } from '../../chords/bindings';
import { memoryBindings, memoryHost, useWindowKeymap } from '../../chords/testing';
import { staticPanel } from '../../panel/testing';
import { usePanelChords } from '../../panel/usePanelChords';
import { mount, teardown } from '../testing';

afterEach(() => {
  provideKeymapBindings(window, undefined);
  teardown();
});

function action(id: string, label: string, keybinding: string, plugin = 'example'): ActionItemV1 {
  return {
    ref: { action: id, target: { pluginID: plugin, route: { connection: '' } } },
    descriptor: { id, label, keybinding, description: '', icon: '', scope: 'plugin', streaming: false, effect: 'write' },
  };
}

const first = action('first', 'First action', 'Mod+Shift+D');
const second = action('second', 'Second action', 'Mod+Shift+D');
const reserved = action('reserved', 'Reserved action', 'Mod+K');
const group = (name: string) => within(screen.getByRole('group', { name }));

/** The chords a group's rows draw: the glyphs of each keycap run, pluses and all. */
const shownChords = (name: string): string[] => [...screen.getByRole('group', { name }).querySelectorAll('kbd [aria-hidden="true"]')].map((node) => node.textContent ?? '');
const COMMANDS = [{ id: 'host.panel.toggle', title: 'Toggle panel' }, { id: 'host.panel.maximize', title: 'Toggle maximized panel' }, { id: 'host.appearance.changeTheme', title: 'Change theme' }];

async function rig(items: readonly ActionItemV1[], host = memoryHost()) {
  const { bindings, document } = await memoryBindings({ host, platform: 'other', nativeWindow: true });
  const source = { active: () => items, subscribe: () => () => undefined };
  const view = <KeyboardSettings source={source} commands={() => COMMANDS} bindings={bindings} platform="other" />;
  return { view, bindings, host, document };
}

/** The workspace around the sheet: its action catalogue and the commands its palette registers. */
function workspace(items: readonly ActionItemV1[]) {
  const store = createActionStore(async () => []);
  const actions: ActionHost = { store, runner: createActionRunner(store), snapshot: store.snapshot, current: store.current, active: () => items, subscribe: () => () => undefined };
  return ({ children }: PropsWithChildren) => (
    <ActionHostContext value={actions}>
      <HostCommandsContext value={() => COMMANDS}>{children}</HostCommandsContext>
    </ActionHostContext>
  );
}

async function setup(items: readonly ActionItemV1[] = [first, second, reserved]) {
  const made = await rig(items);
  return { ...render(made.view), ...made, user: userEvent.setup() };
}

function chord(input: HTMLElement, key: string, shiftKey = false) {
  fireEvent.keyDown(input, { code: `Key${key.toUpperCase()}`, key, ctrlKey: true, shiftKey });
}

/** The page says names and marks. The only sentences are why a chord is refused, and a chord is a value. */
function noProse(): void {
  expectNoProse(document.body, {
    exempt: (text) => KEYBOARD_REASONS.includes(text) || /^Already assigned to .*\.$/u.test(text),
    names: ['Ctrl+Shift+D', 'Ctrl+Shift+G', 'Ctrl+Shift+Y', 'Ctrl+K', 'Ctrl+J', 'Ctrl+Alt+Shift+J', 'First action', 'Second action', 'Reserved action', 'example', 'Toggle maximized panel', 'Toggle panel', 'Change theme'],
  });
}

describe('the Keyboard page', () => {
  it('opens from Settings navigation, with the commands and the actions of the workspace', async () => {
    const { bindings } = await rig([first]);
    provideKeymapBindings(window, bindings);
    const { user } = await mount({ keymap: true, wrapper: workspace([first]) });
    await user.click(screen.getByRole('treeitem', { name: 'Keyboard' }));
    const page = within(screen.getByRole('region', { name: 'Keyboard' }));
    expect(await page.findByRole('group', { name: 'Toggle panel' })).toBeVisible();
    await user.click(page.getByRole('button', { name: 'Accept' }));
    expect(page.getByRole('button', { name: 'Change shortcut', description: 'First action' })).toHaveFocus();
  });

  it('leaves the window on the bindings a person chose when the page goes: another page, or Settings closed', async () => {
    vi.spyOn(navigator, 'platform', 'get').mockReturnValue('Win32');
    const { bindings } = await memoryBindings({ platform: 'other', nativeWindow: true });
    provideKeymapBindings(window, bindings);
    const panel = staticPanel();
    renderHook(() => {
      useWindowKeymap(bindings);
      usePanelChords(panel.store);
    });
    const { user, unmount } = await mount({ keymap: true, wrapper: workspace([]) });
    await user.click(screen.getByRole('treeitem', { name: 'Keyboard' }));
    const row = within(await screen.findByRole('group', { name: 'Toggle panel' }));
    await user.click(row.getByRole('button', { name: 'Change shortcut' }));
    chord(row.getByRole('textbox', { name: 'New shortcut' }), 'y', true);
    await user.click(row.getByRole('button', { name: 'Save shortcut' }));
    expect(keymapOf(window).chordOf('host.panel.toggle')).toBe('Mod+Shift+Y');

    await user.click(screen.getByRole('treeitem', { name: 'Editor' }));
    expect(screen.queryByRole('region', { name: 'Keyboard' })).not.toBeInTheDocument();
    expect(keymapOf(window).chordOf('host.panel.toggle')).toBe('Mod+Shift+Y');

    unmount();
    const outside = document.body.appendChild(document.createElement('button'));
    outside.focus();
    expect(fireEvent.keyDown(outside, { code: 'KeyJ', key: 'j', ctrlKey: true })).toBe(true);
    expect(panel.store.getSnapshot().open).toBe(false);
    expect(fireEvent.keyDown(outside, { code: 'KeyY', key: 'y', ctrlKey: true, shiftKey: true })).toBe(false);
    expect(panel.store.getSnapshot().open).toBe(true);
  });

  it('lists a command with its chord, changes it, and gives it back on Reset', async () => {
    const { user, bindings } = await setup([]);
    const row = group('Toggle panel');
    expect(shownChords('Toggle panel')).toContain('Ctrl+J');
    expect(row.queryByRole('button', { name: 'Reset' })).not.toBeInTheDocument();
    // A screen reader is told the words of the chord, not its glyphs.
    expect(row.getByText('Control J')).toBeInTheDocument();
    await user.click(row.getByRole('button', { name: 'Change shortcut' }));
    chord(row.getByRole('textbox', { name: 'New shortcut' }), 'y', true);
    noProse();
    await user.click(row.getByRole('button', { name: 'Save shortcut' }));
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Mod+Shift+Y');
    expect(shownChords('Toggle panel')).toContain('Ctrl+Shift+Y');
    await user.click(row.getByRole('button', { name: 'Reset' }));
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Mod+J');
    expect(shownChords('Toggle panel')).toContain('Ctrl+J');
    await user.click(group('Change theme').getByRole('button', { name: 'Set shortcut' }));
    expect(group('Change theme').getByRole('textbox', { name: 'New shortcut' })).toHaveFocus();
  });

  it('refuses a chord another command holds, naming it, and then lets it go after a Clear', async () => {
    const { user, bindings } = await setup([]);
    const maximize = group('Toggle maximized panel');
    await user.click(maximize.getByRole('button', { name: 'Change shortcut' }));
    const input = maximize.getByRole('textbox', { name: 'New shortcut' });
    fireEvent.keyDown(input, { code: 'KeyJ', key: 'j', ctrlKey: true });
    expect(maximize.getByRole('alert')).toHaveTextContent('Already assigned to Toggle panel.');
    expect(maximize.getByRole('button', { name: 'Save shortcut' })).toHaveAttribute('aria-disabled', 'true');
    noProse();
    await user.click(group('Toggle panel').getByRole('button', { name: 'Clear shortcut' }));
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBeUndefined();
    fireEvent.keyDown(input, { code: 'KeyJ', key: 'j', ctrlKey: true });
    await user.click(maximize.getByRole('button', { name: 'Save shortcut' }));
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.maximize')).toBe('Mod+J');
  });

  it('names a default command that the page does not list by its title, not by its id', async () => {
    const { user } = await setup([]);
    const row = group('Toggle panel');
    await user.click(row.getByRole('button', { name: 'Change shortcut' }));
    chord(row.getByRole('textbox', { name: 'New shortcut' }), 'k');
    expect(row.getByRole('alert')).toHaveTextContent('Already assigned to Search.');
    noProse();
  });

  it('refuses a Reset that would give back a chord another command holds now, and names that command', async () => {
    const { user, bindings } = await setup([]);
    await user.click(group('Toggle panel').getByRole('button', { name: 'Clear shortcut' }));
    const maximize = group('Toggle maximized panel');
    await user.click(maximize.getByRole('button', { name: 'Change shortcut' }));
    chord(maximize.getByRole('textbox', { name: 'New shortcut' }), 'j');
    await user.click(maximize.getByRole('button', { name: 'Save shortcut' }));
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.maximize')).toBe('Mod+J');

    await user.click(group('Toggle panel').getByRole('button', { name: 'Reset' }));
    expect(screen.getByRole('status')).toHaveTextContent('Already assigned to Toggle maximized panel.');
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBeUndefined();
    noProse();
  });

  it('keeps suggestions inactive, saves only an explicit acceptance, and offers a cleared suggestion without reactivating it', async () => {
    const { user, bindings, host, unmount } = await setup();
    const firstRow = group('First action');
    expect(firstRow.getByText('No shortcut')).toBeVisible();
    expect(bindings.getSnapshot().actions).toEqual([]);

    await user.click(firstRow.getByRole('button', { name: 'Accept' }));
    expect(firstRow.getByRole('button', { name: 'Change shortcut' })).toHaveFocus();
    expect((await memoryBindings({ host })).bindings.getSnapshot().actions.map(({ action: id }) => id)).toEqual(['first']);
    const secondRow = group('Second action');
    const conflict = 'Already assigned to First action (example).';
    expect(secondRow.getByRole('button', { name: 'Accept' })).toHaveAccessibleDescription(conflict);
    expect(secondRow.getByText(conflict, { selector: ':not([hidden])' })).toBeVisible();

    const reservedRow = group('Reserved action');
    const reservedButton = reservedRow.getByRole('button', { name: 'Accept' });
    const reservedReason = 'This shortcut is reserved by Omniview or your platform.';
    expect(reservedButton).toHaveAttribute('aria-disabled', 'true');
    expect(reservedButton).toHaveAccessibleDescription(reservedReason);
    noProse();

    await user.click(firstRow.getByRole('button', { name: 'Clear shortcut' }));
    expect(firstRow.getByRole('button', { name: 'Set shortcut' })).toHaveFocus();
    expect(firstRow.getByRole('button', { name: 'Accept' })).not.toHaveAttribute('aria-disabled');
    unmount();
    expect((await memoryBindings({ host })).bindings.getSnapshot().actions).toEqual([]);
  });

  it('accepts every suggestion of a plugin that does not conflict, and names the ones it left out', async () => {
    const { user, bindings } = await setup([first, second, action('third', 'Third action', 'Mod+Shift+H')]);
    await user.click(screen.getByRole('button', { name: 'Accept all' }));
    expect(bindings.getSnapshot().actions.map(({ action: id }) => id)).toEqual(['first', 'third']);
    const skipped = within(document.querySelector<HTMLElement>('[data-keyboard-skipped]') ?? document.body);
    expect(skipped.getByText('Second action')).toBeVisible();
    expect(screen.queryByRole('button', { name: 'Accept all' })).not.toBeInTheDocument();
  });

  it('searches the commands and the actions by name and by chord', async () => {
    const { user } = await setup([first]);
    await user.type(screen.getByRole('textbox', { name: 'Search' }), 'theme');
    expect(screen.getByRole('group', { name: 'Change theme' })).toBeVisible();
    expect(screen.queryByRole('group', { name: 'Toggle panel' })).not.toBeInTheDocument();
    expect(screen.queryByRole('group', { name: 'First action' })).not.toBeInTheDocument();
    await user.clear(screen.getByRole('textbox', { name: 'Search' }));
    await user.type(screen.getByRole('textbox', { name: 'Search' }), 'ctrl+j');
    expect(screen.getByRole('group', { name: 'Toggle panel' })).toBeVisible();
    expect(screen.queryByRole('group', { name: 'Change theme' })).not.toBeInTheDocument();
  });

  it('resets every command and every action at once', async () => {
    const { user, bindings, document: held } = await setup([first]);
    await bindings.setCommand('host.panel.toggle', 'Mod+Shift+Y');
    await user.click(group('First action').getByRole('button', { name: 'Accept' }));
    await act(async () => {
      await held.read();
    });
    await user.click(screen.getByRole('button', { name: 'Reset all' }));
    expect(bindings.getSnapshot().commands.size).toBe(0);
    expect(bindings.getSnapshot().actions).toEqual([]);
    expect(screen.getByRole('button', { name: 'Reset all' })).toHaveAttribute('aria-disabled', 'true');
  });

  it('keeps the old shortcut during capture, and only changes it on Save', async () => {
    const { user, bindings } = await setup([first, second]);
    const firstRow = group('First action');
    const secondRow = group('Second action');
    await user.click(firstRow.getByRole('button', { name: 'Accept' }));
    await user.click(secondRow.getByRole('button', { name: 'Set shortcut' }));
    const input = secondRow.getByRole('textbox', { name: 'New shortcut' });
    expect(input).toHaveFocus();

    chord(input, 'd', true);
    expect(secondRow.getByRole('button', { name: 'Save shortcut' })).toHaveAttribute('aria-disabled', 'true');
    expect(secondRow.getByRole('alert')).toHaveTextContent('Already assigned to First action (example).');
    chord(input, 'g', true);
    expect(bindings.getSnapshot().actions.map(({ action: id }) => id)).toEqual(['first']);
    await user.click(secondRow.getByRole('button', { name: 'Save shortcut' }));
    expect(bindings.getSnapshot().actions.find(({ action: id }) => id === 'second')?.chord).toBe('Mod+Shift+G');
    expect(secondRow.getByRole('button', { name: 'Change shortcut' })).toHaveFocus();

    await user.click(secondRow.getByRole('button', { name: 'Change shortcut' }));
    chord(secondRow.getByRole('textbox', { name: 'New shortcut' }), 'y', true);
    await user.keyboard('{Escape}');
    expect(secondRow.queryByRole('textbox')).not.toBeInTheDocument();
    expect(bindings.getSnapshot().actions.find(({ action: id }) => id === 'second')?.chord).toBe('Mod+Shift+G');
    noProse();
  });

  it('does not replace a more recent binding while an older edit is open', async () => {
    const { user, bindings } = await setup([first]);
    const row = group('First action');
    await user.click(row.getByRole('button', { name: 'Set shortcut' }));
    chord(row.getByRole('textbox', { name: 'New shortcut' }), 'g', true);

    await act(async () => {
      await bindings.setAction(actionChordKey(first), 'Mod+Shift+D', undefined);
    });
    expect(row.getByRole('alert')).toHaveTextContent('This shortcut changed.');
    const save = row.getByRole('button', { name: 'Save shortcut' });
    expect(save).toHaveAttribute('aria-disabled', 'true');
    await user.click(save);
    expect(bindings.getSnapshot().actions[0]?.chord).toBe('Mod+Shift+D');
  });

  it('keeps the newer binding and reports it if another window saves while Save is pending', async () => {
    const host = memoryHost();
    const made = await rig([first], host);
    const { user } = { ...render(made.view), user: userEvent.setup() };
    const other = (await memoryBindings({ host })).bindings;
    const row = group('First action');
    await user.click(row.getByRole('button', { name: 'Set shortcut' }));
    chord(row.getByRole('textbox', { name: 'New shortcut' }), 'g', true);
    await act(async () => {
      await other.setAction(actionChordKey(first), 'Mod+Shift+D', undefined);
    });
    expect(row.getByRole('alert')).toHaveTextContent('This shortcut changed.');
    expect(row.getByRole('textbox', { name: 'New shortcut' })).toBeVisible();
  });

  it('lets the user remove a saved binding after its action leaves the current context', async () => {
    const { user, bindings, rerender } = await setup([first]);
    await user.click(group('First action').getByRole('button', { name: 'Accept' }));
    rerender(<KeyboardSettings source={undefined} commands={() => COMMANDS} bindings={bindings} platform="other" />);
    const inactive = group('first');
    expect(inactive.getByText('Not available')).toBeVisible();
    await user.click(inactive.getByRole('button', { name: 'Clear shortcut' }));
    expect(bindings.getSnapshot().actions).toEqual([]);
  });
});
