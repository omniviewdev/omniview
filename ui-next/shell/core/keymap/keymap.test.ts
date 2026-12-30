import { describe, expect, it } from 'vitest';
import { isHostChord, parseChord } from '../chords';
import { DEFAULT_ROWS } from './defaults';
import { chordGlyphs, chordKeys, chordName } from '@omniviewdev/kit';
import {
  CONTEXTS,
  createKeymap,
  defaultKeymap,
  isPageSearchKey,
  overlaps,
  ROUTES,
  type Context,
  type DefaultRow,
} from './keymap';

describe('the overlap of contexts', () => {
  // Rows and columns are in the order of CONTEXTS: global list detail panel terminal editor palette tabs settings. The chord is one that no one reserves.
  const TABLE = [
    'xxxxxxxxx',
    'xx..xx...',
    'x.x.xx...',
    'x..xxx...',
    'xxxxxxxxx',
    'xxxxxxxxx',
    'x...xxx..',
    'x...xx.x.',
    'x...xx..x',
  ];

  it('is the table of the module header', () => {
    expect(CONTEXTS).toEqual([
      'global',
      'list',
      'detail',
      'panel',
      'terminal',
      'editor',
      'palette',
      'tabs',
      'settings',
    ]);
    expect(
      CONTEXTS.map((a) =>
        CONTEXTS.map((b) => (overlaps(a, b, 'Mod+Shift+Y') ? 'x' : '.')).join(''),
      ),
    ).toEqual(TABLE);
  });

  it('is symmetric, and a context overlaps itself and the global one', () => {
    for (const a of CONTEXTS) {
      expect(overlaps(a, a, 'Mod+Shift+Y')).toBe(true);
      expect(overlaps(a, 'global', 'Mod+Shift+Y')).toBe(true);
      for (const b of CONTEXTS) {
        expect(overlaps(a, b, 'Mod+Shift+Y'), `${a} ${b}`).toBe(overlaps(b, a, 'Mod+Shift+Y'));
      }
    }
  });

  it("keeps two specific contexts apart, so that the panel's Close and the tab strip's share a chord", () => {
    expect(overlaps('panel', 'tabs', 'Mod+W')).toBe(false);
    expect(overlaps('list', 'detail', 'Mod+Shift+Y')).toBe(false);
    expect(overlaps('palette', 'settings', 'Mod+Shift+Y')).toBe(false);
  });

  it("lets a terminal or an editor take every key except a chord the SDK reserves, which stays the window's", () => {
    for (const context of ['terminal', 'editor'] as const) {
      for (const other of CONTEXTS) {
        expect(overlaps(context, other, 'Mod+Shift+Y'), `${context} ${other}`).toBe(true);
        expect(
          overlaps(context, other, 'Mod+K') || context === other,
          `${context} ${other} Mod+K`,
        ).toBe(context === other);
      }
    }
  });
});

describe('the defaults', () => {
  it('are canonical chords of known contexts, and every one is inside the list the SDK reserves for the host', () => {
    // Those two are left to an editor and a terminal, and so the SDK leaves them free too.
    const free = new Set(['host.tab.back', 'host.tab.forward']);
    for (const row of DEFAULT_ROWS) {
      expect(parseChord(row.chord), `${row.command} ${row.chord}`).toBeDefined();
      expect(CONTEXTS, row.command).toContain(row.context);
      expect(isHostChord(row.chord), `${row.command} ${row.chord}`).toBe(!free.has(row.command));
    }
  });

  it('conflict only where the window chains on purpose: Escape goes to a region, then the overlay, then Settings', () => {
    const rows = DEFAULT_ROWS.filter((row) => row.menuOnly !== true);
    const pairs = new Set<string>();
    for (const [index, a] of rows.entries()) {
      for (const b of rows.slice(index + 1)) {
        if (
          a.command === b.command ||
          a.chord !== b.chord ||
          !overlaps(a.context, b.context, a.chord) ||
          (a.platform !== undefined && b.platform !== undefined && a.platform !== b.platform)
        ) {
          continue;
        }

        pairs.add([a.command, b.command].toSorted().join(' + '));
      }
    }

    expect([...pairs].toSorted()).toEqual([
      'host.extensions.slots.hide + host.region.escape',
      'host.extensions.slots.hide + host.settings.close',
      'host.region.escape + host.settings.close',
    ]);
  });
});

