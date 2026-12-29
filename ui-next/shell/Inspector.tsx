import { useLayoutEffect, useRef, useState } from 'react';
import type { TabsStore } from './core/tabs';
import styles from './Inspector.module.css';
import { rememberFocus, restoreFocus, type Remembered } from './palette/focus';
import type { ShellInspector } from './registration';
import type { PageTab } from './tabs/PageHost';
import { useInspectorOpening, useInspectorPage } from './useInspectorPage';
import { useKeptFocus } from './useKeptFocus';

type InspectorProps = {
  readonly inspector: ShellInspector;
  /** The region opened by an action in the page (`useInspectorOpening`), as it mounts. Only then does it take the focus. */
  readonly opens: boolean;
};

const PAGE = '[data-shell-region="island"]';

/**
 * The right region (LH4b), drawn while the registration has an inspector and the window has room (`useInspectorRoom`): the landmark named by the registration, holding the owner's content. It is a complementary landmark of its own and the
 * content is not: the kit's `InspectorPanel` has none. Its own element takes the focus (`tabIndex` -1, and an F6 stop) when it OPENS, once: when the registration appeared by an action in the page, and the focus was in the page or nowhere. A
 * region that is drawn because another tab was shown or because the window widened leaves the focus where it is (the tab strip, a field the person is typing in). A content replaced in place moves nothing, but for a replacement that removes the
 * control that had the focus inside the region (a record with no primary command): the focus goes to the region's own element (`useKeptFocus`), so the keyboard stays in it. Escape from inside it asks the owner to close it (`useRegionKeys`); and when it
 * goes away with the focus INSIDE it, the focus returns to the element that had it when it mounted, or to the page when that is gone: only a focus that its removal displaced is given back, never one that was already somewhere else or lost.
 * It never closes itself: the owner stops registering it.
 */
function Inspector({ inspector: { label, content }, opens }: InspectorProps) {
  const element = useRef<HTMLElement>(null);
  /** Who had the focus when the region mounted, kept once: React runs the effect again in StrictMode, and by then the region may have the focus. */
  const opener = useRef<Remembered | null>(null);
  /** Whether it opened, as it mounted: it does not change for as long as the region lives, so a content that is replaced moves no focus. */
  const [opening] = useState(opens);
  // A replacement that removes the control that had the focus inside the region leaves the keyboard in it.
  useKeptFocus(element);

  // Mounting remembers the focus, and an opening takes it from the page (or from nothing: a focus on the tab strip, the sidebar or a toast is not the page's action). Going away gives it back, but only if the region held the focus as it
  // went: that is read here, in the cleanup, before React removes the element (a read after it would find the focus already lost, and a focus that was lost or placed elsewhere before the removal is not this region's to restore). The
  // gift is made once the region is out of the document, and only to a focus that is still lost then (a person who moved on keeps theirs).
  useLayoutEffect(() => {
    const aside = element.current;
    const kept = opener.current ?? rememberFocus();
    opener.current = kept;
    if (opening && kept.element?.closest(PAGE) !== null) {
      aside?.focus({ preventScroll: true });
    }

    return () => {
      if (aside?.contains(document.activeElement) === true) {
        queueMicrotask(() => {
          restoreFocus(kept);
        });
      }
    };
  }, [opening]);

  return (
    <aside
      ref={element}
      className={styles.inspector}
      data-ov-area="content"
      data-shell-region="inspector"
      data-shell-focus=""
      tabIndex={-1}
      aria-label={label}
    >
      {content}
    </aside>
  );
}

type InspectorSlotProps = {
  readonly tabs: TabsStore;
  readonly pageKey: ((tab: PageTab) => string) | undefined;
  /** The registration's, whether or not the window has room for it. */
  readonly inspector: ShellInspector | undefined;
  readonly room: boolean;
};

/**
 * Where the right region is drawn, at the end of the frame. It is a leaf that follows the tab on screen itself (`useInspectorPage`) so that the shell does not: a tab switch renders this and the region, and no page. It is there while
 * the registration has none, because it must see a registration appear to tell an opening from a region that is drawn for another reason. It keys the region by the page: another tab is another region, drawn from scratch.
 */
export function InspectorSlot({ tabs, pageKey, inspector, room }: InspectorSlotProps) {
  const page = useInspectorPage(tabs, pageKey);
  const opens = useInspectorOpening(page, inspector !== undefined, room);
  return inspector !== undefined && room ? (
    <Inspector key={page} inspector={inspector} opens={opens} />
  ) : null;
}
