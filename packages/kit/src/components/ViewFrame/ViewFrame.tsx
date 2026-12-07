import { useLayoutEffect, useRef, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import styles from './ViewFrame.module.css';

type ViewFrameBody =
  | {
    /** The strip of the view's tabs: fixed chrome, drawn under the header. Its `TabPanel` goes in `children`, which is then the scroll region. */
    readonly tabs: ReactNode;
    readonly label?: undefined;
  }
  | {
    readonly tabs?: undefined;
    /** Names the scroll region ("Settings"). The region is a labelled, focusable `region`, so a keyboard reaches its scrolling. With `tabs`, the tab panel is that stop instead. */
    readonly label: string;
  };

export type ViewFrameProps = {
  /** Fixed chrome: the page header, and any toolbar that belongs to every state of the view. It never scrolls and its layout never changes with the body. */
  readonly header?: ReactNode;
  /** The body does not scroll: its one child fills it and owns its own scrolling (a table, an editor, a log). Use it for a tab that is a virtualized collection. */
  readonly fill?: boolean | undefined;
  /** Names what the scroll region shows (the selected tab's id). When it changes the region is scrolled back to its start, so a tab never opens at the offset of the one before it. */
  readonly resetKey?: string | undefined;
  /** The scroll region: the active tab's content, or the view's content. */
  readonly children?: ReactNode;
} & ViewFrameBody & DataAttributes;

/**
 * The frame of a large view: a fixed chrome region (`header`, `tabs`) over ONE scroll region (`children`). The chrome never scrolls away, and its layout does not change when the body's
 * length does or when the tab changes: the scrollbar's lane is reserved, so no content shifts sideways either. The frame fills its parent and shrinks inside it (a pane: the host's
 * `layout: 'pane'`, or a flex column with a definite height); the min-height chain is the kit's, so a view never writes it.
 *
 * Build a large view with this, not with a scrolling page: put the title, the actions and the tabs in `header` and `tabs`, the active section in `children`. A section that is itself a
 * virtualized table sets `fill` and lets the table scroll; a section that is a document leaves `fill` off and the frame scrolls it. Never nest a second scroller around a section.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function ViewFrame({ header, tabs, label, fill, resetKey, children, ...rest }: ViewFrameProps) {
  const body = useRef<HTMLDivElement>(null);
  const shown = useRef(resetKey);
  useLayoutEffect(() => {
    if (shown.current !== resetKey) {
      shown.current = resetKey;
      body.current?.scrollTo({ top: 0, left: 0 });
    }
  }, [resetKey]);
  const focusable = tabs === undefined;
  return (
    <div {...dataAttributes(rest)} className={styles.root} data-ov-part="view-frame">
      {header === undefined ? null : <div className={styles.header} data-ov-part="view-frame-header">{header}</div>}
      {tabs === undefined ? null : <div className={styles.chrome} data-ov-part="view-frame-tabs">{tabs}</div>}
      <div
        ref={body}
        className={styles.body}
        data-ov-part="view-frame-body"
        data-ov-fill={fill === true ? '' : undefined}
        role={focusable ? 'region' : undefined}
        aria-label={focusable ? label : undefined}
        tabIndex={focusable && fill !== true ? 0 : undefined}
      >
        {children}
      </div>
    </div>
  );
}