describe('what a person is shown', () => {
  const text = (
    command: string,
    platform: 'mac' | 'other',
    nativeWindow: boolean,
    menu = false,
  ): string | undefined => {
    const chord = defaultKeymap(platform, nativeWindow).chordOf(command, { menu });
    return chord === undefined ? undefined : chordGlyphs(chord, platform);
  };

  it.each([
    ['host.tab.close', '⌘W', 'Ctrl+W', '⌃⌥W', 'Ctrl+Alt+W'],
    ['host.tab.reopen', '⌘⇧T', 'Ctrl+Alt+Shift+T', '⌃⌥⇧T', 'Ctrl+Alt+Shift+T'],
    ['host.tab.next', '⌃Tab', 'Ctrl+Tab', '⌃⌥→', 'Ctrl+Alt+→'],
    ['host.tab.previous', '⌃⇧Tab', 'Ctrl+Shift+Tab', '⌃⌥←', 'Ctrl+Alt+←'],
    ['host.panel.toggle', '⌘J', 'Ctrl+J', '⌃⌥J', 'Ctrl+Alt+J'],
    ['host.sidebar.toggle', '⌘B', 'Ctrl+B', '⌘B', 'Ctrl+B'],
    ['host.panel.maximize', '⌘⇧J', 'Ctrl+Alt+Shift+J', '⌃⌥⇧J', 'Ctrl+Alt+Shift+J'],
    ['host.settings.open', '⌘,', 'Ctrl+,', '⌃⌥,', 'Ctrl+Alt+,'],
    ['host.search', '⌘K', 'Ctrl+K', '⌘K', 'Ctrl+K'],
    ['host.extensions.slots', '⌘⇧E', 'Ctrl+Shift+E', '⌘⇧E', 'Ctrl+Shift+E'],
  ])(
    'writes %s as the window always did: app window then browser tab, Mac then the rest',
    (command, appMac, appOther, tabMac, tabOther) => {
      expect(text(command, 'mac', true)).toBe(appMac);
      expect(text(command, 'other', true)).toBe(appOther);
      expect(text(command, 'mac', false)).toBe(tabMac);
      expect(text(command, 'other', false)).toBe(tabOther);
    },
  );

  it('says a chord only the menu answers when it is asked for: Close Window; New Terminal says the one of the panel', () => {
    expect(text('host.window.close', 'mac', true)).toBeUndefined();
    expect(text('host.window.close', 'mac', true, true)).toBe('⌘⇧W');
    expect(text('host.terminal.new', 'mac', true)).toBe('⌘T');
    expect(text('host.terminal.new', 'other', true)).toBeUndefined();
  });

  it('writes a chord for a screen reader, and as aria-keyshortcuts', () => {
    expect(chordName('Mod+Shift+Enter', 'mac')).toBe('Command Shift Enter');
    expect(chordName('Control+Alt+ArrowRight', 'other')).toBe('Control Alt Right Arrow');
    expect(chordKeys('Mod+K', 'mac')).toBe('Meta+K');
    expect(chordKeys('Control+Alt+W', 'other')).toBe('Control+Alt+W');
    expect(chordGlyphs('Alt+Enter', 'mac')).toBe('⌥↵');
    expect(chordGlyphs('Mod+Shift+Enter', 'other')).toBe('Ctrl+Shift+Enter');
    expect(chordGlyphs('Escape', 'mac')).toBe('Esc');
  });
});

