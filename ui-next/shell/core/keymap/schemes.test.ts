import { describe, expect, it } from 'vitest';
import { parseChord } from '../chords';
import { EMPTY_DOCUMENT, type KeymapDocument, type UserScheme } from './document';
import {
  BUILTIN_SCHEMES,
  builtinFolders,
  builtinRows,
  builtinTitles,
  chainFrom,
  chordsOfRows,
  resolveRows,
  resolveSchemes,
  schemeList,
} from './schemes';
import { DEFAULT_ROWS, DEFAULT_TITLES } from './defaults';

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
const MAC = { platform: 'mac', nativeWindow: true } as const;

describe('the built-in schemes', () => {
  it('are the root and the three that derive from it, root first', () => {
    expect(BUILTIN_SCHEMES.map((scheme) => [scheme.id, scheme.parent])).toEqual([
      ['omniview', undefined],
      ['macos', 'omniview'],
      ['vscode', 'omniview'],
      ['jetbrains', 'omniview'],
    ]);
  });

  it("give the root's rows to the defaults, and to a child every row of its parent that it does not replace", () => {
    expect(builtinRows('omniview')).toBe(DEFAULT_ROWS);
    const jetbrains = builtinRows('jetbrains');
    // Replaced: a command the child binds takes only the child's rows, alternates and other platform's rows included.
    expect(
      jetbrains.filter((row) => row.command === 'host.panel.toggle').map((row) => row.chord),
    ).toEqual(['Mod+Shift+F12', 'Control+Alt+J']);
    // Kept: a command it does not bind has the root's rows.
    expect(jetbrains.filter((row) => row.command === 'host.tab.close')).toEqual(
      DEFAULT_ROWS.filter((row) => row.command === 'host.tab.close'),
    );
    expect(new Set(jetbrains.map((row) => row.command))).toEqual(
      new Set(DEFAULT_ROWS.map((row) => row.command)),
    );
  });

  it('leave a command without a row when the scheme unbinds it', () => {
    expect(DEFAULT_ROWS.some((row) => row.command === 'host.terminal.clear')).toBe(true);
    expect(builtinRows('vscode').some((row) => row.command === 'host.terminal.clear')).toBe(false);
  });

  it('hold only chords of the grammar, in contexts that exist, for commands the root names', () => {
    for (const scheme of BUILTIN_SCHEMES) {
      for (const row of builtinRows(scheme.id)) {
        expect(parseChord(row.chord), `${scheme.id} ${row.command} ${row.chord}`).toBeDefined();
        expect(builtinTitles(scheme.id)[row.command], `${scheme.id} ${row.command}`).toBeDefined();
      }
    }
  });

  it('name each command from the whole chain, and merge the folders the root declares', () => {
    expect(builtinTitles('macos')).toMatchObject(DEFAULT_TITLES);
    expect(builtinFolders('jetbrains')['host.tab']).toBe('Tabs');
  });
});

describe('the chain of a scheme', () => {
  it('ends in the built-in scheme the nearest user scheme is based on, and is empty for a built-in one', () => {
    const d = document('b', user({ id: 'a', parent: 'macos' }), user({ id: 'b', parent: 'a' }));
    expect(chainFrom(d, 'b')).toEqual({ chain: [d.schemes[1], d.schemes[0]], base: 'macos' });
    expect(chainFrom(d, 'jetbrains')).toEqual({ chain: [], base: 'jetbrains' });
  });

  it('lets the nearest scheme decide a command, an empty list unbinding it, and says which scheme did', () => {
    const d = document(
      'b',
      user({
        id: 'a',
        parent: 'macos',
        bindings: [
          { command: 'host.tab.close', chords: ['Mod+Shift+W'] },
          { command: 'host.panel.toggle', chords: ['F8'] },
        ],
      }),
      user({
        id: 'b',
        parent: 'a',
        bindings: [
          { command: 'host.tab.close', chords: ['Mod+W', 'Mod+Alt+W'], contexts: ['tabs'] },
          { command: 'host.panel.toggle', chords: [] },
        ],
      }),
    );
    const { base, choices } = resolveSchemes(d);

    expect(base).toBe('macos');
    expect(choices.get('host.tab.close')).toEqual({
      chords: ['Mod+W', 'Mod+Alt+W'],
      contexts: ['tabs'],
      source: 'b',
    });
    expect(choices.get('host.panel.toggle')).toEqual({
      chords: [],
      contexts: undefined,
      source: 'b',
    });
  });

  it('takes an accepted action from the nearest scheme that holds its identity', () => {
    const action = (chord: string, revision: string) =>
      ({ kind: 'action', pluginID: 'p', action: 'a', scope: 'plugin', chord, revision }) as const;
    const d = document(
      'b',
      user({ id: 'a', parent: 'omniview', actions: [action('Mod+Shift+1', 'old')] }),
      user({ id: 'b', parent: 'a', actions: [action('Mod+Shift+2', 'new')] }),
    );

    expect(resolveSchemes(d).actions).toEqual([action('Mod+Shift+2', 'new')]);
  });
});

