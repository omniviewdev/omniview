import { SearchShortcutProvider } from '@omniviewdev/kit';
import { PanelVisibility } from '@omniviewdev/runtime/api';
import {
  Activity,
  useCallback,
  useEffect,
  useInsertionEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
  type RefObject,
} from 'react';
import { keepScroll, keptScroll } from '../../page/kept';
import { Staying } from '../../page/Staying';
import { usePageSearchKeys } from '../chords/useKeymap';
import type { Location, TabId, TabsStore } from '../core/tabs';
import { useTabs } from './context';
import { DrawnPageContext } from './drawn';
import { DraftTab } from '../useHeldDraft';
import { keyOfPage, type Held, type PageHold, type PageKey, type PageLayout } from './hold';
import { useActiveId, useLocation, useMountedIds, useTabsSelector } from './hooks';
import { PageSurfaceContext, useSuspendedModals } from './modals';
import { followOwnScrollers } from './ownScrollers';
import { usePageEntry } from './pageFocus';
import styles from './PageHost.module.css';
import { SettleContext, StagedPageContext } from './settle';
import { tabDomId } from './words';

/** What a host is asked to draw: the tab, and where it is. The page is drawn again when its key changes (`PageHostProps.pageKey`: by default the tab's place, so a new route is a new page) or the tab is reloaded, never for a title. */
export type PageTab = { readonly id: TabId; readonly location: Location };

type PageHostProps = {
  /** Draws the page of one tab. Called for every mounted tab, so a hidden page keeps its own state and its own subscriptions' place. */
  readonly renderPage: (tab: PageTab) => ReactNode;
  /**
   * What stands around the page of each tab, and around all of them, and so stays when a page or a tab goes: the host's boundary for what a plugin's code throws as it is taken away. A boundary that leaves with its page catches nothing of that.
   */
  readonly around?: ((pages: ReactNode) => ReactNode) | undefined;
  /** What the region shows while no tab is on screen (the plugins are loading, or none is installed). */
  readonly empty: ReactNode;
  /**
   * Who scrolls the page (ch16 S15): the shell's own region (`document`), or the page itself (`pane`; `frame`: a pane whose root is a kit `ViewFrame`, which owns its inline inset; `split`: a pane that draws its own islands). While the tab on screen holds the page it
   * left (`hold`), the region is laid out for that page.
   */
  readonly layout: PageLayout;
  readonly prefix: string;
  readonly panelId: string;
  /**
   * What a tab's page is drawn from scratch for: while the answer is the same text the page stays mounted, with what it keeps in state, and `renderPage` is called again with the new location; when it changes (and when the tab is reloaded) the page is
   * drawn again from scratch. Default: the tab's place (`location.key`), so a new route is a new page. A host whose page keeps part of its route in its own state gives a key that leaves that part out, so a change of it alone is no new page.
   */
  readonly pageKey?: PageKey;
  /** The hold of the tab on screen (`usePageHold`): the page it left, drawn where the page it moved to waits, and what shows the page that waits. */
  readonly hold: PageHold;
};

type Slot = {
  readonly id: TabId;
  readonly visible: boolean;
  readonly layout: PageLayout;
  /** The page the tab keeps on screen while the one it moved to loads: only the tab on screen holds one. */
  readonly held: Held | null;
  readonly release: () => void;
  readonly renderPage: PageHostProps['renderPage'];
  readonly pageKey: PageKey;
};

type Position = { readonly top: number; readonly left: number };

/** A scroller inside a page, known by what it is and not by which element it is: a page that draws it anew (a collection that reads its data again) is still the page's scroller. */
type Remembered = Position & {
  readonly place: string;
  readonly tag: string;
  readonly role: string;
  readonly label: string;
  readonly view: string;
  readonly ordinal: number;
};

/** How long after a page comes back its scrollers are looked for again (a collection may take its time to draw its rows). */
const RESTORE_WINDOW_MS = 10_000;

/** Most scrollers a tab keeps, over the pages of its history; the one scrolled longest ago goes first. */
const MAX_REMEMBERED = 64;

/** The element of the page the tab is at (`Layer`): never the one of the page it left, which the slot may still hold. */
const AT = '[data-page-layer]:not([data-page-layer="held"])';

/** What a scroller shows, when it is one element for several views (a view frame's tabs): `data-ov-view`. Each view keeps its own offset, so what one view left is never put back into another. */
const viewOf = (element: Element): string => element.getAttribute('data-ov-view') ?? '';

