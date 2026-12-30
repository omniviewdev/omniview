import { useLayoutEffect, useRef, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { uniqueKeys } from '../../shared/uniqueKeys';
import { MiddleEllipsis } from '../MiddleEllipsis';
import { MissingValue } from '../MissingValue';
import styles from './KeyValue.module.css';

export type KeyValueRow = {
  /**
   * Names the row among the others, stably: what its subtree, and the focus in it, are kept by when the rows before it come and go. Default: the label (a list's labels are product nouns and
   * unique; a second row with the same name is told apart by its place among the rows of that name). Give an id where a row keeps its place in the list while its label changes.
   */
  readonly id?: string | undefined;
  readonly label: string;
  /** Drawn as given (text, a Status, a Link, a MiddleEllipsis). Absent, null or an empty string: the missing value's dash (`MissingValue`, named "No <label lower case>"). */
  readonly value?: ReactNode;
  /** The value is code, or is compared letter by letter (a command, an expression, a hash, an ARN): the code face. A name, a number, an address, a port and a version are words. */
  readonly code?: boolean | undefined;
  /** @deprecated Since 0.39 nothing is drawn for it: a name, a number, an address and a version are text. Say `code` for a command, an expression or a hash. */
  readonly mono?: boolean | undefined;
  /** Spans every column of a many-column list. */
  readonly wide?: boolean | undefined;
};

export type KeyValueProps = {
  readonly rows: readonly KeyValueRow[];
  /** Pairs per row: 1 (default), 2 or 3. */
  readonly columns?: 1 | 2 | 3 | undefined;
  /** The label track: 96, 130 (default) or 160 px. */
  readonly labelWidth?: 96 | 130 | 160 | undefined;
} & DataAttributes;

/** A text of this many characters is drawn in two halves when it is cut (`MiddleEllipsis`); a shorter one is cut at its end, if at all. */
const LONG = 13;

const cutShort = (element: Element): boolean => element.scrollWidth > element.clientWidth + 1;

/**
 * Gives each value of one line that is cut its whole text as a tip, on the link or button it holds or else on itself, which then takes a tab stop; takes both away where nothing is cut any more. A value that holds a stored secret is left
 * alone: its text goes into no attribute.
 */
function reachCutValues(root: HTMLElement): void {
  for (const value of root.querySelectorAll<HTMLElement>('[data-ov-line]')) {
    const control = value.querySelector<HTMLElement>('a[href], button');
    const target = control ?? value;
    const cut =
      value.querySelector('[data-ov-sensitive]') === null &&
      [value, ...value.querySelectorAll('[data-ov-clip]')].some(cutShort);
    if (cut) {
      target.dataset.ovCut = '';
      target.dataset.ovTip = value.textContent;
      if (control === null) {
        value.tabIndex = 0;
      }
    } else if (target.dataset.ovCut !== undefined) {
      delete target.dataset.ovCut;
      delete target.dataset.ovTip;
      if (control === null) {
        value.removeAttribute('tabindex');
      }
    }
  }
}

function content({ label, value, code }: KeyValueRow, line: boolean): ReactNode {
  if (value === undefined || value === null || value === '') {
    return <MissingValue name={`No ${label.toLowerCase()}`} />;
  }

  // A text of one line keeps its end, which tells it from its siblings.
  const shown =
    line && typeof value === 'string' && value.length >= LONG && !value.includes('\n') ? (
      <MiddleEllipsis>{value}</MiddleEllipsis>
    ) : (
      value
    );
  return code === true ? <span className={styles.code}>{shown}</span> : shown;
}

/**
 * A list of facts: a label and its value, in rows 24 px high (the mock's key-value list, design 12 KV1). The list is a native `dl` of
 * `div > dt + dd`; the label track is 96, 130 or 160 px and the value starts 16 px after it; with 2 or 3 columns the pairs flow
 * across, 24 px apart. The columns step down with the part's own width, not the window's: 3 become 2 below 900 px, 2 become 1 below
 * 640 px. A missing value is the dash of `MissingValue`, named for what is missing. A value is drawn as given, so a `Status`, a `Link`
 * or a `MiddleEllipsis` fits. While there are two columns or more, a value that is not `wide` is one line, so that a longer
 * value moves nothing: a text is cut in the middle, and a value that is cut can be read whole from the keyboard (its link, or else the value itself, takes the tip and a tab stop). In one column every value wraps, and the part has no tab
 * stop of its own. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Tables & lists
 * @icon braces
 */
export function KeyValue({ rows, columns = 1, labelWidth = 130, ...rest }: KeyValueProps) {
  const root = useRef<HTMLDivElement>(null);
  const many = columns > 1;
  // After every draw, as a value may have changed, and whenever the part's width does.
  useLayoutEffect(() => {
    const element = root.current;
    if (element === null || !many) {
      return undefined;
    }

    reachCutValues(element);
    if (typeof ResizeObserver === 'undefined') {
      return undefined;
    }

    const resize = new ResizeObserver(() => {
      reachCutValues(element);
    });
    resize.observe(element);
    return () => {
      resize.disconnect();
    };
  });

  if (rows.length === 0) {
    return null;
  }

  const keyOf = uniqueKeys();
  return (
    <div
      {...dataAttributes(rest)}
      ref={root}
      className={styles.root}
      data-ov-part="key-value"
      data-ov-columns={columns}
      data-ov-label-width={labelWidth}
    >
      <dl className={styles.list}>
        {rows.map((row) => {
          const line = many && row.wide !== true;
          return (
            <div
              key={keyOf(row.id ?? row.label)}
              className={styles.row}
              data-ov-part="row"
              data-ov-wide={row.wide === true ? 'true' : undefined}
            >
              <dt className={styles.label} data-ov-part="label">
                {row.label}
              </dt>
              <dd
                className={styles.value}
                data-ov-part="value"
                data-ov-selectable
                data-ov-line={line ? '' : undefined}
                data-ov-clip={line ? '' : undefined}
              >
                {content(row, line)}
              </dd>
            </div>
          );
        })}
      </dl>
    </div>
  );
}
