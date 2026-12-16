import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { createPaletteStore, type PaletteSeam } from '../../shell';
import { observedResourceSource, observedResourceTransport, refreshObservedResources, type ObservedRankingContextSource, type ObservedResourceTransport } from './resourceSearch';

// The palette's observed resources ask the host again when the host says that the index they search changed, and on no clock. The host says it with a bare event (`resource/estate-inventory/changed`), at most once in 250 ms for a
// window; the palette is the real store over the real source, and the event is what a test sends.

type HostEvent = { readonly name: string; readonly data: unknown; readonly sender?: string };

const wails = vi.hoisted(() => ({
  handlers: new Map<string, Set<(event: HostEvent) => void>>(),
  reconnects: new Set<() => void>(),
}));

vi.mock('@omniviewdev/runtime/runtime', async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  Events: {
    On: (name: string, handler: (event: HostEvent) => void) => {
      const handlers = wails.handlers.get(name) ?? new Set<(event: HostEvent) => void>();
      handlers.add(handler);
      wails.handlers.set(name, handlers);
      return () => {
        handlers.delete(handler);
      };
    },
  },
  onEventsReconnect: (listener: () => void) => {
    wails.reconnects.add(listener);
    return () => {
      wails.reconnects.delete(listener);
    };
  },
}));

const INVENTORY_CHANGED = 'resource/estate-inventory/changed';

const hear = (event: HostEvent): void => {
  for (const handler of [...(wails.handlers.get(event.name) ?? [])]) {
    handler(event);
  }
};

const opened: PaletteSeam['open'] = () => ({ status: 'done', id: 't1', change: 'created', focused: true });
const context: ObservedRankingContextSource = { read: () => undefined, kindHints: () => undefined, subscribe: () => () => undefined };

beforeEach(() => {
  vi.useFakeTimers();
  wails.handlers.clear();
  wails.reconnects.clear();
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('the host\'s event, as the transport hears it', () => {
  it('tells the listener of each event the host emitted, and of none that a window or a plugin emitted', () => {
    const listener = vi.fn();
    const stop = observedResourceTransport.changed(listener);
    hear({ name: INVENTORY_CHANGED, data: null });
    hear({ name: INVENTORY_CHANGED, data: null, sender: '' });
    expect(listener).toHaveBeenCalledTimes(2);

    hear({ name: INVENTORY_CHANGED, data: null, sender: 'main' });
    hear({ name: 'resource/graph-watch/changed', data: {} });
    expect(listener).toHaveBeenCalledTimes(2);
    stop();
  });

  it('tells the listener when the events connection comes back, and lets go of both listenings when it stops', () => {
    const listener = vi.fn();
    const stop = observedResourceTransport.changed(listener);
    for (const reconnect of [...wails.reconnects]) {
      reconnect();
    }

    expect(listener).toHaveBeenCalledOnce();
    stop();
    expect(wails.reconnects.size).toBe(0);
    expect(wails.handlers.get(INVENTORY_CHANGED)?.size).toBe(0);
    hear({ name: INVENTORY_CHANGED, data: null });
    expect(listener).toHaveBeenCalledOnce();
  });
});

/** The palette over the real observed-resource source, with the host's event as a test sends it: `emit` is heard by every listener that is on. */
function palette() {
  const listeners = new Set<() => void>();
  const search = vi.fn<ObservedResourceTransport['search']>(async () => ({ hits: [], nameWordCount: 1 }));
  const transport: ObservedResourceTransport = {
    search,
    resolve: async () => undefined,
    changed: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
  };
  const store = createPaletteStore({ open: opened, onError: () => undefined });
  expect(store.registerProvider(observedResourceSource(transport, context))).toMatchObject({ ok: true });
  return {
    search,
    store,
    stop: refreshObservedResources(store, context, transport),
    emit: () => {
      for (const listener of [...listeners]) {
        listener();
      }
    },
    listeners: () => listeners.size,
  };
}

describe('the palette asks again when the host says the index changed', () => {
  it('asks once for each event while results for a query show, and never when time alone passes', async () => {
    const { search, store, emit, listeners } = palette();
    emit();
    await vi.advanceTimersByTimeAsync(1000);
    expect(search).not.toHaveBeenCalled();
    store.open({});
    expect(listeners()).toBe(0);
    store.setQuery('pump');
    await vi.advanceTimersByTimeAsync(200);
    expect(search).toHaveBeenCalledOnce();
    expect(listeners()).toBe(1);

    await vi.advanceTimersByTimeAsync(3_600_000);
    expect(search).toHaveBeenCalledOnce();
    for (const asked of [2, 3]) {
      emit();
      await vi.advanceTimersByTimeAsync(200);
      expect(search).toHaveBeenCalledTimes(asked);
    }

    await vi.advanceTimersByTimeAsync(3_600_000);
    expect(search).toHaveBeenCalledTimes(3);
  });

  it('listens only while results for a query show: not with no query, and nothing once the palette is closed or the refresh is stopped', async () => {
    const { search, store, stop, emit, listeners } = palette();
    store.open({});
    store.setQuery('pump');
    await vi.advanceTimersByTimeAsync(200);
    expect(listeners()).toBe(1);
    store.setQuery('');
    expect(listeners()).toBe(0);
    store.setQuery('pump');
    await vi.advanceTimersByTimeAsync(200);
    expect(listeners()).toBe(1);

    store.close();
    expect(listeners()).toBe(0);
    const asked = search.mock.calls.length;
    emit();
    await vi.advanceTimersByTimeAsync(3_600_000);
    expect(search).toHaveBeenCalledTimes(asked);

    store.open({});
    store.setQuery('pump');
    await vi.advanceTimersByTimeAsync(200);
    expect(listeners()).toBe(1);
    stop();
    expect(listeners()).toBe(0);
  });
});
