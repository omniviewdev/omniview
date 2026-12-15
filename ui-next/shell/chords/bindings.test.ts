import { describe, expect, it, vi } from 'vitest';
import { withAction, withCommand, type ActionIdentity } from '../core/keymap/document';
import { createHostDocument, type HostDocumentClient } from '../settings/hostDocument';
import type { HostSnapshot } from '../settings/model/types';
import { createKeymapBindings, KEYMAP_DOCUMENT } from './bindings';
import { memoryBindings } from './testing';

// The store over the host's document: what it holds while the host has not answered, what it writes and on which revision, and what it answers when another window wrote first. The host here is `./testing.ts`, which takes a
// write as the guard of `internal/settings/keymap.go` does (only the next revision); the two stubs below are a host that holds a document this build does not read and a host whose document never stops changing.

const ENV = { platform: 'mac', nativeWindow: true } as const;

const first: ActionIdentity = { pluginID: 'example', action: 'first', scope: 'plugin' };
const second: ActionIdentity = { pluginID: 'example', action: 'second', scope: 'plugin' };
const third: ActionIdentity = { pluginID: 'example', action: 'third', scope: 'plugin' };

const holding = (text: string): HostSnapshot => ({
  categories: { keymap: { id: 'keymap', label: 'Keyboard', description: '', icon: '', settings: { bindings: { id: 'bindings', label: '', description: '', type: 'text', value: text } } } },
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
    const document = createHostDocument(refusing(() => '{"version":1,"revision":0,"bindings":[]}', () => undefined), KEYMAP_DOCUMENT);
    const bindings = createKeymapBindings(document, ENV);
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Mod+J');
    expect(bindings.getSnapshot().actions).toEqual([]);
    expect(createKeymapBindings(undefined, ENV).getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Mod+J');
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
    expect(bindings.getSnapshot().keymap.conflict('host.panel.toggle', ['global'], 'Mod+J')?.command).toBe('host.panel.maximize');

    expect(await bindings.resetCommand('host.panel.maximize')).toBeUndefined();
    expect(await bindings.resetCommand('host.panel.toggle')).toBeUndefined();
    expect(bindings.getSnapshot().keymap.chordOf('host.panel.toggle')).toBe('Mod+J');
    expect(bindings.getSnapshot().commands.size).toBe(0);
  });

  it('is not refused for a chord that is only another platform\'s: a row of one platform is held to that platform', async () => {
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
    expect(host.document().bindings).toEqual([
      { kind: 'command', command: 'host.search', chord: 'Mod+Shift+K' },
      { kind: 'command', command: 'host.panel.toggle', chord: 'Mod+Shift+Y' },
    ]);
    expect(host.commits()).toBe(2);
  });

  it('answers each suggestion once, saved or left out, after an edit that had to be made again', async () => {
    const { bindings, host } = await memoryBindings();
    host.write((latest) => withAction(latest, third, 'Mod+Shift+H', 'another-window'));

    // The first try is refused (the host is a revision ahead), the second is made on what it holds and is the one that counts.
    expect(await bindings.acceptActions([{ identity: first, chord: 'Mod+Shift+D' }, { identity: second, chord: 'Mod+Shift+D' }]))
      .toEqual({ saved: [first], skipped: [{ identity: second, problem: 'collision' }] });
    expect(host.document().bindings.map((entry) => (entry.kind === 'action' ? entry.action : entry.command))).toEqual(['third', 'first']);
  });

  it('writes nothing over a document of a version it does not read', async () => {
    const commit = vi.fn<HostDocumentClient['commit']>();
    const document = createHostDocument({
      snapshot: async () => holding('{"version":2,"revision":4,"bindings":[]}'),
      commit,
      onChanged: () => () => undefined,
      onReconnect: () => () => undefined,
    }, KEYMAP_DOCUMENT);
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
    const document = createHostDocument(refusing(
      () => {
        revision += 2;
        return JSON.stringify({ version: 1, revision, bindings: [] });
      },
      () => {
        refusals += 1;
      },
    ), KEYMAP_DOCUMENT);
    const bindings = createKeymapBindings(document, ENV);
    await document.read();

    expect(await bindings.setCommand('host.panel.toggle', 'Mod+Shift+Y')).toBe('conflict');
    expect(refusals).toBe(4);
  });
});
