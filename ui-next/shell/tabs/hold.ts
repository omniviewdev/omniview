import { useCallback, useEffect, useMemo, useState } from 'react';
import { perfSpan } from '../../perf/perfMark';
import type { Location, TabsStore } from '../core/tabs';
import type { ShellRegistration } from '../registration';
import { useActiveId, useTabsSelector } from './hooks';
import type { PageTab } from './PageHost';
import { PAGE_HOLD_MS } from './settle';

/** How the window lays a page out (`ShellRegistration.layout`): the island, the page region and the page's slot follow it. */
export type PageLayout = NonNullable<ShellRegistration['layout']>;

/** What a host draws a tab's page from scratch for (`PageHostProps.pageKey`). */
export type PageKey = ((tab: PageTab) => string) | undefined;

/** The key a tab's page is drawn under: the host's key for it (by default the tab's place) and the tab's generation, so a reload is another page. */
export const keyOfPage = (pageKey: PageKey, tab: PageTab): string =>
  `${pageKey?.(tab) ?? tab.location.key}|${String(tab.location.generation)}`;

/** The page a tab keeps on screen while the one it moved to loads: where it was, the key it was drawn under, and the layout it was drawn in, which it keeps while it is held. */
export type Held = {
  readonly key: string;
  readonly location: Location;
  readonly layout: PageLayout;
};

/** The page on screen as a render sees it. */
type Shown = PageTab & { readonly key: string; readonly layout: PageLayout };

/** The page on screen as the last render saw it, and the page that is held (`PAGE_HOLD_MS`). */
type Track = Shown & { readonly held: Held | null };

/**
 * What the window tracks after a render. A tab on screen that moves to another route keeps the page it had (`held`), unless the page it had was an extension view, which is drawn from its own lease and is not held, or the page it moves to is one. The same route under
 * another key (a reload, the page's plugin that came ready) is the same place drawn again, never beside itself: it starts no hold, and a hold that runs stays. A page that moves again is the page that waits, and the held page stays. Another tab on screen holds nothing. A
 * tab that moves back to the held page holds nothing: that page is the page again. The same key with another location is the same page, given its new location.
 */
function follow(track: Track, now: Shown): Track {
  const same = track.id === now.id;
  const ordinary = now.location.route.kind !== 'extension-view';
  let held = same && ordinary ? track.held : null;
  if (
    same &&
    ordinary &&
    track.key !== now.key &&
    track.location.route !== now.location.route &&
    track.location.route.kind !== 'extension-view'
  ) {
    held ??= { key: track.key, location: track.location, layout: track.layout };
  }

  if (held?.key === now.key) {
    held = null;
  }

  return same &&
    held === track.held &&
    track.key === now.key &&
    track.location === now.location &&
    track.layout === now.layout
    ? track
    : { ...now, held };
}

export type PageHold = {
  /** The page the tab on screen keeps while the page it moved to loads; none while nothing waits. */
  readonly held: Held | null;
  /** Shows the page that waits (it settled: `SettleContext`). Nothing while nothing is held. */
  readonly release: () => void;
};

/**
 * The hold of the tab on screen (FLK S1, HSH-52): the page it left stays on screen, laid out as it was drawn (the island, the page region and its slot keep its layout), while the page it moved to is drawn beside it and loads, until that page settles, the hold's
 * deadline passes or another tab is shown. Kept by the window and not by the page host, because the island is the window's. The tab on screen and its place are read as one slice of the model here, not through `useLocation`: the guard of the page slots
 * (`renderCounts.test.tsx`) counts that hook.
 */
export function usePageHold(store: TabsStore, layout: PageLayout, pageKey: PageKey): PageHold {
  const id = useActiveId(store);
  const location = useTabsSelector(store, (state) =>
    id === null ? undefined : store.selectors.location(state, id),
  );
  const now =
    id === null || location === undefined
      ? null
      : { id, location, key: keyOfPage(pageKey, { id, location }), layout };
  const [track, setTrack] = useState<Track | null>(() =>
    now === null ? null : { ...now, held: null },
  );
  // The window says what it draws in the render that moves the tab, so the old page is never taken off in a commit of its own: the new page is drawn beside it in the same one (state from a render, `useState`'s own pattern).
  const tracked =
    now === null ? null : track === null ? { ...now, held: null } : follow(track, now);
  if (tracked !== track) {
    setTrack(tracked);
  }

  const held = tracked?.held ?? null;
  const release = useCallback(() => {
    setTrack((before) => (before?.held ? { ...before, held: null } : before));
  }, []);
  // The key of the page that waits. Each has a deadline of its own, from the move to it, which is when its skeleton is due: a page the tab moves to meanwhile replaces the one that waits, and the page that is held stays for `PAGE_HOLD_MS` more.
  const waiting = held === null ? null : (now?.key ?? null);
  // The profiling build marks the hold on its timeline: `page.hold.start`, and `page.hold.end` with how long it held and whether the deadline ended it (`deadline: 1`) rather than the page settling, the tab hiding or going back.
  useEffect(() => {
    if (waiting === null) {
      return undefined;
    }

    const end = perfSpan('page.hold');
    let deadline = 0;
    const timer = setTimeout(() => {
      deadline = 1;
      release();
    }, PAGE_HOLD_MS);
    return () => {
      clearTimeout(timer);
      end({ deadline });
    };
  }, [waiting, release]);

  return useMemo(() => ({ held, release }), [held, release]);
}
