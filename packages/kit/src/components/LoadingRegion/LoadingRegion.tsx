import type { ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import bars from '../../shared/placeholder.module.css';
import styles from './LoadingRegion.module.css';

/**
 * Where the data of a region is:
 *
 * - `loading`: nothing to show yet. The placeholder stands where the content will be.
 * - `refreshing`: the content of an earlier read is on screen and a newer one is on its way. The content stays, marked busy.
 * - `ready`: the content.
 */
export type LoadingRegionState = 'loading' | 'refreshing' | 'ready';

export type LoadingRegionProps = {
  /** What the region holds, as its accessible name ("Containers"): the busy status says "Loading Containers". */
  readonly label: string;
  readonly state: LoadingRegionState;
  /** The lines of the default placeholder: static bars, one per line, 12 px apart. Five when absent. Ignored with a `placeholder`. */
  readonly lines?: number | undefined;
  /**
   * The placeholder of a region whose content has a shape of its own (a header and rows, cards): it holds the layout of the content, so that nothing around the region moves when the
   * content arrives. Static; the region adds the delay and the busy status.
   */
  readonly placeholder?: ReactNode;
  /** The content. It is not drawn while the state is `loading`. */
  readonly children?: ReactNode;
} & DataAttributes;

const barWidth = (line: number) => 40 + ((line * 37 + 7 * 53) % 51);

/**
 * A region whose content is read from somewhere that takes time. It keeps its place in the layout in every state: the first load draws a static placeholder where the content will be,
 * after 250 ms so that a fast read never flashes one (at once under reduced motion); a later load keeps the content of the earlier read on screen and marks it busy; a ready region is its
 * content and nothing else. The chrome around the region (header, search, commands) is the caller's and is never inside it: only what waits for data is. Props are closed: no `className`,
 * no `style`; `data-*` passes through.
 */
export function LoadingRegion({ label, state, lines = 5, placeholder, children, ...rest }: LoadingRegionProps) {
  if (state === 'loading') {
    return (
      <div {...dataAttributes(rest)} className={styles.root} data-ov-state="loading" role="status" aria-busy="true" aria-label={`Loading ${label}`}>
        {placeholder ?? Array.from({ length: Math.max(1, Math.floor(lines)) }, (_, line) => (
          <span key={line} className={bars.bar} data-ov-line="" style={{ '--_w': `${String(barWidth(line))}%` }} />
        ))}
      </div>
    );
  }

  return (
    <div {...dataAttributes(rest)} className={styles.root} data-ov-state={state} aria-busy={state === 'refreshing' ? 'true' : undefined}>
      {children}
    </div>
  );
}
