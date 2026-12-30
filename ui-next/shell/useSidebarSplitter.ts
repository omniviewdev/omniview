import { useEffect, useLayoutEffect, useState, type RefObject } from 'react';
import { flushSync } from 'react-dom';
import {
  SIDEBAR_COLLAPSED,
  resolveWidth,
  sidebarCollapses,
  sidebarLimits,
  widthKey,
  type PanelStore,
  type SidebarLayout,
} from './core/panel';
import { systemLane } from './scrollLane';
import { createSplitter, type Splitter, type SplitterModel } from '@omniviewdev/kit/splitter';

/** The width the sidebar is drawn at in a window this wide: its column when collapsed, else what the user chose within the window's limits. */
export const sidebarWidth = (sidebar: SidebarLayout, viewport: number): number =>
  sidebar.collapsed ? SIDEBAR_COLLAPSED : resolveWidth(sidebar.width, viewport, systemLane());

/**
 * The sidebar's width as the shell's splitter sees it: its inline end, sized against the window's width (`viewport`, read once per gesture). A drag below the collapse line snaps to the column as it
 * goes, and its release collapses the sidebar; a drag out of the column snaps to the minimum once it is past the line (by the splitter's band), and its release expands it. A key on a collapsed separator expands it: the right
 * arrow at the width it had, End at the most, Enter at the default.
 */
export function sidebarSplitterModel(
  store: PanelStore,
  viewport: () => number = () => window.innerWidth,
): SplitterModel {
  return {
    measure: () => {
      const width = viewport();
      return { size: sidebarWidth(store.getSnapshot().sidebar, width), ...sidebarLimits(width) };
    },
    collapses: sidebarCollapses,
    collapsedSize: SIDEBAR_COLLAPSED,
    commit: (change) => store.resizeSidebar(change).status === 'done',
    key: (key, shift) => {
      const width = viewport();
      const { sidebar } = store.getSnapshot();
      if (sidebar.collapsed) {
        if (shift) {
          return false;
        }

        switch (key) {
          case 'ArrowRight':
            store.toggleSidebar();
            return true;
          case 'End':
            store.resizeSidebar({ size: sidebarLimits(width).max });
            return true;
          case 'Enter':
            store.resetSidebar();
            return true;
          default:
            return false;
        }
      }

      const answer = widthKey(resolveWidth(sidebar.width, width, systemLane()), width, key, shift);
      if (answer === undefined) {
        return false;
      }

      if ('reset' in answer) {
        store.resetSidebar();
      } else {
        store.resizeSidebar({ size: answer.size });
      }

      return true;
    },
    reset: () => {
      store.resetSidebar();
    },
  };
}

/** What scrolls in either form of the sidebar: the expanded one's tree, the collapsed one's column. */
const SCROLLER = '[role="tree"], [data-shell-part="sidebarColumn"]';

/**
 * The splitter of the sidebar's inline end, for as long as the sidebar is mounted, and the form to draw: the layout's, or while a drag has crossed the collapse line, the drag's (held here only: nothing is
 * saved mid-drag). The inline width a drag wrote and the drag's form are handed back together, once React has drawn the committed layout (as `panel/useSplitter.ts`). Each form is mounted anew when the
 * drag brings it back, so the scroll of the one it leaves (the tree's or the column's) is kept until then, for the length of the drag. `previewing`: the form is a drag's.
 */
export function useSidebarSplitter(
  element: RefObject<HTMLElement | null>,
  store: PanelStore,
  layout: SidebarLayout,
): { readonly splitter: Splitter; readonly collapsed: boolean; readonly previewing: boolean } {
  const [preview, setPreview] = useState<boolean | null>(null);
  /** The scroll offsets of each form a drag has left (a sidebar with more trees has one for each), by whether it is the collapsed one. */
  const [scrolled] = useState(() => new Map<boolean, readonly number[]>());
  const [splitter] = useState(() =>
    createSplitter({
      axis: 'x',
      grow: 1,
      target: () => element.current,
      model: sidebarSplitterModel(store),
      onPreview: (next) => {
        if (next === null) {
          setPreview(null);
          return;
        }

        scrolled.set(
          !next,
          [...(element.current?.querySelectorAll<HTMLElement>(SCROLLER) ?? [])].map(
            (scroller) => scroller.scrollTop,
          ),
        );

        // Told from an animation frame: drawn now, or that frame shows the old form at the new width.
        flushSync(() => {
          setPreview(next);
        });
      },
    }),
  );
  const collapsed = preview ?? layout.collapsed;

  useLayoutEffect(() => {
    splitter.release();
  }, [splitter, layout]);

  useLayoutEffect(() => {
    const tops = scrolled.get(collapsed);
    if (tops !== undefined) {
      element.current?.querySelectorAll<HTMLElement>(SCROLLER).forEach((scroller, at) => {
        scroller.scrollTop = tops[at] ?? 0;
      });
      // Given back once: what is scrolled from here on is the user's.
      scrolled.delete(collapsed);
    }

    if (preview === null) {
      scrolled.clear();
    }
  }, [element, scrolled, preview, collapsed]);

  useEffect(
    () => () => {
      splitter.dispose();
    },
    [splitter],
  );

  return { splitter, collapsed, previewing: preview !== null };
}
