import { describe, expect, it, vi } from 'vitest';
import {
  ENABLED_SETTING,
  EXCLUDED_SETTING,
  NOTICED_SETTING,
  RECORDED_SETTING,
  RECORD_SETTING,
  createRecordedStore,
  isListed,
  recordedOf,
  recordedText,
  recordsConnection,
  withListed,
  type RecordedClient,
  type RecordedConnection,
} from './recordedConnections';
import { category, setting } from './testing';
import type { HostCommit, HostSnapshot, SettingsChange } from './types';

// Which connections are recorded is three settings the host validates: the mode, and one list for each mode, a text of at most 1024 distinct `{plugin, connection}` entries. The page edits the list the mode uses a switch at a time over
// what the host holds when the write begins, so that a switch pressed in another window is not undone. A switch means "record this one" in both modes. Invented names (Acme, east, west).

const entry = (plugin: string, connection: string): RecordedConnection => ({ plugin, connection });
const EAST = '[{"plugin":"acme","connection":"east"}]';
const WEST = '[{"plugin":"acme","connection":"west"}]';
const BOTH = '[{"plugin":"acme","connection":"east"},{"plugin":"acme","connection":"west"}]';

/** What the host holds. A setting that is left out is one the host does not declare. */
type Held = {
  connections: string;
  excluded?: string | undefined;
  record?: string | undefined;
  enabled?: boolean | undefined;
  noticed?: boolean | undefined;
  weakLinks?: boolean | undefined;
};

function hostWith(initial: Held) {
  const held: Held = { ...initial };
  const commits: Array<Readonly<Record<string, unknown>>> = [];
  const told = new Set<(change: SettingsChange) => void>();
  let reads = 0;
  const snapshot = (): HostSnapshot => ({
    categories: {
      graphHistory: category('graphHistory', 'Resource history', '', 'LuHistory', [
        ...(held.enabled === undefined
          ? []
          : [setting('enabled', 'toggle', 'Enabled', '', held.enabled)]),
        ...(held.record === undefined
          ? []
          : [setting('record', 'text', 'Record', '', held.record)]),
        setting('connections', 'text', 'Recorded connections', '', held.connections),
        ...(held.excluded === undefined
          ? []
          : [setting('excluded', 'text', 'Left-out connections', '', held.excluded)]),
        ...(held.noticed === undefined
          ? []
          : [setting('noticed', 'toggle', 'Recording notice', '', held.noticed)]),
        ...(held.weakLinks === undefined
          ? []
          : [setting('weakLinks', 'toggle', 'Show probable links', '', held.weakLinks)]),
      ]),
    },
  });
  const client: RecordedClient = {
    snapshot: async () => {
      reads += 1;
      return snapshot();
    },
    commit: async (_scope, values): Promise<HostCommit> => {
      commits.push(values);
      for (const [id, value] of Object.entries(values)) {
        if (id === RECORDED_SETTING && typeof value === 'string') {
          held.connections = value;
        } else if (id === EXCLUDED_SETTING && typeof value === 'string') {
          held.excluded = value;
        } else if (id === RECORD_SETTING && typeof value === 'string') {
          held.record = value;
        } else if (id === NOTICED_SETTING && typeof value === 'boolean') {
          held.noticed = value;
        } else if (id === ENABLED_SETTING && typeof value === 'boolean') {
          held.enabled = value;
        }
      }

      return { snapshot: snapshot(), applied: true, uncertain: false, message: '' };
    },
    onChanged: (listener) => {
      told.add(listener);
      return () => {
        told.delete(listener);
      };
    },
  };
  return {
    client,
    commits,
    /** The questions of the host's snapshot that the store has put. */
    reads: () => reads,
    /** The host says that settings changed. */
    tell: (change: SettingsChange) => {
      for (const listener of [...told]) {
        listener(change);
      }
    },
    /** Another window changed what the host holds. */
    elsewhere: (change: Partial<Held>) => {
      Object.assign(held, change);
    },
  };
}

