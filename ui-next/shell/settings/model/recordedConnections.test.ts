import { describe, expect, it, vi } from 'vitest';
import { ENABLED_SETTING, RECORDED_SETTING, createRecordedStore, recordedOf, recordedText, withRecording, type RecordedClient, type RecordedConnection } from './recordedConnections';
import { category, setting } from './testing';
import type { HostCommit, HostSnapshot } from './types';

// The list of recorded connections is one setting the host validates: a text of at most 1024 distinct `{plugin, connection}` entries. The page edits it a switch at a time over the list the host holds when the
// write begins, so that a switch pressed in another window is not undone. Invented names (Acme, widgets).

const entry = (plugin: string, connection: string): RecordedConnection => ({ plugin, connection });

/** The host holding a list; `enabled` is the first switch of the whole history, and a host that declares none leaves it out. */
function hostWith(initial: string, enabled?: boolean) {
  let stored = initial;
  let on = enabled;
  const commits: string[] = [];
  const switches: unknown[] = [];
  const snapshot = (): HostSnapshot => ({
    categories: {
      graphHistory: category('graphHistory', 'Resource history', '', 'LuHistory', [
        ...(on === undefined ? [] : [setting('enabled', 'toggle', 'Enabled', '', on)]),
        setting('connections', 'text', 'Recorded connections', '', stored),
      ]),
    },
  });
  const client: RecordedClient = {
    snapshot: async () => snapshot(),
    commit: async (_scope, values): Promise<HostCommit> => {
      const text = values[RECORDED_SETTING];
      if (typeof text === 'string') {
        commits.push(text);
        stored = text;
      }

      if (ENABLED_SETTING in values) {
        switches.push(values[ENABLED_SETTING]);
        on = values[ENABLED_SETTING] === true;
      }

      return { snapshot: snapshot(), applied: true, uncertain: false, message: '' };
    },
    onChanged: () => () => undefined,
  };
  return {
    client,
    commits,
    switches,
    elsewhere: (text: string) => {
      stored = text;
    },
    switchedElsewhere: (value: boolean) => {
      on = value;
    },
  };
}

describe('the list of recorded connections', () => {
  it('reads what the host stores and refuses a text the host would not have accepted', () => {
    expect(recordedOf('[]')).toEqual([]);
    expect(recordedOf('[{"plugin":"acme","connection":"east"},{"plugin":"acme","connection":"west"}]')).toEqual([entry('acme', 'east'), entry('acme', 'west')]);
    for (const text of ['{}', 'null', '[1]', '[{"plugin":"acme"}]', '[{"plugin":1,"connection":"east"}]']) {
      expect(() => recordedOf(text), text).toThrow('The recorded connections are unavailable.');
    }

    expect(() => recordedOf('[{"plugin":')).toThrow();
  });

  it('writes the entries as the host reads them, plugin first', () => {
    expect(recordedText([entry('acme', 'east')])).toBe('[{"plugin":"acme","connection":"east"}]');
    expect(recordedText([])).toBe('[]');
  });

  it('turns one connection on or off, and the same plugin id under another connection or the same connection id under another plugin is another connection', () => {
    const list = [entry('acme', 'east')];
    expect(withRecording(list, entry('acme', 'east'), true)).toBe(list);
    expect(withRecording(list, entry('acme', 'west'), false)).toBe(list);
    expect(withRecording(list, entry('acme', 'west'), true)).toEqual([entry('acme', 'east'), entry('acme', 'west')]);
    expect(withRecording(list, entry('other', 'east'), true)).toEqual([entry('acme', 'east'), entry('other', 'east')]);
    expect(withRecording(list, entry('acme', 'east'), false)).toEqual([]);
  });
});

