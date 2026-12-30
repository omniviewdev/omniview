import type { ReactNode } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataTableLayout } from '../DataTable';
import { Icon } from '../Icon';
import { Popover } from '../Popover';
import { ChooserPanel } from './ChooserPanel';
import styles from './ChooserPanel.module.css';
import type { ColumnChooserColumn } from './columnChoices';

export type ColumnChooserProps = {
  /** Names the trigger and the panel ("Columns"). */
  readonly label: string;
  /** The columns the table declares, those the person hid included: the table's own `columns` are this list. */
  readonly columns: readonly ColumnChooserColumn[];
  /** What the person chose, as the table reads it (`DataTable.layout`). Absent: nothing is chosen, and every column has the default its declaration gives. */
  readonly layout?: DataTableLayout | undefined;
  /** The person showed, hid or moved a column, or reset the choice: the whole next layout, with the widths it holds untouched. The chooser keeps no layout of its own: what is drawn is what `layout` says. */
  readonly onLayoutChange: (next: DataTableLayout) => void;
  /**
   * Columns the table does not declare yet, that the caller finds only when asked (the keys the rows hold): called once each time the panel opens, never while it is closed, and listed beside `columns` (under their `group`) as columns
   * that are not drawn until the person shows them. Showing one says a layout that names it, and the caller declares the column in answer; the ones `columns` declares already are not listed twice.
   */
  readonly available?: (() => readonly ColumnChooserColumn[]) | undefined;
  /** What to call a column the person has chosen that is not declared now (`ChooserPanel`). */
  readonly missing?: ((id: string) => string | undefined) | undefined;
  /** Why the person cannot change the columns now ("Column choices are loading"). The trigger is a Tab stop and the panel opens, but every box, move and reset is unavailable with this as its description, nothing is said to `onLayoutChange`, and the panel prints it. */
  readonly disabledReason?: string | undefined;
  /** The trigger is the square icon command of a column of tools (a panel's vertical toolbar), named by `label`, where the default is the labelled button of a toolbar lane. Say what it is in a tooltip with the `data-*` the trigger takes. */
  readonly iconOnly?: boolean | undefined;
  /** A further section of the panel, under the columns: a list of the caller's own that is chosen in the same place (`ChooserPanel`). */
  readonly below?: ReactNode;
} & DataAttributes;

/**
 * The Columns command of a table: a button that opens a panel listing every column the table declares, each with a box that shows or hides it (a column the person cannot hide has no box and says "Required"), in the order the table
 * keeps them. A column moves by drag, or by Alt with Up or Down on its row; the identity column and what is declared before it stay in front, and the row's commands (the trailing column) are not listed. With more than 12 columns a search
 * field narrows the list by name, and a column the caller gives a `group` is listed under that group's heading and moves among the columns of its group. A column the person has chosen that the table does not declare now (it is not offered any more) is listed
 * as unavailable: it can be hidden, not shown, and it comes back where it was when the table declares it again. Reset columns forgets the choice of what is drawn and in which order, and keeps the widths; Reset column widths forgets the widths alone.
 *
 * Columns the table does not declare yet are offered through `available`, asked for when the panel opens. With a `disabledReason` the panel still opens and shows the columns, and changes nothing.
 *
 * It is controlled: it reads `layout` and says the whole next one in `onLayoutChange`, once for each change, and pairs with `DataTable.layout`. With `iconOnly` the trigger is one glyph in the square command of a toolbar column instead of the labelled button of a lane. The panel is drawn only while it is open, so a closed chooser costs the table nothing, and
 * opening it, closing it or searching in it commits nothing outside it. The list is one Tab stop: the arrows, Home and End move between the rows and Space shows or hides the column. The panel is `ChooserPanel`, which any other popover can hold
 * for the rows of its own. Props are closed: no `className`, no `style`; `data-*` goes to the trigger.
 * @category Tables & lists
 * @icon eye
 */
export function ColumnChooser({
  label,
  columns,
  layout,
  onLayoutChange,
  available,
  missing,
  disabledReason,
  iconOnly,
  below,
  ...rest
}: ColumnChooserProps) {
  return (
    <Popover
      {...dataAttributes(rest)}
      label={label}
      description={disabledReason}
      width="standard"
      align="end"
      iconOnly={iconOnly}
      face={
        iconOnly === true ? (
          <Icon name="columns" />
        ) : (
          <>
            <Icon name="columns" />
            <span className={styles.word}>{label}</span>
          </>
        )
      }
    >
      <div className={below === undefined || below === null ? styles.alone : styles.sections}>
        <ChooserPanel
          label={label}
          columns={columns}
          layout={layout}
          onLayoutChange={onLayoutChange}
          available={available}
          missing={missing}
          disabledReason={disabledReason}
          noun="columns"
          hint="Drag a column, or press Alt with Up or Down, to move it."
          reset={{ label: 'Reset columns', unchanged: 'The columns are as they are declared.' }}
          widthReset={{ label: 'Reset column widths', unchanged: 'No column width is set.' }}
        />
        {below}
      </div>
    </Popover>
  );
}