describe('a list of connections', () => {
  it('reads what the host stores and refuses a text the host would not have accepted', () => {
    expect(recordedOf('[]')).toEqual([]);
    expect(recordedOf(BOTH)).toEqual([entry('acme', 'east'), entry('acme', 'west')]);
    for (const text of [
      '{}',
      'null',
      '[1]',
      '[{"plugin":"acme"}]',
      '[{"plugin":1,"connection":"east"}]',
    ]) {
      expect(() => recordedOf(text), text).toThrow('The recorded connections are unavailable.');
    }

    expect(() => recordedOf('[{"plugin":')).toThrow();
  });

  it('writes the entries as the host reads them, plugin first', () => {
    expect(recordedText([entry('acme', 'east')])).toBe(EAST);
    expect(recordedText([])).toBe('[]');
  });

  it('names a connection in or out of it, and the same plugin id under another connection or the same connection id under another plugin is another connection', () => {
    const list = [entry('acme', 'east')];
    expect(isListed(list, entry('acme', 'east'))).toBe(true);
    expect(isListed(list, entry('other', 'east'))).toBe(false);
    expect(withListed(list, entry('acme', 'east'), true)).toBe(list);
    expect(withListed(list, entry('acme', 'west'), false)).toBe(list);
    expect(withListed(list, entry('acme', 'west'), true)).toEqual([
      entry('acme', 'east'),
      entry('acme', 'west'),
    ]);
    expect(withListed(list, entry('other', 'east'), true)).toEqual([
      entry('acme', 'east'),
      entry('other', 'east'),
    ]);
    expect(withListed(list, entry('acme', 'east'), false)).toEqual([]);
  });
});

describe('the store of the record', () => {
  it('asks the host again for a commit that wrote to its category and for no other, and follows what it finds', async () => {
    const host = hostWith({ connections: EAST });
    const store = createRecordedStore(host.client);
    const stop = store.subscribe(() => undefined);
    await vi.waitFor(() => {
      expect(store.getSnapshot().phase).toBe('ready');
    });
    const reads = host.reads();
    host.tell({ kind: 'host', categories: ['layout'] });
    host.tell({ kind: 'host', categories: [] });
    host.tell({ kind: 'plugin', pluginId: 'acme' });
    for (let turn = 0; turn < 10; turn += 1) {
      await Promise.resolve();
    }

    expect(host.reads()).toBe(reads);
    host.elsewhere({ connections: WEST });
    host.tell({ kind: 'host', categories: ['layout', 'graphHistory'] });
    await vi.waitFor(() => {
      expect(store.getSnapshot().chosen).toEqual([entry('acme', 'west')]);
    });
    expect(host.reads()).toBe(reads + 1);
    stop();
  });
});

describe('what the mode records', () => {
  const east = entry('acme', 'east');
  const west = entry('acme', 'west');

  it('records every connection but the ones left out in `all`, and only the ones chosen in `chosen`', () => {
    expect(recordsConnection({ mode: 'all', chosen: [], excluded: [] }, east)).toBe(true);
    expect(recordsConnection({ mode: 'all', chosen: [], excluded: [east] }, east)).toBe(false);
    expect(recordsConnection({ mode: 'all', chosen: [], excluded: [east] }, west)).toBe(true);
    expect(recordsConnection({ mode: 'chosen', chosen: [], excluded: [] }, east)).toBe(false);
    expect(recordsConnection({ mode: 'chosen', chosen: [east], excluded: [] }, east)).toBe(true);
    expect(recordsConnection({ mode: 'chosen', chosen: [east], excluded: [] }, west)).toBe(false);
  });

  it('reads the list of its own mode and nothing of the other', () => {
    expect(
      recordsConnection({ mode: 'all', chosen: [west], excluded: [] }, east),
      'a chosen connection says nothing in all',
    ).toBe(true);
    expect(
      recordsConnection({ mode: 'chosen', chosen: [east], excluded: [east] }, east),
      'a left-out one says nothing in chosen',
    ).toBe(true);
  });
});

