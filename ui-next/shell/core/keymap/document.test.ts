import { describe, expect, it } from 'vitest';
import {
  decodeDocument,
  deleteScheme,
  deriveOnEdit,
  duplicateScheme,
  EMPTY_DOCUMENT,
  exportScheme,
  importScheme,
  renameScheme,
  withAction,
  withActive,
  withChords,
  withCommand,
  withoutAction,
  withoutChoices,
  withoutCollisions,
  withoutCommand,
  type ActionIdentity,
  type KeymapDocument,
  type UserScheme,
} from './document';

const user = (scheme: Partial<UserScheme> & Pick<UserScheme, 'id' | 'parent'>): UserScheme => ({
  title: scheme.id,
  bindings: [],
  actions: [],
  ...scheme,
});
const document = (active: string, ...schemes: UserScheme[]): KeymapDocument => ({
  version: 2,
  active,
  schemes,
});
const plugin: ActionIdentity = { pluginID: 'p', action: 'a', scope: 'plugin' };

describe('reading the document', () => {
  it('reads the active scheme, the schemes and what each is based on, the chords and contexts of each binding and the actions', () => {
    const wire = {
      version: 2,
      revision: 7,
      active: 'user-1',
      schemes: [
        {
          id: 'user-1',
          title: 'macOS copy',
          parent: 'macos',
          bindings: [
            { command: 'host.tab.close', chords: ['Mod+W'], contexts: ['tabs'] },
            { command: 'host.panel.toggle', chords: [] },
          ],
          actions: [
            {
              kind: 'action',
              pluginID: 'p',
              action: 'a',
              scope: 'plugin',
              chord: 'Mod+Shift+1',
              revision: 'r',
            },
          ],
        },
      ],
    };

    expect(decodeDocument(wire)).toEqual({
      version: 2,
      active: 'user-1',
      schemes: [
        {
          id: 'user-1',
          title: 'macOS copy',
          parent: 'macos',
          bindings: [
            { command: 'host.tab.close', chords: ['Mod+W'], contexts: ['tabs'] },
            { command: 'host.panel.toggle', chords: [] },
          ],
          actions: [
            {
              kind: 'action',
              pluginID: 'p',
              action: 'a',
              scope: 'plugin',
              chord: 'Mod+Shift+1',
              revision: 'r',
            },
          ],
        },
      ],
    });
    expect(decodeDocument({ version: 2, active: 'jetbrains', schemes: [] })).toEqual({
      version: 2,
      active: 'jetbrains',
      schemes: [],
    });
  });

  it('is no document when it is of another version, or its schemes do not make a tree that ends in a built-in scheme', () => {
    const scheme = (id: string, parent: string) => ({ id, title: id, parent, bindings: [] });
    expect(decodeDocument({ version: 1, revision: 0, bindings: [] })).toBeUndefined();
    expect(decodeDocument({ version: 3, active: 'omniview', schemes: [] })).toBeUndefined();
    expect(decodeDocument({ version: 2, active: 'nowhere', schemes: [] })).toBeUndefined();
    expect(
      decodeDocument({ version: 2, active: 'a', schemes: [scheme('a', 'missing')] }),
    ).toBeUndefined();
    expect(
      decodeDocument({ version: 2, active: 'a', schemes: [scheme('a', 'b'), scheme('b', 'a')] }),
    ).toBeUndefined();
    expect(
      decodeDocument({ version: 2, active: 'a', schemes: [scheme('a', 'a')] }),
    ).toBeUndefined();
    expect(
      decodeDocument({ version: 2, active: 'macos', schemes: [scheme('macos', 'omniview')] }),
    ).toBeUndefined();
    expect(
      decodeDocument({
        version: 2,
        active: 'a',
        schemes: [scheme('a', 'omniview'), scheme('a', 'macos')],
      }),
    ).toBeUndefined();
    expect(
      decodeDocument({
        version: 2,
        active: 'a',
        schemes: [{ ...scheme('a', 'omniview'), title: ' ' }],
      }),
    ).toBeUndefined();
    expect(decodeDocument(null)).toBeUndefined();
  });

  it('leaves out an entry that is damaged, and every entry of a command or an action that the scheme holds twice', () => {
    const decoded = decodeDocument({
      version: 2,
      active: 'a',
      schemes: [
        {
          id: 'a',
          title: 'A',
          parent: 'omniview',
          bindings: [
            { command: 'host.tab.close', chords: ['Mod+W'] },
            { command: 'host.tab.next', chords: ['not a chord'] },
            { command: 'host.tab.last', chords: ['Mod+9'], contexts: ['nowhere'] },
            { command: 'action:["p","a","plugin"]', chords: ['Mod+Shift+1'] },
            { command: 'host.panel.toggle', chords: ['F8'] },
            { command: 'host.panel.toggle', chords: ['F9'] },
            { command: 'host.search', chords: ['Mod+Shift+K', 'Mod+Shift+K'], contexts: [] },
            'nope',
          ],
          actions: [
            {
              kind: 'action',
              pluginID: 'p',
              action: 'a',
              scope: 'plugin',
              chord: 'Mod+Shift+1',
              revision: 'one',
            },
            {
              kind: 'action',
              pluginID: 'p',
              action: 'a',
              scope: 'plugin',
              chord: 'Mod+Shift+2',
              revision: 'two',
            },
            {
              kind: 'action',
              pluginID: 'p',
              action: 'b',
              scope: 'plugin',
              chord: 'Mod+K',
              revision: 'reserved',
            },
            {
              kind: 'action',
              pluginID: 'p',
              action: 'c',
              scope: 'instance',
              chord: 'Mod+Shift+3',
              revision: 'no type',
            },
          ],
        },
      ],
    });

    expect(decoded?.schemes[0]?.bindings).toEqual([
      { command: 'host.tab.close', chords: ['Mod+W'] },
      { command: 'host.search', chords: ['Mod+Shift+K'] },
    ]);
    expect(decoded?.schemes[0]?.actions).toEqual([]);
  });
});

