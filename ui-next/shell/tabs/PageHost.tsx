import { Activity, useCallback, useEffect, useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from 'react';
import { keepScroll, keptScroll } from '../../page/kept';
import { perfSpan } from '../../perf/perfMark';
import type { Location, TabId, TabsStore } from '../core/tabs';
import { useTabs } from './context';
import { useActiveId, useLocation, useMountedIds } from './hooks';
import styles from './PageHost.module.css';
import { PAGE_HOLD_MS, SettleContext } from './settle';
import { tabDomId } from './words';

/** What a host is asked to draw: the tab, and where it is. The page is drawn again when its key changes (`PageHostProps.pageKey`: by default the tab's place, so a new route is a new page) or the tab is reloaded, never for a title. */
export type PageTab = { readonly id: TabId; readonly location: Location };

type PageHostProps = {
  /** Draws the page of one tab. Called for every mounted tab, so a hidden page keeps its own state and its own subscriptions' place. */
  readonly renderPage: (tab: PageTab) => ReactNode;
  /** What the region shows while no tab is on screen (the plugins are loading, or none is installed). */
  readonly empty: ReactNode;
  /** Who scrolls the page (ch16 S15): the shell's own region (`document`), or the page itself (`pane`; `frame`: a pane whose root is a kit `ViewFrame`, which owns its inline inset). */
  readonly layout: 'document' | 'pane' | 'frame';
  readonly prefix: string;
  readonly panelId: string;
  /**
   * What a tab's page is drawn from scratch for: while the answer is the same text the page stays mounted, with what it keeps in state, and `renderPage` is called again with the new location; when it changes (and when the tab is reloaded) the page is
   * drawn again from scratch. Default: the tab's place (`location.key`), so a new route is a new page. A host whose page keeps part of its route in its own state gives a key that leaves that part out, so a change of it alone is no new page.
   */
  readonly pageKey?: ((tab: PageTab) => string) | undefined;
};

type Slot = { readonly id: TabId; readonly visible: boolean; readonly layout: 'document' | 'pane' | 'frame'; readonly renderPage: PageHostProps['renderPage']; readonly pageKey: PageHostProps['pageKey'] };

type Position = { readonly top: number; readonly left: number };

/** A scroller inside a page, known by what it is and not by which element it is: a page that draws it anew (a collection that reads its data again) is still the page's scroller. */
type Remembered = Position & { readonly tag: string; readonly role: string; readonly label: string; readonly view: string; readonly ordinal: number };

/** How long after a page comes back its scrollers are looked for again (a collection may take its time to draw its rows). */
const RESTORE_WINDOW_MS = 10_000;

/** What a scroller shows, when it is one element for several views (a view frame's tabs): `data-ov-view`. Each view keeps its own offset, so what one view left is never put back into another. */
const viewOf = (element: Element): string => element.getAttribute('data-ov-view') ?? '';

const scrollersLike = (root: Element, tag: string, role: string, label: string, view: string): Element[] =>
  [...root.querySelectorAll(tag)].filter((element) => (element.getAttribute('role') ?? '') === role && (element.getAttribute('aria-label') ?? '') === label && viewOf(element) === view);

function remember(root: Element, element: Element, memory: Map<string, Remembered>): void {
  // A scroller with nothing to scroll holds no offset: shown again before its content is there, it reports the start, which is not where the person left it.
  if (element.clientHeight > 0 && element.scrollHeight <= element.clientHeight && element.scrollWidth <= element.clientWidth) {
    return;
  }

  const role = element.getAttribute('role') ?? '';
  const label = element.getAttribute('aria-label') ?? '';
  const view = viewOf(element);
  const ordinal = scrollersLike(root, element.tagName, role, label, view).indexOf(element);
  memory.set(JSON.stringify([element.tagName, role, label, view, ordinal]), { tag: element.tagName, role, label, view, ordinal, top: element.scrollTop, left: element.scrollLeft });
}

/** What was last written into a scroller by a restore: a scroller still at that offset is one nobody has moved, so a restore that was clamped may write again once it can reach farther. */
const written = new WeakMap<Element, Position>();

/** The scrollers a restore is looking for, in the page. */
const restorable = (root: Element, memory: ReadonlyMap<string, Remembered>): Array<readonly [Remembered, Element]> =>
  [...memory.values()].flatMap((saved) => {
    const element = scrollersLike(root, saved.tag, saved.role, saved.label, saved.view)[saved.ordinal];
    return element === undefined ? [] : [[saved, element] as const];
  });

/** Puts back what was left, in each scroller that is at its start, or where a restore left it short because the content could not reach that far yet: one the user has scrolled since is left alone. */
function restore(root: Element, memory: ReadonlyMap<string, Remembered>): void {
  for (const [saved, element] of restorable(root, memory)) {
    const last = written.get(element);
    const untouched = (element.scrollTop === 0 && element.scrollLeft === 0) || (element.scrollTop === last?.top && element.scrollLeft === last.left);
    if (untouched && (saved.top > element.scrollTop || saved.left > element.scrollLeft)) {
      element.scrollTop = saved.top;
      element.scrollLeft = saved.left;
      written.set(element, { top: element.scrollTop, left: element.scrollLeft });
    }
  }
}

/**
 * A hidden page's own scrollers keep their offsets (the browser's `display: none` does not reset them). A page that draws a scroller anew when it comes back (the data layer reads a
 * collection again, shows its loading state, and the table is a new element) has lost the offset with the element, so what each scroller was at is kept as it scrolls, and put back
 * for a while after the page is shown, as the scrollers appear AND as their content grows to the height the offset needs (a revealed page draws its content at idle priority, so the
 * scroller can be too short to hold the offset when the page is shown: its content is watched for size).
 */
function useScrollRestore(root: RefObject<HTMLDivElement | null>, memory: Map<string, Remembered>, visible: boolean): void {
  useEffect(() => {
    const element = root.current;
    if (!visible || element === null || memory.size === 0) {
      return undefined;
    }

    const sized = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(() => {
      restore(element, memory);
    });
    const watch = () => {
      for (const [, scroller] of restorable(element, memory)) {
        for (const child of scroller.children) {
          sized?.observe(child);
        }
      }
    };

    restore(element, memory);
    watch();
    const observer = new MutationObserver(() => {
      restore(element, memory);
      watch();
    });
    observer.observe(element, { childList: true, subtree: true });
    const stop = setTimeout(() => {
      observer.disconnect();
      sized?.disconnect();
    }, RESTORE_WINDOW_MS);
    return () => {
      clearTimeout(stop);
      observer.disconnect();
      sized?.disconnect();
    };
  }, [visible, root, memory]);
}

/** Only the visible slot owns the shared document offset. Its location subscription also covers Back and Forward within the tab. */
function useDocumentScroll(store: TabsStore, id: TabId, location: Location | undefined, visible: boolean, layout: Slot['layout']) {
  const root = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const region = root.current?.parentElement;
    if (!visible || !location || !region) {
      return;
    }

    const keep = layout === 'document' && location.route.kind !== 'extension-view';
    const saved = keep ? keptScroll(store.getSnapshot().tabs[id]?.pageState) : undefined;
    region.scrollTop = saved?.top ?? 0;
    region.scrollLeft = saved?.left ?? 0;
    if (!keep) {
      return;
    }

    const onScroll = (event: Event) => {
      const state = store.getSnapshot();
      const tab = state.tabs[id];
      if (event.target === region && state.active === id && tab?.location === location) {
        store.setPageState(id, keepScroll(tab.pageState, { top: region.scrollTop, left: region.scrollLeft }));
      }
    };

    region.addEventListener('scroll', onScroll, { passive: true });
    return () => {
      region.removeEventListener('scroll', onScroll);
    };
  }, [visible, location, layout, store, id]);
  return root;
}