describe("a person's choice", () => {
  const key = (code: string, over: Record<string, unknown> = {}) => ({
    code,
    key: code.slice(-1).toLowerCase(),
    metaKey: true,
    ctrlKey: false,
    altKey: false,
    shiftKey: false,
    ...over,
  });

  it('replaces every default row of the command, keeps its contexts, and leaves the others alone', () => {
    const keymap = createKeymap({
      platform: 'mac',
      nativeWindow: true,
      commands: new Map([['host.tab.close', { chords: ['Mod+Shift+Y'] }]]),
    });
    expect(keymap.route('tabs', key('KeyW'))).toBeUndefined();
    expect(
      keymap.route('tabs', key('KeyW', { metaKey: false, ctrlKey: true, altKey: true })),
    ).toBeUndefined();
    expect(keymap.route('tabs', key('KeyY', { shiftKey: true }))?.command).toBe('host.tab.close');
    expect(keymap.route('tabs', key('Digit1'))?.command).toBe('host.tab.jump.1');
    expect(keymap.contextsOf('host.tab.close')).toEqual(['tabs']);
    expect(keymap.contextsOf('host.appearance.changeTheme')).toEqual(['global']);
  });

  it('can leave a command without a chord, and binds one that had none in the global context', () => {
    const keymap = createKeymap({
      platform: 'other',
      nativeWindow: true,
      commands: new Map([
        ['host.panel.toggle', { chords: [] }],
        ['host.appearance.changeTheme', { chords: ['Mod+Alt+T'] }],
      ]),
    });
    expect(
      keymap.route('panel', { ...key('KeyJ'), metaKey: false, ctrlKey: true }),
    ).toBeUndefined();
    expect(keymap.chordOf('host.panel.toggle')).toBeUndefined();
    expect(
      keymap.find({ ...key('KeyT'), metaKey: false, ctrlKey: true, altKey: true }, ['global'])
        ?.command,
    ).toBe('host.appearance.changeTheme');
  });

  it('reads the letter a key made for the chords that say so, and the physical key for the others', () => {
    const keymap = createKeymap({ platform: 'mac', nativeWindow: true });
    expect(keymap.route('palette', { ...key('KeyV'), key: 'k' })?.command).toBe('host.search');
    expect(keymap.route('palette', { ...key('KeyK'), key: 'v' })).toBeUndefined();
    expect(keymap.route('tabs', { ...key('KeyW'), key: 'z' })?.command).toBe('host.tab.close');
  });

  it("gives a key to what the person bound it to before the host had a use for it, and leaves the host's others", () => {
    const bracket = { ...key('BracketLeft'), key: '[' };
    const theirs = createKeymap({
      platform: 'mac',
      nativeWindow: true,
      commands: new Map([['host.tab.previous', { chords: ['Mod+['] }]]),
    });
    expect(theirs.route('tabs', bracket)?.command).toBe('host.tab.previous');
    expect(theirs.route('tabs', { ...key('BracketRight'), key: ']' })?.command).toBe(
      'host.tab.forward',
    );

    const action = createKeymap({
      platform: 'mac',
      nativeWindow: true,
      actions: [{ command: 'action:x', chord: 'Mod+[', contexts: ['list'] }],
    });
    expect(action.route('tabs', bracket)).toBeUndefined();
    expect(action.find(bracket, ['list'])?.command).toBe('action:x');

    // The panel's own Command W, chosen again, takes nothing from the tabs: the two are never asked together.
    const panel = createKeymap({
      platform: 'mac',
      nativeWindow: true,
      commands: new Map([['host.panel.session.close', { chords: ['Mod+W'] }]]),
    });
    expect(panel.route('tabs', key('KeyW'))?.command).toBe('host.tab.close');
  });

  it("is told what holds a chord, and refuses what is not a chord, or is not the person's to take", () => {
    const keymap = createKeymap({ platform: 'mac', nativeWindow: true });
    expect(keymap.validate('host.appearance.changeTheme', ['global'], 'Mod+J', 'command')).toBe(
      'collision',
    );
    expect(keymap.conflict('host.appearance.changeTheme', ['global'], 'Mod+J')?.command).toBe(
      'host.panel.toggle',
    );
    expect(keymap.validate('host.appearance.changeTheme', ['global'], 'Mod+C', 'command')).toBe(
      'reserved',
    );
    expect(keymap.validate('host.appearance.changeTheme', ['global'], 'Mod+', 'command')).toBe(
      'invalid',
    );
    expect(
      keymap.validate('host.appearance.changeTheme', ['global'], 'Mod+Shift+Y', 'command'),
    ).toBeUndefined();
    // An action is held to the host's own list as well: it may not take the chord a person freed.
    expect(keymap.validate('action:x', ['global'], 'Mod+J', 'action')).toBe('reserved');
    expect(keymap.validate('action:x', ['global'], 'Mod+Alt+R', 'action')).toBeUndefined();
  });

  it("is a binding of a context only: a list's chord does not collide with a detail page's", () => {
    const rows: DefaultRow[] = [{ command: 'host.a', context: 'list', chord: 'Mod+Shift+Y' }];
    const keymap = createKeymap({ platform: 'mac', nativeWindow: true, defaults: rows });
    expect(keymap.conflict('host.b', ['detail'], 'Mod+Shift+Y')).toBeUndefined();
    expect(keymap.conflict('host.b', ['list'], 'Mod+Shift+Y')?.command).toBe('host.a');
    expect(keymap.conflict('host.b', ['panel'], 'Mod+Shift+Y')).toBeUndefined();
  });

  it('applies a row where it says: a platform, and the app window or a browser tab', () => {
    const macApp = createKeymap({ platform: 'mac', nativeWindow: true });
    const otherApp = createKeymap({ platform: 'other', nativeWindow: true });
    const otherTab = createKeymap({ platform: 'other', nativeWindow: false });
    const reopen = { ...key('KeyT'), metaKey: false, ctrlKey: true, shiftKey: true };
    expect(otherApp.route('tabs', reopen)).toBeUndefined();
    expect(otherTab.route('tabs', reopen)?.command).toBe('host.tab.reopen');
    expect(macApp.route('tabs', key('KeyT', { shiftKey: true }))?.command).toBe('host.tab.reopen');
    expect(macApp.route('terminal-clear', key('KeyK'))?.command).toBe('host.terminal.clear');
    expect(
      otherApp.route('terminal-clear', { ...key('KeyK'), metaKey: false, ctrlKey: true }),
    ).toBeUndefined();
    // A chord only the menu answers is the menu's: the window leaves it alone.
    expect(
      otherApp.find({ ...key('KeyT'), metaKey: false, ctrlKey: true, shiftKey: true }, ['global']),
    ).toBeUndefined();
  });
});

