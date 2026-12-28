import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { ViewDataEvent } from '../resource/v2/host';
import type { GraphRead } from './binding';
import { openGraphView, type GraphViewClient } from './graph';
import type { DataState } from './state';

// The client of a graph view, against a host that is a double: what it keeps of the events the host tells (the answer, the deltas of a feed, the state), in what order it accepts them, what it clears when the host withholds, when it asks the host for the view
// again, and what it tells the host of the panel's visibility.

const host = vi.hoisted(() => ({
  emit: undefined as undefined | ((event: unknown) => void),
  listening: new Set<string>(),
  sync: vi.fn<(viewId: string) => Promise<void>>(),
  refresh: vi.fn<(viewId: string) => Promise<void>>(),
  close: vi.fn<(opened: unknown) => Promise<void>>(),
  open: vi.fn<(request: unknown) => Promise<{ viewId: string; pullCursor: string }>>(),
  visible: vi.fn<(viewId: string, visible: boolean) => Promise<void>>(),
}));

vi.mock('./client', () => ({
  DOCUMENT: 'document-one',
  Open: host.open,
  Sync: host.sync,
  Refresh: host.refresh,
  Visible: host.visible,
  Close: vi.fn(),
}));
vi.mock('./store', async (importOriginal) => ({
  ...(await importOriginal<object>()),
  listenToView: (viewId: string, _cursor: string, listener: (event: unknown) => void) => {
    host.emit = listener;
    host.listening.add(viewId);
    return () => {
      host.listening.delete(viewId);
      if (host.emit === listener) host.emit = undefined;
    };
  },
  closeHostView: host.close,
}));
let reconnect: () => void;
let link: (heard: 'up' | 'down') => void = () => undefined;
vi.mock('../eventsReconnect', () => ({
  onEventsReconnect: (listener: () => void) => {
    reconnect = listener;
    return () => undefined;
  },
  observeEventsLink: (listener: (heard: 'up' | 'down') => void) => {
    link = listener;
    return () => undefined;
  },
}));

const READY: DataState = {
  phase: 'ready',
  freshness: 'live',
  coverage: 'complete',
  source: { owner: 'graph', key: 'k' },
};
const DENIED: DataState = {
  phase: 'denied',
  freshness: 'stale',
  coverage: 'unknown',
  source: { owner: 'graph', key: 'k' },
  error: { code: 'FORBIDDEN', class: 'denied', message: 'Access to this data was refused.' },
};
const GONE: DataState = {
  phase: 'not-found',
  freshness: 'stale',
  coverage: 'unknown',
  source: { owner: 'graph', key: 'k' },
};

let sequence = 0;
/** The next event of the generation `generation` of the view, as the host tells it. */
function told(
  kind: ViewDataEvent['kind'],
  generation: string,
  over: Partial<ViewDataEvent> = {},
): void {
  sequence += 1;
  host.emit?.({
    viewId: 'v1',
    viewGeneration: generation,
    sequence: String(sequence),
    kind,
    ...over,
  });
}

/** The views a test opened: each is closed when the test ends, as the panel that holds one closes it, so that none keeps listening to the window for the tests after it. */
const opened: GraphViewClient[] = [];
async function open(read: GraphRead): Promise<GraphViewClient> {
  const view = await openGraphView({ binding: '{}' }, read, new AbortController().signal);
  opened.push(view);
  return view;
}

/** The first page of a feed that a view holds. */
const firstPageOf = (data: unknown): unknown =>
  typeof data === 'object' && data !== null && 'first' in data ? data.first : undefined;

let hidden = false;
const hide = (now: boolean): void => {
  hidden = now;
  document.dispatchEvent(new Event('visibilitychange'));
};

beforeEach(() => {
  sequence = 0;
  hidden = false;
  host.emit = undefined;
  host.listening.clear();
  host.sync.mockReset().mockResolvedValue(undefined);
  host.refresh.mockReset().mockResolvedValue(undefined);
  host.close.mockReset().mockResolvedValue(undefined);
  host.open.mockReset().mockResolvedValue({ viewId: 'v1', pullCursor: 'c0' });
  host.visible.mockReset().mockResolvedValue(undefined);
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden });
});

