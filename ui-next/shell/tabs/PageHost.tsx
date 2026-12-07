import { Activity, Fragment, useEffect, useLayoutEffect, useRef, useState, type ReactNode, type RefObject } from 'react';
import { keepScroll, keptScroll } from '../../page/kept';
import type { Location, TabId, TabsStore } from '../core/tabs';
import { useTabs } from './context';
import { useActiveId, useLocation, useMountedIds } from './hooks';
import styles from './PageHost.module.css';
import { tabDomId } from './words';

/** What a host is asked to draw: the tab, and where it is. The page is drawn again when its key changes (`PageHostProps.pageKey`: by default the tab's place, so a new route is a new page) or the tab is reloaded, never for a title. */
export type PageTab = { readonly id: TabId; readonly location: Location };

type PageHostProps = {
  /** Draws the page of one tab. Called for every mounted tab, so a hidden page keeps its own state and its own subscriptions' place. */
  readonly renderPage: (tab: PageTab) => ReactNode;
  /** What the region shows while no tab is on screen (the plugins are loading, or none is installed). */
  readonly empty: ReactNode;
  /** Who scrolls the page (ch16 S15): the shell's own region (`document`), or the page itself (`pane`). */
  readonly layout: 'document' | 'pane';
  readonly prefix: string;
  readonly panelId: string;
  /**
   * What a tab's page is drawn from scratch for: while the answer is the same text the page stays mounted, with what it keeps in state, and `renderPage` is called again with the new location; when it changes (and when the tab is reloaded) the page is
   * drawn again from scratch. Default: the tab's place (`location.key`), so a new route is a new page. A host whose page keeps part of its route in its own state gives a key that leaves that part out, so a change of it alone is no new page.
   */
  readonly pageKey?: ((tab: PageTab) => string) | undefined;
};

type Slot = { readonly id: TabId; readonly visible: boolean; readonly layout: 'document' | 'pane'; readonly renderPage: PageHostProps['renderPage']; readonly pageKey: PageHostProps['pageKey'] };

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
  const role = element.getAttribute('role') ?? '';
  const label = element.getAttribute('aria-label') ?? '';
  const view = viewOf(element);
  const ordinal = scrollersLike(root, element.tagName, role, label, view).indexOf(element);
  memory.set(JSON.stringify([element.tagName, role, label, view, ordinal]), { tag: element.tagName, role, label, view, ordinal, top: element.scrollTop, left: element.scrollLeft });
}

/** Puts back what was left, in each scroller that is at its start: one the user has scrolled since is left alone. */
function restore(root: Element, memory: ReadonlyMap<string, Remembered>): void {
  for (const saved of memory.values()) {
    const element = scrollersLike(root, saved.tag, saved.role, saved.label, saved.view)[saved.ordinal];
    if (element?.scrollTop === 0 && element.scrollLeft === 0 && (saved.top > 0 || saved.left > 0)) {
      element.scrollTop = saved.top;
      element.scrollLeft = saved.left;
    }
  }
}

/**
 * A hidden page's own scrollers keep their offsets (the browser's `display: none` does not reset them). A page that draws a scroller anew when it comes back (the data layer reads a
 * collection again, shows its loading state, and the table is a new element) has lost the offset with the element, so what each scroller was at is kept as it scrolls, and put back
 * for a while after the page is shown, as the scrollers appear.
 */
function useScrollRestore(root: RefObject<HTMLDivElement | null>, memory: Map<string, Remembered>, visible: boolean): void {
  useEffect(() => {
    const element = root.current;
    if (!visible || element === null || memory.size === 0) {
      return undefined;
    }

    restore(element, memory);
    const observer = new MutationObserver(() => {
      restore(element, memory);
    });
    observer.observe(element, { childList: true, subtree: true });
    const stop = setTimeout(() => {
      observer.disconnect();
    }, RESTORE_WINDOW_MS);
    return () => {
      clearTimeout(stop);
      observer.disconnect();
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

/** Visibility belongs to the slot, not its page. Switching ordinary tabs doesn't call the page renderer again. */
function PageContent({ id, location, renderPage, pageKey }: PageTab & Pick<Slot, 'renderPage' | 'pageKey'>) {
  const tab = { id, location };
  return <Fragment key={`${pageKey?.(tab) ?? location.key}|${String(location.generation)}`}>{renderPage(tab)}</Fragment>;
}

/** One mounted page. It reads its own tab's location, so a route change in another tab does not render it. */
function PageSlot({ id, visible, layout, renderPage, pageKey }: Slot) {
  const store = useTabs();
  const location = useLocation(store, id);
  const root = useDocumentScroll(store, id, location, visible, layout);
  const [memory] = useState(() => new Map<string, Remembered>());
  const ordinary = location?.route.kind !== 'extension-view';
  useScrollRestore(root, memory, visible && ordinary);
  // Activity keeps hidden DOM and state. A mounted peer must actually unmount when its tab is no longer in front.
  if (location === undefined || (location.route.kind === 'extension-view' && !visible)) {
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
        onScrollCapture={(event) => {
          if (ordinary && event.target instanceof Element && event.target !== event.currentTarget) {
            remember(event.currentTarget, event.target, memory);
          }
        }}
      >
        <PageContent id={id} location={location} renderPage={renderPage} pageKey={pageKey} />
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
