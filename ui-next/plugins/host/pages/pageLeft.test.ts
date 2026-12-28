import { describe, expect, it, vi } from 'vitest';
import type { TabsStore } from '../../../shell/core/tabs/store';
import { objectReads } from '../../loader/objectReads';
import { forgetReadsOfPagesLeft } from './pageLeft';

const tab = (id: string, key: string, generation = 0) => ({ id, location: { key, generation } });

describe('a page that was left', () => {
  it('ends the yeses of its reads when a tab closes or moves, and not when another is shown', () => {
    let tabs: Record<string, ReturnType<typeof tab>> = {
      a: tab('a', 'p:c:orders'),
      b: tab('b', 'p:c:list'),
    };
    const listeners: Array<() => void> = [];
    const changed = () => {
      for (const listener of listeners) {
        listener();
      }
    };

    const forget = vi.fn<() => Promise<undefined>>().mockResolvedValue(undefined);
    const store: Pick<TabsStore, 'getSnapshot' | 'subscribe'> = {
      getSnapshot: () => ({ tabs }) as unknown as ReturnType<TabsStore['getSnapshot']>,
      subscribe: (listener) => {
        listeners.push(listener);
        return () => listeners.splice(listeners.indexOf(listener), 1);
      },
    };
    forgetReadsOfPagesLeft(store, forget);
    const set = (next: typeof tabs) => {
      tabs = next;
      changed();
    };

    changed();
    set({ ...tabs, c: tab('c', 'p:c:other') });
    expect(forget).not.toHaveBeenCalled();

    // With no read of an object asked there is nothing to end.
    set({ ...tabs, c: tab('c', 'p:c:elsewhere') });
    expect(forget).not.toHaveBeenCalled();

    objectReads.asked = true;
    set({ a: tab('a', 'p:c:list'), b: tab('b', 'p:c:list'), c: tab('c', 'p:c:other') });
    expect(forget).toHaveBeenCalledTimes(1);
    objectReads.asked = true;

    set({ b: tab('b', 'p:c:list'), c: tab('c', 'p:c:other') });
    expect(forget).toHaveBeenCalledTimes(2);
    objectReads.asked = true;

    set({ b: tab('b', 'p:c:list', 1), c: tab('c', 'p:c:other') });
    expect(forget).toHaveBeenCalledTimes(3);
  });
});
