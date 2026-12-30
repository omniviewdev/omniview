// The row of a grouped list that names what is below it (`DataTableNest.heading`): one cell over all columns, with its box, its chevron, its name and what stands after it.
import {
  memo,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  type KeyboardEvent,
  type MouseEvent as ReactMouseEvent,
} from 'react';
import { dataAttributes } from '../../shared/dataAttributes';
import { Count } from '../Count';
import { FieldContext, type FieldContextValue } from '../FormControl/fieldContext';
import { Icon } from '../Icon';
import { Link } from '../Link';
import { menuTrigger } from '../Menu';
import { TextInput } from '../TextInput';
import styles from './DataTable.module.css';
import { tickedBelow, type Below } from './rowsBelow';
import { INDENTS } from './Row';
import type { DataTableHeading, DataTableHeadingField } from './types';

type HeadingProps<TRow> = {
  readonly row: TRow;
  readonly rowKey: string;
  readonly index: number;
  /** What the heading says of the row; the rows it holds are counted and ticked by the rest of it. */
  readonly below: Below<TRow>;
  /** The selected keys; undefined when the table has no selection, or one that cannot take many rows at once. */
  readonly selected: ReadonlySet<string> | undefined;
  /** The table has a selection column: its place is kept. */
  readonly selects: boolean;
  readonly selectLabel: string;
  readonly selectReason: string | undefined;
  readonly selectReasonId: string;
  readonly current: true | undefined;
  /** It is the chosen row of the table. */
  readonly choice: true | undefined;
  readonly span: number;
  readonly level: number;
  readonly setSize: number;
  readonly position: number;
  readonly expanded: boolean | undefined;
  readonly menu: string | undefined;
  readonly menuLabel: string | undefined;
  readonly menuKey: string;
  readonly onEditing: (key: string | undefined) => void;
};

// The table has one handler for every box: the body's.
const noop = () => undefined;

/** What follows a press, as far as the press is swallowed. */
const PRESS = ['mousedown', 'mouseup', 'click', 'auxclick', 'contextmenu'] as const;
const PRESS_ENDS = ['pointerdown', 'keydown'] as const;

/** Keeps the rest of a press that began now from everything on the page: it was for the name field. */
function swallowPress(view: Window): void {
  const stop = (event: Event) => {
    event.preventDefault();
    event.stopPropagation();
    if (event.type !== 'mousedown' && event.type !== 'mouseup') {
      end();
    }
  };

  // A press that is dragged away or loses what it began on gives no click: the next press or key is another matter.
  const end = () => {
    for (const type of PRESS) {
      view.removeEventListener(type, stop, true);
    }

    for (const type of PRESS_ENDS) {
      view.removeEventListener(type, end, true);
    }
  };

  for (const type of PRESS) {
    view.addEventListener(type, stop, true);
  }

  for (const type of PRESS_ENDS) {
    view.addEventListener(type, end, true);
  }
}

