import { describe, expect, it, vi } from 'vitest';
import { withAction, withCommand, type ActionIdentity } from '../core/keymap/document';
import { createHostDocument, type HostDocumentClient } from '../settings/hostDocument';
import type { HostSnapshot } from '../settings/model/types';
import { createKeymapBindings, KEYMAP_DOCUMENT } from './bindings';
import { customDocument, memoryBindings, memoryHost } from './testing';

// The store over the host's document: what it holds while the host has not answered, what it writes and on which revision, and what it answers when another window wrote first. The host here is `./testing.ts`, which takes a
// write as the guard of `internal/settings/keymap.go` does (only the next revision); the two stubs below are a host that holds a document this build does not read and a host whose document never stops changing.

const ENV = { platform: 'mac', nativeWindow: true } as const;

const first: ActionIdentity = { pluginID: 'example', action: 'first', scope: 'plugin' };
const second: ActionIdentity = { pluginID: 'example', action: 'second', scope: 'plugin' };
const third: ActionIdentity = { pluginID: 'example', action: 'third', scope: 'plugin' };

const holding = (text: string): HostSnapshot => ({
  categories: {
    keymap: {
      id: 'keymap',
      label: 'Keyboard',
      description: '',
      icon: '',
      settings: {
        bindings: { id: 'bindings', label: '', description: '', type: 'text', value: text },
      },
    },
  },
});

/** A host client that answers every question with `text` and refuses every commit, as a host does that is told what it will not keep. */
function refusing(text: () => string, refused: () => void): HostDocumentClient {
  return {
    snapshot: async () => holding(text()),
    commit: async () => {
      refused();
      throw new Error('Settings could not be saved. Check the values and try again.');
    },
    onChanged: () => () => undefined,
    onReconnect: () => () => undefined,
  };
}

describe('what the store holds', () => {
  it('is the defaults alone until the host has answered, and while it cannot be asked', () => {
    const document = createHostDocument(
      refusing(
        () => '{"version":2,"revision":0,"active":"omniview","schemes":[]}',
        () => undefined,
      ),
      KEYMAP_DOCUMENT,
    );
    const bindings = createKeymapBindings(document, ENV);
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Mod+J');
    expect(bindings.getSnapshot().actions).toEqual([]);
    expect(
      createKeymapBindings(undefined, ENV).getSnapshot().keymap.chordOf('host.panel.toggle'),
    ).toBe('Mod+J');
  });

  it('is one object until the document changes, and a read that finds the same revision changes nothing', async () => {
    const { bindings, host, document } = await memoryBindings();
    const held = bindings.getSnapshot();
    expect(bindings.getSnapshot()).toBe(held);
    await document.read();
    expect(bindings.getSnapshot()).toBe(held);

    host.write((latest) => withCommand(latest, 'host.panel.toggle', 'Mod+Shift+Y'));
    await document.read();
    expect(bindings.getSnapshot()).not.toBe(held);
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Mod+Shift+Y');
  });

  it('tells a listener when the document changes, and not when another category does', async () => {
    const { bindings, host, document } = await memoryBindings();
    const heard = vi.fn();
    const stop = bindings.subscribe(heard);
    host.elsewhere(['layout']);
    await document.read();
    expect(heard).not.toHaveBeenCalled();

    host.write((latest) => withCommand(latest, 'host.search', 'Mod+Shift+K'));
    await document.read();
    expect(heard).toHaveBeenCalledTimes(1);
    stop();
  });
});

