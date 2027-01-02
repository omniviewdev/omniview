import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import hidden from '../../shared/visuallyHidden.module.css';
import { Icon } from '../Icon';
import { KeyValue } from '../KeyValue';
import styles from './FieldChanges.module.css';

export type FieldChange = {
  /** Names the line among the others, stably. Default: the label. */
  readonly id?: string | undefined;
  readonly label: string;
  /** What it is now; several values are one to a line. Left out for a thing that is being made. An empty text or list is a value that holds nothing, and reads "none". */
  readonly before?: string | readonly string[] | undefined;
  /** What it will be. Left out for a thing that is being removed. */
  readonly after?: string | readonly string[] | undefined;
  /** The values are identifiers or code: the code face. */
  readonly mono?: boolean | undefined;
};

export type FieldChangesProps = {
  /** Names the lines ("What changes"). */
  readonly label: string;
  readonly rows: readonly FieldChange[];
} & DataAttributes;

function Side({
  side,
  value,
  mono,
}: {
  readonly side: 'before' | 'after';
  readonly value: string | readonly string[];
  readonly mono: boolean | undefined;
}) {
  const text = typeof value === 'string' ? value : value.join('\n');
  return (
    <span
      className={text === '' ? styles.none : styles.value}
      data-ov-part={side}
      data-ov-mono={mono === true && text !== '' ? '' : undefined}
    >
      {text === '' ? 'none' : text}
    </span>
  );
}

function Change({ before, after, mono }: Omit<FieldChange, 'id' | 'label'>) {
  if (before === undefined && after === undefined) {
    return <span className={styles.none}>none</span>;
  }

  const both = before !== undefined && after !== undefined;
  return (
    <span className={styles.change} data-ov-both={both ? '' : undefined}>
      {before === undefined ? null : (
        <>
          <span className={hidden.root}>was </span>
          <Side side="before" value={before} mono={mono} />
        </>
      )}
      {both ? (
        <>
          <span className={hidden.root}>, </span>
          <Icon name="arrow-right" size={16} />
        </>
      ) : null}
      {after === undefined ? null : (
        <>
          <span className={hidden.root}>will be </span>
          <Side side="after" value={after} mono={mono} />
        </>
      )}
    </span>
  );
}

/**
 * What a change does, a line for each thing it changes, for the review before it is sent: what it is now, struck, an arrow and what it will be; or, for a thing that is made or removed, what it says alone. Several values stand
 * one to a line and a long one wraps anywhere: nothing is cut in a review. A screen reader hears "was X, will be Y". For one value inside a line of text use `ValueChange`; to compare two whole records use `DiffView`. Props are
 * closed: no `className`, no `style`; `data-*` passes through.
 * @category Tables & lists
 * @icon arrow-right
 */
export function FieldChanges({ label, rows, ...rest }: FieldChangesProps) {
  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      role="group"
      aria-label={label}
      data-ov-part="field-changes"
    >
      <KeyValue
        labelWidth={160}
        rows={rows.map((row) => ({
          id: row.id,
          label: row.label,
          value: <Change before={row.before} after={row.after} mono={row.mono} />,
        }))}
      />
    </div>
  );
}
