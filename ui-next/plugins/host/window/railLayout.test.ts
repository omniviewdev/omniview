import { afterEach, describe, expect, it, vi } from 'vitest';
import { createRailLayout, moved, shown, type RailClient, type RailPlace } from './railLayout';

const place = (id: string, hidden = false): RailPlace => ({ id, hidden });
const places = (...ids: string[]) => ids.map((id) => place(id));
const idsOf = (list: readonly RailPlace[]) => list.map((one) => one.id);

describe("moved: the host's rule, applied at once", () => {
  const list = places('a', 'b', 'c', 'd');

  it('puts an entry before another, or last', () => {
    expect(idsOf(moved(list, 'c', 'a'))).toEqual(['c', 'a', 'b', 'd']);
    expect(idsOf(moved(list, 'a', 'd'))).toEqual(['b', 'c', 'a', 'd']);
    expect(idsOf(moved(list, 'a', undefined))).toEqual(['b', 'c', 'd', 'a']);
  });

  it('is the same list, not a copy of it, for a move that changes nothing, so that nothing is told', () => {
    expect(moved(list, 'd', undefined)).toBe(list);
    expect(moved(list, 'b', 'c')).toBe(list);
    expect(moved(list, 'b', 'b')).toBe(list);
  });

  it('refuses an entry or a neighbour the list does not hold, as the host does', () => {
    expect(moved(list, 'z', 'a')).toBe(list);
    expect(moved(list, 'a', 'z')).toBe(list);
  });

  it('keeps what the person chose of an entry that it moves', () => {
    const withHidden = [place('a'), place('b', true), place('c')];
    expect(moved(withHidden, 'b', undefined)).toEqual([place('a'), place('c'), place('b', true)]);
  });
});

describe('shown', () => {
  it('sets the visibility of one entry, and nothing else', () => {
    expect(shown(places('a', 'b'), 'b', true)).toEqual([place('a'), place('b', true)]);
  });

  it('is the same list for an entry that is so already and for one the list does not hold', () => {
    const list = [place('a'), place('b', true)];
    expect(shown(list, 'b', true)).toBe(list);
    expect(shown(list, 'z', true)).toBe(list);
  });
});

type Fake = RailClient & {
  readonly reads: ReturnType<typeof vi.fn>;
  readonly moves: ReturnType<typeof vi.fn>;
  readonly hides: ReturnType<typeof vi.fn>;
  /** The host says the order changed. */
  readonly tell: () => void;
  readonly stopped: () => number;
};

/** A host whose answers are what the test says, each a promise the test settles. */
function fakeHost(initial: readonly RailPlace[]): {
  readonly client: Fake;
  readonly set: (next: readonly RailPlace[]) => void;
} {
  let current = initial;
  const listeners = new Set<() => void>();
  let stops = 0;
  const reads = vi.fn(async () => Promise.resolve(current));
  const moves = vi.fn(async (id: string, before: string) => {
    current = moved(current, id, before === '' ? undefined : before);
    return Promise.resolve(current);
  });
  const hides = vi.fn(async (id: string, hidden: boolean) => {
    current = shown(current, id, hidden);
    return Promise.resolve(current);
  });
  const client: Fake = {
    read: reads,
    move: moves,
    hide: hides,
    onChanged: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
        stops += 1;
      };
    },
    reads,
    moves,
    hides,
    tell: () => {
      for (const listener of listeners) {
        listener();
      }
    },
    stopped: () => stops,
  };
  return {
    client,
    set: (next) => {
      current = next;
    },
  };
}

const settle = async () => {
  for (let turn = 0; turn < 20; turn += 1) {
    await Promise.resolve();
  }
};

afterEach(() => {
  vi.restoreAllMocks();
});