describe('editing while a built-in scheme is active', () => {
  it('makes a copy of it, based on it, makes the copy active and edits that', () => {
    const edited = withCommand(document('macos'), 'host.panel.toggle', 'Mod+Shift+Y');

    expect(edited.active).toBe('user-1');
    expect(edited.schemes).toEqual([
      {
        id: 'user-1',
        title: 'macOS copy',
        parent: 'macos',
        bindings: [{ command: 'host.panel.toggle', chords: ['Mod+Shift+Y'] }],
        actions: [],
      },
    ]);
  });

  it('gives the copy a title and an id that no scheme has', () => {
    const taken = document(
      'omniview',
      user({ id: 'user-1', title: 'Omniview copy', parent: 'omniview' }),
    );

    expect(duplicateScheme(taken, 'omniview')).toMatchObject({
      active: 'user-2',
      schemes: [{ id: 'user-1' }, { id: 'user-2', title: 'Omniview copy 2' }],
    });
  });

  it("is no copy at all when a scheme of the person's is active", () => {
    const mine = document('mine', user({ id: 'mine', parent: 'macos' }));

    expect(deriveOnEdit(mine)).toBe(mine);
    expect(withCommand(mine, 'host.panel.toggle', null).schemes).toHaveLength(1);
  });

  it('applies to an accepted action, which is kept with the copy', () => {
    const edited = withAction(EMPTY_DOCUMENT, plugin, 'Mod+Shift+1', 'r1');

    expect(edited.active).toBe('user-1');
    expect(edited.schemes[0]?.actions).toEqual([
      { kind: 'action', ...plugin, chord: 'Mod+Shift+1', revision: 'r1' },
    ]);
  });
});

