import { memo, useState } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Button } from '../Button';
import { Checkbox } from '../Checkbox';
import type { DataTableLayout } from '../DataTable';
import { Icon } from '../Icon';
import { Popover } from '../Popover';
import { RovingGroup } from '../RovingGroup';
import { SearchField } from '../SearchField';
import { sortableItem, useSortable } from '../Sortable';
import { canReset, chosenOnly, moved, readChoices, reset, toggled, withOffered, type Choice, type ColumnChooserColumn } from './columnChoices';
import styles from './ColumnChooser.module.css';

/** More columns than this and the panel has a search field. */
const SEARCHABLE_ABOVE = 12;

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
  /** Why the person cannot change the columns now ("Column choices are loading"). The trigger is a Tab stop and the panel opens, but every box, move and reset is unavailable with this as its description, nothing is said to `onLayoutChange`, and the panel prints it. */
  readonly disabledReason?: string | undefined;
  /** The trigger is the square icon command of a column of tools (a panel's vertical toolbar), named by `label`, where the default is the labelled button of a toolbar lane. Say what it is in a tooltip with the `data-*` the trigger takes. */
  readonly iconOnly?: boolean | undefined;
} & DataAttributes;

/**
 * The Columns command of a table: a button that opens a panel listing every column the table declares, each with a box that shows or hides it (a column the person cannot hide has no box and says "Required"), in the order the table
 * keeps them. A column moves by drag, or by Alt with Up or Down on its row; the identity column and what is declared before it stay in front, and the row's commands (the trailing column) are not listed. With more than 12 columns a search
 * field narrows the list by name, and a column the caller gives a `group` is listed under that group's heading and moves among the columns of its group. A column the person has chosen that the table does not declare now (it is not offered any more) is listed
 * as unavailable: it can be hidden, not shown, and it comes back where it was when it is declared again. Reset forgets the choice of what is drawn and in which order, and keeps the widths.
 *
 * Columns the table does not declare yet are offered through `available`, asked for when the panel opens. With a `disabledReason` the panel still opens and shows the columns, and changes nothing.
 *
 * It is controlled: it reads `layout` and says the whole next one in `onLayoutChange`, once for each change, and pairs with `DataTable.layout`. With `iconOnly` the trigger is one glyph in the square command of a toolbar column instead of the labelled button of a lane. The panel is drawn only while it is open, so a closed chooser costs the table nothing, and
 * opening it, closing it or searching in it commits nothing outside it. The list is one Tab stop: the arrows, Home and End move between the rows and Space shows or hides the column. Props are closed: no `className`, no `style`; `data-*` goes to the trigger.
 * @category Tables & lists
 * @icon eye
 */
export function ColumnChooser({ label, columns, layout, onLayoutChange, available, disabledReason, iconOnly, ...rest }: ColumnChooserProps) {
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
            {label}
          </>
        )
      }
    >
      <ChooserPanel label={label} columns={columns} layout={layout} onLayoutChange={onLayoutChange} available={available} disabledReason={disabledReason} />
    </Popover>
  );
}

type PanelProps = Pick<ColumnChooserProps, 'label' | 'columns' | 'layout' | 'onLayoutChange' | 'available' | 'disabledReason'>;

type SectionModel = { readonly key: string; readonly heading: string | undefined; readonly rows: readonly Choice[] };

/** The rows under their headings: the columns with no group first, then each group in the order the columns declare them, then the columns that are not offered now. A heading is drawn only for a group that has rows. */
function sectionsOf(rows: readonly Choice[], groups: readonly string[]): SectionModel[] {
  const sections: SectionModel[] = [
    { key: 'plain', heading: undefined, rows: rows.filter((row) => row.kind !== 'missing' && row.group === undefined) },
    ...groups.map((group) => ({ key: `group:${group}`, heading: group, rows: rows.filter((row) => row.kind !== 'missing' && row.group === group) })),
    { key: 'missing', heading: 'Unavailable', rows: rows.filter((row) => row.kind === 'missing') },
  ];
  return sections.filter((section) => section.rows.length > 0);
}

function matches(row: Choice, needle: string): boolean {
  return row.name.toLowerCase().includes(needle) || (row.group?.toLowerCase().includes(needle) ?? false);
}

