import { memo, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { dataAttributes } from '../../shared/dataAttributes';
import { Button } from '../Button';
import { Checkbox } from '../Checkbox';
import type { DataTableLayout } from '../DataTable';
import { Icon } from '../Icon';
import { PluginIcon } from '../PluginIcon';
import { RovingGroup } from '../RovingGroup';
import { SearchField } from '../SearchField';
import { sortableItem, useSortable } from '../Sortable';
import {
  canReset,
  chosenOnly,
  hasWidths,
  moved,
  readChoices,
  reset,
  resetWidths,
  toggled,
  withOffered,
  type Choice,
  type ColumnChooserColumn,
} from './columnChoices';
import styles from './ChooserPanel.module.css';

/** More rows than this and the panel has a search field. */
const SEARCHABLE_ABOVE = 12;

export type ChooserPanelProps = {
  /** Names the list of rows ("Columns", "Customize layout"). */
  readonly label: string;
  /** The rows the panel lists, those the person hid included: a `DataTableColumn` is one, and so is anything with an `id` and a `header`. */
  readonly columns: readonly ColumnChooserColumn[];
  /** What the person chose, in the words of a table's layout (`order` and `hidden`; the widths pass through untouched). Absent: nothing is chosen, and every row has the default its declaration gives. */
  readonly layout?: DataTableLayout | undefined;
  /** The person showed, hid or moved a row, or reset the choice: the whole next layout. The panel keeps no layout of its own: what is drawn is what `layout` says. */
  readonly onLayoutChange: (next: DataTableLayout) => void;
  /**
   * Rows the caller does not declare yet, that it finds only when asked: called each time the panel opens, never while it is closed, and again while it is open if the caller gives another function (it has learned of more), and listed beside `columns` (under their `group`) as rows that are not drawn until the person shows them.
   * Showing one says a layout that names it; the ones `columns` declares already are not listed twice.
   */
  readonly available?: (() => readonly ColumnChooserColumn[]) | undefined;
  /** What to call a row the person has chosen that is not declared now, where the caller kept its name; without one it is called by its id. */
  readonly missing?: ((id: string) => string | undefined) | undefined;
  /** Why the person cannot change anything now ("Column choices are loading"). The panel still lists the rows, but every box, move and reset is unavailable with this as its description, nothing is said to `onLayoutChange`, and the panel prints it. */
  readonly disabledReason?: string | undefined;
  /**
   * The list is of what a person added: the shown rows stand first under `heading` with their count, in the person's order whatever their group, and move only among themselves; the rest follow under their groups. A row that is added
   * goes to the end of them. With `limit` of them shown no other can be, and its box says `full`. A row the person chose that is not declared now counts too.
   */
  readonly chosen?:
    | {
        readonly heading: string;
        readonly limit: number;
        readonly full: string;
        readonly missing?: ((id: string) => string) | undefined;
      }
    | undefined;
  /** What the rows are, in the plural and as the caller names them ("columns", "tabs"): the search field's name and the empty states are said in it. The panel has no word of its own for them. */
  readonly noun: string;
  /** What a drag or the keys do: the tip of each grip and the description of each list, while more than one row can move. It is not written on the page. */
  readonly hint?: string | undefined;
  /** A line under the list that the person has to read; `disabledReason` stands in its place. */
  readonly note?: string | undefined;
  /** The command that forgets the choice of what is drawn and in which order (keeping the widths), and the reason it gives while there is nothing to forget. Absent: the panel has no reset. */
  readonly reset?: { readonly label: string; readonly unchanged: string } | undefined;
  /** The command that forgets the widths the person set (keeping what is drawn and in which order), and the reason it gives while there is none. Absent: the panel has no such command. */
  readonly widthReset?: { readonly label: string; readonly unchanged: string } | undefined;
};

type SectionModel = {
  readonly key: string;
  readonly heading: string | undefined;
  readonly rows: readonly Choice[];
  readonly still?: boolean;
};

/** The sections of a list of added things: the added first and movable, the others under their groups and still, what is not offered now last. */
function addedSections(
  rows: readonly Choice[],
  groups: readonly string[],
  heading: string,
): SectionModel[] {
  const added = {
    key: 'added',
    heading,
    rows: rows.filter((row) => row.shown && row.kind !== 'missing'),
  };
  const rest = sectionsOf(
    rows.filter((row) => !row.shown || row.kind === 'missing'),
    groups,
  ).map((section) => ({ ...section, still: true }));
  // Drawn with none added too: the heading says what the list is, and how many it takes.
  return [added, ...rest];
}

/** The rows under their headings: the rows with no group first, then each group in the order the rows declare them, then the rows that are not offered now. A heading is drawn only for a group that has rows. */
function sectionsOf(rows: readonly Choice[], groups: readonly string[]): SectionModel[] {
  const sections: SectionModel[] = [
    {
      key: 'plain',
      heading: undefined,
      rows: rows.filter((row) => row.kind !== 'missing' && row.group === undefined),
    },
    ...groups.map((group) => ({
      key: `group:${group}`,
      heading: group,
      rows: rows.filter((row) => row.kind !== 'missing' && row.group === group),
    })),
    { key: 'missing', heading: 'Unavailable', rows: rows.filter((row) => row.kind === 'missing') },
  ];
  return sections.filter((section) => section.rows.length > 0);
}

function matches(row: Choice, needle: string): boolean {
  return (
    row.name.toLowerCase().includes(needle) || (row.group?.toLowerCase().includes(needle) ?? false)
  );
}

/**
 * The panel that arranges a list: every row with a box that shows or hides it (a row the person cannot hide has no box and says "Required"), in the order the owner keeps them, moved by drag or by Alt with Up or Down. Rows with the same `group` are
 * listed under that group's heading and move among the rows of their group; the first row with `fit: 'id'` and what is declared before it stay in front; a row the person has chosen that is not declared now is listed as unavailable, can be hidden and not shown,
 * and comes back where it was when it is declared again. It is the content of a popover (the Columns command of a table is one, `ColumnChooser`; a page's Customize layout is another): it draws nothing around itself, and the caller owns where it opens. It is
 * controlled: it reads `layout` and says the whole next one in `onLayoutChange`, once for each change. The list is one Tab stop: the arrows, Home and End move between the rows and Space shows or hides one. The words it says are the caller's (`noun`, `hint`, `reset`).
 * @category Tables & lists
 * @icon eye
 */
export function ChooserPanel({
  label,
  columns,
  layout,
  onLayoutChange,
  available,
  disabledReason,
  noun,
  hint,
  note,
  reset: resetting,
  widthReset,
  chosen,
  missing,
}: ChooserPanelProps) {
  const [query, setQuery] = useState('');
  // Asked when the panel opens (it is mounted only while it is open) and when the caller gives another function: typing or choosing does not ask again.
  const offered = useMemo(() => available?.(), [available]);
  const { columns: listed, extra } = withOffered(columns, offered);
  const read = readChoices(listed, layout);
  const choices =
    missing === undefined
      ? read
      : {
          ...read,
          rows: read.rows.map((row) =>
            row.kind === 'missing' ? { ...row, name: missing(row.id) ?? row.name } : row,
          ),
        };
  const locked = disabledReason !== undefined;

  // A change says what the person chose: the offered rows they have not chosen are not written into the layout.
  const say = (next: DataTableLayout | undefined) => {
    const chosen = next === undefined ? undefined : chosenOnly(next, extra, layout);
    if (chosen !== undefined) {
      onLayoutChange(chosen);
    }
  };

  // A row of a list of added things is drawn in another place once it is toggled, so its box is another element: the focus, and with it Escape, goes along.
  const panel = useRef<HTMLDivElement>(null);
  const follow = useRef<string | undefined>(undefined);
  useLayoutEffect(() => {
    const id = follow.current;
    if (id !== undefined) {
      follow.current = undefined;
      [...panel.current!.querySelectorAll<HTMLElement>('[data-ov-column]')]
        .find((row) => row.dataset.ovColumn === id)
        ?.querySelector('input')
        ?.focus();
    }
  });

  const toggle = (id: string) => {
    const next = locked ? undefined : toggled(choices, layout, id);
    follow.current = chosen === undefined || next === undefined ? undefined : id;
    if (chosen === undefined || next === undefined || next.hidden?.includes(id) === true) {
      say(next);
      return;
    }

    const after = readChoices(listed, next);
    const last = after.rows
      .filter((row) => row.shown && row.kind === 'movable' && row.id !== id)
      .at(-1)?.id;
    say(last === undefined ? next : (moved(after, next, id, { after: last }) ?? next));
  };

  // What is chosen and not there takes no place: nothing is drawn for it.
  const taken = choices.rows.filter((row) => row.shown && row.kind !== 'missing').length;
  const full = chosen !== undefined && taken >= chosen.limit ? chosen.full : undefined;

  // `last` is the last row the section draws that can move: a drop past the end of what the section holds goes after it.
  const move = (id: string, before: string | undefined, last: string | undefined) => {
    // A row that is only offered has no place in the layout until it is chosen: there is nothing to move.
    const offeredOnly = extra.has(id) && layout?.order?.includes(id) !== true;
    const place =
      locked || offeredOnly
        ? undefined
        : before !== undefined
          ? { before }
          : last === undefined
            ? undefined
            : { after: last };
    say(place === undefined ? undefined : moved(choices, layout, id, place));
  };

  const searchable = choices.rows.length > SEARCHABLE_ABOVE;
  const needle = searchable ? query.trim().toLowerCase() : '';
  const drawn = needle === '' ? choices.rows : choices.rows.filter((row) => matches(row, needle));
  const sections =
    chosen === undefined
      ? sectionsOf(drawn, choices.groups)
      : addedSections(
          drawn.map((row) =>
            row.kind === 'missing' && chosen.missing !== undefined
              ? { ...row, name: chosen.missing(row.id) }
              : row,
          ),
          choices.groups,
          `${chosen.heading}, ${String(taken)} of ${String(chosen.limit)}`,
        );
  const movable = choices.rows.filter((row) => row.kind === 'movable').length;

  return (
    <div ref={panel} className={styles.panel}>
      {searchable ? (
        <div className={styles.search}>
          <SearchField
            label={`Search ${noun}`}
            value={query}
            onValueChange={setQuery}
            count={needle === '' ? '' : `${String(drawn.length)} of ${String(choices.rows.length)}`}
          />
        </div>
      ) : null}
      <div className={styles.list}>
        <RovingGroup label={label} kind="column" gap={8}>
          {sections.map((section) => (
            <Section
              key={section.key}
              heading={section.heading}
              rows={section.rows}
              onToggle={toggle}
              onMove={move}
              locked={disabledReason}
              still={section.still === true}
              full={full}
              hint={movable > 1 ? hint : undefined}
            />
          ))}
        </RovingGroup>
        {drawn.length === 0 ? (
          <p className={styles.empty}>
            {choices.rows.length === 0 ? `No ${noun}.` : `No matching ${noun}.`}
          </p>
        ) : null}
      </div>
      {locked || note !== undefined ? (
        <p className={styles.hint}>{disabledReason ?? note}</p>
      ) : null}
      {resetting === undefined && widthReset === undefined ? null : (
        <div className={styles.footer}>
          {resetting === undefined ? null : (
            <Button
              variant="secondary"
              size="row"
              disabledReason={
                disabledReason ?? (canReset(columns, layout) ? undefined : resetting.unchanged)
              }
              onClick={() => {
                if (!locked) {
                  onLayoutChange(reset(columns, layout));
                }
              }}
            >
              {resetting.label}
            </Button>
          )}
          {widthReset === undefined ? null : (
            <Button
              variant="secondary"
              size="row"
              disabledReason={
                disabledReason ?? (hasWidths(layout) ? undefined : widthReset.unchanged)
              }
              onClick={() => {
                if (!locked) {
                  onLayoutChange(resetWidths(layout));
                }
              }}
            >
              {widthReset.label}
            </Button>
          )}
        </div>
      )}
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
  /** These rows have no order of their own to change. */
  readonly still: boolean;
  /** Why no further row can be shown. */
  readonly full: string | undefined;
  /** What a drag or the keys do here. */
  readonly hint: string | undefined;
};

/** The rows of one group (or of none), one list the person drags in: a row does not leave its group. */
function Section({ heading, rows, onToggle, onMove, locked, still, full, hint }: SectionProps) {
  const mark = rows.find((row) => row.mark !== undefined)?.mark;
  const last = rows.filter((row) => row.kind === 'movable').at(-1)?.id;
  const sortable = useSortable({
    axis: 'block',
    onMove: (id, before) => {
      onMove(id, before, last);
    },
  });
  const list = (
    <ul
      ref={sortable}
      role="list"
      className={styles.rows}
      aria-description={still ? undefined : hint}
    >
      {rows.map((row) => (
        <ChoiceItem
          key={row.id}
          row={row}
          onToggle={onToggle}
          locked={locked}
          still={still}
          full={row.shown ? undefined : full}
          hint={hint}
        />
      ))}
    </ul>
  );

  return heading === undefined ? (
    list
  ) : (
    <fieldset className={styles.group}>
      <legend className={styles.legend}>
        {mark === undefined ? null : (
          <PluginIcon
            src={mark.image}
            fallback={mark.icon}
            brand={mark.brand}
            tone={mark.tone}
            size={16}
          />
        )}
        {heading}
      </legend>
      {list}
    </fieldset>
  );
}

type ItemProps = {
  readonly row: Choice;
  readonly onToggle: (id: string) => void;
  readonly locked: string | undefined;
  readonly still: boolean;
  readonly full: string | undefined;
  readonly hint: string | undefined;
};

/**
 * A row: the grip, the box and the name. The box is a native checkbox and the one the list's arrows rove to; a row that has none (it is required) says "Required" and, when it can move, is the stop itself, so that the keys that move
 * it reach it. Only a row that can move is a sortable item.
 */
const ChoiceItem = memo(function ChoiceItem({
  row,
  onToggle,
  locked,
  still,
  full,
  hint,
}: ItemProps) {
  // A row that cannot move now (the choices are locked) is not an item of the sortable list: no drag and no Alt with the arrows reach it.
  const movable = row.kind === 'movable' && locked === undefined && !still;
  return (
    <li
      {...dataAttributes(movable ? sortableItem(row.id) : {})}
      className={styles.item}
      data-ov-column={row.id}
      data-ov-kind={row.kind}
      data-roving-item={row.required && movable ? '' : undefined}
    >
      {movable && hint !== undefined ? (
        <span
          className={styles.grip}
          role="img"
          aria-label="Drag handle"
          aria-description={hint}
          data-ov-tip={hint}
        >
          <Icon name="grip-vertical" />
        </span>
      ) : (
        <span className={styles.grip} aria-hidden="true">
          {movable ? <Icon name="grip-vertical" /> : null}
        </span>
      )}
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
            disabledReason={
              locked ?? (row.kind === 'missing' && !row.shown ? 'Not available now.' : full)
            }
            onCheckedChange={() => {
              onToggle(row.id);
            }}
          />
          {row.icon === undefined ? null : <Icon name={row.icon} />}
          <span className={styles.name}>{row.name}</span>
        </label>
      )}
    </li>
  );
});
