import { describe, expect, it, vi } from 'vitest';
import type { ActionDescriptor, ResourceRecord } from '@omniviewdev/runtime/ui/v2';
import { createActionStore, type AccessAnswer, type ActionStore, type AskAccess } from './store';
import type { ActionTargetV1 } from './types';

const target: ActionTargetV1 = {
  pluginID: 'example',
  route: { connection: 'a' },
  reference: {
    address: { provider: 'example', authority: 'one', type: 'widget', scope: [], id: 'one' },
    incarnation: 'first',
  },
};

const record: ResourceRecord = {
  reference: target.reference!,
  representation: { id: 'native', revision: '1' },
  coverage: { kind: 'complete', paths: [] },
  body: {},
};

function descriptor(id: string, patch: Partial<ActionDescriptor> = {}): ActionDescriptor {
  return {
    id,
    label: id,
    description: '',
    icon: '',
    scope: 'instance',
    streaming: false,
    effect: 'write',
    ...patch,
  };
}

const armed = (id: string) =>
  descriptor(id, {
    availability: { reason: 'Declared reason.', provider: { operations: ['widgets:update'] } },
  });

/** A menu of `total` items, the first `arms` of which declare the provider arm. */
function catalog(total: number, arms: number): readonly ActionDescriptor[] {
  return Array.from({ length: total }, (_, index) =>
    index < arms ? armed(`item-${index}`) : descriptor(`item-${index}`),
  );
}

async function openStore(list: readonly ActionDescriptor[], ask?: AskAccess): Promise<ActionStore> {
  const store = createActionStore(async () => list, undefined, undefined, ask);
  store.retain(target);
  await vi.waitFor(() => {
    expect(store.items(target).length).toBe(list.length);
  });
  return store;
}

function deferredAnswer() {
  const { promise, resolve, reject } = Promise.withResolvers<readonly AccessAnswer[]>();
  const ask = vi.fn<AskAccess>(async () => promise);
  return { ask, resolve, reject };
}

const reasonOf = (store: ActionStore, id: string) =>
  store.items(target).find((item) => item.ref.action === id)?.disabledReason;

