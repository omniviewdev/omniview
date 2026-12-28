import type { MenuAction, MenuItem } from '@omniviewdev/kit';
import { describe, expect, it, vi } from 'vitest';
import { NO_SELECTION } from '../TerminalToolbar';
import {
  NO_DIRECTORY,
  NO_INPUT,
  NO_LINKS,
  terminalMenu,
  type TerminalMenuActions,
} from './terminalMenu';

// The terminal's context menu as data: the items of the kit's menu model, for what the terminal is now (a selection, an input that takes what is pasted). Pure: the hook gives them their actions and the kit's host draws them. What is
// checked here is the list, the words, the reasons, and that no item draws a shortcut.

const fakes = () =>
  ({
    copy: vi.fn(),
    paste: vi.fn(),
    selectAll: vi.fn(),
    clear: vi.fn(),
    find: vi.fn(),
  }) satisfies TerminalMenuActions;

const menu = (
  state: { readonly selected?: boolean; readonly input?: boolean } = {},
  actions: TerminalMenuActions = fakes(),
): readonly MenuItem[] =>
  terminalMenu(actions, { selected: state.selected ?? true, input: state.input ?? true });

const action = (items: readonly MenuItem[], id: string): MenuAction => {
  const found = items.find((item) => item.id === id);
  if (found?.kind !== 'action') {
    throw new Error(`no action item "${id}" in ${JSON.stringify(items.map((item) => item.id))}`);
  }

  return found;
};

describe('the items', () => {
  it('are Copy, Paste, Select all, a separator, Clear and Find, in that order', () => {
    expect(
      menu().map((item) => [item.kind, item.id, 'label' in item ? item.label : undefined]),
    ).toEqual([
      ['action', 'copy', 'Copy'],
      ['action', 'paste', 'Paste'],
      ['action', 'select-all', 'Select all'],
      ['separator', 'tools', undefined],
      ['action', 'clear', 'Clear'],
      ['action', 'find', 'Find'],
    ]);
  });

  it('have the glyphs the kit has: Copy, Clear and Find', () => {
    const items = menu();
    expect(action(items, 'copy').icon).toBe('copy');
    expect(action(items, 'clear').icon).toBe('eraser');
    expect(action(items, 'find').icon).toBe('search');
  });
});

// The kit names a menu item by its label alone and draws its shortcut after it, so an item that draws a shortcut has an accessible name that is not all that it draws (WCAG 2.5.3, Label in Name: axe's `label-content-name-mismatch`, found
// by the terminal's probe in a real browser). The terminal takes its chords all the same (`keys.ts`); the items draw none until the kit names an item together with its shortcut.
describe('the hints', () => {
  it('are drawn on no item', () => {
    expect(
      menu().flatMap((item) =>
        'shortcut' in item && item.shortcut !== undefined ? [item.id] : [],
      ),
    ).toEqual([]);
  });
});

describe('Copy', () => {
  it('is available when something is selected', () => {
    expect(action(menu({ selected: true }), 'copy').disabled).toBeFalsy();
  });

  it('says why it is not when nothing is selected, in the words of the toolbar button', () => {
    expect(action(menu({ selected: false }), 'copy').disabled).toBe(NO_SELECTION);
  });
});

describe('Paste', () => {
  it('is available while the terminal takes input', () => {
    expect(action(menu({ input: true }), 'paste').disabled).toBeFalsy();
  });

  it('says why it is not once the terminal takes none: a paste has nowhere to go', () => {
    expect(NO_INPUT).not.toBe('');
    expect(action(menu({ input: false }), 'paste').disabled).toBe(NO_INPUT);
  });

  it('is the only item that needs the input: the others stay available without it', () => {
    const items = menu({ input: false, selected: true });
    expect(
      ['copy', 'select-all', 'clear', 'find'].map((id) => action(items, id).disabled ?? false),
    ).toEqual([false, false, false, false]);
  });
});

describe('selecting an item', () => {
  it.each(['copy', 'paste', 'select-all', 'clear', 'find'] as const)(
    '%s calls its own action, once, and no other',
    (id) => {
      const actions = fakes();
      const items = menu({}, actions);
      action(items, id).onSelect();
      const names = {
        copy: 'copy',
        paste: 'paste',
        'select-all': 'selectAll',
        clear: 'clear',
        find: 'find',
      } as const;
      for (const [name, call] of Object.entries(actions)) {
        expect(call).toHaveBeenCalledTimes(name === names[id] ? 1 : 0);
      }
    },
  );
});