afterEach(async () => {
  await Promise.all(opened.splice(0).map(async (view) => view.close()));
  Reflect.deleteProperty(document, 'hidden');
  vi.useRealTimers();
});

describe('a graph view', () => {
  it('holds the answer and the state of the generation it was told, and is the same object when the host tells an equal answer again', async () => {
    const view = await open('neighbourhood');
    const changed = vi.fn();
    view.subscribe(changed);
    expect(view.getSnapshot().state.phase).toBe('loading');

    told('answer', 'g1', {
      graph: { read: 'neighbourhood', answer: { nodes: [{ id: 1 }] } },
      state: READY,
    });
    const first = view.getSnapshot();
    expect(first.data).toEqual({ nodes: [{ id: 1 }] });
    expect(first.state).toEqual(READY);

    told('answer', 'g1', {
      graph: { read: 'neighbourhood', answer: { nodes: [{ id: 1 }] } },
      state: READY,
    });
    expect(view.getSnapshot()).toBe(first);
    expect(changed).toHaveBeenCalledTimes(1);
    expect(host.sync).toHaveBeenCalledTimes(1);
  });

  it('counts a fresh answer: one that differs, a delta of a feed, or an equal one told after a status; not a status, an equal answer in steady state, or one the host withholds', async () => {
    const view = await open('changes');
    expect(view.getSnapshot().answers).toBe(0);
    told('answer', 'g1', { graph: { read: 'changes', answer: { changes: [] } }, state: READY });
    expect(view.getSnapshot().answers).toBe(1);
    told('answer', 'g1', { graph: { read: 'changes', answer: { changes: [] } }, state: READY });
    expect(view.getSnapshot().answers, 'an equal answer while steadily ready changes nothing').toBe(
      1,
    );
    told('status', 'g1', { state: { ...READY, freshness: 'stale' } });
    told('status', 'g1', { state: READY });
    told('status', 'g1', { state: { ...READY, phase: 'replaced' } });
    told('status', 'g1', { state: READY });
    expect(view.getSnapshot().answers, 'a status alone is none').toBe(1);
    told('answer', 'g1', { graph: { read: 'changes', answer: { changes: [] } }, state: READY });
    expect(view.getSnapshot().answers, 'an equal answer after a non-ready state is fresh').toBe(2);
    told('delta', 'g1', { graph: { read: 'changes', delta: { at: '1' } } });
    expect(view.getSnapshot().answers).toBe(3);
    told('answer', 'g1', {
      graph: { read: 'changes', answer: { changes: [{ at: '2' }] } },
      state: GONE,
    });
    expect(view.getSnapshot().answers, 'a subject that is gone withholds its answer').toBe(3);
    expect(view.getSnapshot().data).toBeUndefined();
  });

  it('counts a delta that the host tells before the `ready` of a recovery, judging it by its own event', async () => {
    const view = await open('changes');
    told('answer', 'g1', { graph: { read: 'changes', answer: { changes: [] } }, state: READY });
    told('status', 'g1', {
      state: { ...READY, phase: 'unavailable', freshness: 'stale', coverage: 'unknown' },
    });
    expect(view.getSnapshot().answers).toBe(1);
    told('delta', 'g1', { graph: { read: 'changes', delta: { at: '1' } } });
    expect(view.getSnapshot().answers).toBe(2);
    told('status', 'g1', { state: READY });
    expect(view.getSnapshot().answers).toBe(2);
  });

  it('holds a feed as its first page and the deltas that came after it, in the order they were told, and starts again with the page when it is told a new one', async () => {
    const view = await open('changes');
    told('answer', 'g1', { graph: { read: 'changes', answer: { changes: [] } }, state: READY });
    told('delta', 'g1', { graph: { read: 'changes', delta: { at: '1' } } });
    told('delta', 'g1', { graph: { read: 'changes', delta: { at: '2' } } });

    expect(view.getSnapshot().data).toEqual({
      first: { changes: [] },
      deltas: [{ at: '1' }, { at: '2' }],
    });

    told('answer', 'g1', {
      graph: { read: 'changes', answer: { changes: [{ at: '1' }] } },
      state: READY,
    });
    expect(view.getSnapshot().data).toEqual({ first: { changes: [{ at: '1' }] }, deltas: [] });
  });

  it('asks the host for the view again for an event that is out of order, and holds nothing of it', async () => {
    const view = await open('changes');
    told('answer', 'g1', { graph: { read: 'changes', answer: { changes: [] } }, state: READY });
    sequence += 1;
    told('delta', 'g1', { graph: { read: 'changes', delta: { at: '9' } } });

    expect(host.sync).toHaveBeenCalledTimes(2);
    expect(view.getSnapshot().state.phase).toBe('loading');
    expect(view.getSnapshot().data).toEqual({ first: { changes: [] }, deltas: [] });
  });

  it('waits for a new generation after a reset, and takes the first event of the next as the new beginning', async () => {
    const view = await open('neighbourhood');
    told('answer', 'g1', {
      graph: { read: 'neighbourhood', answer: { nodes: [1] } },
      state: READY,
    });

    host.emit?.({
      viewId: 'v1',
      viewGeneration: 'g1',
      sequence: '2',
      kind: 'reset',
      reset: { reason: 'resync' },
    });
    expect(view.getSnapshot().state.phase).toBe('loading');
    // An event of the generation that was reset is not the next: the view waits for the first of another.
    host.emit?.({
      viewId: 'v1',
      viewGeneration: 'g1',
      sequence: '3',
      kind: 'answer',
      graph: { read: 'neighbourhood', answer: { nodes: [9] } },
    });
    expect(view.getSnapshot().data).toEqual({ nodes: [1] });

    host.emit?.({
      viewId: 'v1',
      viewGeneration: 'g2',
      sequence: '1',
      kind: 'answer',
      graph: { read: 'neighbourhood', answer: { nodes: [2] } },
      state: READY,
    });
    expect(view.getSnapshot().data).toEqual({ nodes: [2] });
    expect(view.getSnapshot().state).toEqual(READY);
  });

  it('gives the reader a new first page when a generation opens, though it says what the reader held, so that a reset of a feed is known', async () => {
    const view = await open('changes');
    told('answer', 'g1', { graph: { read: 'changes', answer: { changes: [1] } }, state: READY });
    const before = view.getSnapshot();

    host.emit?.({
      viewId: 'v1',
      viewGeneration: 'g1',
      sequence: '2',
      kind: 'reset',
      reset: { reason: 'resync' },
    });
    host.emit?.({
      viewId: 'v1',
      viewGeneration: 'g2',
      sequence: '1',
      kind: 'answer',
      graph: { read: 'changes', answer: { changes: [1] } },
      state: READY,
    });
    const after = view.getSnapshot();

    expect(after.data).toEqual(before.data);
    expect(firstPageOf(after.data)).not.toBe(firstPageOf(before.data));
    expect(after.state).toEqual(READY);
  });

  it("closes the host's view once, and hears nothing of it afterwards", async () => {
    const view = await open('neighbourhood');
    await view.close();
    host.emit?.({
      viewId: 'v1',
      viewGeneration: 'g1',
      sequence: '1',
      kind: 'answer',
      graph: { read: 'neighbourhood', answer: { nodes: [] } },
    });

    expect(host.close).toHaveBeenCalledTimes(1);
    expect(host.emit).toBeUndefined();
  });
});

