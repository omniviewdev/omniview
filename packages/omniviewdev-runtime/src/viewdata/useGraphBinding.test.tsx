import { act, cleanup, renderHook, waitFor } from '@testing-library/react';
import { createElement, useEffect, type ReactNode } from 'react';
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from 'vitest';
import { PanelVisibility } from '../context/visibility/PanelVisibilityContext';
import type { GraphBinding } from './binding';
import type { GraphSnapshot, GraphViewClient } from './graph';
import { loadingState, type DataState } from './state';
import { useGraphBinding } from './useGraphBinding';

// The host's hook for a graph binding, against a client of the view that is a double: when it opens the view (once for a binding, and not for a window that is hidden), what it gives while the view is on its way, what a binding that changed or a view that went
// away leaves behind, and how a Retry opens the view again when it could not be opened.

const graph = vi.hoisted(() => ({
  open: vi.fn<
    (request: { binding: string }, read: string, signal: AbortSignal) => Promise<unknown>
  >(),
}));
vi.mock('./graph', () => ({ openGraphView: graph.open }));

const READY: DataState = {
  phase: 'ready',
  freshness: 'live',
  coverage: 'complete',
  source: { owner: 'graph', key: 'k' },
};
const INFO: GraphBinding = { source: 'graph', read: 'info', request: { pluginID: 'acme' } };
const OTHER: GraphBinding = { source: 'graph', read: 'info', request: { pluginID: 'other' } };

type FakeClient = GraphViewClient & {
  /** What the host tells the view now. */
  readonly say: (snapshot: GraphSnapshot) => void;
  readonly closed: () => number;
  readonly refreshed: () => number;
};

