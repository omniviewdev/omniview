import { act, cleanup, render } from '@testing-library/react';
import { useEffect, type ReactNode } from 'react';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import type { Route } from '../../../shell';
import type { ContextV1 } from '@omniviewdev/runtime/ui/pages/v1';
import {
  createPrefetcher,
  INTENT_DEBOUNCE_MS,
  INTENT_DWELL_MS,
  INTENT_LIFETIME_MS,
  MAX_PREFETCHES,
  PREFETCH_RELEASE_MS,
  PrefetchHost,
  routeKeyOf,
  type Prefetcher,
} from './prefetch';

// The prefetcher decides WHEN a page's warm-up runs: a person's intent (the pointer rests, the keyboard focuses, a palette row is highlighted, a link is hovered) must last a moment before anything is read, at most two warm-ups
// are held, and one is let go two seconds after the intent ends. The host (`PrefetchHost`) mounts the page's own `usePrefetch` for each request in a slot that draws nothing and contains whatever the hook does wrong.

const route = (page: string, params: Record<string, string> = {}): Route => ({
  plugin: 'acme',
  contribution: page,
  params,
});
const widgets = route('widgets');
const gadgets = route('gadgets');
const gizmos = route('gizmos');

const keys = (prefetcher: Prefetcher): string[] =>
  prefetcher.getSnapshot().map((request) => request.route.contribution);

beforeEach(() => {
  vi.useFakeTimers();
});

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe('the prefetcher: when intent becomes a warm-up', () => {
  it('waits for the pointer to rest, and drops the intent of a pointer that leaves first', () => {
    const prefetcher = createPrefetcher();

    prefetcher.intent('row:widgets', widgets, 'pointer', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS - 1);
    expect(keys(prefetcher)).toEqual([]);

    vi.advanceTimersByTime(1);
    expect(keys(prefetcher)).toEqual(['widgets']);

    prefetcher.intent('row:gadgets', gadgets, 'pointer', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS - 1);
    prefetcher.intent('row:gadgets', gadgets, 'pointer', 'off');
    vi.advanceTimersByTime(PREFETCH_RELEASE_MS);

    expect(keys(prefetcher)).toEqual(['widgets']);
    prefetcher.dispose();
  });

  it('uses the longer debounce for focus and a palette highlight, so arrowing through rows warms none of them', () => {
    const prefetcher = createPrefetcher();

    prefetcher.intent('palette:1', widgets, 'palette', 'on');
    vi.advanceTimersByTime(INTENT_DEBOUNCE_MS - 1);
    prefetcher.intent('palette:1', widgets, 'palette', 'off');
    prefetcher.intent('palette:2', gadgets, 'palette', 'on');
    vi.advanceTimersByTime(INTENT_DEBOUNCE_MS - 1);
    prefetcher.intent('palette:2', gadgets, 'palette', 'off');
    prefetcher.intent('palette:3', gizmos, 'palette', 'on');
    expect(keys(prefetcher)).toEqual([]);

    vi.advanceTimersByTime(INTENT_DEBOUNCE_MS);
    expect(keys(prefetcher)).toEqual(['gizmos']);

    prefetcher.intent('field', widgets, 'focus', 'on');
    vi.advanceTimersByTime(INTENT_DEBOUNCE_MS - 1);
    expect(keys(prefetcher)).toEqual(['gizmos']);
    vi.advanceTimersByTime(1);
    expect(keys(prefetcher)).toEqual(['gizmos', 'widgets']);
    prefetcher.dispose();
  });

  it('treats a link like a pointer: it rests for the dwell', () => {
    const prefetcher = createPrefetcher();

    prefetcher.intent('link:widgets', widgets, 'link', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);

    expect(keys(prefetcher)).toEqual(['widgets']);
    prefetcher.dispose();
  });

  it('moves the intent of one key to the route it names now: the row the highlight left is let go, the new one waits its debounce', () => {
    const prefetcher = createPrefetcher();
    prefetcher.intent('palette', widgets, 'palette', 'on');
    vi.advanceTimersByTime(INTENT_DEBOUNCE_MS);
    expect(keys(prefetcher)).toEqual(['widgets']);

    prefetcher.intent('palette', gadgets, 'palette', 'on');
    vi.advanceTimersByTime(INTENT_DEBOUNCE_MS - 1);
    expect(keys(prefetcher)).toEqual(['widgets']);
    vi.advanceTimersByTime(1);
    expect(keys(prefetcher)).toEqual(['widgets', 'gadgets']);

    vi.advanceTimersByTime(PREFETCH_RELEASE_MS);
    expect(keys(prefetcher)).toEqual(['gadgets']);
    prefetcher.dispose();
  });
});

