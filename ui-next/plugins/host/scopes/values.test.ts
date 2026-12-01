import { describe, expect, it, vi } from 'vitest';
import { MAX_VALUE_LENGTH } from './selection';
import { createScopeValues, type ScopeValuesReader } from './values';
import { deferred, type Deferred } from './testing';

// The values of a dimension of a connection (SC1), as the plugin's backend lists them: asked for when a person opens the picker, never by a timer.

/** A reader whose every call waits for the test to answer it, and which remembers what it was asked. */
function reader() {
  const calls: Array<{ readonly plugin: string; readonly connection: string; readonly dimension: string; readonly signal: AbortSignal; readonly answer: Deferred<readonly string[]> }> = [];
  const read: ScopeValuesReader = async (plugin, connection, dimension, signal) => {
    const answer = deferred<readonly string[]>();
    calls.push({ plugin, connection, dimension, signal, answer });
    return answer.promise;
  };

  return { read: vi.fn(read), calls };
}

const ask = async (store: ReturnType<typeof createScopeValues>, connection = 'k1') => store.refresh('acme', connection, 'zone');
const state = (store: ReturnType<typeof createScopeValues>, connection = 'k1') => store.get('acme', connection, 'zone');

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
    expect(state(store)).toEqual({ status: 'loading', values: [] });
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
    expect(state(store)).toEqual({ status: 'loading', values: ['north'] });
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
    expect(state(store, 'k1')).toEqual({ status: 'loading', values: [] });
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

    calls[0]?.answer.reject({ code: 'RESOURCE_LIMIT', title: 'Too many', message: 'There are too many.' });
    await expect(done).resolves.toBeUndefined();

    expect(state(store)).toEqual({ status: 'failed', values: [], code: 'RESOURCE_LIMIT' });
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
    const answer = { type: 'omniview:not-implemented', title: 'Unsupported operation', status: 501, detail: 'Scope discovery dimension is not declared on this route.', code: 'UNSUPPORTED', requestId: '00000000-0000-4000-8000-000000000000', recovery: 'refreshContract' };

    calls[0]?.answer.reject({ message: JSON.stringify(answer), cause: answer, kind: 'RuntimeError' });
    await done;

    expect(state(store)).toEqual({ status: 'failed', values: [], code: 'UNSUPPORTED' });
  });

  it('are failed with no code when the refusal has none', async () => {
    const { read, calls } = reader();
    const store = createScopeValues(read);
    const done = ask(store);

    calls[0]?.answer.reject(new Error('the network went away'));
    await done;

    expect(state(store)).toEqual({ status: 'failed', values: [], code: undefined });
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
    expect(state(store)).toEqual({ status: 'failed', values: ['north'], code: undefined });

    const third = ask(store);
    calls[2]?.answer.resolve(['north', 'south']);
    await third;
    expect(state(store)).toEqual({ status: 'ready', values: ['north', 'south'] });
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

    calls[0]?.answer.resolve(['north', 'x'.repeat(MAX_VALUE_LENGTH + 1), 'y'.repeat(MAX_VALUE_LENGTH)]);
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

      expect(state(store)).toEqual({ status: 'loading', values: [] });
      calls[1]?.answer.resolve(['south']);
      await again;
      expect(state(store)).toEqual({ status: 'ready', values: ['south'] });
    });
  });
});
