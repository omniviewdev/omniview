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
import { canReset, moved, readChoices, reset, toggled, type Choice, type ColumnChooserColumn } from './columnChoices';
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
} & DataAttributes;

/**
 * The Columns command of a table: a button that opens a panel listing every column the table declares, each with a box that shows or hides it (a column the person cannot hide has no box and says "Required"), in the order the table
 * keeps them. A column moves by drag, or by Alt with Up or Down on its row; the identity column and what is declared before it stay in front, and the row's commands (the trailing column) are not listed. With more than 12 columns a search
 * field narrows the list by name, and a column the caller gives a `group` is listed under that group's heading and moves among the columns of its group. A column the person has chosen that the table does not declare now (it is not offered any more) is listed
 * as unavailable: it can be hidden, not shown, and it comes back where it was when it is declared again. Reset forgets the choice of what is drawn and in which order, and keeps the widths.
 *
 * It is controlled: it reads `layout` and says the whole next one in `onLayoutChange`, once for each change, and pairs with `DataTable.layout`. The panel is drawn only while it is open, so a closed chooser costs the table nothing, and
 * opening it, closing it or searching in it commits nothing outside it. The list is one Tab stop: the arrows, Home and End move between the rows and Space shows or hides the column. Props are closed: no `className`, no `style`; `data-*` goes to the trigger.
 */
export function ColumnChooser({ label, columns, layout, onLayoutChange, ...rest }: ColumnChooserProps) {
  return (
    <Popover
      {...dataAttributes(rest)}
      label={label}
      width="standard"
      align="end"
      face={
        <>
          <Icon name="columns" />
          {label}
        </>
      }
    >
      <ChooserPanel label={label} columns={columns} layout={layout} onLayoutChange={onLayoutChange} />
    </Popover>
  );
}

type PanelProps = Pick<ColumnChooserProps, 'label' | 'columns' | 'layout' | 'onLayoutChange'>;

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
function ChooserPanel({ label, columns, layout, onLayoutChange }: PanelProps) {
  const [query, setQuery] = useState('');
  const choices = readChoices(columns, layout);

  const toggle = (id: string) => {
    const next = toggled(choices, layout, id);
    if (next !== undefined) {
      onLayoutChange(next);
    }
  };

  // `last` is the last column the section draws that can move: a drop past the end of what the section holds goes after it.
  const move = (id: string, before: string | undefined, last: string | undefined) => {
    const place = before !== undefined ? { before } : last === undefined ? undefined : { after: last };
    const next = place === undefined ? undefined : moved(choices, layout, id, place);
    if (next !== undefined) {
      onLayoutChange(next);
    }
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
            <Section key={section.key} heading={section.heading} rows={section.rows} onToggle={toggle} onMove={move} />
          ))}
        </RovingGroup>
        {drawn.length === 0 ? <p className={styles.empty}>{choices.rows.length === 0 ? 'No columns.' : 'No matching columns.'}</p> : null}
      </div>
      {movable > 1 ? <p className={styles.hint}>Drag a column, or press Alt with Up or Down, to move it.</p> : null}
      <div className={styles.footer}>
        <Button
          variant="secondary"
          size="row"
          disabledReason={canReset(layout) ? undefined : 'The columns are as they are declared.'}
          onClick={() => {
            onLayoutChange(reset(layout));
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
};

/** The rows of one group (or of none), one list the person drags in: a column does not leave its group. */
function Section({ heading, rows, onToggle, onMove }: SectionProps) {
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
        <ChoiceItem key={row.id} row={row} onToggle={onToggle} />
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

type ItemProps = { readonly row: Choice; readonly onToggle: (id: string) => void };

/**
 * A row: the grip, the box and the name. The box is a native checkbox and the one the list's arrows rove to; a row that has none (it is required) says "Required" and, when it can move, is the stop itself, so that the keys that move
 * it reach it. Only a column that can move is a sortable item.
 */
const ChoiceItem = memo(function ChoiceItem({ row, onToggle }: ItemProps) {
  const movable = row.kind === 'movable';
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
            disabledReason={row.kind === 'missing' && !row.shown ? 'Not available now.' : undefined}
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
