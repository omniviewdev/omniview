import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createColumnLayoutStore, SAVE_DELAY_MS, type LayoutBackend } from '../../page/columnLayout';
import type { WindowState } from '../../shell/session';
import { COLUMNS_SLOT, columnsSlot, slotBackend } from './windowColumnLayout';

// Where the host's own tables keep the columns a person chose: a slot of the window service's saved state (`backend/window`: one set of slots for each window, persisted to `windows.json`), the place the window's session, its
// notices and its scope choices already are. The store over it is the one the plugins' lists have (`page/columnLayout`); what is under test here is the backend it is given: it reads the slot when the store starts, writes the
// document it is given when its revision is still the one that was read, and says so when another window got there first.

type Call = { readonly call: 'get' | 'save'; readonly window: string; readonly slot?: string };

type Service = {
  readonly client: WindowState;
  readonly calls: Call[];
  readonly refuse: { get: boolean; save: boolean };
  /** What the host holds in a slot, as text. */
  readonly held: (name: string, slot?: string) => string | undefined;
  /** Another window wrote the slot of the main window. */
  readonly write: (text: string, name?: string) => void;
};

/** The host's window service as far as the slots go: every window's slots as text, the calls made in order, and what a test makes it refuse. */
function windowService(initial: Readonly<Record<string, Readonly<Record<string, string>>>> = {}): Service {
  const states = new Map(Object.entries(initial).map(([name, slots]) => [name, new Map(Object.entries(slots))]));
  const calls: Call[] = [];
  const refuse = { get: false, save: false };
  const client: WindowState = {
    GetState: async (name) => {
      calls.push({ call: 'get', window: name });
      if (refuse.get) {
        throw new Error('The window service did not answer.');
      }

      return Object.fromEntries(states.get(name) ?? []);
    },
    SaveState: async (name, slot, json) => {
      calls.push({ call: 'save', window: name, slot });
      if (refuse.save) {
        throw new Error('The window service did not answer.');
      }

      // The host refuses a slot that is not JSON, as `validateSlotState` does.
      JSON.parse(json);
      const slots = states.get(name) ?? new Map<string, string>();
      slots.set(slot, json);
      states.set(name, slots);
    },
  };
  return {
    client,
    calls,
    refuse,
    held: (name, slot = COLUMNS_SLOT) => states.get(name)?.get(slot),
    write: (text, name = 'main') => {
      const slots = states.get(name) ?? new Map<string, string>();
      slots.set(COLUMNS_SLOT, text);
      states.set(name, slots);
    },
  };
}

/** Resolves when the backend next tells its listeners: the read, or the write, has landed. */
async function told(backend: LayoutBackend): Promise<void> {
  const { promise, resolve } = Promise.withResolvers<void>();
  const stop = backend.subscribe(() => {
    stop();
    resolve();
  });
  return promise;
}

const DOC = { version: 1, lists: { 'host:operations': { columns: [{ id: 'operation' }, { id: 'source', hidden: true }] } } };

describe('columnsSlot', () => {
  it('is the `columns` slot of the main window, whichever window the page is in, so that every window of the host reads and writes the same one', async () => {
    const service = windowService({ main: { [COLUMNS_SLOT]: JSON.stringify(DOC) } });
    const slot = columnsSlot(service.client);

    await expect(slot.read()).resolves.toBe(JSON.stringify(DOC));
    await slot.write('{"version":1,"lists":{}}');

    expect(service.calls).toEqual([{ call: 'get', window: 'main' }, { call: 'save', window: 'main', slot: 'columns' }]);
    expect(service.held('main')).toBe('{"version":1,"lists":{}}');
  });

  it('reads nothing for a slot nobody wrote', async () => {
    await expect(columnsSlot(windowService().client).read()).resolves.toBeUndefined();
  });
});