describe('the rows a page lists', () => {
  it('say where each command comes from: the built-in scheme that has its rows, or the user scheme that chose it', () => {
    const d = document(
      'mine',
      user({
        id: 'mine',
        title: 'Mine',
        parent: 'jetbrains',
        bindings: [
          { command: 'host.tab.close', chords: ['Mod+Alt+W'] },
          { command: 'host.search', chords: [] },
        ],
      }),
    );
    const rows = new Map(resolveRows(d, MAC).map((row) => [row.command, row]));

    expect(rows.get('host.tab.close')).toMatchObject({
      chords: ['Mod+Alt+W'],
      source: 'mine',
      sourceTitle: 'Mine',
      customized: true,
      unbound: false,
    });
    expect(rows.get('host.search')).toMatchObject({
      chords: [],
      source: 'mine',
      customized: true,
      unbound: true,
    });
    expect(rows.get('host.panel.toggle')).toMatchObject({
      chords: ['Mod+Shift+F12'],
      source: 'jetbrains',
      sourceTitle: 'JetBrains',
      customized: false,
    });
    expect(rows.get('host.tab.last')).toMatchObject({
      source: 'omniview',
      sourceTitle: 'Omniview',
      customized: false,
    });
  });

  it('list a command that the scheme unbinds, without chords, under the scheme that unbinds it', () => {
    const row = resolveRows(document('vscode'), MAC).find(
      (held) => held.command === 'host.terminal.clear',
    );
    expect(row).toMatchObject({
      chords: [],
      source: 'vscode',
      unbound: true,
      title: 'Clear terminal',
    });
  });

  it("show the chords of this window: native ones in the app, alternates in a browser tab, and none of another platform's", () => {
    const toggle = DEFAULT_ROWS.filter((row) => row.command === 'host.panel.toggle');
    expect(chordsOfRows(toggle, { platform: 'mac', nativeWindow: true })).toEqual(['Mod+J']);
    expect(chordsOfRows(toggle, { platform: 'mac', nativeWindow: false })).toEqual([
      'Control+Alt+J',
    ]);
    const jetbrains = builtinRows('jetbrains').filter((row) => row.command === 'host.tab.next');
    expect(chordsOfRows(jetbrains, { platform: 'mac', nativeWindow: true })).toEqual([
      'Control+ArrowRight',
    ]);
    expect(chordsOfRows(jetbrains, { platform: 'other', nativeWindow: true })).toEqual([
      'Alt+ArrowRight',
    ]);
  });

  it("list the built-in and the user schemes, the person's with what they are based on", () => {
    const list = schemeList(document('mine', user({ id: 'mine', title: 'Mine', parent: 'macos' })));
    expect(list.map(({ id, builtin, parent }) => [id, builtin, parent])).toEqual([
      ['omniview', true, undefined],
      ['macos', true, 'omniview'],
      ['vscode', true, 'omniview'],
      ['jetbrains', true, 'omniview'],
      ['mine', false, 'macos'],
    ]);
    expect(schemeList(EMPTY_DOCUMENT)).toHaveLength(4);
  });
});
