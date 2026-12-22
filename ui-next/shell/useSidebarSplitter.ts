import { useEffect, useLayoutEffect, useState, type RefObject } from 'react';
import { SIDEBAR_COLLAPSED, resolveWidth, sidebarCollapses, sidebarLimits, widthKey, type PanelStore, type SidebarLayout } from './core/panel';
import { createSplitter, type Splitter, type SplitterModel } from './splitter';

/** The width the sidebar is drawn at in a window this wide: its column when collapsed, else what the user chose within the window's limits. */
export const sidebarWidth = (sidebar: SidebarLayout, viewport: number): number => (sidebar.collapsed ? SIDEBAR_COLLAPSED : resolveWidth(sidebar.width, viewport));

/**
 * The sidebar's width as the shell's splitter sees it: its inline end, sized against the window's width (`viewport`, read once per gesture). A drag below the collapse line snaps to the column as it
 * goes, and its release collapses the sidebar; a drag out of the column snaps to the minimum once it crosses the line, and its release expands it. A key on a collapsed separator expands it: the right
 * arrow at the width it had, End at the most, Enter at the default.
 */
export function sidebarSplitterModel(store: PanelStore, viewport: () => number = () => window.innerWidth): SplitterModel {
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

      const answer = widthKey(resolveWidth(sidebar.width, width), width, key, shift);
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

/** The splitter of the sidebar's inline end, for as long as the sidebar is mounted; the inline width a drag wrote is handed back once React has drawn the committed layout (as `panel/useSplitter.ts`). */
export function useSidebarSplitter(element: RefObject<HTMLElement | null>, store: PanelStore, layout: SidebarLayout): Splitter {
  const [splitter] = useState(() => createSplitter({ axis: 'x', grow: 1, target: () => element.current, model: sidebarSplitterModel(store) }));

  useLayoutEffect(() => {
    splitter.release();
  }, [splitter, layout]);

  useEffect(
    () => () => {
      splitter.dispose();
    },
    [splitter],
  );

  return splitter;
}
