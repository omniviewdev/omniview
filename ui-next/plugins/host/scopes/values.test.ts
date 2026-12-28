import { describe, expect, it, vi } from 'vitest';
import { MAX_VALUE_LENGTH } from './selection';
import { createScopeValues, type ScopeValuesReader, type ScopeValuesWatcher } from './values';
import { deferred, type Deferred } from './testing';

// The values of a dimension of a connection (SC1), as the plugin's backend lists them: asked for when a person opens the picker, never by a timer.

/** A reader whose every call waits for the test to answer it, and which remembers what it was asked. */
function reader() {
  const calls: Array<{
    readonly plugin: string;
    readonly connection: string;
    readonly dimension: string;
    readonly signal: AbortSignal;
    readonly answer: Deferred<readonly string[]>;
  }> = [];
  const read: ScopeValuesReader = async (plugin, connection, dimension, signal) => {
    const answer = deferred<readonly string[]>();
    calls.push({ plugin, connection, dimension, signal, answer });
    return answer.promise;
  };

  return { read: vi.fn(read), calls };
}

const ask = async (store: ReturnType<typeof createScopeValues>, connection = 'k1') =>
  store.refresh('acme', connection, 'zone');
const state = (store: ReturnType<typeof createScopeValues>, connection = 'k1') =>
  store.get('acme', connection, 'zone');

