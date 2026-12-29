import { act, render, renderHook } from '@testing-library/react';
import { Activity, createElement } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import {
  FELT_MS,
  REFRESH_LIMIT_MS,
  useRefreshFeedback,
  type RefreshFeedback,
} from './useRefreshFeedback';

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  vi.useRealTimers();
});

/** A read that is over at once. */
const instant = async (): Promise<void> => undefined;

/** A read that ends when the test says so, either way. */
type Deferred = {
  readonly read: () => Promise<void>;
  readonly end: () => void;
  readonly fail: (reason: unknown) => void;
};

function deferred(): Deferred {
  const { promise, resolve, reject } = Promise.withResolvers<void>();
  return { read: async () => promise, end: resolve, fail: reject };
}

const setup = (refresh: () => Promise<void>, failed = false) =>
  renderHook(
    (props: { readonly failed: boolean }) =>
      useRefreshFeedback({ title: 'Items', refresh, failed: props.failed }),
    { initialProps: { failed } },
  );

describe("useRefreshFeedback (the user's own Refresh is felt; the slot of the page header says so)", () => {
  it('is quiet at rest: the slot is declared and holds nothing, and nothing is announced', () => {
    const { result } = setup(instant);
    expect(result.current.operation).toBeNull();
    expect(result.current.announcement).toBe('');
    expect(result.current.felt).toBe(false);
  });

  it('shows "Refreshing…" in the slot, indeterminate, with no command (the read cannot be cancelled), as soon as the user asks', () => {
    const read = deferred();
    const refresh = vi.fn(read.read);
    const { result } = setup(refresh);
    act(() => {
      result.current.ask();
    });
    expect(refresh).toHaveBeenCalledTimes(1);
    expect(result.current.felt).toBe(true);
    expect(result.current.operation).toMatchObject({
      title: 'Refresh Items',
      state: 'running',
      text: 'Refreshing…',
      progress: 'indeterminate',
    });
    expect(result.current.operation?.actions).toBeUndefined();
    expect(result.current.announcement).toBe('Refreshing Items');
  });

  it('holds "Refreshing…" for at least 700 ms even when the read is instant (plan 1.4), then says "Updated"', async () => {
    expect(FELT_MS).toBe(700);
    const { result } = setup(instant);
    act(() => {
      result.current.ask();
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(FELT_MS - 1);
    });
    expect(result.current.operation).toMatchObject({ state: 'running', text: 'Refreshing…' });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });
    expect(result.current.operation).toMatchObject({
      title: 'Refresh Items',
      state: 'succeeded',
      text: 'Updated',
    });
    expect(result.current.felt).toBe(false);
    expect(result.current.announcement).toBe('Items refreshed');
  });

  it('says "Updated" as soon as a slow read ends: the felt time is a floor, not an extra wait', async () => {
    const read = deferred();
    const { result } = setup(read.read);
    act(() => {
      result.current.ask();
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(2000);
    });
    expect(result.current.operation).toMatchObject({ state: 'running' });
    await act(async () => {
      read.end();
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(result.current.operation).toMatchObject({ state: 'succeeded', text: 'Updated' });
  });

  it('ignores a second ask while one is felt: one read, one acknowledgement', () => {
    const read = deferred();
    const refresh = vi.fn(read.read);
    const { result } = setup(refresh);
    act(() => {
      result.current.ask();
      result.current.ask();
    });
    expect(refresh).toHaveBeenCalledTimes(1);
  });

  it("clears when it is dismissed, by the Dismiss button or by the presenter's own clock", async () => {
    const { result } = setup(instant);
    act(() => {
      result.current.ask();
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(FELT_MS);
    });
    expect(result.current.operation?.onDismiss).toBeTypeOf('function');
    act(() => {
      result.current.operation?.onDismiss?.();
    });
    expect(result.current.operation).toBeNull();
    expect(result.current.announcement).toBe('');
  });

  it('can be asked again once it is over', async () => {
    const refresh = vi.fn(instant);
    const { result } = setup(refresh);
    act(() => {
      result.current.ask();
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(FELT_MS);
    });
    act(() => {
      result.current.ask();
    });
    expect(refresh).toHaveBeenCalledTimes(2);
    expect(result.current.operation).toMatchObject({ state: 'running' });
  });

  it('does not claim "Updated" when the source failed by the time the read ended', async () => {
    const read = deferred();
    const { result, rerender } = setup(read.read);
    act(() => {
      result.current.ask();
    });
    rerender({ failed: true });
    await act(async () => {
      read.end();
      await vi.advanceTimersByTimeAsync(FELT_MS);
    });
    expect(result.current.operation).toBeNull();
    expect(result.current.announcement).toBe('');
  });

  it('does not revive a completed read during its felt wait when returning to its scope', async () => {
    const { result, rerender } = renderHook(
      (scope: string) =>
        useRefreshFeedback({ title: 'Items', refresh: instant, failed: false, scope }),
      { initialProps: 'east' },
    );
    await act(async () => {
      result.current.ask();
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(result.current.felt).toBe(true);

    rerender('west');
    expect(result.current.operation).toBeNull();
    rerender('east');
    await act(async () => {
      await vi.advanceTimersByTimeAsync(FELT_MS);
    });
    expect(result.current.operation).toBeNull();
    expect(result.current.announcement).toBe('');
  });

  it('leaves no timer and no update behind when the page goes away mid-refresh', async () => {
    const read = deferred();
    const { result, unmount } = setup(read.read);
    act(() => {
      result.current.ask();
    });
    unmount();
    await act(async () => {
      read.end();
      await vi.advanceTimersByTimeAsync(FELT_MS * 2);
    });
    expect(vi.getTimerCount()).toBe(0);
  });
});

describe('useRefreshFeedback: a read that rejects, or never settles (S3)', () => {
  // The contract says a source's `refresh` resolves when the read is over and never rejects, and a plugin's may do either of what it says it does not, or never answer: the hook is the one place that bounds it, for every page that draws it. Until
  // this was bounded the header said "Refreshing…" and the command stayed unavailable for as long as the page was open, and a rejection was an unhandled one.
  // The plugin's own words are the log's: the page says what it says in its own.
  beforeEach(() => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
  });

  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("waits thirty seconds for a read: as long as the host waits for a plugin's bundle, and the person has no way to cancel it", () => {
    expect(REFRESH_LIMIT_MS).toBe(30_000);
  });

  it('says "Refresh did not finish", with a Retry, when the read rejects, at once, and the command is available again', async () => {
    const read = deferred();
    const { result } = setup(read.read);
    act(() => {
      result.current.ask();
    });
    expect(result.current.felt).toBe(true);
    await act(async () => {
      read.fail(new Error('the read failed'));
      await vi.advanceTimersByTimeAsync(0);
    });

    expect(result.current.felt).toBe(false);
    expect(result.current.operation).toMatchObject({
      title: 'Refresh Items',
      state: 'failed',
      text: 'Refresh did not finish',
    });
    expect(result.current.operation?.actions).toMatchObject([
      { id: 'retry', label: 'Retry', kind: 'retry' },
    ]);
    expect(result.current.announcement).toBe('Items did not refresh');
    expect(vi.getTimerCount()).toBe(0);
    expect(console.error).toHaveBeenCalledWith(
      '[page] the refresh of Items was rejected',
      expect.any(Error),
    );
  });

  it('says it the same way when the read throws before it returns a promise', async () => {
    const { result } = setup(() => {
      throw new Error('the read failed');
    });
    await act(async () => {
      result.current.ask();
      await vi.advanceTimersByTimeAsync(0);
    });

    expect(result.current.felt).toBe(false);
    expect(result.current.operation).toMatchObject({
      state: 'failed',
      text: 'Refresh did not finish',
    });
    expect(console.error).toHaveBeenCalledWith(
      '[page] the refresh of Items threw',
      expect.any(Error),
    );
  });

  it('takes a read that returns no promise for a read that is over, as an instant one is: felt, then updated', async () => {
    const { result } = setup((() => undefined) as unknown as () => Promise<void>);
    await act(async () => {
      result.current.ask();
      await vi.advanceTimersByTimeAsync(FELT_MS);
    });

    expect(result.current.operation).toMatchObject({ state: 'succeeded', text: 'Updated' });
  });

  it('gives up on a read that never settles after thirty seconds: says that it did not finish, with a Retry, and the command is available again', async () => {
    const read = deferred();
    const { result } = setup(read.read);
    act(() => {
      result.current.ask();
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(REFRESH_LIMIT_MS - 1);
    });
    expect(result.current.felt).toBe(true);
    expect(result.current.operation).toMatchObject({ state: 'running', text: 'Refreshing…' });

    await act(async () => {
      await vi.advanceTimersByTimeAsync(1);
    });

    expect(result.current.felt).toBe(false);
    expect(result.current.operation).toMatchObject({
      title: 'Refresh Items',
      state: 'failed',
      text: 'Refresh did not finish',
    });
    expect(result.current.operation?.actions).toMatchObject([
      { id: 'retry', label: 'Retry', kind: 'retry' },
    ]);
    expect(result.current.announcement).toBe('Items did not refresh');
    expect(vi.getTimerCount()).toBe(0);
    expect(console.error).toHaveBeenCalledWith(
      '[page] the refresh of Items did not answer in 30 s',
    );
  });

  it('does not give up on a read that answers in time, however long it took: it is updated as a slow read is', async () => {
    const read = deferred();
    const { result } = setup(read.read);
    act(() => {
      result.current.ask();
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(REFRESH_LIMIT_MS - 1);
      read.end();
      await vi.advanceTimersByTimeAsync(0);
    });
    expect(result.current.operation).toMatchObject({ state: 'succeeded', text: 'Updated' });

    await act(async () => {
      await vi.advanceTimersByTimeAsync(REFRESH_LIMIT_MS * 2);
    });
    expect(result.current.operation).toMatchObject({ state: 'succeeded' });
  });

  it('asks the read again on Retry, and says "Refreshing…" again', async () => {
    const refresh = vi.fn(deferred().read);
    const { result } = setup(refresh);
    act(() => {
      result.current.ask();
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(REFRESH_LIMIT_MS);
    });
    expect(result.current.operation).toMatchObject({ state: 'failed' });

    act(() => {
      result.current.operation?.actions?.[0]?.onSelect();
    });

    expect(refresh).toHaveBeenCalledTimes(2);
    expect(result.current.felt).toBe(true);
    expect(result.current.operation).toMatchObject({ state: 'running', text: 'Refreshing…' });
  });

  it('is put away with Dismiss, and the command can be asked again', async () => {
    const refresh = vi.fn(deferred().read);
    const { result } = setup(refresh);
    act(() => {
      result.current.ask();
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(REFRESH_LIMIT_MS);
    });
    act(() => {
      result.current.operation?.onDismiss?.();
    });
    expect(result.current.operation).toBeNull();
    expect(result.current.announcement).toBe('');

    act(() => {
      result.current.ask();
    });
    expect(refresh).toHaveBeenCalledTimes(2);
  });

  /** A read that is answered by the next of `reads`, one for each ask. */
  function serial(reads: readonly Deferred[]) {
    let asks = 0;
    return vi.fn(async () => {
      const mine = reads[asks];
      asks += 1;
      await mine?.read();
    });
  }

  it('is not told by the late answer of a read it gave up on: what was said stays said', async () => {
    const reads = [deferred()];
    const { result } = setup(serial(reads));
    act(() => {
      result.current.ask();
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(REFRESH_LIMIT_MS);
    });
    expect(result.current.operation).toMatchObject({ state: 'failed' });

    await act(async () => {
      reads[0]?.end();
      await vi.advanceTimersByTimeAsync(FELT_MS * 2);
    });

    expect(result.current.operation).toMatchObject({
      state: 'failed',
      text: 'Refresh did not finish',
    });
    expect(result.current.felt).toBe(false);
  });

  it('does not let the late answer of the first read end the second: one read, one acknowledgement', async () => {
    const reads = [deferred(), deferred()];
    const { result } = setup(serial(reads));
    act(() => {
      result.current.ask();
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(REFRESH_LIMIT_MS);
    });
    act(() => {
      result.current.ask();
    });
    expect(result.current.operation).toMatchObject({ state: 'running', text: 'Refreshing…' });

    // The first read answers now, and fails: the second is still the one that is waited for.
    await act(async () => {
      reads[0]?.fail(new Error('late'));
      await vi.advanceTimersByTimeAsync(FELT_MS * 2);
    });
    expect(result.current.operation).toMatchObject({ state: 'running', text: 'Refreshing…' });

    await act(async () => {
      reads[1]?.end();
      await vi.advanceTimersByTimeAsync(FELT_MS);
    });
    expect(result.current.operation).toMatchObject({ state: 'succeeded', text: 'Updated' });
  });

  it('leaves no timer behind when the page goes away while it waits for a read that never settles', () => {
    const { result, unmount } = setup(deferred().read);
    act(() => {
      result.current.ask();
    });
    expect(vi.getTimerCount()).toBe(1);
    unmount();
    expect(vi.getTimerCount()).toBe(0);
  });

  it('says nothing when the page goes away before the read rejects', async () => {
    const read = deferred();
    const { result, unmount } = setup(read.read);
    act(() => {
      result.current.ask();
    });
    unmount();
    await act(async () => {
      read.fail(new Error('late'));
      await vi.advanceTimersByTimeAsync(REFRESH_LIMIT_MS);
    });
    expect(vi.getTimerCount()).toBe(0);
  });
});

describe('useRefreshFeedback with acknowledge false (a page whose own state is the acknowledgement)', () => {
  const quiet = (refresh: () => Promise<void>) =>
    renderHook(() =>
      useRefreshFeedback({ title: 'Items', refresh, failed: false, acknowledge: false }),
    );

  it('says "Refreshing…" while the read runs, and nothing once it ended well, though the end is announced politely', async () => {
    const { result } = quiet(instant);
    act(() => {
      result.current.ask();
    });
    expect(result.current.operation).toMatchObject({ state: 'running', text: 'Refreshing…' });
    expect(result.current.announcement).toBe('Refreshing Items');
    await act(async () => {
      await vi.advanceTimersByTimeAsync(FELT_MS);
    });
    expect(result.current.operation).toBeNull();
    expect(result.current.announcement).toBe('Items refreshed');
    expect(result.current.felt).toBe(false);
  });

  it('can be asked again after a quiet refresh, and says "Refreshing…" again', async () => {
    const refresh = vi.fn(instant);
    const { result } = quiet(refresh);
    act(() => {
      result.current.ask();
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(FELT_MS);
    });
    act(() => {
      result.current.ask();
    });
    expect(refresh).toHaveBeenCalledTimes(2);
    expect(result.current.operation).toMatchObject({ state: 'running', text: 'Refreshing…' });
  });

  it('acknowledges with "Updated" when it is not asked to be quiet: the default is every list\'s', async () => {
    const { result } = renderHook(() =>
      useRefreshFeedback({ title: 'Items', refresh: instant, failed: false, acknowledge: true }),
    );
    act(() => {
      result.current.ask();
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(FELT_MS);
    });
    expect(result.current.operation).toMatchObject({ state: 'succeeded', text: 'Updated' });
  });
});

describe('useRefreshFeedback: a page that is left while it refreshes', () => {
  /** The page in a tab that is kept while another is on screen, as the window keeps it. */
  function kept(refresh: () => Promise<void>) {
    let now: RefreshFeedback | undefined;
    function Page({ scope }: { readonly scope: string }) {
      now = useRefreshFeedback({ title: 'Items', refresh, failed: false, scope });
      return null;
    }

    const draw = (mode: 'visible' | 'hidden', scope: string) =>
      createElement(Activity, { mode, children: createElement(Page, { scope }) });
    const { rerender, unmount } = render(draw('visible', 'east'));
    return {
      current: () => now!,
      leave: (scope = 'east') => {
        rerender(draw('hidden', scope));
      },
      back: (scope = 'east') => {
        rerender(draw('visible', scope));
      },
      unmount,
    };
  }

  const pass = async (ms: number): Promise<void> =>
    act(async () => {
      await vi.advanceTimersByTimeAsync(ms);
    });
  const ask = (page: ReturnType<typeof kept>): void => {
    act(() => {
      page.current().ask();
    });
  };

  it('goes on saying "Refreshing…" where the read still runs, reads no second time, and says its end', async () => {
    const read = deferred();
    const refresh = vi.fn(read.read);
    const page = kept(refresh);
    ask(page);
    page.leave();
    expect(vi.getTimerCount()).toBe(0);
    await pass(5000);
    page.back();
    expect(page.current().operation).toMatchObject({ state: 'running' });
    ask(page);
    expect(refresh).toHaveBeenCalledTimes(1);
    read.end();
    await pass(0);
    expect(page.current().operation).toMatchObject({ state: 'succeeded' });
  });

  it.each([
    ['during the read', 0],
    ['in the time that it is felt', 100],
  ])(
    'says nothing of a refresh that ended well while the page was away, left %s, and can be asked again',
    async (_, felt) => {
      const read = deferred();
      const refresh = vi.fn(read.read);
      const page = kept(refresh);
      ask(page);
      if (felt > 0) {
        read.end();
        await pass(felt);
      }

      page.leave();
      read.end();
      await pass(5000);
      page.back();
      expect(page.current().operation).toBeNull();
      expect(page.current().announcement).toBe('');
      ask(page);
      expect(refresh).toHaveBeenCalledTimes(2);
      expect(page.current().felt).toBe(true);
    },
  );

  it('does not say "Updated" a second time to a person who left while it stood', async () => {
    const page = kept(instant);
    ask(page);
    await pass(FELT_MS);
    expect(page.current().operation).toMatchObject({ state: 'succeeded' });
    page.leave();
    page.back();
    expect(page.current().operation).toBeNull();
  });

  it('says a refresh that failed while the page was away when the page is back, with the Retry', async () => {
    const log = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const read = deferred();
    const page = kept(read.read);
    ask(page);
    page.leave();
    const cause = new Error('gone');
    read.fail(cause);
    await pass(5000);
    page.back();
    expect(page.current().operation).toMatchObject({
      state: 'failed',
      actions: [{ label: 'Retry' }],
    });
    expect(log).toHaveBeenCalledExactlyOnceWith('[page] the refresh of Items was rejected', cause);
    log.mockRestore();
  });

  it('waits no longer than thirty seconds in all: time away counts', async () => {
    const log = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const page = kept(deferred().read);
    ask(page);
    await pass(10_000);
    page.leave();
    await pass(5000);
    page.back();
    await pass(REFRESH_LIMIT_MS - 15_001);
    expect(page.current().operation).toMatchObject({ state: 'running' });
    await pass(1);
    expect(page.current().operation).toMatchObject({ state: 'failed' });

    ask(page);
    page.leave();
    await pass(REFRESH_LIMIT_MS);
    page.back();
    expect(page.current().operation).toMatchObject({ state: 'failed' });
    expect(log).toHaveBeenCalledTimes(2);
    expect(log).toHaveBeenLastCalledWith('[page] the refresh of Items did not answer in 30 s');
    log.mockRestore();
  });

  it('says nothing of another scope that was shown meanwhile, also once the first is back', async () => {
    const read = deferred();
    const page = kept(read.read);
    ask(page);
    page.leave();
    page.leave('west');
    page.leave('east');
    await pass(0);
    page.back('east');
    read.end();
    await pass(FELT_MS);
    expect(page.current().operation).toBeNull();
  });

  it('says nothing to a new scope of a refresh of the one before that failed, once the page was left and is back', async () => {
    const log = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const page = kept(async () => Promise.reject(new Error('gone')));
    ask(page);
    await pass(0);
    page.leave();
    page.back();
    expect(page.current().operation).toMatchObject({ state: 'failed' });
    page.back('west');
    expect(page.current().operation).toBeNull();
    expect(page.current().announcement).toBe('');
    log.mockRestore();
  });

  it('leaves nothing behind when the tab is closed while it is away', async () => {
    const log = vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const read = deferred();
    const page = kept(read.read);
    ask(page);
    page.leave();
    page.unmount();
    read.fail(new Error('gone'));
    await pass(REFRESH_LIMIT_MS);
    expect(vi.getTimerCount()).toBe(0);
    expect(log).not.toHaveBeenCalled();
    log.mockRestore();
  });
});
