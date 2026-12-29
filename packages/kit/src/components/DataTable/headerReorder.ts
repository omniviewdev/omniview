import { moved, readChoices } from '../ColumnChooser/columnChoices';
import type { DataTableColumn, DataTableLayout } from './types';

/** What a drag of the headers does, as the table's header row reads it (`TableHeader`). */
export type HeaderReorder = {
  /** The ids of the drawn columns whose header a person may drag: the ones between the identity (with what is declared before it) and the trailing commands. */
  readonly draggable: ReadonlySet<string>;
  /** The header of `id` was dropped before the header of `before`, or after the last one that moves when there is none: tells the owner the whole next order, and nothing when the drop changes none. */
  readonly onMove: (id: string, before: string | undefined) => void;
};

/**
 * A header drag moves a column as the chooser's rows do, by the chooser's own reading of the layout (`columnChoices.ts`): the same columns can move, and a drop writes the same
 * layout, the order of every column the person has seen (the ones they hid in their places) with the widths and the hidden list kept. The identity, what is declared before it and the
 * commands that end the row are not draggable, so no column is dropped in front of the first or after the last that can move. Only the columns that are shown have a header: a drop before one of
 * them puts the column directly before it in the order, and a column that is hidden stays where it was.
 */
export function headerReorder<TRow>(
  columns: ReadonlyArray<DataTableColumn<TRow>>,
  layout: DataTableLayout | undefined,
  onLayoutChange: (next: DataTableLayout) => void,
): HeaderReorder {
  const choices = readChoices(columns, layout);
  const drawn = choices.rows.filter((row) => row.kind === 'movable' && row.shown);
  const last = drawn.at(-1)?.id;
  return {
    draggable: new Set(drawn.map((row) => row.id)),
    onMove: (id, before) => {
      const place =
        before === undefined ? (last === undefined ? undefined : { after: last }) : { before };
      const next = place === undefined ? undefined : moved(choices, layout, id, place);
      if (next !== undefined) {
        onLayoutChange(next);
      }
    },
  };
}