describe('the edits of the active scheme', () => {
  const mine = document(
    'mine',
    user({
      id: 'mine',
      parent: 'macos',
      bindings: [{ command: 'host.tab.close', chords: ['Mod+W'] }],
    }),
  );

  it('replace what the scheme chose for a command, keeping the contexts it is given', () => {
    const edited = withChords(mine, 'host.tab.close', ['Mod+Alt+W', 'Mod+Shift+W'], ['tabs']);

    expect(edited.schemes[0]?.bindings).toEqual([
      { command: 'host.tab.close', chords: ['Mod+Alt+W', 'Mod+Shift+W'], contexts: ['tabs'] },
    ]);
    expect(withCommand(mine, 'host.tab.close', null).schemes[0]?.bindings).toEqual([
      { command: 'host.tab.close', chords: [] },
    ]);
  });

  it('take a choice away so that the scheme it is based on decides again, and are the same document when there is none', () => {
    expect(withoutCommand(mine, 'host.tab.close').schemes[0]?.bindings).toEqual([]);
    expect(withoutCommand(mine, 'host.panel.toggle')).toBe(mine);
    expect(withoutCommand(document('macos'), 'host.tab.close')).toEqual(document('macos'));
  });

  it('take every choice and action of the scheme away, and are the same document when it has none', () => {
    const full = withAction(mine, plugin, 'Mod+Shift+1', 'r');

    expect(withoutChoices(full).schemes[0]).toMatchObject({ bindings: [], actions: [] });
    expect(withoutChoices(withoutChoices(full))).toEqual(withoutChoices(full));
    const bare = document('mine', user({ id: 'mine', parent: 'macos' }));
    expect(withoutChoices(bare)).toBe(bare);
    expect(withoutChoices(document('macos'))).toEqual(document('macos'));
  });

  it("take an action's chord away from every scheme of the chain that holds it, so that none gives it back", () => {
    const held = { kind: 'action', ...plugin, chord: 'Mod+Shift+1', revision: 'r' } as const;
    const chain = document(
      'b',
      user({ id: 'a', parent: 'omniview', actions: [held] }),
      user({ id: 'b', parent: 'a', actions: [held] }),
    );

    expect(withoutAction(chain, plugin).schemes.map((scheme) => scheme.actions)).toEqual([[], []]);
    expect(withoutAction(chain, { ...plugin, action: 'other' })).toBe(chain);
  });
});