describe('New terminal here', () => {
  const withHere = (state: { readonly here?: boolean } = {}) => {
    const actions = { ...fakes(), newHere: vi.fn() };
    return {
      actions,
      items: terminalMenu(actions, { selected: true, input: true, here: state.here ?? true }),
    };
  };

  it('is not in the menu of a window that cannot open a terminal: no action, no item', () => {
    expect(menu().map((item) => item.id)).not.toContain('new-here');
  });

  it("is the last item, after a separator of its own, with the kit's plus glyph", () => {
    const { items } = withHere();
    expect(
      items.map((item) => [item.kind, item.id, 'label' in item ? item.label : undefined]),
    ).toEqual(
      [
        ['action', 'copy', 'Copy'],
        ['action', 'paste', 'Paste'],
        ['action', 'select-all', 'Select all'],
        ['separator', 'tools'],
        ['action', 'clear', 'Clear'],
        ['action', 'find', 'Find'],
        ['separator', 'terminals'],
        ['action', 'new-here', 'New terminal here'],
      ].map(([kind, id, label]) => [kind, id, label ?? undefined]),
    );
    expect(action(items, 'new-here').icon).toBe('plus');
  });

  it('is available when the terminal can say where it is', () => {
    expect(action(withHere({ here: true }).items, 'new-here').disabled).toBeFalsy();
  });

  it('says why it is not for a terminal that cannot say where it is: there is no directory to open in', () => {
    expect(NO_DIRECTORY).not.toBe('');
    expect(action(withHere({ here: false }).items, 'new-here').disabled).toBe(NO_DIRECTORY);
  });

  it('does not depend on the input: an ended terminal can still be the place a new one opens from', () => {
    const actions = { ...fakes(), newHere: vi.fn() };
    expect(
      action(terminalMenu(actions, { selected: false, input: false, here: true }), 'new-here')
        .disabled,
    ).toBeFalsy();
  });

  it('calls its own action, once, and no other', () => {
    const { actions, items } = withHere();
    action(items, 'new-here').onSelect();
    for (const [name, call] of Object.entries(actions)) {
      expect(call, name).toHaveBeenCalledTimes(name === 'newHere' ? 1 : 0);
    }
  });
});

// THE COMMANDS OF THE SHELL'S MARKS (issue #694 step 5): the keyboard path to what the gutter shows. Every action of the gutter is an item of this menu, named, with the reason it is unavailable when it is.

describe('the commands of the shell', () => {
  const withCommands = (
    commands: {
      readonly count?: number;
      readonly output?: boolean;
      readonly rerun?: string | undefined;
    } = {},
  ) => {
    const actions = {
      ...fakes(),
      commands: {
        previous: vi.fn(),
        next: vi.fn(),
        selectOutput: vi.fn(),
        copyOutput: vi.fn(),
        rerun: vi.fn(),
      },
    };
    const items = terminalMenu(actions, {
      selected: true,
      input: true,
      commands: {
        count: commands.count ?? 3,
        output: commands.output ?? true,
        rerun: 'rerun' in commands ? commands.rerun : undefined,
      },
    });
    return { actions, items };
  };

  it('are not in the menu of a window or a screen that has none: no actions, no items', () => {
    expect(menu().map((item) => item.id)).not.toContain('previous-command');
  });

  it('are five items after the tools, behind a separator of their own: the jumps, the output, and the line again, in the words a person says', () => {
    const { items } = withCommands();
    expect(
      items.map((item) => [item.kind, item.id, 'label' in item ? item.label : undefined]),
    ).toEqual([
      ['action', 'copy', 'Copy'],
      ['action', 'paste', 'Paste'],
      ['action', 'select-all', 'Select all'],
      ['separator', 'tools', undefined],
      ['action', 'clear', 'Clear'],
      ['action', 'find', 'Find'],
      ['separator', 'commands', undefined],
      ['action', 'previous-command', 'Previous command'],
      ['action', 'next-command', 'Next command'],
      ['action', 'select-command-output', 'Select command output'],
      ['action', 'copy-command-output', 'Copy command output'],
      ['action', 'rerun-command', 'Run command again'],
    ]);
  });

  it('are available when there are commands, and each says why it is not when there are none', () => {
    const some = withCommands().items;
    expect(
      [
        'previous-command',
        'next-command',
        'select-command-output',
        'copy-command-output',
        'rerun-command',
      ].map((id) => action(some, id).disabled ?? false),
    ).toEqual([false, false, false, false, false]);
    const none = withCommands({ count: 0, output: false, rerun: 'No commands yet' }).items;
    expect(
      [
        'previous-command',
        'next-command',
        'select-command-output',
        'copy-command-output',
        'rerun-command',
      ].map((id) => action(none, id).disabled),
    ).toEqual(Array.from({ length: 5 }, () => 'No commands yet'));
  });

  it('say that the command printed no output for the two items that need it, and leave the jumps and the re-run alone', () => {
    const { items } = withCommands({ output: false });
    expect(action(items, 'select-command-output').disabled).toBe('This command printed no output');
    expect(action(items, 'copy-command-output').disabled).toBe('This command printed no output');
    expect(action(items, 'previous-command').disabled).toBeFalsy();
    expect(action(items, 'rerun-command').disabled).toBeFalsy();
  });

  it('say why the line cannot be typed again: a command that runs, input that is off', () => {
    expect(
      action(withCommands({ rerun: 'A command is running' }).items, 'rerun-command').disabled,
    ).toBe('A command is running');
    expect(action(withCommands({ rerun: 'Input is off' }).items, 'rerun-command').disabled).toBe(
      'Input is off',
    );
  });

  it('draw no shortcut and call their own action, once, and no other', () => {
    const { actions, items } = withCommands();
    expect(
      items.flatMap((item) => ('shortcut' in item && item.shortcut !== undefined ? [item.id] : [])),
    ).toEqual([]);
    const names = {
      'previous-command': 'previous',
      'next-command': 'next',
      'select-command-output': 'selectOutput',
      'copy-command-output': 'copyOutput',
      'rerun-command': 'rerun',
    } as const;
    for (const [id, name] of Object.entries(names)) {
      action(items, id).onSelect();
      expect(actions.commands[name], id).toHaveBeenCalledTimes(1);
    }
  });

  it('come before New terminal here, which stays the last item', () => {
    const actions = {
      ...fakes(),
      newHere: vi.fn(),
      commands: {
        previous: vi.fn(),
        next: vi.fn(),
        selectOutput: vi.fn(),
        copyOutput: vi.fn(),
        rerun: vi.fn(),
      },
    };
    const ids = terminalMenu(actions, {
      selected: true,
      input: true,
      here: true,
      commands: { count: 1, output: true, rerun: undefined },
    }).map((item) => item.id);
    expect(ids.at(-1)).toBe('new-here');
    expect(ids.indexOf('rerun-command')).toBeLessThan(ids.indexOf('terminals'));
  });
});