describe('the values of a dimension', () => {
  it('are idle and empty until they are asked for, and the same object each time', () => {
    const store = createScopeValues(reader().read);

    expect(state(store)).toEqual({ status: 'idle', values: [] });
    expect(state(store)).toBe(state(store));
  });

  it('are loading from the moment they are asked for, and ready, sorted and each once, when the backend answers', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    const listener = vi.fn();
    store.subscribe(listener);

    const done = ask(store);

    expect(calls).toHaveLength(1);
    expect(calls[0]).toMatchObject({ plugin: 'acme', connection: 'k1', dimension: 'zone' });
    expect(state(store)).toEqual({ status: 'loading', values: [], kept: false });
    expect(listener).toHaveBeenCalledTimes(1);

    calls[0]?.answer.resolve(['south', 'north', 'south', '']);
    await done;

    expect(state(store)).toEqual({ status: 'ready', values: ['north', 'south'] });
    expect(listener).toHaveBeenCalledTimes(2);
  });

  it('keep what they had while they are read again, and answer the same object when the list is the same', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    const first = ask(store);
    calls[0]?.answer.resolve(['north']);
    await first;
    const before = state(store);
    const listener = vi.fn();
    store.subscribe(listener);

    const second = ask(store);
    expect(state(store)).toEqual({ status: 'loading', values: ['north'], kept: true });
    calls[1]?.answer.resolve(['north']);
    await second;

    expect(state(store)).toBe(before);
    // loading, then ready again: the list itself did not change.
    expect(listener).toHaveBeenCalledTimes(2);
  });

  it('are offered when a value appears in a later read, and no longer when it goes', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    const first = ask(store);
    calls[0]?.answer.resolve(['north']);
    await first;

    const second = ask(store);
    calls[1]?.answer.resolve(['north', 'south']);
    await second;
    expect(state(store).values).toEqual(['north', 'south']);

    const third = ask(store);
    calls[2]?.answer.resolve(['south']);
    await third;
    expect(state(store).values).toEqual(['south']);
  });

  it('are asked for once while a read is in flight, and everyone who asked hears the one answer', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);

    const first = ask(store);
    const second = ask(store);

    expect(read).toHaveBeenCalledTimes(1);
    calls[0]?.answer.resolve(['north']);
    await Promise.all([first, second]);
    expect(state(store).status).toBe('ready');

    const third = ask(store);
    expect(read).toHaveBeenCalledTimes(2);
    calls[1]?.answer.resolve(['north']);
    await third;
  });

  it('are asked for apart for each connection, plugin and dimension', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);

    const a = ask(store, 'k1');
    const b = ask(store, 'k2');
    const c = store.refresh('other', 'k1', 'zone');
    const d = store.refresh('acme', 'k1', 'tier');

    expect(calls.map((call) => [call.plugin, call.connection, call.dimension])).toEqual([
      ['acme', 'k1', 'zone'],
      ['acme', 'k2', 'zone'],
      ['other', 'k1', 'zone'],
      ['acme', 'k1', 'tier'],
    ]);
    calls[1]?.answer.resolve(['b']);
    await b;
    expect(state(store, 'k2')).toEqual({ status: 'ready', values: ['b'] });
    expect(state(store, 'k1')).toEqual({ status: 'loading', values: [], kept: false });
    calls.forEach((call) => {
      call.answer.resolve([]);
    });
    await Promise.all([a, c, d]);
  });

  it('are idle again when the read is aborted, its signal says so, and its late answer changes nothing', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    const done = ask(store);

    store.abort('acme', 'k1', 'zone');

    expect(calls[0]?.signal.aborted).toBe(true);
    expect(state(store)).toEqual({ status: 'idle', values: [] });
    calls[0]?.answer.resolve(['late']);
    await done;
    expect(state(store)).toEqual({ status: 'idle', values: [] });
  });

  it('go back to the list they had when a read that began again is aborted', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    const first = ask(store);
    calls[0]?.answer.resolve(['north']);
    await first;
    const before = state(store);

    const second = ask(store);
    store.abort('acme', 'k1', 'zone');
    calls[1]?.answer.reject(new Error('aborted'));
    await second;

    expect(state(store)).toBe(before);
  });

  it('never take the late answer of an older read over the answer of a newer one', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    const older = ask(store);
    store.abort('acme', 'k1', 'zone');
    const newer = ask(store);
    expect(calls).toHaveLength(2);

    calls[1]?.answer.resolve(['new']);
    await newer;
    calls[0]?.answer.resolve(['old']);
    await older;

    expect(state(store)).toEqual({ status: 'ready', values: ['new'] });
  });

  it('never take a failure of an older read over a newer one either, in either order', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    const older = ask(store);
    store.abort('acme', 'k1', 'zone');
    const newer = ask(store);

    calls[0]?.answer.reject(new Error('too late'));
    await older;
    expect(state(store).status).toBe('loading');
    calls[1]?.answer.resolve(['new']);
    await newer;

    expect(state(store)).toEqual({ status: 'ready', values: ['new'] });
  });

  it('are failed, with the code the backend gave, when it refuses; and never reject', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    const done = ask(store);

    calls[0]?.answer.reject({
      code: 'RESOURCE_LIMIT',
      title: 'Too many',
      message: 'There are too many.',
    });
    await expect(done).resolves.toBeUndefined();

    expect(state(store)).toEqual({
      status: 'failed',
      values: [],
      code: 'RESOURCE_LIMIT',
      kept: false,
    });
  });

  it.each([['UNSUPPORTED'], ['FORBIDDEN']])('are failed with the code %s', async (code) => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    const done = ask(store);

    calls[0]?.answer.reject({ code, title: 'Refused', message: 'No.' });
    await done;

    expect(state(store)).toMatchObject({ status: 'failed', code });
  });

  // The answer the real host gave a page for a plugin whose catalog does not declare the dimension, as the seam phase `scope` measured it (422 on the wire): the runtime rejects with the body, whose `message` is the host's error as text and whose `cause` is the same error as an object.
  it('are failed with the code of the error the real host answers, as the runtime rejects with it', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    const done = ask(store);
    const answer = {
      type: 'omniview:not-implemented',
      title: 'Unsupported operation',
      status: 501,
      detail: 'Scope discovery dimension is not declared on this route.',
      code: 'UNSUPPORTED',
      requestId: '00000000-0000-4000-8000-000000000000',
      recovery: 'refreshContract',
    };

    calls[0]?.answer.reject({
      message: JSON.stringify(answer),
      cause: answer,
      kind: 'RuntimeError',
    });
    await done;

    expect(state(store)).toEqual({
      status: 'failed',
      values: [],
      code: 'UNSUPPORTED',
      kept: false,
    });
  });

  it('are failed with no code when the refusal has none', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    const done = ask(store);

    calls[0]?.answer.reject(new Error('the network went away'));
    await done;

    expect(state(store)).toEqual({ status: 'failed', values: [], code: undefined, kept: false });
  });

  it('keep the list they had when a later read fails, and are ready again when one works', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    const first = ask(store);
    calls[0]?.answer.resolve(['north']);
    await first;

    const second = ask(store);
    calls[1]?.answer.reject(new Error('gone'));
    await second;
    expect(state(store)).toEqual({
      status: 'failed',
      values: ['north'],
      code: undefined,
      kept: true,
    });

    const third = ask(store);
    calls[2]?.answer.resolve(['north', 'south']);
    await third;
    expect(state(store)).toEqual({ status: 'ready', values: ['north', 'south'] });
  });

  // What a state says of its list is what the picker says of a chosen value that the list does not hold: that it is not found, once a list was read, and nothing at all before (`picker.ts`). A list that was read and is empty is a list.
  it('say whether the list they hold was read, through a read that is in flight and through one that fails, and an empty list that was read is one', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    const first = ask(store);
    expect(state(store)).toEqual({ status: 'loading', values: [], kept: false });
    calls[0]?.answer.reject(new Error('down'));
    await first;
    expect(state(store)).toEqual({ status: 'failed', values: [], code: undefined, kept: false });

    const second = ask(store);
    expect(state(store)).toEqual({ status: 'loading', values: [], kept: false });
    calls[1]?.answer.resolve([]);
    await second;
    expect(state(store)).toEqual({ status: 'ready', values: [] });

    const third = ask(store);
    expect(state(store)).toEqual({ status: 'loading', values: [], kept: true });
    calls[2]?.answer.reject(new Error('down'));
    await third;
    expect(state(store)).toEqual({ status: 'failed', values: [], code: undefined, kept: true });

    const fourth = ask(store);
    expect(state(store)).toEqual({ status: 'loading', values: [], kept: true });
    store.abort('acme', 'k1', 'zone');
    expect(state(store)).toEqual({ status: 'failed', values: [], code: undefined, kept: true });
    calls[3]?.answer.resolve(['late']);
    await fourth;
  });

  it('abort every read in flight when the store is disposed, and change nothing afterwards', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    const a = ask(store, 'k1');
    const b = ask(store, 'k2');
    const listener = vi.fn();
    store.subscribe(listener);

    store.dispose();
    calls.forEach((call) => {
      call.answer.resolve(['x']);
    });
    await Promise.all([a, b]);

    expect(calls.every((call) => call.signal.aborted)).toBe(true);
    expect(state(store, 'k1').status).toBe('idle');
    expect(listener).not.toHaveBeenCalled();
  });

  it('are ready with no value when the backend answers nothing, as a list with no entry arrives', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    const done = ask(store);

    calls[0]?.answer.resolve(null as unknown as readonly string[]);
    await done;

    expect(state(store)).toEqual({ status: 'ready', values: [] });
  });

  it('leave out a value of more than 253 characters', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    const done = ask(store);

    calls[0]?.answer.resolve([
      'north',
      'x'.repeat(MAX_VALUE_LENGTH + 1),
      'y'.repeat(MAX_VALUE_LENGTH),
    ]);
    await done;

    expect(state(store).values).toEqual(['north', 'y'.repeat(MAX_VALUE_LENGTH)]);
  });

  it('hand out lists that nobody can change', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    expect(Object.isFrozen(state(store).values)).toBe(true);
    const done = ask(store);

    calls[0]?.answer.resolve(['north']);
    await done;

    expect(Object.isFrozen(state(store).values)).toBe(true);
  });

  describe('forgetting a connection', () => {
    it('drops its lists and ends its reads, and tells the listeners', async () => {
      const { read, calls } = reader();
      const store = createScopeValues(read);
      const listed = ask(store, 'k1');
      calls[0]?.answer.resolve(['north']);
      await listed;
      const running = ask(store, 'k1');
      void store.refresh('acme', 'k1', 'tier');
      const listener = vi.fn();
      store.subscribe(listener);

      store.forget('acme', 'k1');

      expect(state(store, 'k1')).toEqual({ status: 'idle', values: [] });
      expect(store.get('acme', 'k1', 'tier')).toEqual({ status: 'idle', values: [] });
      expect(calls[1]?.signal.aborted).toBe(true);
      expect(calls[2]?.signal.aborted).toBe(true);
      expect(listener).toHaveBeenCalledTimes(1);
      calls[1]?.answer.resolve(['late']);
      await running;
      expect(state(store, 'k1')).toEqual({ status: 'idle', values: [] });
    });

    it('leaves the other connections and plugins as they are, and tells nobody of one it never knew', async () => {
      const { read, calls } = reader();
      const store = createScopeValues(read);
      const other = ask(store, 'k2');
      const plugin = store.refresh('other', 'k1', 'zone');
      calls[0]?.answer.resolve(['south']);
      await other;
      const listener = vi.fn();
      store.subscribe(listener);

      store.forget('acme', 'nothing');
      store.forget('acme', 'k1');

      expect(listener).not.toHaveBeenCalled();
      expect(state(store, 'k2')).toEqual({ status: 'ready', values: ['south'] });
      expect(store.get('other', 'k1', 'zone').status).toBe('loading');
      calls[1]?.answer.resolve([]);
      await plugin;
    });

    it('reads again from nothing when it is asked for after', async () => {
      const { read, calls } = reader();
      const store = createScopeValues(read);
      const first = ask(store);
      calls[0]?.answer.resolve(['north']);
      await first;

      store.forget('acme', 'k1');
      const again = ask(store);

      expect(state(store)).toEqual({ status: 'loading', values: [], kept: false });
      calls[1]?.answer.resolve(['south']);
      await again;
      expect(state(store)).toEqual({ status: 'ready', values: ['south'] });
    });
  });
});