describe('the store of the list', () => {
  it('writes the list the host holds now with one switch changed, not the list it showed', async () => {
    const host = hostWith('[{"plugin":"acme","connection":"east"}]');
    const store = createRecordedStore(host.client);
    await store.refresh();
    expect(store.getSnapshot()).toEqual({ phase: 'ready', recorded: [entry('acme', 'east')], on: true });

    host.elsewhere('[{"plugin":"acme","connection":"east"},{"plugin":"acme","connection":"north"}]');
    await store.record(entry('acme', 'west'), true);

    expect(host.commits).toEqual(['[{"plugin":"acme","connection":"east"},{"plugin":"acme","connection":"north"},{"plugin":"acme","connection":"west"}]']);
    expect(store.getSnapshot().recorded).toEqual([entry('acme', 'east'), entry('acme', 'north'), entry('acme', 'west')]);
  });

  it('writes nothing for a switch that is already as it was pressed', async () => {
    const host = hostWith('[{"plugin":"acme","connection":"east"}]');
    const store = createRecordedStore(host.client);

    await store.record(entry('acme', 'east'), true);
    await store.record(entry('acme', 'west'), false);

    expect(host.commits).toEqual([]);
  });

  it('refuses to write over a list it cannot read, and says the host could not apply a write that failed', async () => {
    const broken = hostWith('{"not":"a list"}');
    await expect(createRecordedStore(broken.client).record(entry('acme', 'east'), true)).rejects.toThrow('The recorded connections are unavailable.');
    expect(broken.commits).toEqual([]);

    const refusing = hostWith('[]');
    const client: RecordedClient = { ...refusing.client, commit: vi.fn(async (): Promise<HostCommit> => ({ snapshot: { categories: {} }, applied: false, uncertain: false, message: '' })) };
    await expect(createRecordedStore(client).record(entry('acme', 'east'), true)).rejects.toThrow('The recorded connections could not be saved.');
  });

  it('writes one change at a time, in the order they were asked', async () => {
    const host = hostWith('[]');
    const store = createRecordedStore(host.client);

    await Promise.all([store.record(entry('acme', 'east'), true), store.record(entry('acme', 'west'), true), store.record(entry('acme', 'east'), false)]);

    expect(host.commits).toEqual([
      '[{"plugin":"acme","connection":"east"}]',
      '[{"plugin":"acme","connection":"east"},{"plugin":"acme","connection":"west"}]',
      '[{"plugin":"acme","connection":"west"}]',
    ]);
  });

  it('is failed, with nothing recorded, when the host cannot be read', async () => {
    const host = hostWith('[]');
    const client: RecordedClient = { ...host.client, snapshot: async () => Promise.reject(new Error('down')) };
    const store = createRecordedStore(client);

    await store.refresh();

    expect(store.getSnapshot()).toEqual({ phase: 'failed', recorded: [], on: true });
  });
});

describe('the switch of the whole history', () => {
  it('is only read: a connection turned on under a history that is off is added to the list, and the switch stays where it is', async () => {
    const host = hostWith('[]', false);
    const store = createRecordedStore(host.client);

    await store.record(entry('acme', 'east'), true);

    expect(host.commits).toEqual(['[{"plugin":"acme","connection":"east"}]']);
    expect(host.switches).toEqual([]);
    expect(store.getSnapshot()).toEqual({ phase: 'ready', recorded: [entry('acme', 'east')], on: false });
  });

  it('is never written by a connection, whichever way the connection is turned', async () => {
    for (const enabled of [true, false, undefined]) {
      const host = hostWith('[{"plugin":"acme","connection":"east"}]', enabled);
      const store = createRecordedStore(host.client);

      await store.record(entry('acme', 'east'), false);
      await store.record(entry('acme', 'west'), true);

      expect(host.switches, String(enabled)).toEqual([]);
      expect(host.commits, String(enabled)).toEqual(['[]', '[{"plugin":"acme","connection":"west"}]']);
    }
  });

  it('says whether the history is on: on until it is turned off, and on for a host that declares none', async () => {
    for (const [enabled, expected] of [[true, true], [false, false], [undefined, true]] as const) {
      const store = createRecordedStore(hostWith('[]', enabled).client);

      await store.refresh();

      expect(store.getSnapshot().on, String(enabled)).toBe(expected);
    }
  });

  it('follows the host when the switch is turned elsewhere, and tells those who listen', async () => {
    const host = hostWith('[]', true);
    const store = createRecordedStore(host.client);
    await store.refresh();
    const listener = vi.fn();
    store.subscribe(listener);
    await store.refresh();
    listener.mockClear();

    host.switchedElsewhere(false);
    await store.refresh();

    expect(store.getSnapshot().on).toBe(false);
    expect(listener).toHaveBeenCalledTimes(1);
  });
});
