import { useEffect, useLayoutEffect, useRef, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import styles from './ViewFrame.module.css';

export type ViewFrameProps = {
  /** Names the scroll region ("Item content"): it is a labelled `region`, so a reader finds it and a host can keep where it is scrolled. Give it a name of its own, not the tablist's. */
  readonly label: string;
  /** Fixed chrome: the page header, and any toolbar that belongs to every state of the view. It never scrolls and its layout never changes with the body. */
  readonly header?: ReactNode;
  /** The body does not scroll: its one child fills it and owns its own scrolling (a table, an editor, a log). Use it for a tab that is a virtualized collection. */
  readonly fill?: boolean | undefined;
  /** The strip of the view's tabs: fixed chrome, drawn under the header. Its `TabPanel` goes in `children`, which is then the scroll region, and the panel (not the region) is the keyboard's stop. */
  readonly tabs?: ReactNode;
  /** Names what the scroll region shows (the selected tab's id). When it changes the region is scrolled back to its start, so a tab never opens at the offset of the one before it; a host that remembers scroll offsets keeps one for each. */
  readonly resetKey?: string | undefined;
  /**
   * The frame brings its own 12 px inline inset, on the chrome and inside the scroll region, and expects a parent with none (the host's pane drops its own while it holds a bleeding frame): the scrollbar, an
   * overlay on some platforms, then sits at the parent's edge and never over the content.
   */
  readonly bleed?: boolean | undefined;
  /** The scroll region: the active tab's content, or the view's content. */
  readonly children?: ReactNode;
} & DataAttributes;

/**
 * The frame of a large view: a fixed chrome region (`header`, `tabs`) over ONE scroll region (`children`). The chrome never scrolls away, and its layout does not change when the body's length does or when the
 * tab changes. While the body is scrolled a 1 px rule shows under the chrome (its space is always there, transparent at the top, so nothing moves). The frame fills its parent and shrinks inside it (a pane:
 * the host's `layout: 'pane'`, or a flex column with a definite height); the min-height chain is the kit's, so a view never writes it. On platforms with classic scrollbars the lane is reserved
 * (`scrollbar-gutter`); where the scrollbar is an overlay, `bleed` puts it at the parent's edge.
 *
 * Build a large view with this, not with a scrolling page: put the title, the actions and the tabs in `header` and `tabs`, the active section in `children`. A section that is itself a
 * virtualized table sets `fill` and lets the table scroll; a section that is a document leaves `fill` off and the frame scrolls it. Never nest a second scroller around a section.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function ViewFrame({ header, tabs, label, fill, bleed, resetKey, children, ...rest }: ViewFrameProps) {
  const body = useRef<HTMLDivElement>(null);
  const chrome = useRef<HTMLDivElement>(null);
  const sentinel = useRef<HTMLDivElement>(null);
  const shown = useRef(resetKey);
  useLayoutEffect(() => {
    if (shown.current !== resetKey) {
      shown.current = resetKey;
      if (body.current !== null) {
        body.current.scrollTop = 0;
        body.current.scrollLeft = 0;
      }
    }
  }, [resetKey]);

  // The edge under the chrome follows a sentinel at the start of the body: when it leaves the body's view the body is scrolled. An observer, not a scroll listener, so a scroll costs nothing here.
  // The attribute is written on the chrome's element and not through state, so no render happens for it.
  const scrolls = fill !== true;
  useEffect(() => {
    const root = body.current;
    const target = sentinel.current;
    const edge = chrome.current;
    // Without an IntersectionObserver (a test) there is no edge.
    if (!scrolls || root === null || target === null || edge === null || typeof IntersectionObserver === 'undefined') {
      return undefined;
    }

    const observer = new IntersectionObserver((entries) => {
      const last = entries[entries.length - 1];
      if (last !== undefined) {
        edge.toggleAttribute('data-ov-scrolled', !last.isIntersecting);
      }
    }, { root });
    observer.observe(target);
    return () => {
      observer.disconnect();
      edge.removeAttribute('data-ov-scrolled');
    };
  }, [scrolls]);

  const focusable = tabs === undefined;
  return (
    <div {...dataAttributes(rest)} className={styles.root} data-ov-part="view-frame" data-ov-bleed={bleed === true ? '' : undefined}>
      {header === undefined && tabs === undefined ? null : (
        <div ref={chrome} className={styles.chrome} data-ov-part="view-frame-chrome">
          {header === undefined ? null : <div className={styles.header} data-ov-part="view-frame-header">{header}</div>}
          {tabs === undefined ? null : <div className={styles.tabs} data-ov-part="view-frame-tabs">{tabs}</div>}
        </div>
      )}
      <div
        ref={body}
        className={styles.body}
        data-ov-part="view-frame-body"
        data-ov-fill={fill === true ? '' : undefined}
        data-ov-bleed={bleed === true ? '' : undefined}
        data-ov-view={resetKey}
        role="region"
        aria-label={label}
        tabIndex={focusable && fill !== true ? 0 : undefined}
      >
        {scrolls ? <div ref={sentinel} className={styles.sentinel} aria-hidden="true" data-ov-part="view-frame-sentinel" /> : null}
        {children}
      </div>
    </div>
  );
}
