import { Icon, Popover } from '@omniviewdev/kit';
import { Suspense, lazy, useLayoutEffect, useState, type RefObject } from 'react';
import type { TabId } from '../core/tabs';
import { useTabs } from './context';
import { useTabIds } from './hooks';
import styles from './AllTabs.module.css';

// The list and its rows are loaded when it is first opened.
const List = lazy(async () => import('./AllTabsList'));

/** Whether some face of the strip is out of view. Read again when the strip's room changes and when its tabs do. */
function useOverflow(scroller: RefObject<HTMLElement | null>, ids: readonly TabId[]): boolean {
  const [overflows, setOverflows] = useState(false);
  useLayoutEffect(() => {
    const element = scroller.current;
    if (element === null) {
      return undefined;
    }

    const read = () => {
      setOverflows(element.scrollWidth > element.clientWidth + 1);
    };

    read();
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const resize = new ResizeObserver(read);
    resize.observe(element);
    return () => {
      resize.disconnect();
    };
  }, [scroller, ids]);
  return overflows;
}

/**
 * The list of all tabs (ch16 S49), behind a button at the end of the strip while some face is out of view. Its place is held whether or not the button is in it, so nothing moves when it comes.
 */
export function AllTabs({ scroller }: { readonly scroller: RefObject<HTMLElement | null> }) {
  const store = useTabs();
  const overflows = useOverflow(scroller, useTabIds(store));
  const [open, setOpen] = useState(false);
  return (
    <span className={styles.seat}>
      {overflows || open ? (
        <Popover label="All tabs" face={<Icon name="chevron-down" />} iconOnly width="wide" align="end" open={open} onOpenChange={setOpen}>
          <Suspense fallback={null}>
            <List onDone={() => {
              setOpen(false);
            }} />
          </Suspense>
        </Popover>
      ) : null}
    </span>
  );
}