/** A host that tells when a list changed, as the test says: what was asked to be told of, who is still asking, and the way to say a change. */
function watcher() {
  const asked: Array<{
    readonly plugin: string;
    readonly connection: string;
    readonly dimension: string;
    readonly told: () => void;
    stopped: number;
  }> = [];
  const watch: ScopeValuesWatcher = (plugin, connection, dimension, onChanged) => {
    const entry = { plugin, connection, dimension, told: onChanged, stopped: 0 };
    asked.push(entry);
    return () => {
      entry.stopped += 1;
    };
  };

  return { watch: vi.fn(watch), asked };
}

describe('following the values of a dimension, which the host says have changed (S5)', () => {
  it('asks the host to tell of a change once, whoever follows, and stops asking when the last follower stops', () => {
    const { watch, asked } = watcher();
    const store = createScopeValues(reader().read, watch);

    const first = store.follow('acme', 'k1', 'zone');
    const second = store.follow('acme', 'k1', 'zone');
    store.follow('acme', 'k2', 'zone');

    expect(
      asked.map(({ plugin, connection, dimension }) => [plugin, connection, dimension]),
    ).toEqual([
      ['acme', 'k1', 'zone'],
      ['acme', 'k2', 'zone'],
    ]);
    first();
    expect(asked[0]?.stopped).toBe(0);
    second();
    second();
    expect(asked[0]?.stopped).toBe(1);
    expect(asked[1]?.stopped).toBe(0);

    store.follow('acme', 'k1', 'zone');
    expect(watch).toHaveBeenCalledTimes(3);
  });

  it('reads again, and tells what it read, each time the host says the values changed', async () => {
    const { read, calls } = reader();
    const { watch, asked } = watcher();
    const store = createScopeValues(read, watch);
    store.follow('acme', 'k1', 'zone');
    expect(read).not.toHaveBeenCalled();

    asked[0]?.told();
    expect(calls).toHaveLength(1);
    expect(calls[0]).toMatchObject({ plugin: 'acme', connection: 'k1', dimension: 'zone' });
    calls[0]?.answer.resolve(['north']);
    await vi.waitFor(() => {
      expect(state(store)).toEqual({ status: 'ready', values: ['north'] });
    });

    asked[0]?.told();
    expect(calls).toHaveLength(2);
    calls[1]?.answer.resolve(['north', 'south']);
    await vi.waitFor(() => {
      expect(state(store).values).toEqual(['north', 'south']);
    });
  });

  it('reads one at a time, and once more after it for the changes told while it ran: that read may have started before them', async () => {
    const { read, calls } = reader();
    const { watch, asked } = watcher();
    const store = createScopeValues(read, watch);
    store.follow('acme', 'k1', 'zone');

    asked[0]?.told();
    asked[0]?.told();
    asked[0]?.told();
    expect(calls).toHaveLength(1);

    calls[0]?.answer.resolve(['north']);
    await vi.waitFor(() => {
      expect(calls).toHaveLength(2);
    });
    asked[0]?.told();
    calls[1]?.answer.resolve(['north', 'south']);
    await vi.waitFor(() => {
      expect(calls).toHaveLength(3);
    });
    calls[2]?.answer.resolve(['south']);
    await vi.waitFor(() => {
      expect(state(store)).toEqual({ status: 'ready', values: ['south'] });
    });
    expect(calls).toHaveLength(3);
  });

  it('adds the trailing read to a read a person asked for when the picker opened', async () => {
    const { read, calls } = reader();
    const { watch, asked } = watcher();
    const store = createScopeValues(read, watch);
    store.follow('acme', 'k1', 'zone');
    const opened = ask(store);

    asked[0]?.told();
    calls[0]?.answer.resolve(['north']);
    await opened;

    await vi.waitFor(() => {
      expect(calls).toHaveLength(2);
    });
    calls[1]?.answer.resolve(['north', 'south']);
    await vi.waitFor(() => {
      expect(state(store).values).toEqual(['north', 'south']);
    });
  });

  it('drops a trailing read when its read is ended, and reads nothing for a change told after the last follower stopped', async () => {
    const { read, calls } = reader();
    const { watch, asked } = watcher();
    const store = createScopeValues(read, watch);
    const stop = store.follow('acme', 'k1', 'zone');
    asked[0]?.told();
    asked[0]?.told();

    store.abort('acme', 'k1', 'zone');
    calls[0]?.answer.resolve(['late']);
    await Promise.resolve();
    expect(calls).toHaveLength(1);

    stop();
    asked[0]?.told();
    expect(calls).toHaveLength(1);
  });

  it('is a store that never tells when it was given no host to ask: following it does nothing', () => {
    const { read } = reader();
    const store = createScopeValues(read);

    const stop = store.follow('acme', 'k1', 'zone');
    stop();

    expect(read).not.toHaveBeenCalled();
  });

  it('stops asking about a connection it forgets, once, and a follower that stops afterwards stops nothing else', () => {
    const { watch, asked } = watcher();
    const store = createScopeValues(reader().read, watch);
    const stop = store.follow('acme', 'k1', 'zone');
    store.follow('acme', 'k2', 'zone');

    store.forget('acme', 'k1');
    expect(asked.map((entry) => entry.stopped)).toEqual([1, 0]);

    store.follow('acme', 'k1', 'zone');
    stop();
    expect(asked.map((entry) => entry.stopped)).toEqual([1, 0, 0]);
  });

  it('stops asking about everything when it is disposed, and can be followed again', () => {
    const { watch, asked } = watcher();
    const store = createScopeValues(reader().read, watch);
    const stop = store.follow('acme', 'k1', 'zone');
    store.follow('acme', 'k2', 'zone');

    store.dispose();
    stop();
    expect(asked.map((entry) => entry.stopped)).toEqual([1, 1]);

    store.follow('acme', 'k1', 'zone');
    expect(asked).toHaveLength(3);
    expect(asked[2]?.stopped).toBe(0);
  });
});