describe('the prefetcher: how long a warm-up is held', () => {
  it('lets a slot go PREFETCH_RELEASE_MS after the intent ends, and keeps it when the intent comes back first', () => {
    const prefetcher = createPrefetcher();
    prefetcher.intent('row', widgets, 'pointer', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);

    prefetcher.intent('row', widgets, 'pointer', 'off');
    vi.advanceTimersByTime(PREFETCH_RELEASE_MS - 1);
    expect(keys(prefetcher)).toEqual(['widgets']);
    vi.advanceTimersByTime(1);
    expect(keys(prefetcher)).toEqual([]);

    prefetcher.intent('row', widgets, 'pointer', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);
    prefetcher.intent('row', widgets, 'pointer', 'off');
    vi.advanceTimersByTime(PREFETCH_RELEASE_MS - 1);
    prefetcher.intent('row', widgets, 'pointer', 'on');
    vi.advanceTimersByTime(PREFETCH_RELEASE_MS * 2);

    expect(keys(prefetcher)).toEqual(['widgets']);
    prefetcher.dispose();
  });

  it('holds a route as long as any one intent names it, and counts the release from the last one', () => {
    const prefetcher = createPrefetcher();
    prefetcher.intent('row', widgets, 'pointer', 'on');
    prefetcher.intent('link', widgets, 'link', 'on');
    vi.advanceTimersByTime(INTENT_DEBOUNCE_MS);
    expect(prefetcher.getSnapshot()).toHaveLength(1);

    prefetcher.intent('row', widgets, 'pointer', 'off');
    vi.advanceTimersByTime(PREFETCH_RELEASE_MS * 2);
    expect(keys(prefetcher)).toEqual(['widgets']);

    prefetcher.intent('link', widgets, 'link', 'off');
    vi.advanceTimersByTime(PREFETCH_RELEASE_MS);
    expect(keys(prefetcher)).toEqual([]);
    prefetcher.dispose();
  });

  it(`holds at most ${String(MAX_PREFETCHES)} slots: the newest wins and the oldest is evicted, though its intent has not ended`, () => {
    expect(MAX_PREFETCHES).toBe(2);
    const prefetcher = createPrefetcher();
    prefetcher.intent('a', widgets, 'pointer', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);
    prefetcher.intent('b', gadgets, 'pointer', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);
    expect(keys(prefetcher)).toEqual(['widgets', 'gadgets']);

    prefetcher.intent('c', gizmos, 'pointer', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);

    expect(keys(prefetcher)).toEqual(['gadgets', 'gizmos']);
    // The evicted route's intent is over for good: its release must not take the new slot of the same route away later.
    prefetcher.intent('a', widgets, 'pointer', 'off');
    vi.advanceTimersByTime(PREFETCH_RELEASE_MS);
    expect(keys(prefetcher)).toEqual(['gadgets', 'gizmos']);
    prefetcher.dispose();
  });

  it('lets a slot go at once when its page opens: the page holds what the warm-up read', () => {
    const prefetcher = createPrefetcher();
    prefetcher.intent('a', widgets, 'pointer', 'on');
    prefetcher.intent('b', gadgets, 'pointer', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);
    const listener = vi.fn();
    prefetcher.subscribe(listener);

    prefetcher.opened(routeKeyOf(widgets));

    expect(keys(prefetcher)).toEqual(['gadgets']);
    expect(listener).toHaveBeenCalledTimes(1);

    prefetcher.opened(routeKeyOf(gizmos));
    expect(listener).toHaveBeenCalledTimes(1);
    prefetcher.dispose();
  });

  it('does not warm a route whose page is on screen or in a kept-alive tab, and asks the host at the time the dwell ends', () => {
    let mounted = false;
    const prefetcher = createPrefetcher({
      mounted: (key) => mounted && key === routeKeyOf(widgets),
    });

    prefetcher.intent('row', widgets, 'pointer', 'on');
    mounted = true;
    vi.advanceTimersByTime(INTENT_DWELL_MS);
    expect(keys(prefetcher)).toEqual([]);

    mounted = false;
    prefetcher.intent('row', widgets, 'pointer', 'off');
    prefetcher.intent('row', widgets, 'pointer', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);
    expect(keys(prefetcher)).toEqual(['widgets']);
    prefetcher.dispose();
  });

  it('does not warm while the document is hidden, nor a route the host does not admit (no hook, plugin not ready, not connected)', () => {
    let hidden = true;
    const prefetcher = createPrefetcher({
      hidden: () => hidden,
      eligible: (candidate) => candidate.contribution !== 'gadgets',
    });

    prefetcher.intent('a', widgets, 'pointer', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);
    expect(keys(prefetcher)).toEqual([]);

    hidden = false;
    prefetcher.intent('b', gadgets, 'pointer', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);
    expect(keys(prefetcher)).toEqual([]);

    prefetcher.intent('c', widgets, 'pointer', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);
    expect(keys(prefetcher)).toEqual(['widgets']);
    prefetcher.dispose();
  });

  it('keeps one snapshot while nothing changed, tells a subscriber once for each change, and stops at dispose', () => {
    const prefetcher = createPrefetcher();
    const listener = vi.fn();
    const stop = prefetcher.subscribe(listener);
    const empty = prefetcher.getSnapshot();

    prefetcher.intent('row', widgets, 'pointer', 'on');
    expect(prefetcher.getSnapshot()).toBe(empty);
    expect(listener).not.toHaveBeenCalled();

    vi.advanceTimersByTime(INTENT_DWELL_MS);
    const warm = prefetcher.getSnapshot();
    expect(listener).toHaveBeenCalledTimes(1);
    expect(prefetcher.getSnapshot()).toBe(warm);

    prefetcher.intent('row', widgets, 'pointer', 'off');
    prefetcher.intent('row', widgets, 'pointer', 'on');
    expect(prefetcher.getSnapshot()).toBe(warm);
    expect(listener).toHaveBeenCalledTimes(1);

    stop();
    prefetcher.dispose();
    expect(prefetcher.getSnapshot()).toEqual([]);
    expect(listener).toHaveBeenCalledTimes(1);
    expect(vi.getTimerCount()).toBe(0);
  });

  it('names one route by one key, whatever the order its parameters were written in', () => {
    expect(routeKeyOf(route('item', { name: 'a', space: 'b' }))).toBe(
      routeKeyOf(route('item', { space: 'b', name: 'a' })),
    );
    expect(routeKeyOf(route('item', { name: 'a' }))).not.toBe(
      routeKeyOf(route('item', { name: 'b' })),
    );
    expect(routeKeyOf(route('item'))).not.toBe(
      routeKeyOf({ plugin: 'other', contribution: 'item', params: {} }),
    );
  });
});