// OPEN LINK (#696 step 1: VS Code's "Open Detected Link"): the keyboard path to the links in view. The menu opens from the keyboard (Shift+F10, the Menu key), the submenu opens with the arrow, and each item is a link, named by its
// TARGET: what the item says is what it opens. A hyperlink's text is never the label.
describe('Open link', () => {
  const DOCS = 'https://example.com/docs';
  const withLinks = (links: readonly string[], actions = { ...fakes(), openLink: vi.fn() }) => ({
    actions,
    items: terminalMenu(actions, { selected: true, input: true, links }),
  });
  const submenu = (items: readonly MenuItem[]) => {
    const found = items.find((item) => item.id === 'open-link');
    if (found?.kind !== 'submenu') {
      throw new Error(`no submenu "open-link" in ${JSON.stringify(items.map((item) => item.id))}`);
    }

    return found;
  };

  it('is not in the menu of a window that cannot open an address: no action, no item', () => {
    expect(menu().map((item) => item.id)).not.toContain('open-link');
  });

  it('is a submenu after Find, named for what it does', () => {
    const { items } = withLinks([DOCS]);
    expect(items.map((item) => item.id)).toEqual([
      'copy',
      'paste',
      'select-all',
      'tools',
      'clear',
      'find',
      'open-link',
    ]);
    expect(submenu(items).label).toBe('Open link');
  });

  it('has an item for each link in view, named by its target, in the order they are on the screen', () => {
    const { items } = withLinks([DOCS, 'https://b.example/login']);
    expect(
      submenu(items).items.map((item) => [item.kind, 'label' in item ? item.label : undefined]),
    ).toEqual([
      ['action', DOCS],
      ['action', 'https://b.example/login'],
    ]);
  });

  it('says why it is not available when no link is in view, in words of its own', () => {
    expect(NO_LINKS).not.toBe('');
    expect(submenu(withLinks([]).items).disabled).toBe(NO_LINKS);
    expect(submenu(withLinks([DOCS]).items).disabled).toBeFalsy();
  });

  it('opens the link of the item chosen, once, with its target, and nothing else', () => {
    const { actions, items } = withLinks([DOCS, 'https://b.example/login']);
    const [, second] = submenu(items).items;
    if (second?.kind !== 'action') {
      throw new Error('no second item');
    }

    second.onSelect();
    expect(actions.openLink).toHaveBeenCalledExactlyOnceWith('https://b.example/login');
    for (const [name, call] of Object.entries(actions)) {
      expect(call, name).toHaveBeenCalledTimes(name === 'openLink' ? 1 : 0);
    }
  });

  it('draws no shortcut and no glyph on an item: the target is all that it says', () => {
    const { items } = withLinks([DOCS]);
    expect(
      submenu(items).items.flatMap((item) =>
        'shortcut' in item && item.shortcut !== undefined ? [item.id] : [],
      ),
    ).toEqual([]);
  });

  it('comes before New terminal here, which stays the last item', () => {
    const actions = { ...fakes(), openLink: vi.fn(), newHere: vi.fn() };
    const ids = terminalMenu(actions, {
      selected: true,
      input: true,
      here: true,
      links: [DOCS],
    }).map((item) => item.id);
    expect(ids.at(-1)).toBe('new-here');
    expect(ids.indexOf('open-link')).toBeLessThan(ids.indexOf('terminals'));
  });
});

