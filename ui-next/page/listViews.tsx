import {
  SegmentedControl,
  type DataTableColumn,
  type DataTableHeading,
  type DataTableNest,
} from '@omniviewdev/kit';
import type { ListPageDefinition, ListRowGroupV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { createContext, useContext, useMemo, useState } from 'react';

// The ways a list shows its rows, where its definition offers more than one: cards of the page's own (`cards`), the table, and the table with its rows under headings (`groups`). One switch in the toolbar lane holds them all.

export type ListView = 'cards' | 'flat' | 'grouped';

type Option = { readonly value: ListView; readonly label: string };

export type ListViews = {
  readonly label: string;
  readonly options: readonly Option[];
  /** What is shown until the person chooses. */
  readonly initial: ListView;
};

export function listViews<TRow>(definition: ListPageDefinition<TRow>): ListViews | undefined {
  const { cards, groups } = definition;
  if (cards === undefined && groups === undefined) {
    return undefined;
  }

  const table: readonly Option[] =
    groups === undefined
      ? [{ value: 'flat', label: cards!.table }]
      : [
          { value: 'flat', label: groups.flat },
          { value: 'grouped', label: groups.grouped },
        ];
  return {
    label: groups?.label ?? 'View',
    options: cards === undefined ? table : [{ value: 'cards', label: cards.label }, ...table],
    initial: cards?.first === true ? 'cards' : 'flat',
  };
}

export type ListViewChoice = ListViews & {
  readonly value: ListView;
  readonly choose: (view: ListView) => void;
};

export const ListViewContext = createContext<ListViewChoice | undefined>(undefined);

export function ListViewSwitch() {
  const choice = useContext(ListViewContext);
  return choice === undefined ? null : (
    <SegmentedControl
      label={choice.label}
      options={choice.options}
      value={choice.value}
      onValueChange={choice.choose}
    />
  );
}

const NONE: ReadonlySet<string> = new Set();

/** A heading of the grouped table. The table holds it among the rows, so every question the table asks of a row is answered for it here and never by the page's own code. */
class Head<TRow> {
  constructor(
    readonly group: ListRowGroupV1,
    readonly rows: readonly TRow[],
  ) {}
}

const headOf = <TRow,>(row: TRow): Head<TRow> | undefined =>
  row instanceof Head ? (row as Head<TRow>) : undefined;

const said = new WeakSet();

/** The rows under their headings, in the order each group is first met, and after them the rows of no group. The page's `by` is its own code: a row it fails on has no group. */
function gather<TRow>(
  rows: readonly TRow[],
  by: (row: TRow) => ListRowGroupV1 | undefined,
): readonly TRow[] {
  const groups = new Map<string, { readonly group: ListRowGroupV1; readonly rows: TRow[] }>();
  const loose: TRow[] = [];
  for (const row of rows) {
    let group: ListRowGroupV1 | undefined;
    try {
      group = by(row);
    } catch (error) {
      if (!said.has(by)) {
        said.add(by);
        console.error('[page] the group of a row failed, so it is listed with no group', error);
      }
    }

    if (
      typeof group?.id !== 'string' ||
      typeof group.label !== 'string' ||
      (group.detail !== undefined && typeof group.detail !== 'string')
    ) {
      loose.push(row);
      continue;
    }

    const held = groups.get(group.id);
    if (held === undefined) {
      groups.set(group.id, { group, rows: [row] });
    } else {
      held.rows.push(row);
    }
  }

  const heads = [...groups.values()].map(({ group, rows: under }) => new Head(group, under));
  return [...(heads as unknown as readonly TRow[]), ...loose];
}

export type GroupedTable<TRow> = {
  readonly rows: readonly TRow[];
  readonly nest: DataTableNest<TRow> | undefined;
  readonly getRowKey: (row: TRow) => string;
  readonly columns: ReadonlyArray<DataTableColumn<TRow>>;
  /** The name of the group, where the row is a heading. */
  readonly headName: (row: TRow) => string | undefined;
};

/** What the table is given to draw the rows under headings (`by` given), or as they are. The groups a person closed stay closed while the page is drawn, but for a list that is narrowed (`narrowed`: by what): a match is never hidden in a closed group. */
export function useGroupedTable<TRow>(
  rows: readonly TRow[],
  columns: ReadonlyArray<DataTableColumn<TRow>>,
  getRowKey: (row: TRow) => string,
  by: ((row: TRow) => ListRowGroupV1 | undefined) | undefined,
  narrowed: string | undefined,
): GroupedTable<TRow> {
  const [kept, setKept] = useState<ReadonlySet<string>>(() => new Set<string>());
  // What a person closes while the list is narrowed is closed for that search alone.
  const [within, setWithin] = useState<{
    readonly of: string;
    readonly closed: ReadonlySet<string>;
  }>();
  const closed = narrowed === undefined ? kept : within?.of === narrowed ? within.closed : NONE;
  const grouped = by !== undefined;
  const lines = useMemo(() => (by === undefined ? rows : gather(rows, by)), [rows, by]);
  const keyed = useMemo(
    () => ({
      getRowKey: !grouped
        ? getRowKey
        : (row: TRow) => {
            const head = headOf(row);
            return head === undefined ? getRowKey(row) : `\u0001group:${head.group.id}`;
          },
      columns: !grouped
        ? columns
        : columns.map((column): DataTableColumn<TRow> => {
            const { text, sortKey, keepEnd } = column;
            return {
              ...column,
              text: text && ((row) => (headOf(row) === undefined ? text(row) : '')),
              sortKey: sortKey && ((row) => (headOf(row) === undefined ? sortKey(row) : undefined)),
              keepEnd: keepEnd && ((row) => (headOf(row) === undefined ? keepEnd(row) : 0)),
            };
          }),
    }),
    [grouped, getRowKey, columns],
  );
  const nest = useMemo((): DataTableNest<TRow> | undefined => {
    if (!grouped) {
      return undefined;
    }

    const open = new Set<string>();
    for (const row of lines) {
      const head = headOf(row);
      if (head !== undefined && !closed.has(head.group.id)) {
        open.add(keyed.getRowKey(row));
      }
    }

    return {
      children: (row) => headOf(row)?.rows,
      open,
      onOpenChange: (next) => {
        // A group that a search hides keeps what the person made of it.
        const shut = new Set(closed);
        for (const row of lines) {
          const head = headOf(row);
          if (head !== undefined && next.has(keyed.getRowKey(row))) {
            shut.delete(head.group.id);
          } else if (head !== undefined) {
            shut.add(head.group.id);
          }
        }

        if (narrowed === undefined) {
          setKept(shut);
        } else {
          setWithin({ of: narrowed, closed: shut });
        }
      },
      groupsFirst: true,
      heading: (row): DataTableHeading | undefined => {
        const head = headOf(row);
        return (
          head && {
            name: head.group.label,
            text: head.group.detail,
            to: head.group.to,
            count: head.rows.length,
            menu: false,
          }
        );
      },
    };
  }, [grouped, lines, closed, keyed, narrowed]);
  return { rows: lines, nest, ...keyed, headName: (row) => headOf(row)?.group.label };
}
