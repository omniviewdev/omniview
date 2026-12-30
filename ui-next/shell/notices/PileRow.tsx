import { Chip, compactAge, Icon, tip, useAge } from '@omniviewdev/kit';
import { SourceName } from '../activity/SourceName';
import type { RecordView } from '../core/notices';
import { timeOf } from './centreList';
import { tipAge } from './centreWords';
import styles from './Centre.module.css';
import { glyphOf, SEVERITY_WORD } from './words';

export type PileRowProps = {
  readonly id: string;
  readonly records: readonly [RecordView, ...RecordView[]];
  readonly isOpen: boolean;
  readonly onToggle: (id: string) => void;
};

/** Many messages of one plugin in one line, which says the newest and opens to all of them. It is no record: to see it reads nothing. */
export function PileRow({ id, records, isOpen, onToggle }: PileRowProps) {
  const [newest] = records;
  const at = timeOf(newest);
  const label = useAge(at, compactAge);
  const stamp = useAge(at, tipAge);
  return (
    <article
      className={styles.row}
      data-notices-part="row"
      data-notices-id={id}
      data-severity={newest.severity}
      data-unread={records.some(({ unread }) => unread) ? '' : undefined}
    >
      <button
        type="button"
        className={styles.toggle}
        data-notices-part="rowToggle"
        aria-expanded={isOpen}
        onClick={() => {
          onToggle(id);
        }}
      >
        <span className={styles.glyph} data-notices-part="rowGlyph" aria-hidden="true">
          <Icon name={glyphOf(newest).name} />
        </span>
        <span className={styles.column}>
          <span className={styles.title} data-notices-part="rowTitle" dir="auto">
            <span className={styles.hidden}>{`${SEVERITY_WORD[newest.severity]}: `}</span>
            {newest.title}
          </span>
          <span className={styles.message} data-notices-part="rowText" dir="auto">
            {newest.from === undefined ? null : <SourceName source={newest.from} />}{' '}
            <Chip size="small" tone="muted">{`×${records.length.toLocaleString('en-US')}`}</Chip>{' '}
            <span>{newest.text}</span>
          </span>
        </span>
        <span className={styles.meta}>
          <time
            className={styles.time}
            data-notices-part="rowTime"
            dateTime={new Date(at).toISOString()}
            {...tip(stamp)}
          >
            {label}
          </time>
          <span
            className={styles.unread}
            data-notices-part="rowDot"
            data-tone={
              newest.severity === 'error'
                ? 'error'
                : newest.severity === 'warning'
                  ? 'warning'
                  : 'info'
            }
          >
            {records.some(({ unread }) => unread) ? (
              <span className={styles.hidden}>Unread</span>
            ) : null}
          </span>
        </span>
        <span className={styles.chevron}>
          <Icon name={isOpen ? 'chevron-down' : 'chevron-right'} />
        </span>
      </button>
    </article>
  );
}