describe('the lookup of a key', () => {
  const press = (code: string, key: string, over: Record<string, boolean> = {}) => ({
    code,
    key,
    metaKey: false,
    ctrlKey: false,
    altKey: false,
    shiftKey: false,
    ...over,
  });

  it('tells keys apart that share a code and differ in a modifier or in the character they made, and gives a new event the answer of an earlier one', () => {
    const keymap = createKeymap({ platform: 'mac', nativeWindow: true });
    expect(keymap.route('panel', press('KeyJ', 'j', { metaKey: true }))?.command).toBe(
      'host.panel.toggle',
    );
    expect(
      keymap.route('panel', press('KeyJ', 'j', { metaKey: true, shiftKey: true }))?.command,
    ).toBe('host.panel.maximize');
    expect(keymap.route('panel', press('KeyJ', 'j'))).toBeUndefined();
    expect(keymap.route('panel', press('KeyJ', 'j', { metaKey: true }))?.command).toBe(
      'host.panel.toggle',
    );
    // Search reads the letter a key made: a layout that puts K on another key still finds it.
    expect(keymap.route('palette', press('KeyV', 'k', { metaKey: true }))?.command).toBe(
      'host.search',
    );
    expect(keymap.route('palette', press('KeyV', 'v', { metaKey: true }))).toBeUndefined();
  });

  it('says whether the window binds a key, with or without Control or Command, and leaves out what only the menu answers', () => {
    const keymap = createKeymap({ platform: 'other', nativeWindow: true });
    expect(keymap.binds(press('F6', 'F6'))).toBe(true);
    expect(keymap.binds(press('KeyJ', 'j', { ctrlKey: true }))).toBe(true);
    expect(keymap.binds(press('KeyC', 'c', { ctrlKey: true }))).toBe(false);
    expect(keymap.binds(press('KeyJ', 'j'))).toBe(false);
    expect(keymap.binds(press('KeyT', 't', { ctrlKey: true, shiftKey: true }))).toBe(false);
    const chosen = createKeymap({
      platform: 'other',
      nativeWindow: true,
      commands: new Map([
        ['host.panel.toggle', { chords: ['F8'] }],
        ['host.panel.maximize', { chords: ['Alt+Shift+P'] }],
      ]),
    });
    expect(chosen.binds(press('F8', 'F8'))).toBe(true);
    expect(chosen.binds(press('KeyP', 'p', { altKey: true, shiftKey: true }))).toBe(true);
    expect(chosen.route('panel', press('F8', 'F8'))?.command).toBe('host.panel.toggle');
    expect(chosen.binds(press('KeyJ', 'j', { ctrlKey: true }))).toBe(false);
  });

  it('asks every route in contexts made once, whatever the state it is asked in', () => {
    for (const [name, table] of Object.entries(ROUTES)) {
      for (const state of [{}, { inPanel: true }, { open: true }]) {
        expect(table.contexts(state), name).toBe(table.contexts(state));
      }
    }
  });
});

