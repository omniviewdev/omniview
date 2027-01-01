import { useEffect, useLayoutEffect, useRef, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Seat, Seated, useFrameSeats } from '../PageHeader/line';
import line from '../PageHeader/line.module.css';
import { useTabsUnder } from '../PageHeader/tabsUnder';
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
  /** Names what the scroll region shows (the selected tab's id). The frame keeps one offset for each: a view it has not shown opens at its start, and one it has shown opens where it was left, so a tab never opens at the offset of the one before it. A host that remembers scroll offsets finds the view in `data-ov-view`. */
  readonly resetKey?: string | undefined;
  /** The scroll region: the active tab's content, or the view's content. */
  readonly children?: ReactNode;
} & DataAttributes;

/**
 * The frame of a large view: a fixed chrome region (`header`, `tabs`) over ONE scroll region (`children`). The chrome never scrolls away, and its layout does not change when the body's length does or when the
 * tab changes. While the body is scrolled a 1 px rule shows at the chrome's bottom edge (drawn over its own air, so nothing moves). The frame fills its parent and shrinks inside it (a pane:
 * the host's `layout: 'pane'`, or a flex column with a definite height); the min-height chain is the kit's, so a view never writes it. The frame owns its 12 px inline inset and
 * the lane of the scrollbar lies within the right one, so the chrome, a body that scrolls, one that does not and one that is filled all end at one edge, as far from the right as they begin from the left. The parent adds no inline inset (the host's `frame` layout).
 * The header has 12 px under it, or 2 when a strip follows: the strip's own 6 px of air make the 8 px between the header's last line and the faces.
 * The frame alone owns the space between the chrome and the body and under the body: under a strip the content stands 8 px below it, filling or scrolling, and under the body there are 12 px. A view adds no outer inset of its own.
 *
 * Build a large view with this, not with a scrolling page: put the title, the actions and the tabs in `header` and `tabs`, the active section in `children`. A section that is itself a
 * virtualized table sets `fill` and lets the table scroll; a section that is a document leaves `fill` off and the frame scrolls it. Never nest a second scroller around a section.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Page structure
 */
export function ViewFrame({
  header,
  tabs,
  label,
  fill,
  resetKey,
  children,
  ...rest
}: ViewFrameProps) {
  const body = useRef<HTMLDivElement>(null);
  const chrome = useRef<HTMLDivElement>(null);
  const sentinel = useRef<HTMLDivElement>(null);
  const shown = useRef(resetKey);
  // Where each view was left: written as the body scrolls (a ref, so no render), read when the view comes back.
  const left = useRef(new Map<string, { top: number; left: number }>());
  useLayoutEffect(() => {
    if (shown.current !== resetKey) {
      shown.current = resetKey;
      const at = resetKey === undefined ? undefined : left.current.get(resetKey);
      const element = body.current;
      if (element !== null) {
        element.scrollTop = at?.top ?? 0;
        element.scrollLeft = at?.left ?? 0;
        // The view's content can arrive after the view (a section that renders later): the offset is put back once the body can reach it, unless the person has scrolled in the meantime.
        if (
          at !== undefined &&
          at.top > 0 &&
          element.scrollTop < at.top &&
          typeof ResizeObserver !== 'undefined'
        ) {
          let put = element.scrollTop;
          const sized = new ResizeObserver(() => {
            if (element.scrollTop !== put) {
              sized.disconnect();
              return;
            }

            element.scrollTop = at.top;
            put = element.scrollTop;
            if (put >= at.top) {
              sized.disconnect();
            }
          });
          const watch = () => {
            for (const child of element.children) {
              sized.observe(child);
            }
          };

          watch();
          const changed = new MutationObserver(watch);
          changed.observe(element, { childList: true });
          const stop = setTimeout(() => {
            sized.disconnect();
            changed.disconnect();
          }, 5000);
          return () => {
            clearTimeout(stop);
            sized.disconnect();
            changed.disconnect();
          };
        }
      }
    }

    return undefined;
  }, [resetKey]);

  // The edge under the chrome follows a sentinel at the start of the body: when it leaves the body's view the body is scrolled. An observer, not a scroll listener, so a scroll costs nothing here.
  // The attribute is written on the chrome's element and not through state, so no render happens for it.
  const scrolls = fill !== true;
  const hasChrome = header !== undefined || tabs !== undefined;
  useEffect(() => {
    const root = body.current;
    const target = sentinel.current;
    const edge = chrome.current;
    // Without an IntersectionObserver (a test) there is no edge.
    if (
      !scrolls ||
      root === null ||
      target === null ||
      edge === null ||
      typeof IntersectionObserver === 'undefined'
    ) {
      return undefined;
    }

    const observer = new IntersectionObserver(
      (entries) => {
        const last = entries[entries.length - 1];
        if (last !== undefined) {
          edge.toggleAttribute('data-ov-scrolled', !last.isIntersecting);
        }
      },
      { root },
    );
    observer.observe(target);
    return () => {
      observer.disconnect();
      edge.removeAttribute('data-ov-scrolled');
    };
  }, [scrolls, hasChrome]);

  const { seats, held } = useFrameSeats(true);
  useTabsUnder(held ? seats?.at.end : undefined);
  const focusable = tabs === undefined;
  const strip =
    tabs === undefined ? null : (
      <div className={styles.tabs} data-ov-part="view-frame-tabs">
        {tabs}
      </div>
    );
  const frame = (
    <div {...dataAttributes(rest)} className={styles.root} data-ov-part="view-frame">
      {!hasChrome ? null : (
        <div
          ref={chrome}
          className={styles.chrome}
          data-ov-part="view-frame-chrome"
          data-ov-tabs={tabs === undefined ? undefined : ''}
          data-ov-line={held ? '' : undefined}
        >
          {header === undefined ? null : (
            <div className={styles.header} data-ov-part="view-frame-header">
              {header}
            </div>
          )}
          {seats === null ? (
            strip
          ) : (
            <>
              <div
                className={held ? line.line : undefined}
                data-ov-part={held ? 'page-line' : undefined}
              >
                <Seat seats={seats} name="start" />
                {strip}
                <Seat seats={seats} name="facts" />
                <Seat seats={seats} name="end" />
              </div>
              <Seat seats={seats} name="lead" />
            </>
          )}
        </div>
      )}
      <div
        ref={body}
        className={styles.body}
        data-ov-part="view-frame-body"
        data-ov-fill={fill === true ? '' : undefined}
        data-ov-inset={fill === true ? '' : undefined}
        data-ov-scrolls={fill === true ? undefined : 'pane'}
        data-ov-view={resetKey}
        role="region"
        aria-label={label}
        data-ov-scroll-region=""
        tabIndex={focusable && fill !== true ? 0 : undefined}
        onScroll={(event) => {
          // A body with nothing to scroll (the view's content has not arrived, or the view was just shown) holds no offset: its start is not where the person left the view.
          if (
            shown.current !== undefined &&
            !(
              event.currentTarget.clientHeight > 0 &&
              event.currentTarget.scrollHeight <= event.currentTarget.clientHeight
            )
          ) {
            left.current.set(shown.current, {
              top: event.currentTarget.scrollTop,
              left: event.currentTarget.scrollLeft,
            });
          }
        }}
      >
        {scrolls ? (
          <div
            ref={sentinel}
            className={styles.sentinel}
            aria-hidden="true"
            data-ov-part="view-frame-sentinel"
          />
        ) : null}
        {children}
      </div>
    </div>
  );
  return seats === null ? (
    frame
  ) : (
    <Seated seats={seats} offered={header !== undefined}>
      {frame}
    </Seated>
  );
}
