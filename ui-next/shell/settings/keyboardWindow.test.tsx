import { act, cleanup, fireEvent, render, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { createKeymapBindings, KEYMAP_DOCUMENT } from '../chords/bindings';
import { memoryBindings, memoryHost } from '../chords/testing';
import { provideKeymapBindings } from '../chords/windowBindings';
import { createHostDocument } from './hostDocument';
import { fakeHost, fakeWindows, withKeymap } from './model/testing';
import { mount } from './testing';
import SettingsWindow from './window';

// The Keyboard page is one page of Settings, in the sheet of the workspace and in the Settings window alike, and the window is a page of its own with a keymap of its own: what a person changes in one reaches the other through the host's
// category `keymap`, and the window's own chords are the person's.

const ENV = { platform: 'other', nativeWindow: true } as const;

/** The chords a group's rows draw: the glyphs of each keycap run, pluses and all. */
const shownChords = (name: string): string[] => [...screen.getByRole('group', { name }).querySelectorAll('kbd [aria-hidden="true"]')].map((node) => node.textContent ?? '');

afterEach(() => {
  provideKeymapBindings(window, undefined);
  cleanup();
  document.body.replaceChildren();
  vi.restoreAllMocks();
});

/** Lets what the host's answers and the stores' events started settle. */
const settle = async (): Promise<void> => {
  await act(async () => {
    for (let round = 0; round < 24; round += 1) {
      await Promise.resolve();
    }
  });
};

const pageIds = (): Array<string | null> => screen.getAllByRole('treeitem').flatMap((item) => (item.hasAttribute('data-settings-page') ? [item.getAttribute('data-settings-page')] : []));

async function mountWindow(windows = fakeWindows({ requestId: 1, target: '/settings?category=keymap', visible: true })) {
  render(<SettingsWindow client={withKeymap(fakeHost().client)} windows={windows.client} />);
  await settle();
  return windows;
}

describe('the pages of Settings', () => {
  it('are the same in the sheet and in the window: a page is never in one and not the other', async () => {
    const sheet = await mount({ keymap: true });
    const inSheet = pageIds();
    sheet.unmount();
    await mountWindow();
    expect(pageIds()).toEqual(inSheet);
    expect(inSheet).toContain('keymap');
  });
});

describe('the Keyboard page in the window', () => {
  it('lists the host\'s commands and changes a chord for the workspace too, with no reload there', async () => {
    const host = memoryHost();
    const workspace = createKeymapBindings(createHostDocument(host.client, KEYMAP_DOCUMENT), ENV);
    const heard = vi.fn();
    const stop = workspace.subscribe(heard);
    const own = createKeymapBindings(createHostDocument(host.client, KEYMAP_DOCUMENT), ENV);
    provideKeymapBindings(window, own);
    await mountWindow();
    expect(workspace.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Mod+J');

    const user = userEvent.setup();
    const row = within(await screen.findByRole('group', { name: 'Toggle panel' }));
    await user.click(row.getByRole('button', { name: 'Change shortcut' }));
    fireEvent.keyDown(row.getByRole('textbox', { name: 'New shortcut' }), { code: 'KeyY', key: 'y', ctrlKey: true, shiftKey: true });
    await user.click(row.getByRole('button', { name: 'Save shortcut' }));
    await settle();

    expect(host.document().bindings).toEqual([{ kind: 'command', command: 'host.panel.toggle', chord: 'Mod+Shift+Y' }]);
    expect(workspace.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Mod+Shift+Y');
    expect(heard).toHaveBeenCalled();
    expect(shownChords('Toggle panel')).toContain('Ctrl+Shift+Y');
    stop();
  });

  it('shows what the workspace changed, as it happens', async () => {
    const host = memoryHost();
    provideKeymapBindings(window, createKeymapBindings(createHostDocument(host.client, KEYMAP_DOCUMENT), ENV));
    await mountWindow();
    await screen.findByRole('group', { name: 'Toggle panel' });
    expect(shownChords('Toggle panel')).toContain('Ctrl+J');
    host.write((latest) => ({ ...latest, bindings: [{ kind: 'command', command: 'host.panel.toggle', chord: 'Mod+Shift+Y' }] }));
    await settle();
    expect(shownChords('Toggle panel')).toContain('Ctrl+Shift+Y');
  });
});

describe('the keys of the window itself', () => {
  it('follow the person\'s bindings, and not the defaults', async () => {
    const host = memoryHost({ version: 1, bindings: [{ kind: 'command', command: 'host.settings.close', chord: 'Mod+Shift+Y' }] });
    const { bindings } = await memoryBindings({ host, platform: 'other', nativeWindow: true });
    provideKeymapBindings(window, bindings);
    const windows = await mountWindow();
    const user = userEvent.setup();
    await user.keyboard('{Escape}');
    expect(windows.calls.hide).toBe(0);
    await user.keyboard('{Control>}{Shift>}y{/Shift}{/Control}');
    expect(windows.calls.hide).toBe(1);
  });

  it('follow a binding another window writes while it is open', async () => {
    const host = memoryHost();
    const { bindings } = await memoryBindings({ host, platform: 'other', nativeWindow: true });
    provideKeymapBindings(window, bindings);
    const windows = await mountWindow();
    host.write(() => ({ version: 1, bindings: [{ kind: 'command', command: 'host.settings.close', chord: 'Mod+Shift+Y' }] }));
    await settle();
    const user = userEvent.setup();
    await user.keyboard('{Control>}{Shift>}y{/Shift}{/Control}');
    expect(windows.calls.hide).toBe(1);
  });
});
