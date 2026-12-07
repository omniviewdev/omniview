// What a list says when it has no rows to draw, and the footer that says how many it has. Each state is its own thing with its own words: an
// empty list is never the answer to a read that failed, that was partial or that saw nothing.
import type { ReactNode } from 'react';
import { Button } from '../Button';
import { EmptyState } from '../EmptyState';
import type { IconName } from '../Icon';
import { Notice } from '../Notice';
import styles from './TimelineList.module.css';
import type { HistoryAction, HistoryEmptyReason } from './types';
import { RETRY, failedTitle, loadingName, type Nouns } from './words';

/** The widths of the bars of the skeleton: a fixed set, so that it is the same placeholder every time. */
const BARS = [78, 62, 70, 54] as const;

/**
 * The first read of the rows: four rows of static bars (no shimmer) in a busy status named for what loads. It appears 250 ms after it mounts,
 * so a read that is fast never flashes one (the stylesheet does it; at once under reduced motion). Nothing is announced: the footer's count
 * is the one announcement, and it comes when the rows do.
 */
export function LoadingBody({ nouns }: { readonly nouns: Nouns }) {
  return (
    <div className={styles.skeleton} role="status" aria-busy="true" aria-label={loadingName(nouns)} data-ov-part="loading">
      {BARS.map((width, row) => (
        <div key={row} className={styles.skeletonRow}>
          <span className={styles.skeletonTime}>
            <span className={styles.bar} />
          </span>
          <span />
          <span className={styles.bar} style={{ '--_w': `${String(width)}%` }} />
        </div>
      ))}
    </div>
  );
}

const EMPTY_GLYPH: Readonly<Record<HistoryEmptyReason, IconName>> = {
  /** The window was seen from end to end and held no change: a check. */
  observed: 'circle-check',
  /** Part or all of the window was not seen: an eye that is shut. */
  'not-observed': 'eye-off',
  /** The window starts before the history does. */
  'before-start': 'history',
};

/** No rows, and why, in the caller's words. The reason picks the glyph and `data-ov-why`, so that the three never look alike. A polite status: it answers a query. */
export function EmptyBody({ why, title, text, action }: { readonly why: HistoryEmptyReason; readonly title: string; readonly text: string; readonly action: HistoryAction | undefined }) {
  return (
    <div className={styles.state} role="status" data-ov-part="empty" data-ov-why={why}>
      <EmptyState icon={EMPTY_GLYPH[why]} title={title} hint={text} action={action} />
    </div>
  );
}

/** A ready list that has no row at all: it says so, and claims nothing about why, since the caller said nothing (an empty answer to a query is the `empty` state). */
export function NothingBody() {
  return (
    <div className={styles.state} role="status" data-ov-part="nothing">
      <EmptyState icon="circle-minus" title="Nothing to show" hint="This list has no rows." />
    </div>
  );
}

/** A read failed: one notice, with what went wrong and a way to try again. It is an alert, because it appears after something the person asked for. */
export function FailedBody({ nouns, message, onRetry }: { readonly nouns: Nouns; readonly message: string; readonly onRetry: () => void }) {
  return (
    <div className={styles.failure} data-ov-part="failed">
      <Notice
        tone="error"
        live="alert"
        title={failedTitle(nouns)}
        actions={
          <Button variant="secondary" size="compact" icon="refresh" onClick={onRetry}>
            {RETRY}
          </Button>
        }
      >
        {message}
      </Notice>
    </div>
  );
}

type FooterProps = {
  /** The count, in the footer's own words: `Showing 11 of 11 changes`. */
  readonly text: string;
  /** The list holds part of what exists: the count is a warning. */
  readonly partial: boolean;
  /** The caller's words at the end: `Window: Dec 4`. */
  readonly note: string | undefined;
  /** Buttons after the note: `Load more`, the caller's advice. */
  readonly actions: ReactNode;
};

/**
 * The line under the list: how many rows it shows and how many exist at least, then what the caller adds and what the person can do. The count is a polite
 * status, so it is announced when it changes; the buttons are not part of it.
 */
export function Footer({ text, partial, note, actions }: FooterProps) {
  const hasEnd = (note !== undefined && note !== '') || actions !== null;
  return (
    <div className={styles.footer} data-ov-part="footer">
      <span className={styles.count} role="status" data-ov-tone={partial ? 'warning' : undefined} data-ov-part="count">
        {text}
      </span>
      {hasEnd ? (
        <span className={styles.footerEnd}>
          {note === undefined || note === '' ? null : <span className={styles.note}>{note}</span>}
          {actions}
        </span>
      ) : null}
    </div>
  );
}