describe('what the host withholds', () => {
  it.each([
    ['a denial', DENIED],
    ['an object that is gone', GONE],
  ] as const)(
    "clears the answer for %s: what the view held is no longer the reader's, and a reader that comes late is told nothing of it",
    async (_name, state) => {
      const view = await open('neighbourhood');
      told('answer', 'g1', {
        graph: { read: 'neighbourhood', answer: { nodes: [1] } },
        state: READY,
      });
      expect(view.getSnapshot().data).toEqual({ nodes: [1] });

      told('status', 'g1', { state });
      expect(view.getSnapshot().data).toBeUndefined();
      expect(view.getSnapshot().state.phase).toBe(state.phase);
    },
  );

  it('accepts a retained denial when the host dropped answer 1 and retired the view', async () => {
    const view = await open('neighbourhood');
    const late = host.emit;
    told('status', 'g1', { state: DENIED, sequence: '2' });
    expect(view.getSnapshot()).toEqual({ data: undefined, state: DENIED, answers: 0 });
    expect(host.sync).toHaveBeenCalledTimes(1);
    expect(host.listening.has('v1')).toBe(false);
    late?.({
      viewId: 'v1',
      viewGeneration: 'g1',
      sequence: '1',
      kind: 'answer',
      graph: { read: 'neighbourhood', answer: { nodes: [1] } },
      state: READY,
    });
    expect(view.getSnapshot()).toEqual({ data: undefined, state: DENIED, answers: 0 });
  });

  it('clears the first page and deltas across a gap and starts again only on an explicit refresh', async () => {
    const view = await open('changes');
    told('answer', 'g1', { graph: { read: 'changes', answer: { changes: [] } }, state: READY });
    told('delta', 'g1', { graph: { read: 'changes', delta: { at: '1' } } });
    told('status', 'g1', { state: DENIED, sequence: '5' });
    expect(view.getSnapshot()).toEqual({ data: undefined, state: DENIED, answers: 2 });
    expect(host.sync).toHaveBeenCalledTimes(1);

    host.open.mockResolvedValueOnce({ viewId: 'v2', pullCursor: 'c2' });
    await view.refresh();
    told('answer', 'g2', {
      viewId: 'v2',
      sequence: '1',
      graph: { read: 'changes', answer: { changes: [{ at: '2' }] } },
      state: READY,
    });
    expect(view.getSnapshot().data).toEqual({ first: { changes: [{ at: '2' }] }, deltas: [] });
  });
});

