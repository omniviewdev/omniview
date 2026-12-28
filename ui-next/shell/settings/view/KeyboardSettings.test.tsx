import {
  act,
  fireEvent,
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MenuHost } from '@omniviewdev/kit';
import type { PropsWithChildren } from 'react';
import { afterAll, afterEach, beforeAll, describe, expect, it, vi } from 'vitest';
import { installPopover, teardown as teardownPopover } from '../../notices/testing';
import { ActionHostContext } from '../../../plugins/host/actions/context';
import type { ActionHost } from '../../../plugins/host/actions/host';
import { createActionRunner } from '../../../plugins/host/actions/run';
import { createActionStore } from '../../../plugins/host/actions/store';
import { KeyboardSettings } from '../../../plugins/host/actions/KeyboardSettings';
import { HostCommandsContext } from '../../../plugins/host/actions/hostCommands';
import { actionChordKey } from '../../../plugins/host/actions/project/chords';
import { provideKeymapBindings } from '../../chords/windowBindings';
import type { ActionItemV1 } from '../../../plugins/host/actions/types';
import { keymapOf } from '../../chords/bindings';
import { memoryBindings, memoryHost, useWindowKeymap } from '../../chords/testing';
import { staticPanel } from '../../panel/testing';
import { usePanelChords } from '../../panel/usePanelChords';
import { mount, teardown } from '../testing';

beforeAll(installPopover);
afterAll(teardownPopover);
afterEach(() => {
  provideKeymapBindings(window, undefined);
  teardown();
});

function action(id: string, label: string, keybinding: string, plugin = 'example'): ActionItemV1 {
  return {
    ref: { action: id, target: { pluginID: plugin, route: { connection: '' } } },
    descriptor: {
      id,
      label,
      keybinding,
      description: '',
      icon: '',
      scope: 'plugin',
      streaming: false,
      effect: 'write',
    },
  };
}

const first = action('first', 'First action', 'Mod+Shift+D');
const second = action('second', 'Second action', 'Mod+Shift+D');
const reserved = action('reserved', 'Reserved action', 'Mod+K');
const COMMANDS = [
  { id: 'host.panel.toggle', title: 'Toggle panel' },
  { id: 'host.panel.maximize', title: 'Toggle maximized panel' },
  { id: 'host.appearance.changeTheme', title: 'Change theme' },
];

const tree = () => within(screen.getByRole('tree', { name: 'Keymap' }));
/** A row of the tree by its name (the name says more after a comma: what the row is inherited from, or that it conflicts). */
const rowOf = (name: string): HTMLElement =>
  tree().getByRole('treeitem', { name: new RegExp(`^${name}(?:,|$)`, 'u') });
const maybeRow = (name: string): HTMLElement | null =>
  tree().queryByRole('treeitem', { name: new RegExp(`^${name}(?:,|$)`, 'u') });
/** The chords a row draws: the glyphs of each keycap run, pluses and all. */
const chordsOfRow = (name: string): string[] =>
  [...rowOf(name).querySelectorAll('kbd:not([data-keymap-part="suggestion"] kbd)')].map(
    (node) => node.querySelector('[aria-hidden="true"]')?.textContent ?? '',
  );

async function rig(
  items: readonly ActionItemV1[],
  host = memoryHost(),
  options: { readonly commands?: typeof COMMANDS } = {},
) {
  const { bindings, document } = await memoryBindings({
    host,
    platform: 'other',
    nativeWindow: true,
  });
  const source = { active: () => items, subscribe: () => () => undefined };
  const view = (
    <MenuHost>
      <KeyboardSettings
        source={source}
        commands={() => options.commands ?? COMMANDS}
        bindings={bindings}
        platform="other"
      />
    </MenuHost>
  );
  return { view, bindings, host, document };
}

/** The workspace around the sheet: its action catalogue and the commands its palette registers. */
function workspace(items: readonly ActionItemV1[]) {
  const store = createActionStore(async () => []);
  const actions: ActionHost = {
    store,
    runner: createActionRunner(store),
    snapshot: store.snapshot,
    current: store.current,
    active: () => items,
    evidence: () => undefined,
    applyRecord: () => undefined,
    pin: () => () => true,
    stays: () => () => true,
    markGone: () => undefined,
    gone: () => false,
    subscribe: () => () => undefined,
  };
  return ({ children }: PropsWithChildren) => (
    <ActionHostContext value={actions}>
      <HostCommandsContext value={() => COMMANDS}>
        <MenuHost>{children}</MenuHost>
      </HostCommandsContext>
    </ActionHostContext>
  );
}