describe('slotBackend', () => {
  it('reads the slot when its first listener comes, and not before: loading until it answers, then the value the host holds with the text as its revision', async () => {
    const service = windowService({ main: { [COLUMNS_SLOT]: JSON.stringify(DOC) } });
    const backend = slotBackend(columnsSlot(service.client));
    expect(backend.getSnapshot()).toEqual({ phase: 'loading', value: undefined, revision: '' });
    expect(service.calls).toEqual([]);

    const answered = told(backend);
    const stop = backend.subscribe(() => undefined);
    await answered;

    expect(backend.getSnapshot()).toEqual({ phase: 'ready', value: DOC, revision: JSON.stringify(DOC) });
    expect(service.calls).toEqual([{ call: 'get', window: 'main' }]);
    stop();
  });

  it('reads a slot nobody wrote as nothing stored: no value and the empty revision, which is what a first write is made over', async () => {
    const backend = slotBackend(columnsSlot(windowService().client));
    const answered = told(backend);
    backend.subscribe(() => undefined);
    await answered;
    expect(backend.getSnapshot()).toEqual({ phase: 'ready', value: undefined, revision: '' });
  });

  it('reads again for the next first listener once the last one has gone, and the listeners that come meanwhile share the one read', async () => {
    const service = windowService({ main: { [COLUMNS_SLOT]: JSON.stringify(DOC) } });
    const backend = slotBackend(columnsSlot(service.client));
    const answered = told(backend);
    const stopFirst = backend.subscribe(() => undefined);
    const stopSecond = backend.subscribe(() => undefined);
    await answered;
    expect(service.calls).toHaveLength(1);

    stopFirst();
    stopSecond();
    // A read that finds what the store holds tells nobody, so the second read is seen in the calls of the host.
    backend.subscribe(() => undefined);
    await vi.waitFor(() => {
      expect(service.calls).toHaveLength(2);
    });
  });

  it('is the error phase when the host cannot be read or holds text that is not JSON, and keeps what it last read', async () => {
    const service = windowService({ main: { [COLUMNS_SLOT]: JSON.stringify(DOC) } });
    service.refuse.get = true;
    const backend = slotBackend(columnsSlot(service.client));
    const failed = told(backend);
    const stop = backend.subscribe(() => undefined);
    await failed;
    expect(backend.getSnapshot()).toEqual({ phase: 'error', value: undefined, revision: '' });
    stop();

    service.refuse.get = false;
    const ready = told(backend);
    const again = backend.subscribe(() => undefined);
    await ready;
    expect(backend.getSnapshot().phase).toBe('ready');
    again();

    // A hand-edited `windows.json` holds the slot as a string the host never checked.
    service.write('{ not json');
    const damaged = told(backend);
    backend.subscribe(() => undefined);
    await damaged;
    expect(backend.getSnapshot()).toEqual({ phase: 'error', value: DOC, revision: JSON.stringify(DOC) });
  });

  describe('swap', () => {
    async function ready(initial?: unknown) {
      const service = windowService(initial === undefined ? {} : { main: { [COLUMNS_SLOT]: JSON.stringify(initial) } });
      const backend = slotBackend(columnsSlot(service.client));
      const answered = told(backend);
      const heard = vi.fn();
      backend.subscribe(heard);
      await answered;
      heard.mockClear();
      service.calls.length = 0;
      return { service, backend, heard };
    }

    it('writes the value as the text of the slot when the host still holds the revision that was read, and the snapshot holds it, told once', async () => {
      const { service, backend, heard } = await ready(DOC);
      const next = { version: 1, lists: { 'host:operations': { columns: [{ id: 'operation' }] } } };

      const answer = await backend.swap(JSON.stringify(DOC), next);

      expect(answer).toEqual({ kind: 'swapped' });
      expect(service.held('main')).toBe(JSON.stringify(next));
      expect(backend.getSnapshot()).toEqual({ phase: 'ready', value: next, revision: JSON.stringify(next) });
      expect(heard).toHaveBeenCalledTimes(1);
      expect(service.calls).toEqual([{ call: 'get', window: 'main' }, { call: 'save', window: 'main', slot: 'columns' }]);
    });

    it('writes over a slot nobody has written with the empty revision', async () => {
      const { service, backend } = await ready();
      await expect(backend.swap('', DOC)).resolves.toEqual({ kind: 'swapped' });
      expect(service.held('main')).toBe(JSON.stringify(DOC));
    });

    it('writes nothing and says conflict when another window wrote the slot since the read, and the snapshot holds what is there now', async () => {
      const { service, backend, heard } = await ready(DOC);
      const theirs = { version: 1, lists: { 'host:problems': { columns: [{ id: 'condition' }] } } };
      service.write(JSON.stringify(theirs));

      const answer = await backend.swap(JSON.stringify(DOC), { version: 1, lists: {} });

      expect(answer).toEqual({ kind: 'conflict' });
      expect(service.held('main')).toBe(JSON.stringify(theirs));
      expect(service.calls.filter((call) => call.call === 'save')).toEqual([]);
      expect(backend.getSnapshot()).toEqual({ phase: 'ready', value: theirs, revision: JSON.stringify(theirs) });
      expect(heard).toHaveBeenCalledTimes(1);
    });

    it('says failed when the host does not take the write, and holds what it had', async () => {
      const { service, backend } = await ready(DOC);
      service.refuse.save = true;

      const answer = await backend.swap(JSON.stringify(DOC), { version: 1, lists: {} });

      expect(answer.kind).toBe('failed');
      expect(backend.getSnapshot()).toEqual({ phase: 'ready', value: DOC, revision: JSON.stringify(DOC) });
    });

    it('says failed when the host cannot be read to check the revision, and writes nothing', async () => {
      const { service, backend } = await ready(DOC);
      service.refuse.get = true;

      const answer = await backend.swap(JSON.stringify(DOC), { version: 1, lists: {} });

      expect(answer.kind).toBe('failed');
      expect(service.calls.filter((call) => call.call === 'save')).toEqual([]);
    });
  });
});