describe('a view that failed', () => {
  /** Tells events out of order until the view gives up asking the host for the view again. */
  const exhaust = (): void => {
    for (let round = 0; round < 4; round += 1) {
      host.emit?.({
        viewId: 'v1',
        viewGeneration: `g${String(round)}`,
        sequence: '1',
        kind: 'answer',
        graph: { read: 'neighbourhood', answer: { nodes: [round] } },
        state: READY,
      });
      host.emit?.({
        viewId: 'v1',
        viewGeneration: `g${String(round)}`,
        sequence: '5',
        kind: 'answer',
        graph: { read: 'neighbourhood', answer: { nodes: [round] } },
      });
    }
  };

  it('never reopens a failed graph automatically when its window returns', async () => {
    vi.useFakeTimers();
    const view = await open('neighbourhood');
    exhaust();
    hide(true);
    await vi.advanceTimersByTimeAsync(5_000);
    hide(false);
    await vi.advanceTimersByTimeAsync(5_000);
    expect(host.open).toHaveBeenCalledTimes(1);
    expect(view.getSnapshot().state.phase).toBe('failed');
  });

  it('is opened again by a refresh, and is no longer failed while it waits for what the host tells', async () => {
    const view = await open('neighbourhood');
    exhaust();
    expect(view.getSnapshot().state.phase).toBe('failed');
    expect(host.open).toHaveBeenCalledTimes(1);

    await view.refresh();
    expect(host.open).toHaveBeenCalledTimes(2);
    expect(host.close).toHaveBeenCalledTimes(1);
    expect(view.getSnapshot().state.phase).toBe('loading');
  });

  it('releases a failed replacement and its listener before retrying the open', async () => {
    vi.useFakeTimers();
    const view = await open('changes');
    const failed = { viewId: 'v2', pullCursor: 'c2' };
    const next = { viewId: 'v3', pullCursor: 'c3' };
    host.refresh.mockRejectedValueOnce({
      code: 'NOT_FOUND',
      title: 'Not found',
      message: 'Source view not found.',
    });
    host.open.mockResolvedValueOnce(failed).mockResolvedValueOnce(next);
    host.sync.mockRejectedValueOnce({
      code: 'UNAVAILABLE',
      title: 'Unavailable',
      message: 'Sync failed.',
    });
    const { promise: closing, resolve: release } = Promise.withResolvers<void>();
    host.close.mockResolvedValueOnce(undefined).mockReturnValueOnce(closing);

    const recovering = view.refresh();
    await vi.advanceTimersByTimeAsync(1000);
    expect(host.listening.size).toBe(0);
    expect(host.close).toHaveBeenLastCalledWith(failed);
    expect(host.open).toHaveBeenCalledTimes(2);

    release();
    await vi.runAllTimersAsync();
    await recovering;
    expect([...host.listening]).toEqual(['v3']);
    told('answer', 'g3', {
      viewId: 'v3',
      graph: { read: 'changes', answer: { nodes: [3] } },
      state: READY,
    });
    expect(view.getSnapshot().data).toEqual({ first: { nodes: [3] }, deltas: [] });
    await view.close();
    expect(host.close).toHaveBeenLastCalledWith(next);
    expect(host.close).toHaveBeenCalledTimes(3);
    expect(host.listening.size).toBe(0);
  });

  it('is opened again by a refresh when the host no longer holds the view, and a refresh of a view that it holds reads it again', async () => {
    const view = await open('neighbourhood');
    await view.refresh();
    expect(host.refresh).toHaveBeenCalledTimes(1);
    expect(host.open).toHaveBeenCalledTimes(1);

    host.refresh.mockRejectedValueOnce({
      code: 'NOT_FOUND',
      title: 'Not found',
      message: 'Source view not found.',
    });
    await view.refresh();
    expect(host.open).toHaveBeenCalledTimes(2);
  });
});

