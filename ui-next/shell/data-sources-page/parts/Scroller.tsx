import { useLayoutEffect, useRef, type ReactNode } from 'react';
import type { PageStore } from '../state';

/** A part of the page that scrolls, and stands where it was left: `at` names what it shows, the same in every layout. */
export function Scroller({
  store,
  at,
  className,
  scrolls,
  children,
}: {
  readonly store: PageStore;
  readonly at: string;
  readonly className: string | undefined;
  /** What it is at the edges of its view (`data-ov-scrolls`, the kit's base styles). */
  readonly scrolls?: 'pane' | 'body' | 'rows' | undefined;
  readonly children: ReactNode;
}) {
  const root = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    root.current!.scrollTop = store.scrolls.get(at) ?? 0;
  }, [store, at]);
  return (
    <div
      ref={root}
      className={className}
      data-kept-scroll=""
      data-ov-scrolls={scrolls}
      onScroll={(event) => {
        store.scrolls.set(at, event.currentTarget.scrollTop);
      }}
    >
      {children}
    </div>
  );
}
