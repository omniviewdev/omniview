import { Button } from '../Button';
import type { FormAction } from '../FormActions';
import { Icon } from '../Icon';
import { StatusGlyph } from '../Status/StatusGlyph';
import reveal from '../../shared/reveal.module.css';
import styles from './DataView.module.css';

/** The rows of a first-load skeleton: the mock's eight static rows under a head row (core.js `H.skeleton`, 13 ES2). */
const SKELETON_ROWS = 8;

/**
 * The width of one bar, in percent: the mock's own formula, so a skeleton is the same placeholder every time (a static one, never a
 * shimmer): 40 plus a deterministic 0 to 50 from the row and the column.
 */
const barWidth = (row: number, column: number) => 40 + ((row * 37 + column * 53) % 51);

/**
 * The first load of a collection (plan 1.4): the final column count as a head row and eight rows of bars, in a busy status named for what
 * loads. It appears 250 ms after it mounts, so a read that is fast never flashes one (at once under reduced motion; the stylesheet does it).
 */
export function LoadingBody({
  label,
  columns,
}: {
  readonly label: string;
  readonly columns: number;
}) {
  return (
    <div
      className={`${styles.skeleton} ${reveal.reveal}`}
      role="status"
      aria-busy="true"
      aria-label={`Loading ${label}`}
    >
      {Array.from({ length: SKELETON_ROWS + 1 }, (_, row) => (
        <div
          key={row}
          className={styles.skeletonRow}
          data-ov-skeleton-row=""
          data-ov-head={row === 0 ? '' : undefined}
          style={{ '--_cols': columns }}
        >
          {Array.from({ length: columns }, (__, column) => (
            <span
              key={column}
              style={{ '--_w': `${String(barWidth(row, row === 0 ? column + 7 : column))}%` }}
            />
          ))}
        </div>
      ))}
    </div>
  );
}

/** The blocks of a first-load skeleton of cards: eight, as the table's eight rows, with the three bars of the mock's `skeleton__card` in each. */
const SKELETON_CARDS = 8;
const SKELETON_CARD_BARS = 3;

/**
 * The first load of a collection shown as cards: blocks in the card grid's columns, each holding the bars of a title, a line and a fact. Like the table's
 * skeleton it is a static placeholder in a busy status named for what loads, and it appears 250 ms after it mounts.
 */
export function CardsLoadingBody({ label }: { readonly label: string }) {
  return (
    <div
      className={`${styles.skeleton} ${reveal.reveal}`}
      role="status"
      aria-busy="true"
      aria-label={`Loading ${label}`}
    >
      <div className={styles.skeletonCards}>
        {Array.from({ length: SKELETON_CARDS }, (_, card) => (
          <div key={card} className={styles.skeletonCard} data-ov-skeleton-card="">
            {Array.from({ length: SKELETON_CARD_BARS }, (__, bar) => (
              <span key={bar} style={{ '--_w': `${String(barWidth(card, bar))}%` }} />
            ))}
          </div>
        ))}
      </div>
    </div>
  );
}

function BodyAction({ action }: { readonly action: FormAction }) {
  return (
    <Button
      icon={action.icon}
      busy={action.busy}
      disabledReason={action.disabledReason}
      onClick={action.onSelect}
    >
      {action.label}
    </Button>
  );
}

/**
 * The one line when there is nothing to list ("No Items", "No Items match"), with an optional hint and the one action that leads out of it: under the table's header, or alone for cards. It is a
 * polite status: it appears in answer to a search. The command that clears a search is the toolbar's (plan E9), not this line's. `busy`: what fills it is under way, and the glyph is that of progress.
 */
export function EmptyBody({
  title,
  hint,
  action,
  busy = false,
}: {
  readonly title: string;
  readonly hint?: string | undefined;
  readonly action?: FormAction | undefined;
  readonly busy?: boolean | undefined;
}) {
  return (
    <div className={styles.empty} role="status">
      {busy ? <StatusGlyph role="progress" motion="auto" /> : <Icon name="search-x" />}
      <b>{title}</b>
      {hint === undefined ? null : <span>{hint}</span>}
      {action === undefined ? null : <BodyAction action={action} />}
    </div>
  );
}

/**
 * A failure that leaves no rows: one alert explaining what failed and why, with one recovery action.
 * This defaults to Retry when there is a way to try again (plan 1.4; 15 5.8, 17 K18, K24).
 */
export function ErrorBody({
  title,
  message,
  onRetry,
  action,
}: {
  readonly title: string;
  readonly message?: string | undefined;
  readonly onRetry?: (() => void) | undefined;
  readonly action?: FormAction | undefined;
}) {
  const recovery =
    action ?? (onRetry === undefined ? undefined : { label: 'Retry', onSelect: onRetry });
  return (
    <div className={styles.failure}>
      <div className={styles.notice} role="alert">
        <Icon name="status-error" />
        <div className={styles.noticeBody}>
          <b>{title}</b>
          {message === undefined ? null : (
            <>
              <br />
              {message}
            </>
          )}
        </div>
        {recovery === undefined ? null : (
          <div className={styles.noticeAction}>
            <BodyAction action={recovery} />
          </div>
        )}
      </div>
    </div>
  );
}