function fakeClient(
  initial: GraphSnapshot = { data: undefined, state: loadingState, answers: 0 },
): FakeClient {
  const listeners = new Set<() => void>();
  let snapshot = initial;
  let closed = 0;
  let refreshed = 0;
  return {
    subscribe: (listener) => {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => snapshot,
    visible: vi.fn().mockResolvedValue(undefined),
    refresh: async () => {
      refreshed += 1;
    },
    close: async () => {
      closed += 1;
    },
    say: (next) => {
      snapshot = next;
      for (const listener of [...listeners]) {
        listener();
      }
    },
    closed: () => closed,
    refreshed: () => refreshed,
  };
}

let hidden = false;
const show = (): void => {
  hidden = false;
  document.dispatchEvent(new Event('visibilitychange'));
};

const tick = (): Promise<void> => {
  const { promise, resolve } = Promise.withResolvers<void>();
  setTimeout(resolve, 0);
  return promise;
};

/** Lets what is on its way happen: the code of the view comes by an import, and what the double answers is taken. */
const settle = async (): Promise<void> => {
  await act(async () => {
    await tick();
    await tick();
  });
};

/** Draws the hook for `binding`, and waits until the view has been asked for `opens` times in all. */
async function read(binding: GraphBinding | undefined, opens = 1) {
  const view = renderHook(
    ({ given }: { given: GraphBinding | undefined }) => useGraphBinding(given),
    { initialProps: { given: binding } },
  );
  if (opens > 0) {
    await waitFor(() => {
      expect(graph.open).toHaveBeenCalledTimes(opens);
    });
  }

  await settle();
  return view;
}

beforeAll(async () => {
  // The hook imports the view's code lazily, on purpose, and the server resolves the first import of a module and not the later ones: this one is the hook's, made ahead so that no test waits on the server.
  await import('./graph');
});

beforeEach(() => {
  hidden = false;
  graph.open.mockReset();
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  Reflect.deleteProperty(document, 'hidden');
});

describe('useGraphBinding', () => {
  it('reads nothing for no binding, and is idle', async () => {
    const view = await read(undefined, 0);

    expect(graph.open).not.toHaveBeenCalled();
    expect(view.result.current.state.phase).toBe('idle');
    expect(view.result.current.data).toBeUndefined();
  });

  it('opens the view once for a binding, as text with the version of the format and the verb, and gives what the host tells, for as long as nothing changes', async () => {
    const client = fakeClient();
    graph.open.mockResolvedValue(client);
    const view = await read(INFO);

    expect(graph.open.mock.calls[0]?.[1]).toBe('info');
    expect(JSON.parse(graph.open.mock.calls[0]?.[0].binding ?? '{}')).toMatchObject({
      source: 'graph',
      read: 'info',
      request: { pluginID: 'acme' },
    });
    expect(view.result.current.state.phase).toBe('loading');

    const told: GraphSnapshot = { data: { available: true }, state: READY, answers: 1 };
    await act(async () => {
      client.say(told);
    });
    expect(view.result.current.data).toBe(told.data);
    expect(view.result.current.state).toBe(READY);

    // The same binding again, in a new object: the same view.
    view.rerender({ given: { ...INFO } });
    await settle();
    expect(graph.open).toHaveBeenCalledTimes(1);
    expect(client.closed()).toBe(0);
  });

  it('is not drawn again for what the view tells that it told before', async () => {
    const client = fakeClient();
    graph.open.mockResolvedValue(client);
    // What is committed, not what is called: React may call the hook once more for a state it then bails out of.
    let commits = 0;
    const view = renderHook(() => {
      const result = useGraphBinding(INFO);
      useEffect(() => {
        commits += 1;
      });
      return result;
    });
    await waitFor(() => {
      expect(graph.open).toHaveBeenCalledTimes(1);
    });
    await settle();

    const told: GraphSnapshot = { data: { available: true }, state: READY, answers: 1 };
    await act(async () => {
      client.say(told);
    });
    const drawn = commits;
    await act(async () => {
      client.say(told);
    });
    expect(commits).toBe(drawn);
    expect(view.result.current.data).toBe(told.data);
  });

  it('never asks the host for a binding replaced before the view code arrives', async () => {
    graph.open.mockResolvedValue(fakeClient());
    const view = renderHook((binding: GraphBinding) => useGraphBinding(binding), {
      initialProps: INFO,
    });
    view.rerender(OTHER);
    await settle();
    expect(graph.open).toHaveBeenCalledTimes(1);
    expect(JSON.parse(graph.open.mock.calls[0]![0].binding)).toMatchObject({
      request: OTHER.request,
    });
  });

  it('closes the view when the panel goes away, and one that arrives after it did is closed too', async () => {
    const client = fakeClient();
    graph.open.mockResolvedValue(client);
    const view = await read(INFO);
    view.unmount();
    expect(client.closed()).toBe(1);

    const late = fakeClient();
    const { promise, resolve } = Promise.withResolvers<unknown>();
    graph.open.mockReturnValueOnce(promise);
    const second = renderHook(() => useGraphBinding(OTHER));
    await waitFor(() => {
      expect(graph.open).toHaveBeenCalledTimes(2);
    });
    expect(graph.open.mock.calls[1]?.[2].aborted).toBe(false);
    second.unmount();
    expect(graph.open.mock.calls[1]?.[2].aborted, 'the host stops what it does for it').toBe(true);
    await act(async () => {
      resolve(late);
      await tick();
    });
    expect(late.closed()).toBe(1);
  });

  it('opens another view for another binding, closes the one it held, and gives nothing of the old one while the new one is on its way', async () => {
    const first = fakeClient();
    graph.open.mockResolvedValueOnce(first);
    const view = await read(INFO);
    await act(async () => {
      first.say({ data: { of: 'acme' }, state: READY, answers: 1 });
    });
    expect(view.result.current.data).toEqual({ of: 'acme' });

    graph.open.mockReturnValueOnce(new Promise(() => undefined));
    view.rerender({ given: OTHER });
    expect(view.result.current.data).toBeUndefined();
    expect(view.result.current.state.phase).toBe('loading');
    await waitFor(() => {
      expect(first.closed()).toBe(1);
    });
  });

  it('reports the answers of the view as its generation, and carries on from there when it is given the view of another binding', async () => {
    const first = fakeClient();
    graph.open.mockResolvedValueOnce(first);
    const view = await read(INFO);
    expect(view.result.current.generation).toBe(0);
    await act(async () => {
      first.say({ data: { of: 'acme' }, state: READY, answers: 1 });
    });
    expect(view.result.current.generation).toBe(1);
    await act(async () => {
      first.say({ data: { of: 'acme' }, state: { ...READY, freshness: 'stale' }, answers: 1 });
    });
    expect(view.result.current.generation, 'a state alone is no answer').toBe(1);
    await act(async () => {
      first.say({ data: { of: 'acme' }, state: READY, answers: 2 });
    });
    expect(view.result.current.generation).toBe(2);

    const second = fakeClient();
    graph.open.mockResolvedValueOnce(second);
    view.rerender({ given: OTHER });
    expect(view.result.current.generation, 'nothing of the new view is told yet').toBe(2);
    await waitFor(() => {
      expect(graph.open).toHaveBeenCalledTimes(2);
    });
    await settle();
    await act(async () => {
      second.say({ data: { of: 'other' }, state: READY, answers: 1 });
    });
    expect(view.result.current.generation).toBe(3);
  });

  it('never reports less to a reader that stays through no binding and back, and shows nothing of the view that was closed', async () => {
    const first = fakeClient();
    graph.open.mockResolvedValueOnce(first);
    const view = await read(INFO);
    await act(async () => {
      first.say({ data: { of: 'acme' }, state: READY, answers: 2 });
    });
    expect(view.result.current.generation).toBe(2);

    view.rerender({ given: undefined });
    expect(view.result.current.generation).toBe(2);
    const second = fakeClient();
    graph.open.mockResolvedValueOnce(second);
    view.rerender({ given: INFO });
    expect(view.result.current.data, 'nothing of the view that was closed').toBeUndefined();
    expect(view.result.current.generation).toBe(2);
    await waitFor(() => {
      expect(graph.open).toHaveBeenCalledTimes(2);
    });
    await settle();
    await act(async () => {
      second.say({ data: { of: 'acme' }, state: READY, answers: 1 });
    });
    expect(view.result.current.generation).toBe(3);
  });

  it('reads again by the view it holds when it is asked to refresh', async () => {
    const client = fakeClient();
    graph.open.mockResolvedValue(client);
    const view = await read(INFO);

    await act(async () => {
      await view.result.current.refresh();
    });
    expect(client.refreshed()).toBe(1);
    expect(graph.open).toHaveBeenCalledTimes(1);
  });
});

describe('a view that could not be opened', () => {
  it('waits for a host that is busy, and says nothing of it', async () => {
    const client = fakeClient();
    graph.open
      .mockRejectedValueOnce({
        code: 'RESOURCE_LIMIT',
        class: 'busy',
        title: 'Limit',
        message: 'Too many views are open.',
      })
      .mockResolvedValueOnce(client);
    const view = await read(INFO);
    expect(view.result.current.state).toMatchObject({ phase: 'loading' });
    await waitFor(() => {
      expect(graph.open).toHaveBeenCalledTimes(2);
    });
    expect(view.result.current.state.error).toBeUndefined();
  });

  it('says why, and opens the view again when it is asked to refresh, and is no longer failed while it waits', async () => {
    graph.open.mockRejectedValueOnce({
      code: 'RESOURCE_LIMIT',
      title: 'Limit',
      message: 'Too many views are open.',
    });
    const view = await read(INFO);
    expect(view.result.current.state).toMatchObject({
      phase: 'failed',
      error: { code: 'RESOURCE_LIMIT' },
    });

    const client = fakeClient();
    graph.open.mockResolvedValueOnce(client);
    await act(async () => {
      await view.result.current.refresh();
    });
    await waitFor(() => {
      expect(graph.open).toHaveBeenCalledTimes(2);
    });
    await settle();
    expect(view.result.current.state.phase).toBe('loading');

    await act(async () => {
      client.say({ data: { available: true }, state: READY, answers: 1 });
    });
    expect(view.result.current.state).toBe(READY);
  });

  it('is told as a denial when the host refused the window, and a refresh asks again', async () => {
    graph.open.mockRejectedValueOnce({
      code: 'FORBIDDEN',
      title: 'Forbidden',
      message: 'Access to this data was refused.',
    });
    const view = await read(INFO);
    expect(view.result.current.state.phase).toBe('denied');

    graph.open.mockResolvedValueOnce(fakeClient());
    await act(async () => {
      await view.result.current.refresh();
    });
    await waitFor(() => {
      expect(graph.open).toHaveBeenCalledTimes(2);
    });
  });

  it('says the same of a view whose code could not be loaded: it is another attempt, as the open is', async () => {
    graph.open.mockRejectedValueOnce(new Error('Failed to fetch dynamically imported module'));
    const view = await read(INFO);
    expect(view.result.current.state.phase).toBe('failed');

    graph.open.mockResolvedValueOnce(fakeClient());
    await act(async () => {
      await view.result.current.refresh();
    });
    await waitFor(() => {
      expect(graph.open).toHaveBeenCalledTimes(2);
    });
  });
});

it('keeps the mounted graph view and follows its panel from an initially hidden mount', async () => {
  vi.useFakeTimers();
  let visible = false;
  const wrapper = ({ children }: { children: ReactNode }) =>
    createElement(PanelVisibility, { visible }, children);
  const client = fakeClient({ data: { available: true }, state: READY, answers: 1 });
  const opening = Promise.withResolvers<void>();
  graph.open.mockImplementationOnce(async () => {
    opening.resolve();
    return client;
  });
  const view = renderHook(() => useGraphBinding(INFO), { wrapper });
  await act(async () => {
    await opening.promise;
  });
  expect(client.visible).toHaveBeenCalledExactlyOnceWith(false);
  visible = true;
  view.rerender();
  expect(client.visible).toHaveBeenLastCalledWith(true);
  visible = false;
  view.rerender();
  expect(client.visible).toHaveBeenLastCalledWith(false);
  expect(view.result.current.data).toEqual({ available: true });
  expect(graph.open).toHaveBeenCalledTimes(1);
  expect(client.closed()).toBe(0);
});

describe('a window that is hidden', () => {
  it('opens nothing for a panel that mounts while the window is hidden, and opens the view once when it is shown', async () => {
    hidden = true;
    graph.open.mockResolvedValue(fakeClient());
    const view = await read(INFO, 0);
    expect(graph.open).not.toHaveBeenCalled();
    expect(view.result.current.state.phase).toBe('loading');

    await act(async () => {
      show();
    });
    await waitFor(() => {
      expect(graph.open).toHaveBeenCalledTimes(1);
    });

    // A window that is shown again opens nothing more: the view holds its own pause.
    await act(async () => {
      show();
    });
    await settle();
    expect(graph.open).toHaveBeenCalledTimes(1);
  });

  it('opens nothing when the panel goes away while the window is hidden, and no longer hears the window', async () => {
    hidden = true;
    graph.open.mockResolvedValue(fakeClient());
    const view = await read(INFO, 0);
    view.unmount();

    await act(async () => {
      show();
    });
    await settle();
    expect(graph.open).not.toHaveBeenCalled();
  });
});