describe('the provider arm in the action store', () => {
  it('makes no call for a menu of 20 items when none declares the arm', async () => {
    const ask = vi.fn<AskAccess>();
    const store = await openStore(catalog(20, 0), ask);
    const release = store.requestAccess(target);
    expect(ask).not.toHaveBeenCalled();
    expect(store.items(target).every((item) => item.disabledReason === undefined)).toBe(true);
    release();
  });

  it('makes exactly one call for a menu of 20 items of which 3 declare the arm, naming those 3 and the one target', async () => {
    const { ask, resolve } = deferredAnswer();
    const store = await openStore(catalog(20, 3), ask);
    const release = store.requestAccess(target);
    expect(ask).toHaveBeenCalledTimes(1);
    const [asked, ids] = ask.mock.calls[0];
    expect(ids).toEqual(['item-0', 'item-1', 'item-2']);
    expect(asked.reference).toEqual(target.reference);
    expect(asked).not.toHaveProperty('record');
    // The items wait for the answer: disabled, never available.
    expect(reasonOf(store, 'item-0')).toMatch(/checking/i);
    expect(reasonOf(store, 'item-3')).toBeUndefined();
    resolve([
      { action: 'item-0', state: 'allowed' },
      { action: 'item-1', state: 'denied', reason: 'Your role cannot update widgets.' },
      { action: 'item-2', state: 'unknown' },
    ]);
    await vi.waitFor(() => {
      expect(reasonOf(store, 'item-0')).toBeUndefined();
    });
    expect(reasonOf(store, 'item-1')).toBe('example says: “Your role cannot update widgets.”');
    expect(reasonOf(store, 'item-2')).toMatch(/could not be confirmed/i);
    expect(reasonOf(store, 'item-3')).toBeUndefined();
    expect(ask).toHaveBeenCalledTimes(1);
    release();
  });

  it('is unknown, never available, when the call fails or leaves an action out', async () => {
    const failing = deferredAnswer();
    const store = await openStore(catalog(2, 2), failing.ask);
    store.requestAccess(target);
    failing.reject(new Error('the provider is down'));
    await vi.waitFor(() => {
      expect(reasonOf(store, 'item-0')).toMatch(/could not be confirmed/i);
    });
    expect(reasonOf(store, 'item-1')).toMatch(/could not be confirmed/i);

    const partial = deferredAnswer();
    const other = await openStore(catalog(2, 2), partial.ask);
    other.requestAccess(target);
    partial.resolve([
      { action: 'item-0', state: 'allowed' },
      { action: 'not-asked', state: 'allowed' },
    ]);
    await vi.waitFor(() => {
      expect(reasonOf(other, 'item-0')).toBeUndefined();
    });
    expect(reasonOf(other, 'item-1')).toMatch(/could not be confirmed/i);
  });

  it('is disabled until a menu asks: a surface that never asks never shows the arm as available', async () => {
    const store = await openStore(catalog(2, 1), vi.fn<AskAccess>());
    expect(reasonOf(store, 'item-0')).toMatch(/unavailable/i);
    const noAsker = await openStore(catalog(2, 1));
    noAsker.requestAccess(target);
    expect(reasonOf(noAsker, 'item-0')).toMatch(/unavailable/i);
  });

  it('joins a second request for the same target while one is held, and asks again for the next opening', async () => {
    const ask = vi.fn<AskAccess>(async () => [{ action: 'item-0', state: 'allowed' }]);
    const store = await openStore(catalog(3, 1), ask);
    const first = store.requestAccess(target);
    const second = store.requestAccess(target);
    expect(ask).toHaveBeenCalledTimes(1);
    await vi.waitFor(() => {
      expect(reasonOf(store, 'item-0')).toBeUndefined();
    });
    first();
    first();
    // One opening still holds it: releasing twice is releasing once.
    expect(reasonOf(store, 'item-0')).toBeUndefined();
    const third = store.requestAccess(target);
    expect(ask).toHaveBeenCalledTimes(1);
    second();
    third();
    // The menu closed: the answer is gone with it.
    expect(reasonOf(store, 'item-0')).toMatch(/unavailable/i);
    store.requestAccess(target);
    expect(ask).toHaveBeenCalledTimes(2);
  });

  it('asks again for a recreated object and for a changed source revision, and drops an answer when the catalog is renewed', async () => {
    const ask = vi.fn<AskAccess>(async () => [{ action: 'item-0', state: 'allowed' }]);
    const store = await openStore(catalog(1, 1), ask);
    store.requestAccess(target);
    store.requestAccess({ ...target, reference: { ...target.reference!, incarnation: 'second' } });
    store.requestAccess({ ...target, record: { ...record, sourceRevision: '7' } });
    expect(ask).toHaveBeenCalledTimes(3);
    await vi.waitFor(() => {
      expect(reasonOf(store, 'item-0')).toBeUndefined();
    });
    store.invalidate('example', 'a');
    await vi.waitFor(() => {
      expect(store.items(target).length).toBe(1);
    });
    expect(reasonOf(store, 'item-0')).toMatch(/unavailable/i);
  });

  describe('a new version of the object while it is asked of again', () => {
    const at = (sourceRevision: string, over: Partial<ActionTargetV1> = {}): ActionTargetV1 => ({
      ...target,
      record: { ...record, sourceRevision },
      ...over,
    });
    const said = (store: ActionStore, of: ActionTargetV1) =>
      store.items(of).map(({ disabledReason }) => disabledReason);

    it('keeps the last answers through any number of versions, until its own are here', async () => {
      const gates: Array<(state: 'allowed' | 'denied') => void> = [];
      const ask = vi.fn<AskAccess>(async (_target, ids) => {
        const gate = Promise.withResolvers<'allowed' | 'denied'>();
        gates.push(gate.resolve);
        const state = await gate.promise;
        return ids.map((action) => ({ action, state }));
      });
      const store = await openStore(catalog(1, 1), ask);
      let release = store.requestAccess(at('0'));
      expect(said(store, at('0'))[0]).toMatch(/checking your access/i);
      gates[0]('allowed');
      await vi.waitFor(() => {
        expect(said(store, at('0'))).toEqual([undefined]);
      });

      for (let version = 1; version <= 20; version += 1) {
        const next = store.requestAccess(at(String(version)));
        release();
        release = next;
        expect(said(store, at(String(version)))).toEqual([undefined]);
      }

      expect(ask).toHaveBeenCalledTimes(21);
      // The first nineteen are asked for nobody any more: only the last one's answer counts.
      gates[5]('denied');
      gates[20]('denied');
      await vi.waitFor(() => {
        expect(said(store, at('20'))[0]).toMatch(/example says/i);
      });
    });

    it('waits for another object, and for one that no menu held an answer of', async () => {
      const ask = vi
        .fn<AskAccess>()
        .mockResolvedValueOnce([{ action: 'item-0', state: 'allowed' }])
        .mockReturnValue(new Promise(() => undefined));
      const store = await openStore(catalog(1, 1), ask);
      const release = store.requestAccess(at('1'));
      await vi.waitFor(() => {
        expect(said(store, at('1'))).toEqual([undefined]);
      });

      const recreated = at('2', { reference: { ...target.reference!, incarnation: 'second' } });
      store.requestAccess(recreated);
      expect(said(store, recreated)[0]).toMatch(/checking your access/i);

      release();
      store.requestAccess(at('3'));
      expect(said(store, at('3'))[0]).toMatch(/checking your access/i);
    });
  });

  it('publishes the pending state when a menu starts asking, so an open menu can say so', async () => {
    const { ask } = deferredAnswer();
    const store = await openStore(catalog(2, 1), ask);
    const listener = vi.fn();
    store.subscribe(listener);
    expect(reasonOf(store, 'item-0')).toMatch(/unavailable/i);
    store.requestAccess(target);
    expect(listener).toHaveBeenCalled();
    expect(reasonOf(store, 'item-0')).toMatch(/checking your access/i);
  });

  it('cancels the call when the last menu that asked is gone, and not while another still holds it', async () => {
    const signals: AbortSignal[] = [];
    const ask = vi.fn<AskAccess>(async (_target, _ids, signal) => {
      signals.push(signal);
      return new Promise(() => undefined);
    });
    const store = await openStore(catalog(2, 1), ask);
    const first = store.requestAccess(target);
    const second = store.requestAccess(target);
    expect(signals).toHaveLength(1);
    first();
    expect(signals[0].aborted).toBe(false);
    second();
    expect(signals[0].aborted).toBe(true);
    // The next opening is a fresh question with a fresh signal.
    store.requestAccess(target);
    expect(signals).toHaveLength(2);
    expect(signals[1].aborted).toBe(false);
  });

  it('cancels the call when the store is disposed or the catalog is renewed', async () => {
    const signals: AbortSignal[] = [];
    const ask = vi.fn<AskAccess>(async (_target, _ids, signal) => {
      signals.push(signal);
      return new Promise(() => undefined);
    });
    const store = await openStore(catalog(2, 1), ask);
    store.requestAccess(target);
    store.dispose();
    expect(signals[0].aborted).toBe(true);
  });

  it('asks in requests of at most 32 ids, and a failed request is unknown for its own ids alone', async () => {
    const ask = vi.fn<AskAccess>(async (_target, ids) => {
      if (ids.includes('item-40')) {
        throw new Error('the provider is down');
      }

      return ids.map((action) => ({ action, state: 'allowed' as const }));
    });
    const store = await openStore(catalog(70, 70), ask);
    store.requestAccess(target);
    await vi.waitFor(() => {
      expect(reasonOf(store, 'item-0')).toBeUndefined();
    });
    expect(ask.mock.calls.map(([, ids]) => ids.length)).toEqual([32, 32, 6]);
    expect(ask.mock.calls.flatMap(([, ids]) => ids)).toEqual(
      Array.from({ length: 70 }, (_, index) => `item-${index}`),
    );
    expect(reasonOf(store, 'item-31')).toBeUndefined();
    expect(reasonOf(store, 'item-32')).toMatch(/could not be confirmed/i);
    expect(reasonOf(store, 'item-40')).toMatch(/could not be confirmed/i);
    expect(reasonOf(store, 'item-63')).toMatch(/could not be confirmed/i);
    expect(reasonOf(store, 'item-64')).toBeUndefined();
    expect(reasonOf(store, 'item-69')).toBeUndefined();
  });

  it('queues its requests within the host’s bound of four calls: a menu of 129 armed ids is answered in full', async () => {
    let inFlight = 0,
      peak = 0;
    const gates: Array<() => void> = [];
    const ask = vi.fn<AskAccess>(async (_target, ids) => {
      peak = Math.max(peak, ++inFlight);
      const gate = Promise.withResolvers<void>();
      gates.push(gate.resolve);
      await gate.promise;
      inFlight--;
      return ids.map((action) => ({ action, state: 'allowed' as const }));
    });
    const store = await openStore(catalog(129, 129), ask);
    store.requestAccess(target);
    await vi.waitFor(() => {
      expect(gates).toHaveLength(4);
    });
    expect(ask).toHaveBeenCalledTimes(4);
    for (let released = 0; released < 5; released++) {
      await vi.waitFor(() => {
        expect(gates.length).toBeGreaterThan(0);
      });
      gates.shift()!();
    }

    await vi.waitFor(() => {
      expect(reasonOf(store, 'item-128')).toBeUndefined();
    });
    expect(ask).toHaveBeenCalledTimes(5);
    expect(ask.mock.calls.map(([, ids]) => ids.length).sort((a, b) => a - b)).toEqual([
      1, 32, 32, 32, 32,
    ]);
    expect(peak).toBe(4);
    expect(store.items(target).every((item) => item.disabledReason === undefined)).toBe(true);
  });

  it('does not start a queued request once the menu is gone', async () => {
    const gates: Array<() => void> = [];
    const ask = vi.fn<AskAccess>(async () => {
      const gate = Promise.withResolvers<void>();
      gates.push(gate.resolve);
      await gate.promise;
      return [];
    });
    const store = await openStore(catalog(129, 129), ask);
    const release = store.requestAccess(target);
    await vi.waitFor(() => {
      expect(gates).toHaveLength(4);
    });
    release();
    for (const gate of gates) {
      gate();
    }

    await Promise.resolve();
    await Promise.resolve();
    expect(ask).toHaveBeenCalledTimes(4);
  });

  it('drops an answer that arrives after the menu closed or the store was disposed', async () => {
    const closed = deferredAnswer();
    const store = await openStore(catalog(1, 1), closed.ask);
    store.requestAccess(target)();
    closed.resolve([{ action: 'item-0', state: 'allowed' }]);
    await Promise.resolve();
    expect(reasonOf(store, 'item-0')).toMatch(/unavailable/i);

    const disposed = deferredAnswer();
    const other = await openStore(catalog(1, 1), disposed.ask);
    other.requestAccess(target);
    other.dispose();
    disposed.resolve([{ action: 'item-0', state: 'allowed' }]);
    await Promise.resolve();
    expect(other.items(target)).toEqual([]);
  });
});