describe('the schemes themselves', () => {
  it('make a scheme active, built in or not, and refuse one that does not exist', () => {
    const mine = document('omniview', user({ id: 'mine', parent: 'macos' }));

    expect(withActive(mine, 'mine')?.active).toBe('mine');
    expect(withActive(mine, 'jetbrains')?.active).toBe('jetbrains');
    expect(withActive(mine, 'omniview')).toBe(mine);
    expect(withActive(mine, 'nowhere')).toBeUndefined();
  });

  it("copy a scheme of the person's with what it chose, under the same parent", () => {
    const mine = document(
      'mine',
      user({
        id: 'mine',
        title: 'Mine',
        parent: 'macos',
        bindings: [{ command: 'host.tab.close', chords: ['Mod+W'] }],
      }),
    );
    const copy = duplicateScheme(mine, 'mine');

    expect(copy?.active).toBe('user-1');
    expect(copy?.schemes[1]).toMatchObject({
      id: 'user-1',
      title: 'Mine copy',
      parent: 'macos',
      bindings: [{ command: 'host.tab.close', chords: ['Mod+W'] }],
    });
    expect(duplicateScheme(mine, 'nowhere')).toBeUndefined();
  });

  it("rename a scheme of the person's, and refuse a blank title, one that another scheme has (a built-in one too) and a built-in scheme", () => {
    const mine = document(
      'mine',
      user({ id: 'mine', title: 'Mine', parent: 'macos' }),
      user({ id: 'other', title: 'Other', parent: 'macos' }),
    );

    expect(renameScheme(mine, 'mine', '  Work  ')?.schemes[0]?.title).toBe('Work');
    expect(renameScheme(mine, 'mine', 'Mine')).toBe(mine);
    expect(renameScheme(mine, 'mine', ' ')).toBeUndefined();
    expect(renameScheme(mine, 'mine', 'other')).toBeUndefined();
    expect(renameScheme(mine, 'mine', 'MACOS')).toBeUndefined();
    expect(renameScheme(mine, 'macos', 'Mine too')).toBeUndefined();
  });

  it('delete a scheme so that what is based on it keeps what it gave, and the active scheme falls back to its parent', () => {
    const chain = document(
      'b',
      user({
        id: 'a',
        parent: 'macos',
        bindings: [
          { command: 'host.tab.close', chords: ['Alt+Shift+1'] },
          { command: 'host.search', chords: ['Alt+Shift+2'] },
        ],
      }),
      user({
        id: 'b',
        parent: 'a',
        bindings: [{ command: 'host.tab.close', chords: ['Alt+Shift+3'] }],
      }),
    );

    const gone = deleteScheme(chain, 'a');
    expect(gone?.schemes).toEqual([
      {
        id: 'b',
        title: 'b',
        parent: 'macos',
        bindings: [
          { command: 'host.tab.close', chords: ['Alt+Shift+3'] },
          { command: 'host.search', chords: ['Alt+Shift+2'] },
        ],
        actions: [],
      },
    ]);
    expect(gone?.active).toBe('b');
    expect(deleteScheme(chain, 'b')?.active).toBe('a');
    expect(deleteScheme(document('a', chain.schemes[0]), 'a')?.active).toBe('macos');
    expect(deleteScheme(chain, 'macos')).toBeUndefined();
  });

  it('write a scheme as a file that comes to the same on another machine, flat over the built-in scheme and with no actions', () => {
    const chain = withAction(
      document(
        'b',
        user({
          id: 'a',
          parent: 'macos',
          bindings: [
            { command: 'host.tab.close', chords: ['Alt+Shift+1'] },
            { command: 'host.search', chords: ['Alt+Shift+2'] },
          ],
        }),
        user({
          id: 'b',
          title: 'Work',
          parent: 'a',
          bindings: [{ command: 'host.tab.close', chords: ['Alt+Shift+3'], contexts: ['tabs'] }],
        }),
      ),
      plugin,
      'Mod+Shift+1',
      'r',
    );
    const text = exportScheme(chain, 'b');
    const imported = importScheme(EMPTY_DOCUMENT, text ?? '');

    expect(JSON.parse(text ?? '')).toMatchObject({ title: 'Work', parent: 'macos' });
    expect(imported?.active).toBe('user-1');
    expect(imported?.schemes[0]).toEqual({
      id: 'user-1',
      title: 'Work',
      parent: 'macos',
      actions: [],
      bindings: [
        { command: 'host.tab.close', chords: ['Alt+Shift+3'], contexts: ['tabs'] },
        { command: 'host.search', chords: ['Alt+Shift+2'] },
      ],
    });
    expect(exportScheme(chain, 'nowhere')).toBeUndefined();
    expect(JSON.parse(exportScheme(chain, 'jetbrains') ?? '')).toMatchObject({
      parent: 'jetbrains',
      bindings: [],
    });
  });

  it('refuse to import a text that is no scheme file, or one based on a scheme that is not built in', () => {
    expect(importScheme(EMPTY_DOCUMENT, 'not json')).toBeUndefined();
    expect(importScheme(EMPTY_DOCUMENT, '{"format":"other"}')).toBeUndefined();
    expect(
      importScheme(
        EMPTY_DOCUMENT,
        JSON.stringify({
          format: 'omniview-keymap-scheme',
          version: 2,
          title: 'X',
          parent: 'mine',
          bindings: [],
        }),
      ),
    ).toBeUndefined();
  });
});

describe('what collides', () => {
  const choice = (command: string, ...chords: string[]) =>
    ({ kind: 'command', command, chords, source: 's' }) as const;

  it('leaves out every entry that shares a chord with another where their contexts overlap, whichever chord of several it is', () => {
    const entries = [
      choice('one', 'Mod+Shift+1', 'Mod+Shift+2'),
      choice('two', 'Mod+Shift+3', 'Mod+Shift+2'),
      choice('three', 'Mod+Shift+4'),
    ];

    expect(withoutCollisions(entries, () => ['global']).map((entry) => entry.command)).toEqual([
      'three',
    ]);
    expect(
      withoutCollisions(entries, (entry) => (entry.command === 'one' ? ['list'] : ['panel'])).map(
        (entry) => entry.command,
      ),
    ).toEqual(['one', 'two', 'three']);
  });
});