/** Writes the name in its place. The text is the caller's, and the table keeps the row mounted while this is there (`onEditing`). */
function NameField({
  field,
  rowKey,
  onEditing,
}: {
  readonly field: DataTableHeadingField;
  readonly rowKey: string;
  readonly onEditing: (key: string | undefined) => void;
}) {
  const { label, value, onChange, error, onConfirm, onCancel } = field;
  const id = useId();
  const rootRef = useRef<HTMLSpanElement>(null);
  const errorRef = useRef<HTMLSpanElement>(null);
  // What was confirmed last: a press elsewhere does not ask again for a name that was refused.
  const confirmed = useRef<string | undefined>(undefined);
  const leave = useRef(noop as () => void);
  useLayoutEffect(() => {
    leave.current = () => {
      if (confirmed.current !== value) {
        confirmed.current = value;
        onConfirm();
      }
    };
  });

  // Brings the field into view, clear of the header, and then its words: they stand below the row, over the next one.
  const show = useRef(() => {
    const root = rootRef.current!;
    const region = root.closest('[data-ov-scroll-region]')!;
    const left = region.scrollLeft;
    for (const part of [root.querySelector('input'), errorRef.current]) {
      part?.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
    }

    region.scrollLeft = left;
  });

  useLayoutEffect(() => {
    onEditing(rowKey);
    return () => {
      onEditing(undefined);
    };
  }, [onEditing, rowKey]);

  // After the layout effects of the commit: a menu that opened the field has given the focus back by then.
  useEffect(() => {
    const input = rootRef.current!.querySelector('input')!;
    input.focus();
    input.select();
  }, []);

  useEffect(() => {
    const root = rootRef.current!;
    const view = root.ownerDocument.defaultView!;
    const region = root.closest('[data-ov-scroll-region]');
    let beganInside = false;
    // On the window: what else hears a press (the place of the focus, a drag of a header) must not take this one for its own.
    const onPress = (event: Event) => {
      const { target } = event;
      if (!(target instanceof Node)) {
        return;
      }

      const inside = root.contains(target);
      if (event.type === 'pointerdown') {
        beganInside = inside;
      } else if (beganInside) {
        // Text selected by a drag out of the field: the click goes to what holds both ends of it, and is no press on that.
        beganInside = false;
        if (!inside) {
          event.preventDefault();
          event.stopPropagation();
        }

        return;
      }

      if (inside) {
        return;
      }

      // The region itself is its scrollbar.
      const swallowed = target !== region && region?.contains(target) === true;
      if (swallowed) {
        event.stopPropagation();
        if (event.type === 'click') {
          event.preventDefault();
        } else {
          swallowPress(view);
        }
      }

      leave.current();
      if (swallowed) {
        // Once the answer is drawn. A name that is still not taken says so: nothing else tells why the press did nothing.
        queueMicrotask(() => {
          if (root.isConnected) {
            root.querySelector('input')!.focus({ preventScroll: true });
            show.current();
          }
        });
      }
    };

    // Assistive technology may press with a click alone. After a pointer's press it asks nothing again.
    view.addEventListener('pointerdown', onPress, true);
    view.addEventListener('click', onPress, true);
    return () => {
      view.removeEventListener('pointerdown', onPress, true);
      view.removeEventListener('click', onPress, true);
    };
  }, []);

  useLayoutEffect(() => {
    if (error !== undefined) {
      show.current();
    }
  }, [error]);

  // The words of a refusal are no place for the focus: it stays in the field.
  const onMouseDown = (event: ReactMouseEvent) => {
    if (!(event.target instanceof HTMLInputElement)) {
      event.preventDefault();
    }
  };

  const onKeyDownCapture = (event: KeyboardEvent) => {
    // WebKit reports the key that ends a composition as 229, with the composition over.
    if (event.keyCode === 229) {
      event.stopPropagation();
    }
  };

  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key === 'Tab') {
      leave.current();
    } else if (event.key === 'Enter' || event.key === 'Escape') {
      event.stopPropagation();
    }
  };

  const context: FieldContextValue = {
    controlId: `${id}-control`,
    labelId: `${id}-label`,
    label,
    describedBy: error === undefined ? undefined : `${id}-error`,
    invalid: error !== undefined,
    warning: false,
    required: false,
    disabledReason: undefined,
    reasonShown: false,
    readOnly: false,
  };

  return (
    // eslint-disable-next-line jsx-a11y/no-static-element-interactions -- it hears the keys of the field in it
    <span
      ref={rootRef}
      className={styles.field}
      data-ov-part="heading-field"
      onMouseDown={onMouseDown}
      onKeyDownCapture={onKeyDownCapture}
      onKeyDown={onKeyDown}
    >
      <label id={context.labelId} htmlFor={context.controlId} className={styles.hidden}>
        {label}
      </label>
      <FieldContext value={context}>
        <TextInput
          value={value}
          onValueChange={onChange}
          onCommit={() => {
            confirmed.current = value;
            onConfirm();
          }}
          dirty
          onRevert={onCancel}
        />
      </FieldContext>
      {error === undefined ? null : (
        <span
          ref={errorRef}
          id={context.describedBy}
          className={styles.fieldError}
          data-ov-area="floating"
          role="alert"
        >
          {error}
        </span>
      )}
    </span>
  );
}

function Name({ heading }: { readonly heading: DataTableHeading }) {
  const { name, to, onOpen } = heading;
  return (
    <span className={styles.headingName} data-ov-part="heading-name" data-ov-clip="">
      {to !== undefined ? (
        <Link to={to}>{name}</Link>
      ) : onOpen !== undefined ? (
        <button type="button" tabIndex={0} className={styles.open} onClick={onOpen}>
          {name}
        </button>
      ) : (
        name
      )}
    </span>
  );
}