async function setup(items: readonly ActionItemV1[] = [first, second, reserved]) {
  const made = await rig(items);
  return { ...render(made.view), ...made, user: userEvent.setup() };
}

/** Opens the menu of a row as the context click does, and chooses an item. */
async function choose(
  user: ReturnType<typeof userEvent.setup>,
  name: string,
  item: string | RegExp,
): Promise<void> {
  fireEvent.contextMenu(rowOf(name));
  await user.click(await screen.findByRole('menuitem', { name: item }));
}

function press(key: string, shiftKey = false) {
  fireEvent.keyDown(screen.getByRole('textbox', { name: /shortcut/iu }), {
    code: `Key${key.toUpperCase()}`,
    key,
    ctrlKey: true,
    shiftKey,
  });
}

describe('the Keymap page', () => {
  it('opens from Settings navigation, with the commands and the actions of the workspace', async () => {
    const { bindings } = await rig([first]);
    provideKeymapBindings(window, bindings);
    const { user } = await mount({ keymap: true, wrapper: workspace([first]) });
    await user.click(screen.getByRole('treeitem', { name: 'Keymap' }));
    const page = within(screen.getByRole('region', { name: 'Keymap' }));
    expect(await page.findByRole('treeitem', { name: /^Toggle panel/u })).toBeVisible();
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
    await user.click(screen.getByRole('treeitem', { name: 'Keymap' }));
    await screen.findByRole('tree', { name: 'Keymap' });
    await choose(user, 'Toggle panel', 'Add shortcut');
    press('y', true);
    await user.click(screen.getByRole('button', { name: 'Save shortcut' }));
    await waitFor(() => {
      expect(keymapOf(window).chordOf('host.panel.toggle')).toBe('Mod+J');
    });
    expect(keymapOf(window).chordOf('host.panel.toggle', {})).toBeDefined();
    await waitFor(() => {
      expect(
        keymapOf(window)
          .bindings()
          .some(({ command, chord }) => command === 'host.panel.toggle' && chord === 'Mod+Shift+Y'),
      ).toBe(true);
    });

    await user.click(screen.getByRole('treeitem', { name: 'Editor' }));
    expect(screen.queryByRole('region', { name: 'Keymap' })).not.toBeInTheDocument();
    expect(
      keymapOf(window)
        .bindings()
        .some(({ command, chord }) => command === 'host.panel.toggle' && chord === 'Mod+Shift+Y'),
    ).toBe(true);

    unmount();
    const outside = document.body.appendChild(document.createElement('button'));
    outside.focus();
    expect(
      fireEvent.keyDown(outside, { code: 'KeyY', key: 'y', ctrlKey: true, shiftKey: true }),
    ).toBe(false);
    expect(panel.store.getSnapshot().open).toBe(true);
  });

  it('draws folders of commands, each row with its shortcuts as keycaps at its end', async () => {
    await setup([]);
    expect(tree().getByRole('treeitem', { name: 'Panels' })).toHaveAttribute(
      'aria-expanded',
      'true',
    );
    expect(chordsOfRow('Toggle panel')).toEqual(['Ctrl+J']);
    // A screen reader is told the words of the chord, not its glyphs.
    expect(within(rowOf('Toggle panel')).getByText('Control J')).toBeInTheDocument();
    expect(chordsOfRow('Change theme')).toEqual([]);
    expect(tree().getByRole('treeitem', { name: 'Other' })).toBeInTheDocument();
  });

  it("names a command in its folder without the folder's own name, and keeps the full title for a search", async () => {
    const made = await rig([], memoryHost(), {
      commands: [
        { id: 'host.terminal.resizePane', title: 'Terminal: Resize Pane…' },
        { id: 'host.panel.toggle', title: 'Panel: Toggle' },
        ...COMMANDS,
      ],
    });
    const { user } = { ...render(made.view), user: userEvent.setup() };
    expect(rowOf('Resize Pane…')).toBeInTheDocument();
    expect(maybeRow('Terminal: Resize Pane…')).toBeNull();
    expect(rowOf('Panel: Toggle')).toBeInTheDocument();
    await user.type(screen.getByRole('searchbox'), 'Terminal: Resize');
    expect(await screen.findByRole('treeitem', { name: /^Resize Pane…/u })).toBeInTheDocument();
  });

  it('adds a shortcut from the row menu, keeping the ones the row has, on a copy of the built-in scheme', async () => {
    const { user, bindings } = await setup([]);
    await choose(user, 'Toggle panel', 'Add shortcut');
    press('y', true);
    await user.click(screen.getByRole('button', { name: 'Save shortcut' }));
    await waitFor(() => {
      expect(chordsOfRow('Toggle panel')).toEqual(['Ctrl+J', 'Ctrl+Shift+Y']);
    });
    expect(bindings.getSnapshot().document.schemes.map(({ title }) => title)).toEqual([
      'Omniview copy',
    ]);
    expect(bindings.getSnapshot().document.active).toBe(
      bindings.getSnapshot().document.schemes[0]?.id,
    );
  });

  it('opens the editor on Enter, and names the command that has a chord when it is refused', async () => {
    const { user } = await setup([]);
    rowOf('Toggle maximized panel').focus();
    await user.keyboard('{Enter}');
    press('j');
    expect(screen.getByRole('alert')).toHaveTextContent(
      'Ctrl+J is already used by Toggle panel. Choose another.',
    );
    expect(screen.getByRole('button', { name: 'Save shortcut' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    press('k');
    expect(screen.getByRole('alert')).toHaveTextContent('Ctrl+K is already used by Search.');
  });

  it('removes one chord of a row, and gives the chords back with Reset to the scheme it is based on', async () => {
    const { user, bindings } = await setup([]);
    await choose(user, 'Toggle panel', 'Remove Ctrl+J');
    await waitFor(() => {
      expect(chordsOfRow('Toggle panel')).toEqual([]);
    });
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBeUndefined();
    expect(rowOf('Toggle panel')).toHaveAccessibleName(/Modified/u);

    await choose(user, 'Toggle panel', 'Reset to Omniview');
    await waitFor(() => {
      expect(chordsOfRow('Toggle panel')).toEqual(['Ctrl+J']);
    });
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Mod+J');
  });

  it('says where a shortcut comes from only when another scheme than the active one or the root decides it', async () => {
    const { user, bindings } = await setup([]);
    await bindings.setScheme('jetbrains');
    await bindings.duplicateScheme('jetbrains');
    await waitFor(() => {
      expect(bindings.getSnapshot().document.schemes).toHaveLength(1);
    });
    expect(rowOf('Toggle panel')).toHaveAccessibleName(/^Toggle panel, inherited from JetBrains/u);
    expect(rowOf('Toggle maximized panel')).not.toHaveAccessibleName(/inherited/u);

    await choose(user, 'Toggle maximized panel', 'Add shortcut');
    press('y', true);
    await user.click(screen.getByRole('button', { name: 'Save shortcut' }));
    await waitFor(() => {
      expect(rowOf('Toggle maximized panel')).toHaveAccessibleName(/Modified/u);
    });
    expect(rowOf('Toggle maximized panel')).not.toHaveAccessibleName(/inherited/u);
  });

  it("puts the words of a row's shortcuts in its accessible name", async () => {
    await setup([]);
    expect(rowOf('Toggle panel')).toHaveAccessibleName('Toggle panel, Control J');
    expect(rowOf('Change theme')).toHaveAccessibleName('Change theme');
  });

  it('shows only what was changed with Show modified, and only what clashes with Show conflicts', async () => {
    const { user, bindings } = await setup([first, second]);
    await user.click(
      within(screen.getByRole('toolbar', { name: 'Keymap actions' })).getByRole('button', {
        name: 'Show modified',
      }),
    );
    expect(screen.getByText('No shortcuts match.')).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Show modified' }));

    await act(async () => {
      await bindings.setChords('host.panel.maximize', ['Mod+Shift+Y']);
    });
    await user.click(screen.getByRole('button', { name: 'Show modified' }));
    expect(maybeRow('Toggle maximized panel')).not.toBeNull();
    expect(maybeRow('Toggle panel')).toBeNull();

    await user.click(screen.getByRole('button', { name: 'Show modified' }));
    await user.click(screen.getByRole('button', { name: 'Accept', description: 'First action' }));
    await user.click(screen.getByRole('button', { name: 'Show conflicts' }));
    expect(screen.getByText('No shortcuts match.')).toBeVisible();
  });

  it('searches by words with the modes of the field, and by shortcut with the recorder', async () => {
    const { user } = await setup([first]);
    const search = screen.getByRole('searchbox', { name: 'Search shortcuts' });
    await user.type(search, 'theme');
    expect(maybeRow('Change theme')).not.toBeNull();
    expect(maybeRow('Toggle panel')).toBeNull();
    await user.clear(search);
    await user.type(search, 'ctrl+j');
    expect(maybeRow('Toggle panel')).not.toBeNull();
    expect(maybeRow('Change theme')).toBeNull();
    await user.clear(search);
    await user.type(search, '^change');
    expect(screen.getByText('No shortcuts match.')).toBeVisible();
    await user.click(screen.getByRole('button', { name: 'Regex' }));
    expect(maybeRow('Change theme')).not.toBeNull();
    await user.clear(search);

    const find = screen.getByRole('button', { name: 'Find by shortcut' });
    await user.click(find);
    fireEvent.keyDown(screen.getByRole('textbox', { name: 'Shortcut to find' }), {
      code: 'KeyJ',
      key: 'j',
      ctrlKey: true,
    });
    expect(maybeRow('Toggle panel')).not.toBeNull();
    expect(maybeRow('Toggle maximized panel')).toBeNull();
    expect(find).toHaveAccessibleDescription('Active');
    await user.click(find);
    expect(maybeRow('Toggle maximized panel')).not.toBeNull();
  });

  it('keeps suggestions inactive, saves only an explicit acceptance, and offers a cleared suggestion again', async () => {
    const { user, bindings, host, unmount } = await setup();
    expect(chordsOfRow('First action')).toEqual([]);
    expect(bindings.getSnapshot().actions).toEqual([]);

    await user.click(screen.getByRole('button', { name: 'Accept', description: 'First action' }));
    await waitFor(() => {
      expect(chordsOfRow('First action')).toEqual(['Ctrl+Shift+D']);
    });
    expect(
      (await memoryBindings({ host })).bindings.getSnapshot().actions.map(({ action: id }) => id),
    ).toEqual(['first']);
    const conflict = within(rowOf('Second action')).getByRole('button', { name: 'Accept' });
    expect(conflict).toHaveAttribute('aria-disabled', 'true');
    expect(conflict).toHaveAccessibleDescription(
      'Ctrl+Shift+D is already used by First action (example). Choose another.',
    );
    expect(
      within(rowOf('Reserved action')).getByRole('button', { name: 'Accept' }),
    ).toHaveAttribute('aria-disabled', 'true');

    await choose(user, 'First action', /^Remove /u);
    await waitFor(() => {
      expect(chordsOfRow('First action')).toEqual([]);
    });
    expect(
      screen.getByRole('button', { name: 'Accept', description: 'First action' }),
    ).not.toHaveAttribute('aria-disabled');
    unmount();
    expect((await memoryBindings({ host })).bindings.getSnapshot().actions).toEqual([]);
  });

  it('accepts every suggestion that does not conflict, and names the ones it left out', async () => {
    const { user, bindings } = await setup([
      first,
      second,
      action('third', 'Third action', 'Mod+Shift+H'),
    ]);
    await user.click(screen.getByRole('button', { name: 'Accept all suggestions' }));
    await waitFor(() => {
      expect(bindings.getSnapshot().actions.map(({ action: id }) => id)).toEqual([
        'first',
        'third',
      ]);
    });
    expect(
      await screen.findByText('Second action', { selector: '[role="status"] *' }),
    ).toBeVisible();
    expect(
      screen.queryByRole('button', { name: 'Accept all suggestions' }),
    ).not.toBeInTheDocument();
  });

  it('changes an action shortcut only on Save, and not over a newer binding', async () => {
    const { user, bindings } = await setup([first]);
    await choose(user, 'First action', 'Add shortcut');
    press('g', true);
    expect(bindings.getSnapshot().actions).toEqual([]);
    await act(async () => {
      await bindings.setAction(actionChordKey(first), 'Mod+Shift+D', undefined);
    });
    expect(screen.getByRole('alert')).toHaveTextContent('This shortcut changed.');
    expect(screen.getByRole('button', { name: 'Save shortcut' })).toHaveAttribute(
      'aria-disabled',
      'true',
    );
    await user.keyboard('{Escape}');
    expect(bindings.getSnapshot().actions[0]?.chord).toBe('Mod+Shift+D');
  });

  it('lets the user remove a saved binding after its action leaves the current context', async () => {
    const { user, bindings, rerender } = await setup([first]);
    await user.click(screen.getByRole('button', { name: 'Accept', description: 'First action' }));
    await waitFor(() => {
      expect(bindings.getSnapshot().actions).toHaveLength(1);
    });
    rerender(
      <MenuHost>
        <KeyboardSettings
          source={undefined}
          commands={() => COMMANDS}
          bindings={bindings}
          platform="other"
        />
      </MenuHost>,
    );
    expect(rowOf('first')).toHaveAccessibleName(/Not available/u);
    await choose(user, 'first', /^Remove /u);
    await waitFor(() => {
      expect(bindings.getSnapshot().actions).toEqual([]);
    });
  });
});

describe('the scheme row', () => {
  const scheme = () => screen.getByRole('combobox', { name: 'Scheme' });
  const gear = async (user: ReturnType<typeof userEvent.setup>, item: string) => {
    await user.click(screen.getByRole('button', { name: 'Scheme actions' }));
    await user.click(await screen.findByRole('menuitem', { name: item }));
  };

  it('picks the scheme in use, and says what a user scheme is based on', async () => {
    const { user, bindings } = await setup([]);
    expect(scheme()).toHaveValue('omniview');
    expect(screen.queryByText(/^Based on/u)).not.toBeInTheDocument();
    await user.selectOptions(scheme(), 'jetbrains');
    await waitFor(() => {
      expect(bindings.getSnapshot().document.active).toBe('jetbrains');
    });
    await gear(user, 'Duplicate');
    await waitFor(() => {
      expect(screen.getByText('Based on JetBrains')).toBeVisible();
    });
    expect(bindings.getSnapshot().document.schemes).toHaveLength(1);
  });

  it('keeps Rename, Delete and Reset away from a built-in scheme and says why', async () => {
    const { user } = await setup([]);
    await user.click(screen.getByRole('button', { name: 'Scheme actions' }));
    for (const item of ['Rename…', 'Delete…', 'Reset to defaults']) {
      expect(await screen.findByRole('menuitem', { name: item })).toHaveAttribute(
        'aria-disabled',
        'true',
      );
    }
  });

  it('renames and deletes a scheme of the person', async () => {
    const { user, bindings } = await setup([]);
    await gear(user, 'Duplicate');
    await waitFor(() => {
      expect(bindings.getSnapshot().document.schemes).toHaveLength(1);
    });
    await gear(user, 'Rename…');
    const name = screen.getByRole('textbox', { name: 'Name' });
    await user.clear(name);
    await user.type(name, 'Mine');
    await user.click(screen.getByRole('button', { name: 'Rename' }));
    await waitFor(() => {
      expect(bindings.getSnapshot().document.schemes[0]?.title).toBe('Mine');
    });
    await gear(user, 'Delete…');
    await user.click(screen.getByRole('button', { name: 'Delete' }));
    await waitFor(() => {
      expect(bindings.getSnapshot().document.schemes).toEqual([]);
    });
    expect(bindings.getSnapshot().document.active).toBe('omniview');
  });

  it('imports a scheme another machine exported', async () => {
    const { user, bindings } = await setup([]);
    await bindings.setChords('host.panel.toggle', ['Mod+Shift+Y']);
    const text = bindings.exportScheme(bindings.getSnapshot().document.active) ?? '';
    await bindings.deleteScheme(bindings.getSnapshot().document.active);
    await waitFor(() => {
      expect(bindings.getSnapshot().document.schemes).toEqual([]);
    });
    await gear(user, 'Import…');
    await user.upload(
      document.querySelector<HTMLInputElement>('input[type="file"]')!,
      new File([text], 'scheme.keymap.json', { type: 'application/json' }),
    );
    await waitFor(() => {
      expect(bindings.getSnapshot().document.schemes).toHaveLength(1);
    });
    expect(chordsOfRow('Toggle panel')).toEqual(['Ctrl+Shift+Y']);
  });
});