/** Lets the promises that are settled run: each `await` is one tick of the microtask queue. */
const ticks = async (count: number): Promise<void> => {
  for (let at = 0; at < count; at += 1) {
    await Promise.resolve();
  }
};

// The read that a change told while a read ran makes after it (S5) is asked for a tick after the read ended, and the connection can be forgotten, the store disposed or the last follower let go of in between: it must not read for a key that nobody follows any
// more, nor bring back the entry of a connection that was forgotten. The test lets the action fall on each of the ticks that follow the answer, so that it falls between the end of the read and the tick that asks, whatever the number of ticks a read takes.
describe('the read that follows a change told while a read ran', () => {
  type Act = (store: ReturnType<typeof createScopeValues>, stop: () => void) => void;
  const forgets: Act = (store) => {
    store.forget('acme', 'k1');
  };

  const disposes: Act = (store) => {
    store.dispose();
  };

  const lets: Act = (_store, stop) => {
    stop();
  };

  const actions: ReadonlyArray<readonly [string, Act]> = [
    ['the connection is forgotten', forgets],
    ['the store is disposed', disposes],
    ['the last follower lets go', lets],
  ];

  it.each(actions)(
    'is not asked for, and brings nothing back, when %s before it is asked for',
    async (_name, act) => {
      for (const wait of [0, 1, 2, 3, 4, 5, 6]) {
        const { read, calls } = reader();
        const { watch, asked } = watcher();
        const store = createScopeValues(read, watch);
        const stop = store.follow('acme', 'k1', 'zone');
        // A change while the first read runs: one more read is due after it.
        asked[0]?.told();
        asked[0]?.told();
        expect(calls).toHaveLength(1);

        calls[0]?.answer.resolve(['north']);
        await ticks(wait);
        const started = calls.length;
        act(store, stop);
        await ticks(10);

        expect(calls, `the action ${String(wait)} ticks after the answer`).toHaveLength(started);
      }
    },
  );

  it('does not bring back the entry of a connection that was forgotten: it is idle, as it is for one never asked for', async () => {
    for (const wait of [0, 1, 2, 3, 4, 5, 6]) {
      const { read, calls } = reader();
      const { watch, asked } = watcher();
      const store = createScopeValues(read, watch);
      store.follow('acme', 'k1', 'zone');
      asked[0]?.told();
      asked[0]?.told();

      calls[0]?.answer.resolve(['north']);
      await ticks(wait);
      store.forget('acme', 'k1');
      await ticks(10);

      expect(state(store), `forgotten ${String(wait)} ticks after the answer`).toEqual({
        status: 'idle',
        values: [],
      });
    }
  });

  // While one more read is due, `answer` tells nobody what the read found (the next read tells `loading`): when that read is not made, the listeners are told then, or a picker that was drawn `loading` stays so.
  it('tells the listeners what the read found when the one more read is not made because the last follower let go', async () => {
    for (const wait of [0, 1, 2, 3, 4, 5, 6]) {
      const { read, calls } = reader();
      const { watch, asked } = watcher();
      const store = createScopeValues(read, watch);
      const stop = store.follow('acme', 'k1', 'zone');
      let heard = state(store);
      store.subscribe(() => {
        heard = state(store);
      });
      asked[0]?.told();
      asked[0]?.told();

      calls[0]?.answer.resolve(['north']);
      await ticks(wait);
      stop();
      await ticks(10);

      expect(heard, `the last follower let go ${String(wait)} ticks after the answer`).toEqual(
        state(store),
      );
    }
  });

  it('is still made for a key that is followed: the guard is no reason to leave a change unread', async () => {
    const { read, calls } = reader();
    const { watch, asked } = watcher();
    const store = createScopeValues(read, watch);
    store.follow('acme', 'k1', 'zone');
    asked[0]?.told();
    asked[0]?.told();

    calls[0]?.answer.resolve(['north']);
    await ticks(10);
    expect(calls).toHaveLength(2);
    expect(state(store)).toMatchObject({ status: 'loading', values: ['north'] });

    calls[1]?.answer.resolve(['north', 'south']);
    await ticks(10);
    expect(state(store)).toEqual({ status: 'ready', values: ['north', 'south'] });
  });
});