describe('Open link names the address as the browser reads it', () => {
  it('has the host right after the scheme, in punycode for an international name', () => {
    const actions = { ...fakes(), openLink: vi.fn() };
    const items = terminalMenu(actions, {
      selected: true,
      input: true,
      links: ['https://\u0430pple.com/x'],
    });
    const found = items.find((item) => item.id === 'open-link');
    if (found?.kind !== 'submenu') {
      throw new Error('no submenu');
    }

    expect(found.items.map((item) => ('label' in item ? item.label : undefined))).toEqual([
      'https://xn--pple-43d.com/x',
    ]);
    const [first] = found.items;
    if (first?.kind === 'action') {
      first.onSelect();
    }

    expect(actions.openLink).toHaveBeenCalledExactlyOnceWith('https://\u0430pple.com/x');
  });
});

// FILE LINKS IN OPEN LINK (#696 step 4): the files the host resolved in the lines in view, after the web addresses, each named by what it would copy: the absolute path with its line and column. Until an editor registers `openFile`
// (step 5) the action is the host's `openFile`, which reveals the file in the file manager and copies the path, and the item says both.
describe('Open link lists the file links in view', () => {
  const FILE = { path: '/work/src/a.go', kind: 'file', line: 12, col: 3 } as const;
  const withFiles = (
    files: ReadonlyArray<
      typeof FILE | { readonly path: string; readonly kind: 'dir' | 'file'; readonly line?: number }
    >,
    links: readonly string[] = [],
  ) => {
    const actions = { ...fakes(), openLink: vi.fn(), openFile: vi.fn() };
    const items = terminalMenu(actions, {
      selected: true,
      input: true,
      links,
      files,
      fileManager: 'Finder',
    });
    const found = items.find((item) => item.id === 'open-link');
    if (found?.kind !== 'submenu') {
      throw new Error('no submenu');
    }

    return { actions, submenu: found };
  };

  it('has an item for each file, after the web addresses, saying what it does and what it copies', () => {
    const { submenu } = withFiles(
      [FILE, { path: '/work/src', kind: 'dir' }, { path: '/work/b.go', kind: 'file', line: 7 }],
      ['https://example.com/docs'],
    );
    expect(submenu.items.map((item) => ('label' in item ? item.label : undefined))).toEqual([
      'https://example.com/docs',
      'Reveal in Finder and copy path /work/src/a.go:12:3',
      'Reveal in Finder and copy path /work/src',
      'Reveal in Finder and copy path /work/b.go:7',
    ]);
  });

  it('is available with files and no web address, and says why it is not when neither is in view', () => {
    expect(withFiles([FILE]).submenu.disabled).toBeFalsy();
    expect(withFiles([]).submenu.disabled).toBe(NO_LINKS);
  });

  it("gives the file of the item chosen to the host's `openFile`, once, as it was resolved, and opens no address", () => {
    const { actions, submenu } = withFiles([FILE, { path: '/work/b.go', kind: 'file', line: 7 }]);
    const [, second] = submenu.items;
    if (second?.kind !== 'action') {
      throw new Error('no second item');
    }

    second.onSelect();
    expect(actions.openFile).toHaveBeenCalledExactlyOnceWith({
      path: '/work/b.go',
      kind: 'file',
      line: 7,
    });
    expect(actions.openLink).not.toHaveBeenCalled();
  });

  it('has no file items for a menu with no open action', () => {
    const actions = { ...fakes(), openLink: vi.fn() };
    const items = terminalMenu(actions, { selected: true, input: true, links: [], files: [FILE] });
    const found = items.find((item) => item.id === 'open-link');
    expect(found?.kind === 'submenu' ? found.items : undefined).toEqual([]);
  });
});