describe("the panel's visibility", () => {
  it('is told to the host when it changes, for the view that is open, and for no view that was closed', async () => {
    const view = await open('neighbourhood');
    expect(host.visible).not.toHaveBeenCalled();

    hide(true);
    expect(host.visible).toHaveBeenLastCalledWith('v1', false);
    await Promise.resolve();
    hide(false);
    expect(host.visible).toHaveBeenLastCalledWith('v1', true);
    expect(host.visible).toHaveBeenCalledTimes(2);

    await view.close();
    hide(true);
    expect(host.visible).toHaveBeenCalledTimes(2);
  });

  it('combines the panel and the window on one channel, waiting for a pending hide before showing', async () => {
    const view = await open('neighbourhood');
    const pending = Promise.withResolvers<void>();
    host.visible.mockReturnValueOnce(pending.promise);
    const hiding = view.visible(false);
    hide(true);
    hide(false);
    expect(host.visible.mock.calls).toEqual([['v1', false]]);
    const showing = view.visible(true);
    expect(host.visible.mock.calls).toEqual([['v1', false]]);
    pending.resolve();
    await Promise.all([hiding, showing]);
    expect(host.visible.mock.calls).toEqual([
      ['v1', false],
      ['v1', true],
    ]);
  });

  describe('that the host is too busy to read', () => {
    const BUSY: DataState = {
      phase: 'failed',
      freshness: 'stale',
      coverage: 'unknown',
      source: { owner: 'graph', key: 'k' },
      error: {
        code: 'RESOURCE_LIMIT',
        class: 'busy',
        message: 'Too many graph requests are running.',
      },
    };
    beforeEach(() => {
      vi.useFakeTimers();
    });

    it('is asked for again by itself, and keeps what it holds meanwhile', async () => {
      // No random part, so that the wait ends when its number says.
      vi.spyOn(Math, 'random').mockReturnValue(0);
      const view = await open('info');
      told('answer', 'g1', { graph: { read: 'info', answer: { recording: true } }, state: READY });
      told('status', 'g1', { state: BUSY });
      expect(view.getSnapshot()).toMatchObject({
        data: { recording: true },
        state: { phase: 'loading' },
      });
      expect(view.getSnapshot().state.error).toBeUndefined();
      await vi.advanceTimersByTimeAsync(99);
      expect(host.refresh).not.toHaveBeenCalled();
      await vi.advanceTimersByTimeAsync(1);
      expect(host.refresh).toHaveBeenCalledExactlyOnceWith('v1');

      told('status', 'g1', { state: BUSY });
      await vi.advanceTimersByTimeAsync(199);
      expect(host.refresh).toHaveBeenCalledTimes(1);
      await vi.advanceTimersByTimeAsync(1);
      expect(host.refresh).toHaveBeenCalledTimes(2);
      told('answer', 'g1', { graph: { read: 'info', answer: { recording: false } }, state: READY });
      expect(view.getSnapshot()).toMatchObject({ data: { recording: false }, state: READY });
    });

    it('tells the reader once the host has been busy for too long', async () => {
      const view = await open('info');
      for (let time = 0; time < 9; time++) {
        told('status', 'g1', { state: BUSY });
        await vi.advanceTimersByTimeAsync(5_000);
      }
      expect(host.refresh).toHaveBeenCalledTimes(8);
      expect(view.getSnapshot().state).toEqual(BUSY);
    });

    it('is asked for no more once the view is closed', async () => {
      const view = await open('info');
      told('status', 'g1', { state: BUSY });
      await view.close();
      await vi.advanceTimersByTimeAsync(5_000);
      expect(host.refresh).not.toHaveBeenCalled();
    });
  });

  it('says of a denied reopen that it is not shared, where the host says so', async () => {
    const view = await open('changes');
    await view.visible(false);
    host.visible.mockRejectedValueOnce({
      code: 'NOT_FOUND',
      title: 'Not found',
      message: 'Source view not found.',
    });
    host.open.mockRejectedValueOnce({
      type: 'resource',
      title: 'Not shared',
      status: 403,
      detail: 'Not shared.',
      code: 'GRANT_DENIED',
    });
    await view.visible(true);
    expect(view.getSnapshot().state).toMatchObject({
      phase: 'denied',
      error: { code: 'GRANT_DENIED', reason: 'not_lent' },
    });
  });

  it('clears both the first page and deltas when the host denies a reopen after a hidden close', async () => {
    vi.useFakeTimers();
    const view = await open('changes');
    told('answer', 'g1', { graph: { read: 'changes', answer: { changes: [] } }, state: READY });
    told('delta', 'g1', { graph: { read: 'changes', delta: { at: '1' } } });
    await view.visible(false);
    host.visible.mockRejectedValueOnce({
      code: 'NOT_FOUND',
      title: 'Not found',
      message: 'Source view not found.',
    });
    host.open.mockRejectedValueOnce({
      code: 'FORBIDDEN',
      title: 'Denied',
      message: 'Not permitted.',
    });
    await view.visible(true);
    expect(view.getSnapshot()).toEqual({ data: undefined, state: DENIED, answers: 2 });
    expect(host.listening.size).toBe(0);
    hide(true);
    await vi.advanceTimersByTimeAsync(10_000);
    hide(false);
    await vi.advanceTimersByTimeAsync(10_000);
    expect(
      host.open,
      'one initial open and one refusal, no automatic retries',
    ).toHaveBeenCalledTimes(2);
  });

  it('says what it holds is stale while the events connection is down, and until the view is built again', async () => {
    const view = await open('changes');
    told('answer', 'one', { graph: { read: 'changes', answer: { nodes: [] } }, state: READY });
    expect(view.getSnapshot().state).toMatchObject({ phase: 'ready', freshness: 'live' });

    link('down');
    expect(view.getSnapshot().state).toMatchObject({ phase: 'ready', freshness: 'stale' });
    expect(view.getSnapshot().data).toBeDefined();
    link('up');
    expect(view.getSnapshot().state.freshness, 'what was told while it was down is not known').toBe(
      'stale',
    );

    host.open.mockResolvedValueOnce({ viewId: 'v1', pullCursor: 'c1' });
    reconnect();
    await vi.waitFor(() => {
      expect(host.listening.has('v1')).toBe(true);
    });
    sequence = 0;
    told('answer', 'two', { graph: { read: 'changes', answer: { nodes: [] } }, state: READY });
    expect(view.getSnapshot().state).toMatchObject({ phase: 'ready', freshness: 'live' });
  });

  it('names its document when it opens a view, and lets go of the view when the page goes', async () => {
    await open('neighbourhood');
    expect(host.open.mock.calls[0]?.[0]).toMatchObject({
      binding: '{}',
      document: expect.stringMatching(/\S{8,}/) as unknown,
    });
    expect(host.listening.size).toBe(1);

    window.dispatchEvent(new Event('pagehide'));

    expect(host.listening.size).toBe(0);
    expect(host.close).toHaveBeenCalled();
  });

  it('retires a lost graph view without reopening it in a hidden window', async () => {
    vi.useFakeTimers();
    await open('neighbourhood');
    hide(true);
    reconnect();
    await vi.advanceTimersByTimeAsync(0);
    expect(host.listening.size).toBe(0);
    expect(host.open).toHaveBeenCalledTimes(1);
    hide(false);
    await vi.advanceTimersByTimeAsync(0);
    expect(host.open).toHaveBeenCalledTimes(2);
    expect(host.listening.has('v1')).toBe(true);
  });

  it('is told at once when the panel is hidden as the view opens, so that the host closes the view if the panel stays hidden', async () => {
    hidden = true;
    await open('neighbourhood');

    expect(host.visible).toHaveBeenCalledWith('v1', false);
  });

  it('opens the view again when the host closed it for a window that stayed hidden, and keeps what it held until the host answers', async () => {
    const view = await open('neighbourhood');
    told('answer', 'one', {
      graph: { read: 'neighbourhood', answer: { nodes: ['a'] } },
      state: READY,
    });
    hide(true);
    host.visible.mockRejectedValueOnce({
      code: 'NOT_FOUND',
      title: 'Not found',
      message: 'Source view not found.',
    });
    host.open.mockResolvedValueOnce({ viewId: 'v2', pullCursor: 'c1' });

    hide(false);
    await vi.waitFor(() => {
      expect(host.open).toHaveBeenCalledTimes(2);
    });
    expect(host.sync).toHaveBeenLastCalledWith('v2');
    expect(view.getSnapshot().data, 'what the view held is shown while the host answers').toEqual({
      nodes: ['a'],
    });
    expect(view.getSnapshot().state).toMatchObject({ phase: 'loading', freshness: 'stale' });
  });

  it('does not open the view again for a failed answer that is not the loss of the view, or for a window that is hidden', async () => {
    await open('neighbourhood');
    host.visible.mockRejectedValueOnce({
      code: 'UNAVAILABLE',
      title: 'Unavailable',
      message: 'The host is busy.',
    });
    hide(true);
    await Promise.resolve();
    host.visible.mockRejectedValueOnce({
      code: 'UNAVAILABLE',
      title: 'Unavailable',
      message: 'The host is busy.',
    });
    hide(false);
    await Promise.resolve();
    host.visible.mockRejectedValueOnce({
      code: 'NOT_FOUND',
      title: 'Not found',
      message: 'Source view not found.',
    });
    hide(true);
    await Promise.resolve();

    expect(
      host.open,
      'only a window that is shown asks for the view again, and only when the host does not know it',
    ).toHaveBeenCalledTimes(1);
  });
});