// What changed while a window did not follow a key was told to nobody in it, and a stream that another window keeps open has no first signal for a window that joins it again (the first signal is the stream's own). So a key that holds a list this window read is read again, once,
// when it is followed. A key it never read is not: a picker's open reads it, and nothing it shows can be old.
describe('following a key that holds a list that was read', () => {
  /** A store with the list `north` read for `k1`, and nobody following it. */
  async function listed() {
    const { read, calls } = reader();
    const { watch, asked } = watcher();
    const store = createScopeValues(read, watch);
    const first = ask(store);
    calls[0]?.answer.resolve(['north']);
    await first;
    return { store, calls, asked };
  }

  it('reads it again, and tells what it read, when it is followed: what changed while nobody followed it is not told by anyone', async () => {
    const { store, calls } = await listed();

    store.follow('acme', 'k1', 'zone');

    expect(calls).toHaveLength(2);
    expect(state(store)).toEqual({ status: 'loading', values: ['north'], kept: true });
    calls[1]?.answer.resolve(['north', 'south']);
    await ticks(10);
    expect(state(store)).toEqual({ status: 'ready', values: ['north', 'south'] });
    expect(calls).toHaveLength(2);
  });

  it('reads once for the follower that attaches the watch, and not for the ones that join a key that is followed: it is told its changes', async () => {
    const { store, calls } = await listed();

    store.follow('acme', 'k1', 'zone');
    store.follow('acme', 'k1', 'zone');

    expect(calls).toHaveLength(2);
  });

  it('reads again each time it is followed after the last follower let go of it', async () => {
    const { store, calls } = await listed();
    const stop = store.follow('acme', 'k1', 'zone');
    calls[1]?.answer.resolve(['north']);
    await ticks(10);
    stop();
    expect(calls).toHaveLength(2);

    store.follow('acme', 'k1', 'zone');

    expect(calls).toHaveLength(3);
  });

  it('shares the read that is in flight, and makes no other: a picker that is open reads it as it is followed', async () => {
    const { store, calls } = await listed();
    const pending = ask(store);
    expect(calls).toHaveLength(2);

    store.follow('acme', 'k1', 'zone');

    expect(calls).toHaveLength(2);
    calls[1]?.answer.resolve(['north', 'south']);
    await pending;
    expect(state(store)).toEqual({ status: 'ready', values: ['north', 'south'] });
    expect(calls).toHaveLength(2);
  });

  it('does not read a key that was never read, nor one whose read was refused with no list to hold: nothing it shows can be old', async () => {
    const { read, calls } = reader();
    const { watch } = watcher();
    const store = createScopeValues(read, watch);

    store.follow('acme', 'k1', 'zone');
    expect(calls).toHaveLength(0);

    const refused = ask(store, 'k2');
    calls[0]?.answer.reject({ code: 'UNSUPPORTED', title: 'Unsupported', message: 'No.' });
    await refused;
    expect(state(store, 'k2')).toMatchObject({
      status: 'failed',
      code: 'UNSUPPORTED',
      kept: false,
    });

    store.follow('acme', 'k2', 'zone');
    expect(calls).toHaveLength(1);
  });
});