describe('the prefetcher: an intent that never ends', () => {
  // A link or an entry that goes away with the pointer or the focus on it (Back, a closed tab, a tab that is hidden, a tree that is built again) never says `off`.
  it('lets a slot go INTENT_LIFETIME_MS after its intent began, as an `off` lets it go: PREFETCH_RELEASE_MS later', () => {
    const prefetcher = createPrefetcher();
    prefetcher.intent('link', widgets, 'link', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);
    expect(keys(prefetcher)).toEqual(['widgets']);

    vi.advanceTimersByTime(INTENT_LIFETIME_MS - 1);
    vi.advanceTimersByTime(PREFETCH_RELEASE_MS - 1);
    expect(keys(prefetcher)).toEqual(['widgets']);
    vi.advanceTimersByTime(1);
    expect(keys(prefetcher)).toEqual(['widgets']);
    vi.advanceTimersByTime(1);
    expect(keys(prefetcher)).toEqual([]);
    expect(vi.getTimerCount()).toBe(0);
    prefetcher.dispose();
  });

  it('counts the lifetime from the last intent that took hold of the page, which holds the page for the others as well', () => {
    const prefetcher = createPrefetcher();
    prefetcher.intent('row', widgets, 'pointer', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);
    vi.advanceTimersByTime(INTENT_LIFETIME_MS - 1_000);
    // The page is warm: this intent holds it at once, and the lifetime starts again.
    prefetcher.intent('link', widgets, 'link', 'on');
    vi.advanceTimersByTime(INTENT_LIFETIME_MS - 1);
    expect(keys(prefetcher)).toEqual(['widgets']);

    vi.advanceTimersByTime(1);
    vi.advanceTimersByTime(PREFETCH_RELEASE_MS);
    expect(keys(prefetcher)).toEqual([]);
    prefetcher.dispose();
  });

  it('does not touch an intent that ended first: its release is the only timer left, and nothing is ended later', () => {
    const prefetcher = createPrefetcher();
    prefetcher.intent('row', widgets, 'pointer', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);
    prefetcher.intent('row', widgets, 'pointer', 'off');
    expect(vi.getTimerCount()).toBe(1);
    vi.advanceTimersByTime(PREFETCH_RELEASE_MS);
    expect(keys(prefetcher)).toEqual([]);
    expect(vi.getTimerCount()).toBe(0);

    prefetcher.intent('row', widgets, 'pointer', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);
    vi.advanceTimersByTime(INTENT_LIFETIME_MS - 1);
    expect(keys(prefetcher)).toEqual(['widgets']);
    prefetcher.dispose();
    expect(vi.getTimerCount()).toBe(0);
  });

  it('lets the key of an intent that ended by itself take hold of the same page again, with a new intent', () => {
    const prefetcher = createPrefetcher();
    prefetcher.intent('link', widgets, 'link', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS + INTENT_LIFETIME_MS + PREFETCH_RELEASE_MS);
    expect(keys(prefetcher)).toEqual([]);

    // The person leaves the link and comes back to it: the same key, the same page.
    prefetcher.intent('link', widgets, 'link', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);
    expect(keys(prefetcher)).toEqual(['widgets']);
    prefetcher.dispose();
  });

  it('ends the intents that held a page when it opens: the same key takes hold of the same page again with its next `on`, and its late `off` touches nothing', () => {
    const prefetcher = createPrefetcher();
    prefetcher.intent('link', widgets, 'link', 'on');
    prefetcher.intent('row', widgets, 'pointer', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);
    prefetcher.opened(routeKeyOf(widgets));
    expect(keys(prefetcher)).toEqual([]);

    // The page went again (its tab closed) and the pointer is still on the link: a new intent, not a no-op for the one that was.
    prefetcher.intent('link', widgets, 'link', 'on');
    vi.advanceTimersByTime(INTENT_DWELL_MS);
    expect(keys(prefetcher)).toEqual(['widgets']);

    // The `off` of the intent that opened it came late: it is not the new one's.
    prefetcher.intent('row', widgets, 'pointer', 'off');
    vi.advanceTimersByTime(PREFETCH_RELEASE_MS);
    expect(keys(prefetcher)).toEqual(['widgets']);
    prefetcher.dispose();
  });
});