const scrollersLike = (
  root: Element,
  tag: string,
  role: string,
  label: string,
  view: string,
): Element[] =>
  [...root.querySelectorAll(tag)].filter(
    (element) =>
      (element.getAttribute('role') ?? '') === role &&
      (element.getAttribute('aria-label') ?? '') === label &&
      viewOf(element) === view,
  );

function remember(
  root: Element,
  element: Element,
  memory: Map<string, Remembered>,
  place: string,
): void {
  // A scroller with nothing to scroll holds no offset: shown again before its content is there, it reports the start, which is not where the person left it.
  if (
    element.clientHeight > 0 &&
    element.scrollHeight <= element.clientHeight &&
    element.scrollWidth <= element.clientWidth
  ) {
    return;
  }

  const role = element.getAttribute('role') ?? '';
  const label = element.getAttribute('aria-label') ?? '';
  const view = viewOf(element);
  const ordinal = scrollersLike(root, element.tagName, role, label, view).indexOf(element);
  const name = JSON.stringify([place, element.tagName, role, label, view, ordinal]);
  memory.delete(name);
  memory.set(name, {
    place,
    tag: element.tagName,
    role,
    label,
    view,
    ordinal,
    top: element.scrollTop,
    left: element.scrollLeft,
  });
  if (memory.size > MAX_REMEMBERED) {
    memory.delete(memory.keys().next().value!);
  }
}

/** What was last written into a scroller by a restore: a scroller still at that offset is one nobody has moved, so a restore that was clamped may write again once it can reach farther. */
const written = new WeakMap<Element, Position>();

/** The scrollers a restore is looking for, in the page the tab is at. */
function restorable(
  slot: Element,
  memory: ReadonlyMap<string, Remembered>,
  place: string,
): Array<readonly [Remembered, Element]> {
  const root = slot.querySelector(`:scope > ${AT}`);
  return root === null
    ? []
    : [...memory.values()]
        .filter((saved) => saved.place === place)
        .flatMap((saved) => {
          const element = scrollersLike(root, saved.tag, saved.role, saved.label, saved.view)[
            saved.ordinal
          ];
          return element === undefined ? [] : [[saved, element] as const];
        });
}