describe("the window's copy of the host's order", () => {
  it("is loading until the host has answered once, and then ready with the host's order", async () => {
    const { client } = fakeHost(places('a', 'b'));
    const store = createRailLayout(client);
    expect(store.getSnapshot()).toEqual({ status: 'loading', places: [] });
    const stop = store.start();
    await settle();
    expect(store.getSnapshot()).toEqual({ status: 'ready', places: places('a', 'b') });
    stop();
  });

  it('is failed when the host cannot answer, tells so, and stays usable: an answer that comes later is taken', async () => {
    const fail = vi.fn();
    const { client } = fakeHost(places('a'));
    client.reads.mockRejectedValueOnce(new Error('no host'));
    const store = createRailLayout(client, fail);
    store.start();
    await settle();
    expect(store.getSnapshot().status).toBe('failed');
    expect(fail).toHaveBeenCalledWith(expect.any(String), expect.any(Error));

    client.tell();
    await settle();
    expect(store.getSnapshot()).toEqual({ status: 'ready', places: places('a') });
  });

  it('keeps what it has when a later read fails: a window with an order does not lose it to a host that blinks', async () => {
    const { client } = fakeHost(places('a', 'b'));
    const store = createRailLayout(client, () => undefined);
    store.start();
    await settle();
    client.reads.mockRejectedValueOnce(new Error('blink'));
    client.tell();
    await settle();
    expect(store.getSnapshot()).toEqual({ status: 'ready', places: places('a', 'b') });
  });

  it('reads again when the host says the order changed, and keeps the same array and the same places when nothing differs, so that nothing is told', async () => {
    const { client, set } = fakeHost(places('a', 'b'));
    const store = createRailLayout(client);
    const heard = vi.fn();
    store.subscribe(heard);
    store.start();
    await settle();
    const first = store.getSnapshot();
    expect(heard).toHaveBeenCalledTimes(1);

    client.tell();
    await settle();
    expect(store.getSnapshot()).toBe(first);
    expect(heard).toHaveBeenCalledTimes(1);

    set(places('b', 'a'));
    client.tell();
    await settle();
    expect(idsOf(store.getSnapshot().places)).toEqual(['b', 'a']);
    expect(heard).toHaveBeenCalledTimes(2);
  });

  it('asks the host one question at a time: a word that the order changed while a read is on its way reads once more, after it', async () => {
    const { client } = fakeHost(places('a'));
    const gates: Array<() => void> = [];
    client.reads.mockImplementation(
      async () =>
        new Promise<readonly RailPlace[]>((resolve) => {
          gates.push(() => {
            resolve(places('a'));
          });
        }),
    );
    const store = createRailLayout(client);
    store.start();
    client.tell();
    client.tell();
    expect(client.reads).toHaveBeenCalledTimes(1);
    gates.shift()?.();
    await settle();
    expect(client.reads).toHaveBeenCalledTimes(2);
    gates.shift()?.();
    await settle();
    expect(client.reads).toHaveBeenCalledTimes(2);
  });

  it('stops listening, and reads no more, when it is stopped', async () => {
    const { client } = fakeHost(places('a'));
    const store = createRailLayout(client);
    const stop = store.start();
    await settle();
    stop();
    stop();
    expect(client.stopped()).toBe(1);
  });

  describe('what the person does', () => {
    it('is shown at once, in the call that made it, and sent to the host, which answers with the order that stays', async () => {
      const { client } = fakeHost(places('a', 'b', 'c'));
      const store = createRailLayout(client);
      store.start();
      await settle();

      store.move('c', 'a');
      expect(idsOf(store.getSnapshot().places)).toEqual(['c', 'a', 'b']);
      await settle();
      expect(client.moves).toHaveBeenCalledWith('c', 'a');
      expect(idsOf(store.getSnapshot().places)).toEqual(['c', 'a', 'b']);

      store.move('c', undefined);
      store.setHidden('a', true);
      expect(store.getSnapshot().places).toContainEqual(place('a', true));
      await settle();
      expect(client.moves).toHaveBeenLastCalledWith('c', '');
      expect(client.hides).toHaveBeenCalledWith('a', true);
    });

    it('asks the host nothing for a move that changes nothing', async () => {
      const { client } = fakeHost(places('a', 'b'));
      const store = createRailLayout(client);
      store.start();
      await settle();
      store.move('b', undefined);
      store.move('a', 'b');
      store.setHidden('a', false);
      store.move('z', 'a');
      await settle();
      expect(client.moves).not.toHaveBeenCalled();
      expect(client.hides).not.toHaveBeenCalled();
    });

    it("sends changes one at a time and in the order they were made, and the answer that stays is the last one's", async () => {
      const { client } = fakeHost(places('a', 'b', 'c', 'd'));
      const gates: Array<() => void> = [];
      client.moves.mockImplementation(
        async (id: string, before: string) =>
          new Promise<readonly RailPlace[]>((resolve) => {
            gates.push(() => {
              resolve(moved(places('a', 'b', 'c', 'd'), id, before === '' ? undefined : before));
            });
          }),
      );
      const store = createRailLayout(client);
      store.start();
      await settle();

      store.move('d', 'a');
      store.move('c', 'a');
      await settle();
      expect(client.moves).toHaveBeenCalledTimes(1);
      expect(idsOf(store.getSnapshot().places)).toEqual(['d', 'c', 'a', 'b']);
      gates.shift()?.();
      await settle();
      // The host's answer to the first change would put the rail back for a moment: it waits for the second's.
      expect(idsOf(store.getSnapshot().places)).toEqual(['d', 'c', 'a', 'b']);
      expect(client.moves).toHaveBeenCalledTimes(2);
      gates.shift()?.();
      await settle();
      expect(idsOf(store.getSnapshot().places)).toEqual(['c', 'a', 'b', 'd']);
    });

    it('is put back when the host refuses it, by reading the order again, and says so', async () => {
      const fail = vi.fn();
      const { client } = fakeHost(places('a', 'b', 'c'));
      client.moves.mockRejectedValueOnce(new Error('the host refused'));
      const store = createRailLayout(client, fail);
      store.start();
      await settle();

      store.move('c', 'a');
      expect(idsOf(store.getSnapshot().places)).toEqual(['c', 'a', 'b']);
      await settle();
      expect(idsOf(store.getSnapshot().places)).toEqual(['a', 'b', 'c']);
      expect(fail).toHaveBeenCalledWith(
        expect.stringContaining('could not be changed'),
        expect.any(Error),
      );
    });

    it('is not undone by an answer to a question that was asked before it', async () => {
      const { client } = fakeHost(places('a', 'b', 'c'));
      const store = createRailLayout(client);
      store.start();
      await settle();

      const reads: Array<() => void> = [];
      client.reads.mockImplementationOnce(
        async () =>
          new Promise<readonly RailPlace[]>((resolve) => {
            reads.push(() => {
              resolve(places('a', 'b', 'c'));
            });
          }),
      );
      client.tell();
      store.move('c', 'a');
      reads.shift()?.();
      await settle();
      expect(idsOf(store.getSnapshot().places)).toEqual(['c', 'a', 'b']);
    });

    it('reads again once its change is answered, when the host said the order changed while the change was on its way: the answer to a change need not describe what another window did', async () => {
      const { client, set } = fakeHost(places('a', 'b', 'c'));
      const store = createRailLayout(client);
      store.start();
      await settle();

      // This window's move is on its way. The host answers it with the order as it stood when it made the move, before the other window took `c` off the rail.
      const answer = Promise.withResolvers<readonly RailPlace[]>();
      client.moves.mockImplementation(async () => answer.promise);
      store.move('b', 'a');
      await settle();

      // The host says so: what it reads is not shown, for the person's change is the one on screen.
      set([place('b'), place('a'), place('c', true)]);
      client.tell();
      await settle();
      expect(store.getSnapshot().places).toEqual(places('b', 'a', 'c'));

      answer.resolve(places('b', 'a', 'c'));
      await settle();
      expect(store.getSnapshot().places).toEqual([place('b'), place('a'), place('c', true)]);
    });

    it('does nothing before the host has answered: there is no order to change', () => {
      const { client } = fakeHost(places('a', 'b'));
      const store = createRailLayout(client);
      store.move('b', 'a');
      store.setHidden('a', true);
      expect(client.moves).not.toHaveBeenCalled();
      expect(store.getSnapshot()).toEqual({ status: 'loading', places: [] });
    });
  });
});