/**
 * One page the slot draws, in an element of its own that the slot keys by the page's key: a page that was waiting is shown by changing this element's `data-page-layer`, and so it is neither drawn again nor moved.
 * `held`: the page the tab left, still on screen. `staged`: the page the tab moved to, drawn but not shown (its effects run, so it loads), hidden from the eye, the keyboard and assistive technology. `shown`: the page on screen when nothing waits.
 * A page that waits is given what it tells the host that it settled with; the page that is held is given none.
 */
function Layer({ layer, id, location, renderPage, release }: PageTab & Pick<Slot, 'renderPage'> & { readonly layer: 'held' | 'staged' | 'shown'; readonly release: () => void }) {
  const staged = layer === 'staged';
  return (
    <div className={styles.layer} data-page-layer={layer} inert={staged} aria-hidden={staged ? true : undefined}>
      <SettleContext value={layer === 'held' ? null : release}>{renderPage({ id, location })}</SettleContext>
    </div>
  );
}

/** The page a tab keeps on screen while the one it moved to loads: where it was, and the key it was drawn under. */
type Held = { readonly key: string; readonly location: Location };

/** The page of the slot as the last render saw it, and the one that is held (`PAGE_HOLD_MS`). */
type Track = { readonly key: string; readonly location: Location; readonly held: Held | null };

/**
 * What the slot tracks after a render. A tab on screen that moves to another page keeps the page it had (`held`), unless the page it had was an extension view, which is drawn from its own lease and is not held, or the page it moves to is one. A page that moves again
 * is the page that waits, and the held page stays. A tab that is not on screen holds nothing. A tab that moves back to the held page holds nothing: that page is the page again. The same key with another location is the same page, given its new location.
 */
function follow(track: Track, now: { readonly key: string; readonly location: Location }, holding: boolean): Track {
  let held = holding ? track.held : null;
  if (track.key !== now.key) {
    held = holding && track.location.route.kind !== 'extension-view' ? (held ?? { key: track.key, location: track.location }) : null;
  }

  if (held?.key === now.key) {
    held = null;
  }

  return held === track.held && track.key === now.key && track.location === now.location ? track : { ...now, held };
}

