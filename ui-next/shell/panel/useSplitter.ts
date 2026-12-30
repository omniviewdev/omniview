import { useEffect, useLayoutEffect, useState, type RefObject } from 'react';
import { collapses, heightKey, limitsOf, resolveHeight, type PanelStore } from '../core/panel';
import { createSplitter, type Splitter, type SplitterModel } from '@omniviewdev/kit/splitter';
import { leaveHandle } from './focus';
import { usePanel } from './context';

/** The panel's height as the shell's splitter sees it: its top edge, sized against the window's height (`viewport`, read once per gesture). */
export function panelSplitterModel(
  store: PanelStore,
  viewport: () => number = () => window.innerHeight,
): SplitterModel {
  return {
    measure: () => {
      const height = viewport();
      return { size: resolveHeight(store.getSnapshot().height, height), ...limitsOf(height) };
    },
    collapses,
    commit: (change) => store.resize(change).status === 'done',
    key: (key, shift) => {
      const height = viewport();
      const answer = heightKey(
        resolveHeight(store.getSnapshot().height, height),
        height,
        key,
        shift,
      );
      if (answer === undefined) {
        return false;
      }

      if ('reset' in answer) {
        store.resetHeight();
      } else {
        store.resize({ size: answer.size });
      }

      return true;
    },
    reset: () => {
      store.resetHeight();
    },
  };
}

/**
 * The splitter of the panel's top edge: the shell's splitter (`@omniviewdev/kit/splitter`) for as long as the panel is mounted, and the one hand-back it needs React for: once the committed size is drawn, the
 * inline size the drag wrote is removed and the stylesheet's rule (`--_size`, else the default) is the size again. It runs in a layout effect, in the commit that draws the new size, so the
 * panel never shows the old size between the two.
 */
export function useSplitter(
  panel: RefObject<HTMLElement | null>,
  height: number | null,
  open: boolean,
): Splitter {
  const { store } = usePanel();
  const [splitter] = useState(() =>
    createSplitter({
      axis: 'y',
      grow: -1,
      target: () => panel.current,
      model: panelSplitterModel(store),
      onCollapse: leaveHandle,
    }),
  );

  useLayoutEffect(() => {
    splitter.release();
  }, [splitter, height, open]);

  useEffect(
    () => () => {
      splitter.dispose();
    },
    [splitter],
  );

  return splitter;
}