describe('what a reset gives back', () => {
  it('is refused while another command holds a default of it, and is given once that chord is free', async () => {
    const { bindings } = await memoryBindings();
    expect(await bindings.clearCommand('host.panel.toggle')).toBeUndefined();
    expect(await bindings.setCommand('host.panel.maximize', 'Mod+J')).toBeUndefined();
    expect(await bindings.resetCommand('host.panel.toggle')).toBe('collision');
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBeUndefined();
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.maximize')).toBe('Mod+J');
    expect(
      bindings.getSnapshot().keymap.conflict('host.panel.toggle', ['global'], 'Mod+J')?.command,
    ).toBe('host.panel.maximize');

    expect(await bindings.resetCommand('host.panel.maximize')).toBeUndefined();
    expect(await bindings.resetCommand('host.panel.toggle')).toBeUndefined();
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Mod+J');
    expect(bindings.getSnapshot().commands.size).toBe(0);
  });

  it("is not refused for a chord that is only another platform's: a row of one platform is held to that platform", async () => {
    const { bindings } = await memoryBindings({ platform: 'mac' });
    // Focus Pane Above is Command Option Up on a Mac and has no row elsewhere; Control Option Up is another key on a Mac.
    expect(await bindings.clearCommand('host.panel.pane.up')).toBeUndefined();
    expect(await bindings.setCommand('host.panel.toggle', 'Control+Alt+ArrowUp')).toBeUndefined();
    expect(await bindings.resetCommand('host.panel.pane.up')).toBeUndefined();
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.pane.up')).toBe('Mod+Alt+ArrowUp');
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Control+Alt+ArrowUp');

    // The same chord on the platform the row is for is a collision.
    expect(await bindings.clearCommand('host.panel.pane.up')).toBeUndefined();
    expect(await bindings.setCommand('host.panel.toggle', 'Mod+Alt+ArrowUp')).toBeUndefined();
    expect(await bindings.resetCommand('host.panel.pane.up')).toBe('collision');
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.pane.up')).toBeUndefined();
  });

  it('is not refused for defaults that share a chord by design', async () => {
    const { bindings } = await memoryBindings();
    // Escape is the default of three commands whose contexts overlap: giving one of them back is no collision.
    expect(await bindings.setCommand('host.region.escape', 'F9')).toBeUndefined();
    expect(await bindings.resetCommand('host.region.escape')).toBeUndefined();
    expect(bindings.getSnapshot().keymap.chordOf('host.region.escape')).toBe('Escape');
  });

  it('writes nothing for a command the person never changed', async () => {
    const { bindings, host } = await memoryBindings();
    expect(await bindings.resetCommand('host.panel.toggle')).toBeUndefined();
    expect(host.commits()).toBe(0);
  });
});

describe('what the store writes', () => {
  it('keeps what another window wrote first, when its own edit was made on an older revision', async () => {
    // This window has not been told (it listens to nothing): it holds revision 0 while the host holds 1.
    const { bindings, host } = await memoryBindings();
    host.write((latest) => withCommand(latest, 'host.search', 'Mod+Shift+K'));

    expect(await bindings.setCommand('host.panel.toggle', 'Mod+Shift+Y')).toBeUndefined();
    // The first edit made a copy of the root scheme, which the second one found active and edited.
    expect(host.document().active).toBe('user-1');
    expect(host.document().schemes[0]).toMatchObject({
      id: 'user-1',
      title: 'Omniview copy',
      parent: 'omniview',
      bindings: [
        { command: 'host.search', chords: ['Mod+Shift+K'] },
        { command: 'host.panel.toggle', chords: ['Mod+Shift+Y'] },
      ],
    });
    expect(host.commits()).toBe(2);
  });

  it('answers each suggestion once, saved or left out, after an edit that had to be made again', async () => {
    const { bindings, host } = await memoryBindings();
    host.write((latest) => withAction(latest, third, 'Mod+Shift+H', 'another-window'));

    // The first try is refused (the host is a revision ahead), the second is made on what it holds and is the one that counts.
    expect(
      await bindings.acceptActions([
        { identity: first, chord: 'Mod+Shift+D' },
        { identity: second, chord: 'Mod+Shift+D' },
      ]),
    ).toEqual({ saved: [first], skipped: [{ identity: second, problem: 'collision' }] });
    expect(host.document().schemes[0]?.actions.map((entry) => entry.action)).toEqual([
      'third',
      'first',
    ]);
  });

  it('writes nothing over a document of a version it does not read', async () => {
    const commit = vi.fn<HostDocumentClient['commit']>();
    const document = createHostDocument(
      {
        snapshot: async () => holding('{"version":3,"revision":4,"bindings":[]}'),
        commit,
        onChanged: () => () => undefined,
        onReconnect: () => () => undefined,
      },
      KEYMAP_DOCUMENT,
    );
    const bindings = createKeymapBindings(document, ENV);
    await document.read();

    expect(await bindings.setCommand('host.panel.toggle', 'Mod+Shift+Y')).toBe('storage');
    expect(await bindings.resetAll()).toBe('storage');
    expect(commit).not.toHaveBeenCalled();
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Mod+J');
  });

  it('says conflict, after a few tries, when another window keeps writing first', async () => {
    let revision = 0;
    let refusals = 0;
    const document = createHostDocument(
      refusing(
        () => {
          revision += 2;
          return JSON.stringify({ version: 2, revision, active: 'omniview', schemes: [] });
        },
        () => {
          refusals += 1;
        },
      ),
      KEYMAP_DOCUMENT,
    );
    const bindings = createKeymapBindings(document, ENV);
    await document.read();

    expect(await bindings.setCommand('host.panel.toggle', 'Mod+Shift+Y')).toBe('conflict');
    expect(refusals).toBe(4);
  });
});

