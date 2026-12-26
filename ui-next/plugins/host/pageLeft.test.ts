import { describe, expect, it, vi } from 'vitest';
import { forgetReadsOfPagesLeft } from './pageLeft';

const tab = (id: string, key: string, generation = 0) => ({ id, location: { key, generation } });

describe('a page that was left', () => {
  it('ends the yeses of its reads when a tab closes or moves, and not when another is shown', () => {
    let tabs: Record<string, ReturnType<typeof tab>> = { a: tab('a', 'p:c:orders'), b: tab('b', 'p:c:list') };
    let changed = () => {};
    const forget = vi.fn(async () => {});
    forgetReadsOfPagesLeft({ getSnapshot: () => ({ tabs }) as never, subscribe: (listener) => {
      changed = listener;
      return () => {};
    } }, forget);
    const set = (next: typeof tabs) => {
      tabs = next;
      changed();
    };

    changed();
    set({ ...tabs, c: tab('c', 'p:c:other') });
    expect(forget).not.toHaveBeenCalled();

    set({ a: tab('a', 'p:c:list'), b: tab('b', 'p:c:list'), c: tab('c', 'p:c:other') });
    expect(forget).toHaveBeenCalledTimes(1);

    set({ b: tab('b', 'p:c:list'), c: tab('c', 'p:c:other') });
    expect(forget).toHaveBeenCalledTimes(2);

    set({ b: tab('b', 'p:c:list', 1), c: tab('c', 'p:c:other') });
    expect(forget).toHaveBeenCalledTimes(3);
  });
});