describe('PrefetchHost', () => {
  const contextOf = (page: string): ContextV1 => ({ plugin: 'acme', route: { page, params: {} } });

  function draw(
    prefetcher: Prefetcher,
    hooks: Record<string, (context: ContextV1) => void>,
    Scope?: (props: { children: ReactNode }) => ReactNode,
  ) {
    const resolve = (candidate: Route) => {
      const usePrefetch = hooks[candidate.contribution];
      return usePrefetch === undefined
        ? undefined
        : { usePrefetch, context: contextOf(candidate.contribution) };
    };

    return render(
      Scope === undefined ? (
        <PrefetchHost prefetcher={prefetcher} resolve={resolve} />
      ) : (
        <PrefetchHost prefetcher={prefetcher} resolve={resolve} Scope={Scope} />
      ),
    );
  }

  const warm = (prefetcher: Prefetcher, ...routes: Route[]) => {
    act(() => {
      for (const [index, target] of routes.entries()) {
        prefetcher.intent(`k${String(index)}`, target, 'pointer', 'on');
      }

      vi.advanceTimersByTime(INTENT_DWELL_MS);
    });
  };

  it("mounts the page's hook once with the context the host built, draws nothing, and unmounts it when the slot is released", () => {
    const prefetcher = createPrefetcher();
    const seen: ContextV1[] = [];
    const left = vi.fn();
    const hooks = {
      widgets: (context: ContextV1) => {
        seen.push(context);
        useEffect(() => left, []);
      },
    };
    const { container } = draw(prefetcher, hooks);

    warm(prefetcher, widgets);
    expect(new Set(seen).size).toBe(1);
    expect(seen[0]?.route.page).toBe('widgets');
    expect(container).toBeEmptyDOMElement();
    expect(left).not.toHaveBeenCalled();

    act(() => {
      prefetcher.intent('k0', widgets, 'pointer', 'off');
      vi.advanceTimersByTime(PREFETCH_RELEASE_MS);
    });
    expect(left).toHaveBeenCalledTimes(1);
    prefetcher.dispose();
  });

  it('wraps each slot in the scope the host gave, and mounts nothing for a route the host cannot resolve', () => {
    const prefetcher = createPrefetcher();
    const scoped = vi.fn();
    const hook = vi.fn();
    const Scope = ({ children }: { children: ReactNode }): ReactNode => {
      scoped();
      return children;
    };

    draw(prefetcher, { widgets: hook }, Scope);

    warm(prefetcher, gadgets);
    expect(scoped).not.toHaveBeenCalled();

    warm(prefetcher, widgets);
    expect(scoped).toHaveBeenCalled();
    expect(hook).toHaveBeenCalled();
    prefetcher.dispose();
  });

  it('contains a hook that throws: nothing reaches the window, the other slot goes on, and the failure is logged and not drawn', () => {
    vi.spyOn(console, 'error').mockImplementation(() => undefined);
    const prefetcher = createPrefetcher();
    const fine = vi.fn();
    const { container } = draw(prefetcher, {
      widgets: () => {
        throw new Error('a plugin bug');
      },
      gadgets: fine,
    });

    expect(() => {
      warm(prefetcher, widgets, gadgets);
    }).not.toThrow();

    expect(fine).toHaveBeenCalled();
    expect(container).toBeEmptyDOMElement();
    expect(console.error).toHaveBeenCalled();
    prefetcher.dispose();
  });

  it('lets a hook that suspends wait with nothing drawn', () => {
    const prefetcher = createPrefetcher();
    const never = new Promise<never>(() => undefined);
    const { container } = draw(prefetcher, {
      widgets: () => {
        // oxlint-disable-next-line typescript/only-throw-error -- how a suspending hook says it waits
        throw never;
      },
    });

    expect(() => {
      warm(prefetcher, widgets);
    }).not.toThrow();
    expect(container).toBeEmptyDOMElement();
    prefetcher.dispose();
  });
});