function HeadingImpl<TRow>({
  row,
  rowKey,
  index,
  below,
  selected,
  selects,
  selectLabel,
  selectReason,
  selectReasonId,
  current,
  choice,
  span,
  level,
  setSize,
  position,
  expanded,
  menu,
  menuLabel,
  menuKey,
  onEditing,
}: HeadingProps<TRow>) {
  const heading = below.heading(row)!;
  const ticked = selected === undefined ? undefined : tickedBelow(row, rowKey, below, selected);
  return (
    <tr
      className={styles.row}
      aria-rowindex={index + 2}
      data-ov-index={index}
      data-ov-chosen={choice ? '' : current ? 'quiet' : undefined}
      aria-current={current === true ? 'true' : undefined}
      tabIndex={-1}
      data-ov-nest=""
      data-ov-heading=""
      aria-level={level}
      aria-setsize={setSize}
      aria-posinset={position}
      aria-expanded={expanded}
      {...dataAttributes(menu === undefined ? {} : menuTrigger(menu, menuKey, 'context'))}
      data-ov-menu-label={menuLabel}
    >
      <td
        role="gridcell"
        className={styles.cell}
        data-ov-kind="heading"
        colSpan={span}
        aria-colspan={span}
      >
        <div
          className={styles.across}
          data-ov-selects={selects ? '' : undefined}
          data-ov-field={heading.field === undefined ? undefined : ''}
        >
          {selects ? (
            <span className={styles.boxPlace} data-ov-box-place="">
              {ticked === undefined ? null : (
                <input
                  ref={(element) => {
                    // The mixed state is a property of the element, not an attribute.
                    if (element !== null) {
                      element.indeterminate = ticked === 'mixed';
                    }
                  }}
                  type="checkbox"
                  tabIndex={0}
                  className={styles.check}
                  checked={ticked === true}
                  onChange={noop}
                  onClick={
                    selectReason === undefined
                      ? undefined
                      : (event) => {
                          // The browser puts back both what the press flipped: the checked state and the dash.
                          event.preventDefault();
                        }
                  }
                  aria-label={selectLabel}
                  aria-disabled={selectReason === undefined ? undefined : 'true'}
                  aria-describedby={selectReason === undefined ? undefined : selectReasonId}
                  data-ov-tip={selectReason}
                  data-ov-select=""
                />
              )}
            </span>
          ) : null}
          <div className={styles.nest}>
            {level > 1 ? (
              <span
                className={styles.indent}
                data-ov-part="indent"
                style={{ '--_depth': Math.min(level - 1, INDENTS) }}
                aria-hidden="true"
              />
            ) : null}
            <span
              className={styles.disclosure}
              data-ov-toggle={expanded === undefined ? undefined : ''}
              aria-hidden="true"
            >
              {expanded === undefined ? null : <Icon name="chevron-right" size={12} />}
            </span>
            <div className={styles.said}>
              {heading.picture}
              {heading.field === undefined ? (
                <Name heading={heading} />
              ) : (
                <NameField field={heading.field} rowKey={rowKey} onEditing={onEditing} />
              )}
              {heading.count === undefined ? null : heading.countLabel === undefined ? (
                <Count value={heading.count} />
              ) : (
                <span className={styles.count}>
                  <span aria-hidden="true">
                    <Count value={heading.count} />
                  </span>
                  <span className={styles.hidden}>{heading.countLabel}</span>
                </span>
              )}
              {heading.text === undefined ? null : (
                <span className={styles.headingText} data-ov-part="heading-text" data-ov-clip="">
                  {heading.text}
                </span>
              )}
            </div>
          </div>
          {heading.commands === undefined &&
          (menu === undefined || menuLabel === undefined) ? null : (
            <div className={styles.commands}>
              {heading.commands}
              {menu === undefined || menuLabel === undefined ? null : (
                <button
                  type="button"
                  tabIndex={0}
                  className={styles.menu}
                  aria-label={menuLabel}
                  data-ov-tip="Actions"
                  {...menuTrigger(menu, menuKey)}
                >
                  <Icon name="ellipsis" />
                </button>
              )}
            </div>
          )}
        </div>
      </td>
    </tr>
  );
}

/** One mounted heading. It renders again when its row, its place, the selection or `heading` changes: a scroll renders none that is mounted. */
export const Heading = memo(HeadingImpl) as typeof HeadingImpl;