describe('the host\'s column choices through the store and the main window\'s slot', () => {
  beforeEach(() => {
    vi.useFakeTimers();
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  const quiet = { onHide: () => () => undefined };

  /** One window's store of the host's choices over the service, started and read. */
  async function window(service: Service) {
    const store = createColumnLayoutStore({ backend: slotBackend(columnsSlot(service.client)), lifecycle: quiet, report: vi.fn() });
    store.activate();
    await vi.advanceTimersByTimeAsync(0);
    return store;
  }

  it('keeps a choice for its scope in the slot, in one write for the burst, and the next start reads it back', async () => {
    const service = windowService();
    const store = await window(service);
    const write = store.writer('host:operations');

    write({ order: ['operation', 'source'], hidden: ['source'] });
    write({ order: ['operation', 'source'], hidden: ['source'], widths: { operation: 300 } });
    await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);

    expect(service.calls.filter((call) => call.call === 'save')).toEqual([{ call: 'save', window: 'main', slot: 'columns' }]);
    expect(JSON.parse(service.held('main') ?? 'null')).toEqual({
      version: 1,
      lists: { 'host:operations': { columns: [{ id: 'operation', width: 300 }, { id: 'source', hidden: true }] } },
    });

    // The window is started again: a store that has read what the host holds.
    const next = await window(service);
    expect(next.snapshot('host:operations').layout).toEqual({ order: ['operation', 'source'], hidden: ['source'], widths: { operation: 300 } });
    expect(next.snapshot('host:problems').layout).toBeUndefined();
  });

  it('keeps each list under its own scope: a choice for one list leaves the others as they were read', async () => {
    const service = windowService({ main: { [COLUMNS_SLOT]: JSON.stringify(DOC) } });
    const store = await window(service);

    store.writer('host:problems')({ order: ['condition', 'target'], hidden: ['target'] });
    await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);

    expect(JSON.parse(service.held('main') ?? 'null')).toEqual({
      version: 1,
      lists: { ...DOC.lists, 'host:problems': { columns: [{ id: 'condition' }, { id: 'target', hidden: true }] } },
    });
    expect(store.snapshot('host:operations').layout).toEqual({ order: ['operation', 'source'], hidden: ['source'] });
  });

  it('keeps what another window chose when this one chooses for another list: the write that lost to it is made again over what is there', async () => {
    const service = windowService();
    const first = await window(service);
    const second = await window(service);

    first.writer('host:operations')({ order: ['operation', 'source'], hidden: ['source'] });
    await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);
    // The second window has not heard of it: it holds the slot as it read it, empty.
    second.writer('host:problems')({ order: ['condition', 'target'], hidden: ['target'] });
    await vi.advanceTimersByTimeAsync(SAVE_DELAY_MS);

    expect(JSON.parse(service.held('main') ?? 'null')).toEqual({
      version: 1,
      lists: {
        'host:operations': { columns: [{ id: 'operation' }, { id: 'source', hidden: true }] },
        'host:problems': { columns: [{ id: 'condition' }, { id: 'target', hidden: true }] },
      },
    });
    expect(second.snapshot('host:operations').layout).toEqual({ order: ['operation', 'source'], hidden: ['source'] });
  });
});
