import { useId, useRef, useState, type ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { IdentityRef } from '../../shared/identityRef';
import { uniqueKeys } from '../../shared/uniqueKeys';
import { Avatar } from '../Avatar';
import { Link, useShut, type LinkedRowLinkTarget, type LinkTarget } from '../Link/Link';
import { PopoverPanel } from '../Popover/Popover';
import { RovingGroup } from '../RovingGroup';
import { tip } from '../TooltipHost';
import styles from './ListRows.module.css';

type ListRowCells = {
  readonly id: string;
  /** The first line. */
  readonly title: ReactNode;
  /** A second, muted line. One of only white space draws nothing and keeps the line's room: the title stands in the middle of the two lines, level with what stands beside it. */
  readonly detail?: ReactNode;
  /** The trailing muted value (an age, a count). */
  readonly meta?: ReactNode;
  /** A glyph before the text (a `Status` symbol, an `Icon`). */
  readonly icon?: ReactNode;
  /** The connection the row names: its tile stands in place of `icon`. */
  readonly identity?: IdentityRef | undefined;
  /**
   * Controls after the row: up to two `IconButton`s or `Button`s of size `row`. Each is its own Tab stop and a sibling of the row's own
   * control, never inside it: using one never activates the row. A row without `aside` leaves the column empty.
   */
  readonly aside?: ReactNode;
  /** The plain-text tooltip of the whole row. */
  readonly tip?: string | undefined;
  /** The thing the row names is gone: its title is struck and dimmed, so a list of what was and what is is told apart without a word. The caller still names why in `tip` or a `Badge` in `meta`. */
  readonly removed?: boolean | undefined;
};

/** What a row opens beside it: a panel named by `label` that holds `content`. */
export type ListRowPanel = { readonly label: string; readonly content: ReactNode };

/** A row is text, or one control: a button (`onActivate`, or `panel`) or a link (`to`). Only one of them. */
export type ListRow = ListRowCells &
  (
    | { readonly onActivate?: undefined; readonly to?: undefined; readonly panel?: undefined }
    | {
        /**
         * The row is a button that opens a panel beside it, over the page: what the row has no room for, so that the row stays its lines whatever it holds. The panel is a `dialog`: the focus goes into it, Escape and a press elsewhere close it.
         * What it holds is drawn only while it is open and follows the row.
         */
        readonly panel: ListRowPanel;
        readonly onActivate?: undefined;
        readonly to?: undefined;
      }
    | {
        /** The row is a button: the whole of its cells is one control, a Tab stop. */
        readonly onActivate: () => void;
        readonly to?: undefined;
        readonly panel?: undefined;
        /** The row's state as a toggle (`aria-pressed`) and its selected fill. Absent, the row is a plain command. */
        readonly selected?: boolean | undefined;
        /** Why the row cannot be activated. It stays focusable with `aria-disabled`, does nothing, and has this as its description. */
        readonly disabledReason?: string | undefined;
      }
    | {
        /** The row is a link to a destination in the host, or to a row that the host named by a handle (`linked`): a native anchor (needs a `LinkProvider`). The anchor is the title, with a `detail` that is a string, and its press covers the row: a control in another cell stands beside the anchor and takes its own press. The title holds no control, and the tip of what stands in `meta` and is no control does not show: say it in the row's `tip`. Where the host opens nothing for it the row is text, with a mark beside its title where it says why, and without a destination it is text. */
        readonly to: LinkTarget | LinkedRowLinkTarget | undefined;
        readonly onActivate?: undefined;
        readonly panel?: undefined;
      }
  );

export type ListRowsProps = {
  /** Names the list ("Recent warnings"). */
  readonly label: string;
  readonly rows: readonly ListRow[];
} & DataAttributes;

/** A node that draws something: not absent, null, false or an empty string. */
const drawn = (node: ReactNode) =>
  node !== undefined && node !== null && node !== false && node !== '';

/** What stands before a row's text. */
const iconOf = (row: ListRow): ReactNode =>
  row.identity === undefined ? row.icon : <Avatar identity={row.identity} size={16} />;

/**
 * A list of rows that are text (the mock's `H.listrows` of `H.listrow`, as the Recent warnings card draws them): an optional glyph, a title
 * over an optional muted detail line, each clipped to one line with an ellipsis, and an optional trailing muted value. The rows share their
 * columns: a glyph, a meta, an aside or none is the same width in every row, so each cell starts at the same x in each row, and a row is 24 px
 * at the least (22 px compact) and as tall as its lines. A row is text unless it is given `onActivate` (a button) or `to` (a link): then it
 * is one control and one Tab stop, and the `aside` controls that follow it are siblings, each its own Tab stop. A link in a title of a
 * text row is the caller's. The list is a native `ul` named by `label`. A list whose rows open panels is one Tab stop (a `RovingGroup`): Up and Down move between its rows. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Tables & lists
 * @icon list
 */
export function ListRows({ label, rows, ...rest }: ListRowsProps) {
  if (rows.length === 0) {
    return null;
  }

  const keyOf = uniqueKeys();
  const list = (
    <ul
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-chooser=""
      role="list"
      aria-label={label}
      data-ov-part="list-rows"
      data-ov-area="list"
      data-ov-icon={rows.some((row) => drawn(iconOf(row))) ? 'true' : undefined}
      data-ov-meta={rows.some((row) => drawn(row.meta)) ? 'true' : undefined}
      data-ov-aside={rows.some((row) => drawn(row.aside)) ? 'true' : undefined}
    >
      {rows.map((row) => (
        <Item key={keyOf(row.id)} row={row} />
      ))}
    </ul>
  );

  // Rows with panels are one Tab stop with the arrows inside: a long list of them is not a long walk.
  return rows.some((row) => row.panel !== undefined) ? (
    <RovingGroup label={label} kind="column">
      {list}
    </RovingGroup>
  ) : (
    list
  );
}

function Item({ row }: { readonly row: ListRow }) {
  // Of the row's one description or of its panel: a row has only one of the two.
  const reasonId = useId();
  const [open, setOpen] = useState(false);
  const trigger = useRef<HTMLButtonElement>(null);
  const shut = useShut(row.to);
  // The words of a row that is a link are the link. What may hold a control of its own stands beside it, never in it.
  const worded = typeof row.detail === 'string';
  const room = typeof row.detail === 'string' && row.detail !== '' && row.detail.trim() === '';
  const detail =
    drawn(row.detail) && !room ? (
      <div className={styles.detail} data-ov-part="detail" data-ov-clip="">
        {row.detail}
      </div>
    ) : null;
  const lines = (
    <>
      <div className={styles.title} data-ov-part="title" data-ov-clip="">
        {shut && row.to !== undefined ? <Link to={row.to}>{row.title}</Link> : row.title}
      </div>
      {worded ? detail : null}
    </>
  );
  const icon = iconOf(row);
  const cells = (
    <>
      {drawn(icon) ? (
        <span className={styles.icon} data-ov-part="icon">
          {icon}
        </span>
      ) : null}
      <div className={styles.text} data-ov-part="text" data-ov-room={room ? '' : undefined}>
        {row.to === undefined || shut ? (
          lines
        ) : (
          <Link to={row.to} data-ov-stretch="">
            {lines}
          </Link>
        )}
        {worded ? null : detail}
      </div>
      {drawn(row.meta) ? (
        <span className={styles.meta} data-ov-part="meta">
          {row.meta}
        </span>
      ) : null}
    </>
  );

  let body: ReactNode = cells;
  if (row.to !== undefined && !shut) {
    body = <div data-ov-action="link">{cells}</div>;
  } else if (row.panel !== undefined) {
    // The row's tip is the control's, so that it is not said over the panel, which is a child of the row.
    body = (
      <>
        <button
          {...dataAttributes(tip(row.tip))}
          ref={trigger}
          type="button"
          data-ov-action="panel"
          aria-haspopup="dialog"
          aria-expanded={open}
          onClick={() => {
            setOpen(!open);
          }}
        >
          {cells}
        </button>
        {open ? (
          <PopoverPanel
            id={reasonId}
            label={row.panel.label}
            anchor={trigger}
            width={360}
            align="start"
            onClose={(back) => {
              if (back) {
                trigger.current?.focus({ preventScroll: true });
              }

              setOpen(false);
            }}
          >
            {row.panel.content}
          </PopoverPanel>
        ) : null}
      </>
    );
  } else if (row.onActivate !== undefined) {
    const reason =
      row.disabledReason !== undefined && row.disabledReason.trim() !== ''
        ? row.disabledReason
        : undefined;
    const activate = row.onActivate;
    body = (
      <button
        type="button"
        tabIndex={0}
        data-ov-action="button"
        aria-pressed={row.selected}
        data-ov-chosen={row.selected === true ? '' : undefined}
        aria-disabled={reason === undefined ? undefined : 'true'}
        aria-describedby={reason === undefined ? undefined : reasonId}
        onClick={() => {
          if (reason === undefined) {
            activate();
          }
        }}
      >
        {cells}
        {reason === undefined ? null : (
          <span id={reasonId} hidden>
            {reason}
          </span>
        )}
      </button>
    );
  }

  return (
    <li
      {...dataAttributes(tip(row.panel === undefined ? row.tip : undefined))}
      data-ov-tip-covers={row.to !== undefined && !shut ? '' : undefined}
      className={styles.row}
      data-ov-part="list-row"
      data-ov-removed={row.removed === true ? 'true' : undefined}
    >
      {body}
      {drawn(row.aside) ? (
        <div className={styles.aside} data-ov-part="aside">
          {row.aside}
        </div>
      ) : null}
    </li>
  );
}