describe('the schemes', () => {
  it('give the window the rows of the active built-in scheme, and follow the person to another', async () => {
    const { bindings } = await memoryBindings({ platform: 'mac' });
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Mod+J');

    expect(await bindings.setScheme('jetbrains')).toBeUndefined();
    expect(bindings.getSnapshot()).toMatchObject({
      base: 'jetbrains',
      document: { active: 'jetbrains', schemes: [] },
    });
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Mod+Shift+F12');
    expect(bindings.getSnapshot().keymap.chordOf('host.tab.close')).toBe('Mod+W');
    expect(await bindings.setScheme('nowhere')).toBe('invalid');
  });

  it('copy a built-in scheme that is edited, once, and edit the copy from then on', async () => {
    const { bindings, host } = await memoryBindings({ platform: 'mac' });
    await bindings.setScheme('vscode');

    expect(await bindings.setCommand('host.panel.toggle', 'Mod+Shift+Y')).toBeUndefined();
    expect(await bindings.clearCommand('host.search')).toBeUndefined();
    expect(host.document().schemes).toEqual([
      {
        id: 'user-1',
        title: 'Visual Studio Code copy',
        parent: 'vscode',
        actions: [],
        bindings: [
          { command: 'host.panel.toggle', chords: ['Mod+Shift+Y'] },
          { command: 'host.search', chords: [] },
        ],
      },
    ]);
    expect(bindings.getSnapshot()).toMatchObject({
      base: 'vscode',
      document: { active: 'user-1' },
    });
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Mod+Shift+Y');
    expect(bindings.getSnapshot().keymap.chordOf('host.search')).toBeUndefined();
    expect(bindings.getSnapshot().keymap.chordOf('host.settings.open')).toBe('Mod+,');
  });

  it('hold several chords for a command, each checked, and none for a command left unbound', async () => {
    const { bindings } = await memoryBindings({ platform: 'mac' });

    expect(
      await bindings.setChords('host.panel.toggle', ['Mod+Shift+Y', 'Mod+Alt+Y']),
    ).toBeUndefined();
    const keymap = bindings.getSnapshot().keymap;
    expect(
      keymap
        .bindings()
        .filter((binding) => binding.command === 'host.panel.toggle')
        .map((binding) => binding.chord),
    ).toEqual(['Mod+Shift+Y', 'Mod+Alt+Y']);
    expect(await bindings.setChords('host.panel.maximize', ['Mod+Alt+Y'])).toBe('collision');
    expect(await bindings.setChords('host.panel.maximize', ['nonsense'])).toBe('invalid');
    expect(await bindings.setChords('host.panel.toggle', [])).toBeUndefined();
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBeUndefined();
  });

  it("run a choice that names its contexts in those, and in the command's own otherwise", async () => {
    const host = memoryHost({
      version: 2,
      active: 'mine',
      schemes: [
        {
          id: 'mine',
          title: 'Mine',
          parent: 'omniview',
          actions: [],
          bindings: [
            { command: 'host.tab.close', chords: ['Alt+Shift+9'], contexts: ['global'] },
            { command: 'host.tab.next', chords: ['Alt+Shift+8'] },
          ],
        },
      ],
    });
    const { bindings } = await memoryBindings({ host, platform: 'mac' });
    const contexts = (command: string) =>
      bindings
        .getSnapshot()
        .keymap.bindings()
        .filter((binding) => binding.command === command)
        .map((binding) => binding.context);

    expect(contexts('host.tab.close')).toEqual(['global']);
    expect(contexts('host.tab.next')).toEqual(['tabs']);
  });

  it('give a command back what the scheme it is based on gives it, and refuse while another command holds that chord', async () => {
    const host = memoryHost({
      version: 2,
      active: 'mine',
      schemes: [
        {
          id: 'base',
          title: 'Base',
          parent: 'omniview',
          actions: [],
          bindings: [{ command: 'host.panel.toggle', chords: ['Alt+Shift+7'] }],
        },
        {
          id: 'mine',
          title: 'Mine',
          parent: 'base',
          actions: [],
          bindings: [
            { command: 'host.panel.toggle', chords: ['Mod+Shift+Y'] },
            { command: 'host.panel.maximize', chords: ['Alt+Shift+7'] },
          ],
        },
      ],
    });
    const { bindings } = await memoryBindings({ host, platform: 'mac' });

    expect(await bindings.resetCommand('host.panel.toggle')).toBe('collision');
    expect(await bindings.resetCommand('host.panel.maximize')).toBeUndefined();
    expect(await bindings.resetCommand('host.panel.toggle')).toBeUndefined();
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Alt+Shift+7');
    expect(host.document().schemes.map((scheme) => scheme.bindings.length)).toEqual([1, 0]);
  });

  it("take the active scheme's own choices away on a reset of everything, and nothing from the scheme it is based on", async () => {
    const host = memoryHost({
      version: 2,
      active: 'mine',
      schemes: [
        {
          id: 'base',
          title: 'Base',
          parent: 'omniview',
          actions: [],
          bindings: [{ command: 'host.search', chords: ['Alt+Shift+6'] }],
        },
        {
          id: 'mine',
          title: 'Mine',
          parent: 'base',
          actions: [],
          bindings: [{ command: 'host.panel.toggle', chords: ['Mod+Shift+Y'] }],
        },
      ],
    });
    const { bindings } = await memoryBindings({ host, platform: 'mac' });

    expect(await bindings.resetAll()).toBeUndefined();
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Mod+J');
    expect(bindings.getSnapshot().keymap.chordOf('host.search')).toBe('Alt+Shift+6');
  });

  it('copy, rename, delete, export and import a scheme, and answer invalid for what cannot be done', async () => {
    const { bindings, host } = await memoryBindings({
      host: memoryHost(
        customDocument({ kind: 'command', command: 'host.panel.toggle', chord: 'Mod+Shift+Y' }),
      ),
    });

    expect(await bindings.duplicateScheme('custom')).toBeUndefined();
    expect(host.document().active).toBe('user-1');
    expect(await bindings.renameScheme('user-1', 'Work')).toBeUndefined();
    expect(await bindings.renameScheme('user-1', 'Custom')).toBe('invalid');
    expect(await bindings.renameScheme('macos', 'Mine')).toBe('invalid');

    const text = bindings.exportScheme('user-1') ?? '';
    expect(await bindings.deleteScheme('user-1')).toBeUndefined();
    expect(host.document().schemes.map((scheme) => scheme.id)).toEqual(['custom']);
    expect(await bindings.deleteScheme('jetbrains')).toBe('invalid');
    expect(await bindings.importScheme(text)).toBeUndefined();
    expect(host.document().schemes.at(-1)).toMatchObject({
      title: 'Work',
      parent: 'omniview',
      bindings: [{ command: 'host.panel.toggle', chords: ['Mod+Shift+Y'] }],
    });
    expect(await bindings.importScheme('not a scheme')).toBe('invalid');
    expect(bindings.exportScheme('nowhere')).toBeUndefined();
  });

  it('write nothing for a scheme edit that changes nothing', async () => {
    const { bindings, host } = await memoryBindings();

    expect(await bindings.setScheme('omniview')).toBeUndefined();
    expect(await bindings.resetAll()).toBeUndefined();
    expect(host.commits()).toBe(0);
  });
});
