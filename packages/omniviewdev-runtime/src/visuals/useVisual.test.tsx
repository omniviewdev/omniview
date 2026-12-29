import { act, cleanup, render } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { visualStore } from './host';
import { useVisual, useWatchedVisual } from './useVisual';

const host = vi.hoisted(() => ({
  watch: vi.fn(async (_keys: readonly string[]) => []),
  unwatch: vi.fn(async (_keys: readonly string[]) => undefined),
}));
vi.mock('./host', async () => {
  // The factory runs before this module's imports (vi.mock is hoisted), so it loads the store itself.
  const { VisualStore } = await import('./store');
  const visualStore = new VisualStore({
    types: async () => ({ epoch: 'e1', types: { 'type:k/pods': { id: 1, icon: 'box' } } }),
    watch: host.watch,
    unwatch: host.unwatch,
    listen: () => () => undefined,
    onReconnect: () => () => undefined,
    frame: (flush) => {
      queueMicrotask(flush);
    },
  });
  return { visualStore, visualSource: visualStore };
});

afterEach(cleanup);

describe('useVisual', () => {
  it("reads the object's visual, else its type's, and renders again only when one of its two keys changes", async () => {
    const renders = vi.fn();
    function Probe() {
      const style = useVisual('res:a', 'type:k/pods');
      renders(style?.icon);
      return null;
    }

    render(<Probe />);
    await act(async () => Promise.resolve());
    expect(renders).toHaveBeenLastCalledWith('box');

    renders.mockClear();
    await act(async () => {
      visualStore.admit('b', { self: { id: 2, icon: 'layers' } });
      await Promise.resolve();
    });
    expect(renders).not.toHaveBeenCalled();

    await act(async () => {
      visualStore.admit('a', { self: { id: 3, icon: 'database' } });
      await Promise.resolve();
    });
    expect(renders.mock.calls).toEqual([['database']]);
  });
});

describe('the default of a connection', () => {
  it('is no visual: a page that reads the key draws what it drew before the host made one, and follows it once somebody chose', async () => {
    const seen = vi.fn();
    function Probe() {
      seen(useVisual('conn:a/b')?.tone);
      return null;
    }

    const get = vi
      .spyOn(visualStore, 'get')
      .mockReturnValue({ id: 9, letters: 'AB', tone: 'pink', auto: true });
    const { rerender } = render(<Probe />);
    expect(seen).toHaveBeenLastCalledWith(undefined);
    get.mockReturnValue({ id: 10, letters: 'AB', tone: 'red' });
    rerender(<Probe />);
    expect(seen).toHaveBeenLastCalledWith('red');
    get.mockRestore();
  });
});

describe('useWatchedVisual', () => {
  it('watches a key while mounted, once for every reader of it, and releases it on unmount', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
    try {
      function Tab() {
        useWatchedVisual('res:tab');
        return null;
      }

      const first = render(<Tab />);
      const second = render(<Tab />);
      await act(async () => {
        vi.advanceTimersByTime(50);
        await Promise.resolve();
      });
      expect(host.watch.mock.calls.filter(([keys]) => keys.includes('res:tab'))).toHaveLength(1);

      first.unmount();
      vi.advanceTimersByTime(50);
      expect(host.unwatch).not.toHaveBeenCalled();

      second.unmount();
      vi.advanceTimersByTime(50);
      expect(host.unwatch).toHaveBeenCalledWith(['res:tab']);
    } finally {
      vi.useRealTimers();
    }
  });
});