/** Visibility belongs to the slot, not its page. Switching ordinary tabs doesn't call the page renderer again. */
function PageSlot({ id, visible, layout, renderPage, pageKey }: Slot) {
  const store = useTabs();
  const location = useLocation(store, id);
  const key = location === undefined ? undefined : `${pageKey?.({ id, location }) ?? location.key}|${String(location.generation)}`;
  const ordinary = location?.route.kind !== 'extension-view';
  const [track, setTrack] = useState<Track | null>(() => (location === undefined || key === undefined ? null : { key, location, held: null }));
  // The slot says what it draws in the render that moves the tab, so the old page is never taken off in a commit of its own: the new page is drawn beside it in the same one (state from a render, `useState`'s own pattern).
  let tracked = track;
  if (location !== undefined && key !== undefined) {
    tracked = track === null ? { key, location, held: null } : follow(track, { key, location }, visible && ordinary);
    if (tracked !== track) {
      setTrack(tracked);
    }
  }

  const held = tracked?.held ?? null;
  const release = useCallback(() => {
    setTrack((before) => (before?.held ? { ...before, held: null } : before));
  }, []);
  const holding = held !== null;
  // One deadline for the hold, from the first move: a page the tab moves to meanwhile replaces the one that waits, and never makes the page that is held stay longer than `PAGE_HOLD_MS`.
  // The profiling build marks the hold on its timeline: `page.hold.start`, and `page.hold.end` with how long it held and whether the deadline ended it (`deadline: 1`) rather than the page settling, the tab hiding or going back.
  useEffect(() => {
    if (!holding) {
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
  }, [holding, release]);

  // The offset of the region is the offset of the page on screen: the old page does not jump to the top while it is held.
  const root = useDocumentScroll(store, id, held?.location ?? location, visible, layout);
  const [memory] = useState(() => new Map<string, Remembered>());
  useScrollRestore(root, memory, visible && ordinary);
  // Activity keeps hidden DOM and state. A mounted peer must actually unmount when its tab is no longer in front.
  if (location === undefined || key === undefined || (location.route.kind === 'extension-view' && !visible)) {
    return null;
  }

  // React hides what is not on screen: its effects are released, so a hidden page holds no timer and no subscription, its renders wait for idle time, and the browser does no layout and
  // no paint for it (`display: none`). Its state and its DOM stay, so it comes back as it was. The key is the page's own (`pageKey`, by default its place): another page, or a reload, draws it from scratch, and a page whose key did not change is given the new location.
  return (
    <Activity mode={visible ? 'visible' : 'hidden'}>
      <div
        ref={root}
        className={styles.content}
        data-layout={layout}
        data-page-slot=""
        data-tab-id={id}
        data-holding={holding ? '' : undefined}
        onScrollCapture={(event) => {
          if (ordinary && event.target instanceof Element && event.target !== event.currentTarget) {
            remember(event.currentTarget, event.target, memory);
          }
        }}
      >
        {held === null ? null : <Layer key={held.key} layer="held" id={id} location={held.location} renderPage={renderPage} release={release} />}
        <Layer key={key} layer={holding ? 'staged' : 'shown'} id={id} location={location} renderPage={renderPage} release={release} />
      </div>
    </Activity>
  );
}

/**
 * The page region of the island (ch16 R7, S15, S29): the one tabpanel every tab controls, with the pages of the mounted tabs in it. The tab model says which pages are mounted
 * (`selectors.mounted`: the keep-alive policy, default five, the one on screen and four hidden); this draws each in its own slot, and hides all but the tab on screen with React's
 * `Activity` (docs/ui-next/optimisations.md HSH-21, MNR-K1). A tab that leaves the list is unmounted, and is drawn from scratch when it is shown again.
 *
 * Scroll. A hidden page's own scrollers keep their offsets (measured in WebKit and Chromium: `display: none` does not reset them). The region itself scrolls the pages that do not own
 * their scrolling (`document`), and it is one element for every tab, so its offset is kept per tab here and put back before the tab is painted.
 */
export function PageHost({ renderPage, empty, layout, prefix, panelId, pageKey }: PageHostProps) {
  const store = useTabs();
  const mounted = useMountedIds(store);
  const active = useActiveId(store);

  // A press or a key in the page is use: a preview tab becomes permanent (S24); a permanent tab is no change.
  const keep = () => {
    store.keep();
  };

  const hosted = active !== null && mounted.length > 0;
  return (
    <div
      id={panelId}
      className={styles.page}
      role={hosted ? 'tabpanel' : undefined}
      tabIndex={layout === 'pane' ? undefined : 0}
      aria-labelledby={hosted ? tabDomId(prefix, active) : undefined}
      data-shell-part="page"
      data-layout={layout}
      onPointerDownCapture={keep}
      onKeyDownCapture={keep}
    >
      {hosted ? (
        mounted.map((id) => <PageSlot key={id} id={id} visible={id === active} layout={layout} renderPage={renderPage} pageKey={pageKey} />)
      ) : (
        <div className={styles.content} data-layout={layout}>
          {empty}
        </div>
      )}
    </div>
  );
}