describe('the store of the lists', () => {
  it('reads the mode and both lists, the switch of the whole history and the notice', async () => {
    const host = hostWith({
      connections: EAST,
      excluded: WEST,
      record: 'all',
      enabled: true,
      noticed: false,
    });
    const store = createRecordedStore(host.client);
    expect(store.getSnapshot().phase).toBe('loading');

    await store.refresh();

    expect(store.getSnapshot()).toEqual({
      phase: 'ready',
      mode: 'all',
      chosen: [entry('acme', 'east')],
      excluded: [entry('acme', 'west')],
      on: true,
      noticed: false,
      weakLinks: false,
    });
  });

  it('says whether a person turned on the probable links, which a host that declares no such setting never has', async () => {
    const off = createRecordedStore(
      hostWith({ connections: EAST, record: 'all', weakLinks: false }).client,
    );
    await off.refresh();
    expect(off.getSnapshot().weakLinks).toBe(false);

    const on = createRecordedStore(
      hostWith({ connections: EAST, record: 'all', weakLinks: true }).client,
    );
    await on.refresh();
    expect(on.getSnapshot().weakLinks).toBe(true);

    const undeclared = createRecordedStore(hostWith({ connections: EAST, record: 'all' }).client);
    await undeclared.refresh();
    expect(undeclared.getSnapshot().weakLinks).toBe(false);
  });

  it('tells what listens when the person turns the probable links on or off in another window', async () => {
    const host = hostWith({ connections: EAST, record: 'all', weakLinks: false });
    const store = createRecordedStore(host.client);
    await store.refresh();
    const listener = vi.fn();
    const stop = store.subscribe(listener);
    await vi.waitFor(() => {
      expect(host.reads()).toBeGreaterThan(0);
    });
    listener.mockClear();

    host.elsewhere({ weakLinks: true });
    host.tell({ kind: 'host', categories: ['graphHistory'] });
    await vi.waitFor(() => {
      expect(store.getSnapshot().weakLinks).toBe(true);
    });
    expect(listener).toHaveBeenCalledTimes(1);
    stop();
  });

  it('is `chosen` for a host that declares no mode, which is the only way such a host records, and not told of the notice it cannot keep', async () => {
    const store = createRecordedStore(hostWith({ connections: EAST }).client);

    await store.refresh();

    expect(store.getSnapshot()).toEqual({
      phase: 'ready',
      mode: 'chosen',
      chosen: [entry('acme', 'east')],
      excluded: [],
      on: true,
      noticed: true,
      weakLinks: false,
    });
  });

  it('is failed for a mode it does not know, and for a list it cannot read', async () => {
    for (const held of [
      { connections: EAST, record: 'some' },
      { connections: '{}', record: 'all' },
      { connections: EAST, record: 'all', excluded: 'null' },
    ]) {
      const store = createRecordedStore(hostWith(held).client);

      await store.refresh();

      expect(store.getSnapshot().phase, JSON.stringify(held)).toBe('failed');
    }
  });

  it('writes the list of chosen connections when the mode is `chosen`, over the list the host holds now and not the one it showed', async () => {
    const host = hostWith({ connections: EAST, excluded: WEST, record: 'chosen' });
    const store = createRecordedStore(host.client);
    await store.refresh();

    host.elsewhere({
      connections: '[{"plugin":"acme","connection":"east"},{"plugin":"acme","connection":"north"}]',
    });
    await store.record(entry('acme', 'west'), true);

    expect(host.commits).toEqual([
      {
        [RECORDED_SETTING]:
          '[{"plugin":"acme","connection":"east"},{"plugin":"acme","connection":"north"},{"plugin":"acme","connection":"west"}]',
      },
    ]);
    expect(store.getSnapshot().chosen).toEqual([
      entry('acme', 'east'),
      entry('acme', 'north'),
      entry('acme', 'west'),
    ]);
    expect(store.getSnapshot().excluded, 'the other list is not touched').toEqual([
      entry('acme', 'west'),
    ]);
  });

  it('writes the list of left-out connections when the mode is `all`: a switch pressed off leaves the connection out, and on puts it back', async () => {
    const host = hostWith({ connections: EAST, excluded: '[]', record: 'all' });
    const store = createRecordedStore(host.client);
    await store.refresh();

    await store.record(entry('acme', 'west'), false);
    expect(store.getSnapshot().excluded).toEqual([entry('acme', 'west')]);
    expect(recordsConnection(store.getSnapshot(), entry('acme', 'west'))).toBe(false);
    await store.record(entry('acme', 'west'), true);

    expect(host.commits).toEqual([{ [EXCLUDED_SETTING]: WEST }, { [EXCLUDED_SETTING]: '[]' }]);
    expect(recordsConnection(store.getSnapshot(), entry('acme', 'west'))).toBe(true);
    expect(store.getSnapshot().chosen, 'the list of chosen connections is not touched').toEqual([
      entry('acme', 'east'),
    ]);
  });

  it('writes in the list of the mode the host holds when the write begins, which another window may have changed', async () => {
    const host = hostWith({ connections: '[]', excluded: '[]', record: 'all' });
    const store = createRecordedStore(host.client);
    await store.refresh();

    host.elsewhere({ record: 'chosen' });
    await store.record(entry('acme', 'east'), true);

    expect(host.commits).toEqual([{ [RECORDED_SETTING]: EAST }]);
    expect(store.getSnapshot().mode).toBe('chosen');
  });

  it('writes nothing for a switch that is already as it was pressed, in either mode', async () => {
    const chosen = hostWith({ connections: EAST, excluded: '[]', record: 'chosen' });
    await createRecordedStore(chosen.client).record(entry('acme', 'east'), true);
    await createRecordedStore(chosen.client).record(entry('acme', 'west'), false);
    expect(chosen.commits).toEqual([]);

    const all = hostWith({ connections: '[]', excluded: WEST, record: 'all' });
    await createRecordedStore(all.client).record(entry('acme', 'east'), true);
    await createRecordedStore(all.client).record(entry('acme', 'west'), false);
    expect(all.commits).toEqual([]);
  });

  it('refuses to write over a list it cannot read, and says the host could not apply a write that failed', async () => {
    const broken = hostWith({ connections: '{"not":"a list"}', record: 'chosen' });
    await expect(
      createRecordedStore(broken.client).record(entry('acme', 'east'), true),
    ).rejects.toThrow('The recorded connections are unavailable.');
    expect(broken.commits).toEqual([]);

    const refusing = hostWith({ connections: '[]', record: 'chosen' });
    const client: RecordedClient = {
      ...refusing.client,
      commit: vi.fn(async (): Promise<HostCommit> => ({
        snapshot: { categories: {} },
        applied: false,
        uncertain: false,
        message: '',
      })),
    };
    await expect(createRecordedStore(client).record(entry('acme', 'east'), true)).rejects.toThrow(
      'The recorded connections could not be saved.',
    );
  });

  it('does not write a list the host would refuse for its length, and says which list it was', async () => {
    const entries = Array.from({ length: 1024 }, (_, index) => entry('acme', `c${String(index)}`));
    const full = JSON.stringify(entries);
    const chosen = hostWith({ connections: full, excluded: '[]', record: 'chosen' });
    await expect(
      createRecordedStore(chosen.client).record(entry('acme', 'more'), true),
    ).rejects.toThrow('At most 1024 connections can be recorded.');
    const all = hostWith({ connections: '[]', excluded: full, record: 'all' });
    await expect(
      createRecordedStore(all.client).record(entry('acme', 'more'), false),
    ).rejects.toThrow('At most 1024 connections can be left out.');
    expect(chosen.commits).toEqual([]);
    expect(all.commits).toEqual([]);
  });

  it('writes one change at a time, in the order they were asked', async () => {
    const host = hostWith({ connections: '[]', excluded: '[]', record: 'chosen' });
    const store = createRecordedStore(host.client);

    await Promise.all([
      store.record(entry('acme', 'east'), true),
      store.record(entry('acme', 'west'), true),
      store.record(entry('acme', 'east'), false),
    ]);

    expect(host.commits).toEqual([
      { [RECORDED_SETTING]: EAST },
      { [RECORDED_SETTING]: BOTH },
      { [RECORDED_SETTING]: WEST },
    ]);
  });

  it('is failed, with nothing recorded, when the host cannot be read', async () => {
    const host = hostWith({ connections: '[]' });
    const client: RecordedClient = {
      ...host.client,
      snapshot: async () => Promise.reject(new Error('down')),
    };
    const store = createRecordedStore(client);

    await store.refresh();

    expect(store.getSnapshot()).toMatchObject({
      phase: 'failed',
      chosen: [],
      excluded: [],
      on: true,
    });
  });
});

