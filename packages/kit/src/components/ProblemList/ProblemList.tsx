import { memo } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import hidden from '../../shared/visuallyHidden.module.css';
import { SEVERITY_PRESENTATION } from '../../signals/severity';
import { Icon } from '../Icon';
import { MiddleEllipsis } from '../MiddleEllipsis';
import styles from './ProblemList.module.css';

/**
 * How serious a problem is: an `error` keeps the thing from working, a `warning` needs a look and nothing is broken, an `info` is said and asks for nothing. They are the steps of the severity scale (`SEVERITIES`) of the same
 * names, drawn with the glyph and the word the scale gives them. A list of problems has no trace and no debug (a problem is not a log line), and a fatal failure is a problem of severity `error`: the caller maps it, as the SDK's
 * severity package sets out.
 */
export type ProblemSeverity = 'error' | 'warning' | 'info';

/** One problem: what is wrong, where, and who said so. */
export type ProblemListItem = {
  /** Names the problem among the others, stably: the row is kept by it, so a problem that is still there keeps its row (and its text selection) when the list is read again. */
  readonly id: string;
  readonly severity: ProblemSeverity;
  /** What is wrong, in the words of the tool that found it. Plain text: it wraps, it is never cut, and it can be selected. */
  readonly message: string;
  /** Where it is: a path with its line and column (`src/main.go:12:3`). A path that does not fit gives way at its start, so the file and the place stay. Absent or empty: the problem names no place. */
  readonly location?: string | undefined;
  /** Who found it, a tool (`compiler`). Absent or empty: not said. */
  readonly source?: string | undefined;
};

export type ProblemListProps = {
  /** Names the list ("Problems of orders-api"). */
  readonly label: string;
  /** In the order to read them: the list never sorts. A list with none draws nothing; what to say about no problems is the caller's. */
  readonly problems: readonly ProblemListItem[];
} & DataAttributes;

/** A list of more problems than this lets the browser skip the layout and paint of the rows that are far off screen. */
const LONG = 50;

type RowProps = Omit<ProblemListItem, 'id'>;

/** Every prop is a string, so a row that is read again with the same problem is not drawn again. */
const Row = memo(function Row({ severity, message, location, source }: RowProps) {
  const where = location === undefined || location === '' ? undefined : location;
  const by = source === undefined || source === '' ? undefined : source;
  // The severity in words, for assistive technology: the glyph is never what says it (design 13 S1).
  const look = SEVERITY_PRESENTATION[severity];
  return (
    <li className={styles.row} data-ov-part="problem" data-ov-severity={severity}>
      <span className={styles.glyph} data-ov-part="severity">
        <Icon name={look.glyph} />
        <span className={hidden.root}>{`${look.word}: `}</span>
      </span>
      <div className={styles.text} data-ov-part="text">
        <span className={styles.message} data-ov-part="message" data-ov-selectable="">
          {message}
        </span>
        {where === undefined && by === undefined ? null : (
          <div className={styles.where} data-ov-part="where">
            {where === undefined ? null : (
              <span className={styles.location} data-ov-part="location" data-ov-selectable="">
                <MiddleEllipsis path>{where}</MiddleEllipsis>
              </span>
            )}
            {by === undefined ? null : (
              <span className={styles.source} data-ov-part="source">
                {by}
              </span>
            )}
          </div>
        )}
      </div>
    </li>
  );
});

/**
 * The problems a tool found in one thing, one row each: the glyph of the severity, what is wrong in the tool's own words (it wraps, it is never cut, and it can be
 * selected), and under it, muted, where it is (a path with its line and column in the code face, which gives way at its start when it does not fit) and who found it. The
 * rows are text: the list has no tab stop, no button and no selection, and the caller keeps what to do about a problem. The severity is said in words to assistive
 * technology, never by the glyph alone. The list is a native `ul` named by `label`, in the order given; a row is kept by its `id` and is not drawn again while its own
 * problem is the same text, so a list read again after every build costs the rows that differ. A list of more than 50 problems lets the browser skip the rows far off screen.
 * With no problems it draws nothing. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Tables & lists
 * @icon bug
 */
export function ProblemList({ label, problems, ...rest }: ProblemListProps) {
  if (problems.length === 0) {
    return null;
  }

  return (
    <ul
      {...dataAttributes(rest)}
      className={styles.root}
      role="list"
      aria-label={label}
      data-ov-part="problem-list"
      data-ov-long={problems.length > LONG ? 'true' : undefined}
    >
      {problems.map((problem) => (
        <Row
          key={problem.id}
          severity={problem.severity}
          message={problem.message}
          location={problem.location}
          source={problem.source}
        />
      ))}
    </ul>
  );
}