/** Puts back what was left, in each scroller that is at its start, or where a restore left it short because the content could not reach that far yet: one the user has scrolled since is left alone. */
function restore(slot: Element, memory: ReadonlyMap<string, Remembered>, place: string): void {
  for (const [saved, element] of restorable(slot, memory, place)) {
    const last = written.get(element);
    const untouched =
      (element.scrollTop === 0 && element.scrollLeft === 0) ||
      (element.scrollTop === last?.top && element.scrollLeft === last.left);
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
function useScrollRestore(
  root: RefObject<HTMLDivElement | null>,
  memory: Map<string, Remembered>,
  place: string,
  visible: boolean,
): void {
  useEffect(() => {
    const element = root.current;
    if (!visible || element === null || memory.size === 0) {
      return undefined;
    }

    const sized =
      typeof ResizeObserver === 'undefined'
        ? undefined
        : new ResizeObserver(() => {
            restore(element, memory, place);
          });
    const watch = () => {
      for (const [, scroller] of restorable(element, memory, place)) {
        for (const child of scroller.children) {
          sized?.observe(child);
        }
      }
    };

    restore(element, memory, place);
    watch();
    const observer = new MutationObserver(() => {
      restore(element, memory, place);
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
  }, [visible, root, memory, place]);
}

/** Only the visible slot owns the shared document offset. Its location subscription also covers Back and Forward within the tab. */
function useDocumentScroll(
  store: TabsStore,
  id: TabId,
  location: Location | undefined,
  visible: boolean,
  layout: Slot['layout'],
) {
  const root = useRef<HTMLDivElement>(null);
  // The view and the step of the history whose offset the region has: a view that replaces its own parameters is at another location of the same place, and stays where it is scrolled.
  const viewAt = useRef<string | undefined>(undefined);
  useLayoutEffect(() => {
    const region = root.current?.parentElement;
    if (!visible || !location || !region) {
      viewAt.current = undefined;
      return;
    }

    const keep = layout === 'document' && location.route.kind !== 'extension-view';
    const saved = keep ? keptScroll(store.getSnapshot().tabs[id]?.pageState) : undefined;
    const view =
      location.route.kind === 'extension-view'
        ? `${String(store.getSnapshot().tabs[id]?.history.index)} ${String(location.generation)} ${location.key}`
        : undefined;
    if (view === undefined || view !== viewAt.current) {
      region.scrollTop = saved?.top ?? 0;
      region.scrollLeft = saved?.left ?? 0;
    }

    viewAt.current = view;
    if (!keep) {
      return;
    }

    const onScroll = (event: Event) => {
      const state = store.getSnapshot();
      const tab = state.tabs[id];
      if (event.target === region && state.active === id && tab?.location === location) {
        store.setPageState(
          id,
          keepScroll(tab.pageState, { top: region.scrollTop, left: region.scrollLeft }),
        );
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
 * `held`: the page the tab left, still on screen. `staged`: the page the tab moved to, drawn but not shown (its effects run, so it loads), hidden from the eye, the keyboard and assistive technology, and laid out in its own layout (`layout`). `shown`: the page on screen when
 * nothing waits. Only a staged page can end the hold. Each page is told where it was drawn and whether the tab is still there (`DrawnPage`): the page the tab left keeps its own location, and is not
 * at it.
 */
function Layer({
  layer,
  drawnKey,
  id,
  location,
  layout,
  keyNow,
  renderPage,
  release,
}: PageTab &
  Pick<Slot, 'renderPage' | 'release'> & {
    readonly layer: 'held' | 'staged' | 'shown';
    /** The key the slot draws this page under. */
    readonly drawnKey: string;
    /** The layout of a page that waits; none for a page the slot lays out. */
    readonly layout?: PageLayout | undefined;
    /** The key of the page the tab is at now. */
    readonly keyNow: () => string | undefined;
  }) {
  const staged = layer === 'staged';
  const entry = usePageEntry(layer === 'shown', staged);
  useSuspendedModals(entry, layer === 'shown');
  const searchKeys = usePageSearchKeys();
  const current = useCallback(() => keyNow() === drawnKey, [keyNow, drawnKey]);
  const drawn = useMemo(() => ({ id, location, current }), [id, location, current]);
  // Changing the context when a page becomes held would render the departing page again.
  // Update the gate at commit, before any child can report settlement from a layout effect.
  const waiting = useRef(staged);
  useInsertionEffect(() => {
    waiting.current = staged;
  }, [staged]);
  const report = useCallback(() => {
    if (waiting.current) {
      release();
    }
  }, [release]);
  return (
    <div
      ref={entry}
      className={styles.layer}
      data-page-layer={layer}
      data-layout={layout}
      data-ov-inset={layout === 'pane' ? '' : undefined}
      inert={layer !== 'shown'}
      aria-hidden={staged ? true : undefined}
    >
      {/* `/` reaches only the shown layer (`shownLayer`), so a held or staged page draws no hint. */}
      <SearchShortcutProvider keys={layer === 'shown' ? searchKeys : undefined} root={entry}>
        <DrawnPageContext value={drawn}>
          <SettleContext value={report}>
            <StagedPageContext value={staged}>
              <PageSurfaceContext value={entry}>{renderPage({ id, location })}</PageSurfaceContext>
            </StagedPageContext>
          </SettleContext>
        </DrawnPageContext>
      </SearchShortcutProvider>
    </div>
  );
}

/** Visibility belongs to the slot, not its page. Switching ordinary tabs doesn't call the page renderer again. */
function PageSlot({ id, visible, layout, held, release, renderPage, pageKey }: Slot) {
  const store = useTabs();
  const location = useLocation(store, id);
  const key = location === undefined ? undefined : keyOfPage(pageKey, { id, location });
  const ordinary = location?.route.kind !== 'extension-view';
  // The host's key as the last commit had it, for a page that asks at any moment whether the tab is still at it (`DrawnPage.current`): what a page writes to its tab is held to the page the tab is at.
  const latestPageKey = useRef(pageKey);
  useLayoutEffect(() => {
    latestPageKey.current = pageKey;
  }, [pageKey]);
  const keyNow = useCallback(() => {
    const now = store.selectors.location(store.getSnapshot(), id);
    return now === undefined ? undefined : keyOfPage(latestPageKey.current, { id, location: now });
  }, [store, id]);
  // A page that is held keeps the layout it was drawn in; the page that waits is laid out in its own (`Layer`).
  const shown = held === null ? layout : held.layout;
  // The offset of the region is the offset of the page on screen: the old page does not jump while it is held.
  const root = useDocumentScroll(store, id, held?.location ?? location, visible, shown);
  // What the scrollers of each page of the tab's history were left at. The place in the history is part of it: two pages can draw scrollers that look alike (two lists), and what one was at is never put into the other, nor into the same page opened anew.
  const [memory] = useState(() => new Map<string, Remembered>());
  const step = useTabsSelector(store, (state) => state.tabs[id]?.history.index);
  const place = `${String(step)}|${key ?? ''}`;
  useScrollRestore(root, memory, place, visible && ordinary);
  // A document scrolls in the region of the page host itself. A page that was not drawn yet has no slot.
  const drawnHere = location !== undefined && key !== undefined;
  useLayoutEffect(
    () =>
      visible && shown !== 'document' && root.current !== null
        ? followOwnScrollers(root.current)
        : undefined,
    [root, shown, visible, drawnHere],
  );
  if (location === undefined || key === undefined) {
    return null;
  }

  // React hides what is not on screen: its effects are released, so a hidden page holds no timer and no subscription, its renders wait for idle time, and the browser does no layout and
  // no paint for it (`display: none`). Its state and its DOM stay, so it comes back as it was. The key is the page's own (`pageKey`, by default its place): another page, or a reload, draws it from scratch, and a page whose key did not change is given the new location.
  // The bindings that the page reads are told whether its tab is on screen (`PanelVisibility`): the host closes the view of a tab that stays in the background for 5 s, and its upstream with its last view.
  return (
    <PanelVisibility visible={visible}>
      <DraftTab value={id}>
        <Activity mode={visible ? 'visible' : 'hidden'}>
          <div
            ref={root}
            className={styles.content}
            data-layout={shown}
            data-ov-inset={shown === 'pane' ? '' : undefined}
            data-page-slot=""
            data-tab-id={id}
            data-holding={held === null ? undefined : ''}
            onScrollCapture={(event) => {
              if (
                ordinary &&
                event.target instanceof Element &&
                event.target !== event.currentTarget
              ) {
                const layer = event.target.closest(AT);
                if (layer !== null) {
                  remember(layer, event.target, memory, place);
                }
              }
            }}
          >
            {held === null ? null : (
              <Layer
                key={held.key}
                layer="held"
                drawnKey={held.key}
                id={id}
                location={held.location}
                keyNow={keyNow}
                renderPage={renderPage}
                release={release}
              />
            )}
            <Layer
              key={key}
              layer={held === null ? 'shown' : 'staged'}
              drawnKey={key}
              id={id}
              location={location}
              layout={held === null ? undefined : layout}
              keyNow={keyNow}
              renderPage={renderPage}
              release={release}
            />
          </div>
        </Activity>
      </DraftTab>
    </PanelVisibility>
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
const bare = (pages: ReactNode): ReactNode => pages;

export function PageHost({
  renderPage,
  around = bare,
  empty,
  layout,
  prefix,
  panelId,
  pageKey,
  hold,
}: PageHostProps) {
  const store = useTabs();
  const mounted = useMountedIds(store);
  const active = useActiveId(store);
  // The region is laid out for the page on screen: while the tab on screen holds the page it left, for that page.
  const shown = hold.held?.layout ?? layout;

  // With no tab on screen (`TabsState.left`) the mounted pages stay behind the empty one, with what is typed in them.
  const hosted = active !== null && mounted.length > 0;
  const emptyEntry = usePageEntry(!hosted);
  const searchKeys = usePageSearchKeys();
  return (
    <div
      id={panelId}
      className={styles.page}
      role={hosted ? 'tabpanel' : undefined}
      data-ov-scroll-region=""
      tabIndex={shown === 'pane' ? undefined : 0}
      aria-labelledby={hosted ? tabDomId(prefix, active) : undefined}
      data-shell-part="page"
      data-layout={shown}
    >
      {/* A closed tab leaves through a boundary of its own (`Staying`): the other tabs are not drawn anew for what its page throws. */}
      {around(
        <Staying
          around={around}
          items={mounted.map((id) => ({
            key: id,
            node: (
              <PageSlot
                id={id}
                visible={id === active}
                layout={layout}
                held={id === active ? hold.held : null}
                release={hold.release}
                renderPage={renderPage}
                pageKey={pageKey}
              />
            ),
          }))}
        />,
      )}
      {hosted ? null : (
        <div
          ref={emptyEntry}
          className={styles.content}
          data-layout={layout}
          data-ov-inset={layout === 'pane' ? '' : undefined}
          data-page-empty=""
        >
          <SearchShortcutProvider keys={searchKeys} root={emptyEntry}>
            {empty}
          </SearchShortcutProvider>
        </div>
      )}
    </div>
  );
}