describe('the mode', () => {
  it('is chosen with one write, and a person who chose it is not told later that recording began', async () => {
    const host = hostWith({ connections: EAST, excluded: '[]', record: 'all', noticed: false });
    const store = createRecordedStore(host.client);
    await store.refresh();

    await store.setMode('chosen');

    expect(host.commits).toEqual([{ [RECORD_SETTING]: 'chosen', [NOTICED_SETTING]: true }]);
    expect(store.getSnapshot()).toMatchObject({ mode: 'chosen', noticed: true });
    expect(store.getSnapshot().chosen, 'the lists are kept').toEqual([entry('acme', 'east')]);
  });

  it('is not written when it is the mode already, and keeps the notice a host that cannot remember it does not declare', async () => {
    const same = hostWith({ connections: '[]', record: 'all', noticed: false });
    await createRecordedStore(same.client).setMode('all');
    expect(same.commits).toEqual([]);

    const forgetful = hostWith({ connections: '[]', record: 'all' });
    await createRecordedStore(forgetful.client).setMode('chosen');
    expect(forgetful.commits).toEqual([{ [RECORD_SETTING]: 'chosen' }]);
  });
});

describe('the notice that recording began', () => {
  it('is remembered with one write, and not written again once it was', async () => {
    const host = hostWith({ connections: '[]', excluded: '[]', record: 'all', noticed: false });
    const store = createRecordedStore(host.client);
    await store.refresh();

    await store.markNoticed();
    await store.markNoticed();

    expect(host.commits).toEqual([{ [NOTICED_SETTING]: true }]);
    expect(store.getSnapshot().noticed).toBe(true);
  });

  it('is not remembered by a host that cannot', async () => {
    const host = hostWith({ connections: '[]', record: 'all' });
    const store = createRecordedStore(host.client);

    await store.markNoticed();

    expect(host.commits).toEqual([]);
  });
});

