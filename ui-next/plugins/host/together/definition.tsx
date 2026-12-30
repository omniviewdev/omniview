import {
  Avatar,
  LinkProvider,
  MiddleEllipsis,
  type DataTableColumn,
  type LinkHandler,
} from '@omniviewdev/kit';
import type { ListFilterDefinition, ListFilterField } from '@omniviewdev/runtime/ui/pages/v1';
import type { ReactNode } from 'react';
import { HOST_COLUMN, type ListRecords } from './route';
import type { RowOwner, TogetherRow } from './rows';
import styles from './Together.module.css';
import { capital, type Nouns } from './words';

/** The column that says which connection a row is from. No plugin's column has its id. */
export const OWNER_COLUMN = `${HOST_COLUMN}connection`;
/** The most characters that the column says of a name, and what one takes of its width with the inset of the cell (px). */
export const SAID = 20;
/** The same in a narrow window: whose a row is always has its column, and the state of the row its word. */
export const SAID_NARROW = 14;
export const NARROW = 1200;
const CHARACTER = 7.4;
const INSET = 28;
const LEAST = 104;
/** The tile of a row's connection and its gap (px), which stand before what the plugin draws. */
const TILE = 28;

/** Whose the row is, and of when it is where that is not now. */
const whose = ({ name, asOf }: RowOwner): string => [name, asOf].filter(Boolean).join(', ');

function Cell({
  row: { owner },
  names = false,
  linksOf,
  children,
}: {
  /** It has the tile of the connection, which keeps its color. */
  readonly names?: boolean;
  readonly row: TogetherRow<unknown>;
  readonly linksOf: (connection: string) => LinkHandler;
  readonly children: ReactNode;
}) {
  return (
    <LinkProvider handler={linksOf(owner.connection)}>
      <span
        className={styles.cell}
        data-stale={owner.stale ? (names ? 'name' : 'value') : undefined}
      >
        {children}
      </span>
    </LinkProvider>
  );
}

function columnOf<TRow>(
  column: DataTableColumn<TRow>,
  linksOf: (connection: string) => LinkHandler,
): DataTableColumn<TogetherRow<TRow>> {
  const { cell, text, sortKey, keepEnd, chosen: _chosen, ...said } = column;
  const names = column.fit === 'id';
  return {
    ...said,
    ...(names ? { lead: TILE + (column.lead ?? 0) } : {}),
    ...(text === undefined ? {} : { text: ({ row }) => text(row) }),
    ...(sortKey === undefined ? {} : { sortKey: ({ row }) => sortKey(row) }),
    ...(keepEnd === undefined ? {} : { keepEnd: ({ row }) => keepEnd(row) }),
    cell: (row) => (
      <Cell row={row} names={names} linksOf={linksOf}>
        {names ? (
          <span className={styles.name} data-ov-tip={`${row.name}, ${whose(row.owner)}`}>
            <Avatar identity={row.owner.identity} size={20} />
            <span className={styles.own}>{cell(row.row)}</span>
          </span>
        ) : (
          cell(row.row)
        )}
      </Cell>
    ),
  };
}

function fieldOf<TRow>(field: ListFilterField<TRow>): ListFilterField<TogetherRow<TRow>> {
  if (field.kind === 'keyed') {
    const { keys, read } = field;
    return {
      ...field,
      keys: ({ row }: TogetherRow<TRow>) => keys(row),
      read: ({ row }: TogetherRow<TRow>, key: string) => read(row, key),
    };
  }

  const { read } = field;
  return { ...field, read: ({ row }: TogetherRow<TRow>) => read(row) };
}

/**
 * The plugin's definition of its list, over rows that say which connection they are from: its columns that need nothing but the row, with the tile of the connection before the name and its name beside it, and its search and filters. What is of one connection alone (commands, row menus and buttons, the points of other
 * plugins) is not in it.
 */
export function togetherDefinition<TRow>(
  definition: ListFilterDefinition<TRow>,
  { columns: named }: Pick<ListRecords, 'columns'>,
  reaches: Nouns,
  linksOf: (connection: string) => LinkHandler,
  /** The names of the connections as the column says them, by the name. */
  short: ReadonlyMap<string, string>,
): ListFilterDefinition<TogetherRow<TRow>> {
  const { title, nouns, tile, defaultSort, lines, rowGlyph, refreshNotice, rowLabel, filters } =
    definition;
  const own = definition.columns
    .filter(({ id }) => named.includes(id))
    .map((column) => columnOf(column, linksOf));
  const at = own.findIndex(({ fit }) => fit === 'id') + 1;
  const owner: DataTableColumn<TogetherRow<TRow>> = {
    id: OWNER_COLUMN,
    header: capital(reaches.one),
    // The room that the longest needs, which `SAID` holds to a limit.
    fit: 'fixed',
    width: Math.max(
      LEAST,
      Math.ceil(Math.max(0, ...[...short.values()].map(({ length }) => length)) * CHARACTER) +
        INSET,
    ),
    required: true,
    text: (row) => short.get(row.owner.name) ?? row.owner.name,
    sortKey: (row) => row.owner.name,
    cell: (row) => (
      <span className={styles.cell} data-stale={row.owner.stale ? 'value' : undefined}>
        <span className={styles.owner}>
          <MiddleEllipsis
            {...(row.owner.asOf === undefined &&
            (short.get(row.owner.name) ?? row.owner.name) === row.owner.name
              ? {}
              : { 'data-ov-tip': whose(row.owner) })}
          >
            {short.get(row.owner.name) ?? row.owner.name}
          </MiddleEllipsis>
        </span>
      </span>
    ),
  };
  return {
    title,
    nouns,
    tile,
    defaultSort,
    lines,
    rowGlyph: rowGlyph ?? 20,
    refreshNotice,
    columns: [...own.slice(0, at), owner, ...own.slice(at)],
    getRowKey: (row) => row.key,
    searchText: ({ row }) => definition.searchText(row),
    rowLabel: (row) => `${rowLabel?.(row.row) ?? row.name}, ${whose(row.owner)}`,
    filters: { ...filters, fields: filters.fields.map(fieldOf) },
  };
}
