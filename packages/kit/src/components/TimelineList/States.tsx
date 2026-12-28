// What a list says when it has no rows to draw, and the footer that says how many it has. Each state is its own thing with its own words: an
// empty list is never the answer to a read that failed, that was partial or that saw nothing.
import type { ReactNode } from 'react';
import { Badge } from '../Badge';
import { Button } from '../Button';
import { EmptyState } from '../EmptyState';
import type { IconName } from '../Icon';
import { Notice } from '../Notice';
import reveal from '../../shared/reveal.module.css';
import styles from './TimelineList.module.css';
import type { HistoryAction, HistoryEmptyReason } from './types';
import { DETAILS, GAPS, RETRY, failedTitle, loadingName, type Nouns } from './words';

/** The widths of the bars of the skeleton: a fixed set, so that it is the same placeholder every time. */
const BARS = [78, 62, 70, 54] as const;

/**
 * The first read of the rows: four rows of static bars (no shimmer) in a busy status named for what loads. It appears 250 ms after it mounts,
 * so a read that is fast never flashes one (the stylesheet does it; at once under reduced motion). Nothing is announced: the footer's count
 * is the one announcement, and it comes when the rows do.
 */
export function LoadingBody({ nouns }: { readonly nouns: Nouns }) {
  return (
    <div
      className={`${styles.skeleton} ${reveal.reveal}`}
      role="status"
      aria-busy="true"
      aria-label={loadingName(nouns)}
      data-ov-part="loading"
    >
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

/** No rows, and why: the reason picks the glyph and `data-ov-why`, so that the three never look alike, and the title says it in a few words. The caller's sentence is optional, and a surface that carries no prose leaves it out. A polite status: it answers a query. */
export function EmptyBody({
  why,
  title,
  text,
  action,
}: {
  readonly why: HistoryEmptyReason;
  readonly title: string;
  readonly text: string | undefined;
  readonly action: HistoryAction | undefined;
}) {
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
      <EmptyState icon="circle-minus" title="Nothing to show" />
    </div>
  );
}

/** A read failed: one notice with its title and a way to try again, an alert because it appears after something the person asked for. What went wrong, when the caller says it, is behind a Details button: the notice stays one line until it is opened. */
export function FailedBody({
  nouns,
  message,
  onRetry,
}: {
  readonly nouns: Nouns;
  readonly message: string | undefined;
  readonly onRetry: () => void;
}) {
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
        details={message === undefined ? undefined : { label: DETAILS, text: message }}
      />
    </div>
  );
}

type FooterProps = {
  /** The count, in the footer's own words: `11 changes`, `500 of 1,204+ changes`. */
  readonly text: string;
  /** The list holds part of what exists: the count is a warning. */
  readonly partial: boolean;
  /** How many gaps the rows hold, as a mark with a number after the count; 0 draws none. The caller gives it when the day headers do not carry the counts (a list of one day). */
  readonly gaps: number;
  /** The caller's words at the end: `Window: Dec 4`. */
  readonly note: string | undefined;
  /** Buttons after the note: `Load more`, the caller's advice. */
  readonly actions: ReactNode;
};

/**
 * The line under the list: how many rows it shows and how many exist at least, with the gaps in them as a mark and a number when the headers do not say them, then what the caller adds and what the person can do. The
 * count is a polite status, so it is announced when it changes; the mark and the buttons are not part of it.
 */
export function Footer({ text, partial, gaps, note, actions }: FooterProps) {
  const hasEnd = (note !== undefined && note !== '') || actions !== null;
  const count = (
    <span
      className={styles.count}
      role="status"
      data-ov-tone={partial ? 'warning' : undefined}
      data-ov-part="count"
    >
      {text}
    </span>
  );
  return (
    <div className={styles.footer} data-ov-part="footer">
      {gaps === 0 ? (
        count
      ) : (
        <span className={styles.counts}>
          {count}
          <Badge
            icon="eye-off"
            count={gaps}
            tone="warning"
            label={GAPS.label}
            description={GAPS.description}
          />
        </span>
      )}
      {hasEnd ? (
        <span className={styles.footerEnd}>
          {note === undefined || note === '' ? null : <span className={styles.note}>{note}</span>}
          {actions}
        </span>
      ) : null}
    </div>
  );
}