describe('the switch of the whole history', () => {
  it('is only read: a connection turned on under a history that is off is added to the list, and the switch stays where it is', async () => {
    const host = hostWith({ connections: '[]', record: 'chosen', enabled: false });
    const store = createRecordedStore(host.client);

    await store.record(entry('acme', 'east'), true);

    expect(host.commits).toEqual([{ [RECORDED_SETTING]: EAST }]);
    expect(store.getSnapshot()).toMatchObject({ chosen: [entry('acme', 'east')], on: false });
  });

  it('is never written by a connection or by the mode, whichever way they are turned', async () => {
    for (const enabled of [true, false, undefined]) {
      const host = hostWith({ connections: EAST, excluded: '[]', record: 'chosen', enabled });
      const store = createRecordedStore(host.client);

      await store.record(entry('acme', 'east'), false);
      await store.record(entry('acme', 'west'), true);
      await store.setMode('all');
      await store.record(entry('acme', 'west'), false);

      expect(
        host.commits
          .flatMap((commit) => Object.keys(commit))
          .filter((id) => id === ENABLED_SETTING),
        String(enabled),
      ).toEqual([]);
      expect(host.commits.length, String(enabled)).toBe(4);
    }
  });

  it('says whether the history is on: on until it is turned off, and on for a host that declares none', async () => {
    for (const [enabled, expected] of [
      [true, true],
      [false, false],
      [undefined, true],
    ] as const) {
      const store = createRecordedStore(hostWith({ connections: '[]', enabled }).client);

      await store.refresh();

      expect(store.getSnapshot().on, String(enabled)).toBe(expected);
    }
  });

  it('follows the host when the switch is turned elsewhere, and tells those who listen', async () => {
    const host = hostWith({ connections: '[]', enabled: true });
    const store = createRecordedStore(host.client);
    await store.refresh();
    const listener = vi.fn();
    store.subscribe(listener);
    await store.refresh();
    listener.mockClear();

    host.elsewhere({ enabled: false });
    await store.refresh();

    expect(store.getSnapshot().on).toBe(false);
    expect(listener).toHaveBeenCalledTimes(1);
  });

  it('tells nobody when a read finds the lists as they were: the same arrays are held', async () => {
    const host = hostWith({ connections: EAST, excluded: WEST, record: 'all' });
    const store = createRecordedStore(host.client);
    await store.refresh();
    const before = store.getSnapshot();
    const listener = vi.fn();
    store.subscribe(listener);
    await store.refresh();
    listener.mockClear();

    await store.refresh();

    expect(listener).not.toHaveBeenCalled();
    expect(store.getSnapshot().chosen).toBe(before.chosen);
    expect(store.getSnapshot().excluded).toBe(before.excluded);
  });
});