describe('the contexts the router asks in', () => {
  it("takes the panel's own chords only from inside the panel, and Search's close chord only while it is open", () => {
    const keymap = createKeymap({ platform: 'mac', nativeWindow: true });
    const close = {
      code: 'KeyW',
      key: 'w',
      metaKey: true,
      ctrlKey: false,
      altKey: false,
      shiftKey: false,
    };
    expect(keymap.route('panel', close)).toBeUndefined();
    expect(keymap.route('panel', close, { inPanel: true })?.command).toBe(
      'host.panel.session.close',
    );
    const search = {
      code: 'KeyK',
      key: 'k',
      metaKey: true,
      ctrlKey: false,
      altKey: false,
      shiftKey: false,
    };
    expect(keymap.route('palette', search, { open: false })?.context).toBe('global');
    expect(keymap.route('palette', search, { open: true })?.context).toBe('palette');
  });

  it("keeps from an open palette the tab chords, the panel's toggle and maximize and the sidebar's toggle", () => {
    const keymap = createKeymap({ platform: 'other', nativeWindow: true });
    const ctrl = (code: string, over: Record<string, unknown> = {}) => ({
      code,
      key: code,
      metaKey: false,
      ctrlKey: true,
      altKey: false,
      shiftKey: false,
      ...over,
    });
    expect(keymap.blocks(ctrl('KeyW'))).toBe(true);
    expect(keymap.blocks(ctrl('KeyJ'))).toBe(true);
    expect(keymap.blocks(ctrl('KeyB'))).toBe(true);
    expect(keymap.blocks(ctrl('KeyK'))).toBe(false);
    expect(keymap.blocks(ctrl('Comma'))).toBe(false);
  });
});

describe('the page search key', () => {
  const slash = {
    code: 'Slash',
    key: '/',
    ctrlKey: false,
    altKey: false,
    shiftKey: false,
    metaKey: false,
  };

  it('is the `/` character however the layout types it, with no Ctrl, Alt or Meta and outside a composition', () => {
    expect(isPageSearchKey(slash)).toBe(true);
    expect(isPageSearchKey({ ...slash, code: 'Digit7', shiftKey: true })).toBe(true);
    for (const flag of ['ctrlKey', 'altKey', 'metaKey', 'isComposing'] as const) {
      expect(isPageSearchKey({ ...slash, [flag]: true }), flag).toBe(false);
    }
  });
});

describe("the chords that are the application's in a code editor too", () => {
  const press = (
    key: string,
    code: string,
    modifiers: Partial<Record<'metaKey' | 'ctrlKey' | 'altKey' | 'shiftKey', boolean>> = {},
  ) => ({
    key,
    code,
    metaKey: false,
    ctrlKey: false,
    altKey: false,
    shiftKey: false,
    ...modifiers,
  });
  const keymap = createKeymap({
    platform: 'mac',
    nativeWindow: true,
    defaults: DEFAULT_ROWS,
    commands: new Map([['host.sidebar.toggle', { chords: ['Mod+P'] }]]),
    actions: [{ command: 'acme.restart', chord: 'Mod+Shift+Y', contexts: ['global'] }],
  });

  it("are its own commands' that run wherever the focus is, the person's choice with them", () => {
    const chords = keymap.editorChords();
    expect(chords).toEqual(
      expect.arrayContaining(['Mod+K', 'Mod+J', 'Mod+W', 'Mod+1', 'Control+Tab', 'Mod+P']),
    );
    // Replaced by the person's choice; an editing key, a key with no modifier and an accepted action are none of them.
    expect(chords).not.toContain('Mod+B');
    expect(chords.filter((chord) => !/(Mod|Control)\+/.test(chord))).toEqual([]);
    // A Mac's Control alone edits text and Alt alone types characters: a person's chord on one stays the editor's.
    const theirs = createKeymap({
      platform: 'mac',
      nativeWindow: true,
      defaults: DEFAULT_ROWS,
      commands: new Map([
        ['host.sidebar.toggle', { chords: ['Control+D', 'Alt+L', 'Control+Alt+L'] }],
      ]),
    });
    expect(theirs.editorChords()).toContain('Control+Alt+L');
    expect(theirs.editorChords()).not.toContain('Control+D');
    expect(theirs.editorChords()).not.toContain('Alt+L');
    expect(chords).not.toContain('Mod+Shift+Y');
    expect(keymap.takesFromEditor(press('p', 'KeyP', { metaKey: true }))).toBe(true);
    expect(keymap.takesFromEditor(press('f', 'KeyF', { metaKey: true }))).toBe(false);
    expect(keymap.takesFromEditor(press('Escape', 'Escape'))).toBe(false);
  });
});