/** What the open panel holds. It is mounted by the popover only while the panel is open, so the list is read and drawn only then. */
function ChooserPanel({ label, columns, layout, onLayoutChange, available, disabledReason }: PanelProps) {
  const [query, setQuery] = useState('');
  // Asked once, when the panel opens (it is mounted only while it is open): what the caller finds is as of that moment, and typing or choosing does not ask again.
  const [offered] = useState(() => available?.());
  const { columns: listed, extra } = withOffered(columns, offered);
  const choices = readChoices(listed, layout);
  const locked = disabledReason !== undefined;

  // A change says what the person chose: the offered columns they have not chosen are not written into the layout.
  const say = (next: DataTableLayout | undefined) => {
    const chosen = next === undefined ? undefined : chosenOnly(next, extra, layout);
    if (chosen !== undefined) {
      onLayoutChange(chosen);
    }
  };

  const toggle = (id: string) => {
    say(locked ? undefined : toggled(choices, layout, id));
  };

  // `last` is the last column the section draws that can move: a drop past the end of what the section holds goes after it.
  const move = (id: string, before: string | undefined, last: string | undefined) => {
    // A column that is only offered has no place in the layout until it is chosen: there is nothing to move.
    const offeredOnly = extra.has(id) && layout?.order?.includes(id) !== true;
    const place = locked || offeredOnly ? undefined : before !== undefined ? { before } : last === undefined ? undefined : { after: last };
    say(place === undefined ? undefined : moved(choices, layout, id, place));
  };

  const searchable = choices.rows.length > SEARCHABLE_ABOVE;
  const needle = searchable ? query.trim().toLowerCase() : '';
  const drawn = needle === '' ? choices.rows : choices.rows.filter((row) => matches(row, needle));
  const sections = sectionsOf(drawn, choices.groups);
  const movable = choices.rows.filter((row) => row.kind === 'movable').length;

  return (
    <div className={styles.panel}>
      {searchable ? (
        <div className={styles.search}>
          <SearchField label="Search columns" value={query} onValueChange={setQuery} count={needle === '' ? '' : `${String(drawn.length)} of ${String(choices.rows.length)}`} />
        </div>
      ) : null}
      <div className={styles.list}>
        <RovingGroup label={label} kind="column" gap={8}>
          {sections.map((section) => (
            <Section key={section.key} heading={section.heading} rows={section.rows} onToggle={toggle} onMove={move} locked={disabledReason} />
          ))}
        </RovingGroup>
        {drawn.length === 0 ? <p className={styles.empty}>{choices.rows.length === 0 ? 'No columns.' : 'No matching columns.'}</p> : null}
      </div>
      {locked ? <p className={styles.hint}>{disabledReason}</p> : movable > 1 ? <p className={styles.hint}>Drag a column, or press Alt with Up or Down, to move it.</p> : null}
      <div className={styles.footer}>
        <Button
          variant="secondary"
          size="row"
          disabledReason={disabledReason ?? (canReset(columns, layout) ? undefined : 'The columns are as they are declared.')}
          onClick={() => {
            if (!locked) {
              onLayoutChange(reset(columns, layout));
            }
          }}
        >
          Reset columns
        </Button>
      </div>
    </div>
  );
}

type SectionProps = {
  readonly heading: string | undefined;
  readonly rows: readonly Choice[];
  readonly onToggle: (id: string) => void;
  readonly onMove: (id: string, before: string | undefined, last: string | undefined) => void;
  /** Why nothing here can change now. */
  readonly locked: string | undefined;
};

/** The rows of one group (or of none), one list the person drags in: a column does not leave its group. */
function Section({ heading, rows, onToggle, onMove, locked }: SectionProps) {
  const last = rows.filter((row) => row.kind === 'movable').at(-1)?.id;
  const sortable = useSortable({
    axis: 'block',
    onMove: (id, before) => {
      onMove(id, before, last);
    },
  });
  const list = (
    <ul ref={sortable} role="list" className={styles.rows}>
      {rows.map((row) => (
        <ChoiceItem key={row.id} row={row} onToggle={onToggle} locked={locked} />
      ))}
    </ul>
  );

  return heading === undefined ? (
    list
  ) : (
    <fieldset className={styles.group}>
      <legend className={styles.legend}>{heading}</legend>
      {list}
    </fieldset>
  );
}

type ItemProps = { readonly row: Choice; readonly onToggle: (id: string) => void; readonly locked: string | undefined };

/**
 * A row: the grip, the box and the name. The box is a native checkbox and the one the list's arrows rove to; a row that has none (it is required) says "Required" and, when it can move, is the stop itself, so that the keys that move
 * it reach it. Only a column that can move is a sortable item.
 */
const ChoiceItem = memo(function ChoiceItem({ row, onToggle, locked }: ItemProps) {
  // A column that cannot move now (the choices are locked) is not an item of the sortable list: no drag and no Alt with the arrows reach it.
  const movable = row.kind === 'movable' && locked === undefined;
  return (
    <li
      {...dataAttributes(movable ? sortableItem(row.id) : {})}
      className={styles.item}
      data-ov-column={row.id}
      data-ov-kind={row.kind}
      data-roving-item={row.required && movable ? '' : undefined}
    >
      <span className={styles.grip} aria-hidden="true">
        {movable ? <Icon name="grip-vertical" /> : null}
      </span>
      {row.required ? (
        <span className={styles.fixed}>
          <span className={styles.slot} />
          <span className={styles.name}>{row.name}</span>
          <span className={styles.note}>Required</span>
        </span>
      ) : (
        <label className={styles.choice}>
          <Checkbox
            data-roving-item=""
            checked={row.shown}
            disabledReason={locked ?? (row.kind === 'missing' && !row.shown ? 'Not available now.' : undefined)}
            onCheckedChange={() => {
              onToggle(row.id);
            }}
          />
          <span className={styles.name}>{row.name}</span>
        </label>
      )}
    </li>
  );
});
