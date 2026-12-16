import { Badge, DataTable, MissingValue, ResourceRef, Text, tip, type ColumnChooserColumn, type DataTableColumn, type DataTableLayout, type DataTableSort } from '@omniviewdev/kit';
import { typeVisualKey } from '@omniviewdev/runtime/ui/v2';
import { useCallback, useMemo, useState } from 'react';
import type { Cell, Envelope, Column, EnvelopeNode } from '@omniviewdev/runtime/api';
import { addressOf, cellText, isNumeric, linkOf, placeOf, rangeMarkOf, rowsOf, sentenceOf, sortKeyOf, tipOf, type LinkContext, type Reading, type ResultRow } from '../core/results';
import type { Sent } from '../core/statement';
import { CELL, NO_PAGE, RESULT_GRAPH, STATEMENT } from '../words';

// The rows of an answer to a statement, as a table whose columns are the answer's. A cell says what it holds in its own way: a resource is a reference to it (its mark, its kind and its name) and a link to the page that shows it when the answer was read now, or to the Explore view at the instant the answer is as of (`linkOf`), a label recorded by name only is a lock, a value that is not
// there is the dash that is named for what is missing, and a value this version cannot show is a dotted circle. Each glyph is named, and a tip is a name: the one tip of a cell is the kind token of a resource, the word a statement says it by. Nothing is drawn as empty that is not.

/** A resource at an end of a relationship, as the sentence names it: its kind and its name, and where it is, muted. */
function End({ end, read }: { readonly end: EnvelopeNode; readonly read: Reading }) {
  const { type, id, scope } = addressOf(end);
  const place = placeOf(scope);
  return (
    <>
      {CELL.resource(read.kindName(type), id)}
      {place === '' ? null : (
        <>
          {' '}
          <Text as="span" tone="muted">
            {CELL.place(place)}
          </Text>
        </>
      )}
    </>
  );
}

type CellProps = { readonly cell: Cell | undefined; readonly type: string; readonly read: Reading; readonly link: LinkContext };

/** The tilde after a cell that holds a resource or a relationship whose time is only a bound, with the range as its name and its tip: nothing for a cell that holds none. */
function RangeMark({ cell, read }: { readonly cell: Cell; readonly read: Reading }) {
  const mark = rangeMarkOf(cell, read);
  return mark === undefined ? null : (
    <>
      {' '}
      <Badge focusable={false} {...mark} />
    </>
  );
}

function CellView({ cell, type, read, link }: CellProps) {
  if (cell === undefined) {
    return <MissingValue name={CELL.none} />;
  }

  if (cell.tag === 'null') {
    return <MissingValue name={type === 'label' ? CELL.noLabel : CELL.none} />;
  }

  if (cell.tag === 'withheld') {
    return <Badge icon="lock" focusable={false} {...CELL.withheldMark} />;
  }

  if (cell.tag === 'unknown') {
    return <Badge icon="circle-dashed" focusable={false} {...CELL.unknownMark} />;
  }

  if (cell.tag === 'node') {
    const target = linkOf(cell.node, link);
    const { provider, type, id, scope } = addressOf(cell.node);
    const place = placeOf(scope);
    return (
      <Text as="span" {...tip(tipOf(cell))}>
        <ResourceRef kind={read.kindName(type)} name={id} type={typeVisualKey(provider, type)} target={target} unavailable={NO_PAGE} />
        {place === '' ? null : (
          <>
            {' '}
            <Text as="span" tone="muted">
              {CELL.place(place)}
            </Text>
          </>
        )}
        <RangeMark cell={cell} read={read} />
      </Text>
    );
  }

  if (cell.tag === 'edge') {
    const { from, words, to } = sentenceOf(cell.edge);
    return (
      <Text as="span">
        <End end={from} read={read} /> {words} <End end={to} read={read} />
        <RangeMark cell={cell} read={read} />
      </Text>
    );
  }

  return (
    <>
      {cellText(cell, read)}
      <RangeMark cell={cell} read={read} />
    </>
  );
}

/** A plan and a run have different columns. A change of page size leaves the same table, with its order and its columns. */
export const resultOf = (sent: Sent | undefined): string => (sent === undefined ? '' : `${sent.explain ? 'plan' : 'table'}:${sent.at}\n${sent.text}`);

/** The id of a column of an answer: the answer's columns are the statement's own, so an id says nothing beyond that statement. */
const columnIdOf = (index: number): string => `c${String(index)}`;

/** The columns of an answer as the Columns command lists them: the first is the one that names the row, and it is always drawn. */
export const chooserColumnsOf = (columns: readonly Column[]): readonly ColumnChooserColumn[] =>
  columns.map((column, index) => ({ id: columnIdOf(index), header: column.name, fit: index === 0 ? 'id' : 'flex' }));

/**
 * What the person chose for the columns of the answer table (their width, order and which are drawn), and how they change it. It is the answer's and is not kept anywhere: it is held in memory, and another statement is the
 * table its answer gives, as the sort is. Whatever else is read of the same statement (Load more, another page size) keeps it.
 */
export function useResultLayout(of: string): { readonly layout: DataTableLayout | undefined; readonly onLayoutChange: (next: DataTableLayout) => void } {
  const [held, setHeld] = useState<{ readonly of: string; readonly layout: DataTableLayout } | undefined>();
  const onLayoutChange = useCallback(
    (next: DataTableLayout) => {
      setHeld({ of, layout: next });
    },
    [of],
  );
  return { layout: held?.of === of ? held.layout : undefined, onLayoutChange };
}

type ResultsProps = {
  /** What the rows answer (`resultOf`). The sort is of it too. */
  readonly of: string;
  readonly envelope: Envelope;
  readonly read: Reading;
  readonly link: LinkContext;
  /** What the person chose for the columns of this answer (`useResultLayout`). */
  readonly layout: DataTableLayout | undefined;
  readonly onLayoutChange: (next: DataTableLayout) => void;
  /** Only a run that can be drawn shares a selection with the canvas. */
  readonly selectedRow?: string | undefined;
  readonly onSelectRow?: ((row: ResultRow | undefined) => void) | undefined;
};

export function Results({ of, envelope, read, link, layout, onLayoutChange, selectedRow, onSelectRow }: ResultsProps) {
  // The sort is of the statement it was chosen in, whatever page of its rows is shown: another statement is in the order it gave.
  const [held, setHeld] = useState<{ readonly of: string; readonly sort: DataTableSort } | undefined>();
  const sort = held?.of === of ? held.sort : undefined;
  // The page hands its context over as new objects at each render, and the columns are made again only for what they read: a width, a move or a hidden column is a change of the layout alone, and no row is drawn again for it.
  const { kindName, say } = read;
  const { asOf } = link;
  const columns = useMemo(() => {
    const reading: Reading = { kindName, say };
    const target: LinkContext = { asOf };
    return envelope.columns.map((column, index): DataTableColumn<ResultRow> => {
      const numeric = isNumeric(envelope, index);
      return {
        id: columnIdOf(index),
        header: column.name,
        fit: index === 0 ? 'id' : 'flex',
        align: numeric ? 'end' : 'start',
        cell: (row) => <CellView cell={row.cells[index]} type={column.type} read={reading} link={target} />,
        text: (row) => cellText(row.cells[index] ?? { tag: 'null' }, reading),
        sortKey: (row) => sortKeyOf(row.cells[index] ?? { tag: 'null' }, numeric, reading),
        sortKind: numeric ? 'number' : 'text',
      };
    });
  }, [envelope, kindName, say, asOf]);
  const rows = useMemo(() => rowsOf(envelope), [envelope]);

  return (
    <DataTable
      label={STATEMENT.table}
      rows={rows}
      getRowKey={rowKey}
      selection={onSelectRow === undefined ? undefined : {
        selected: new Set(selectedRow === undefined ? [] : [selectedRow]),
        label: (row) => RESULT_GRAPH.select(Number(row.key) + 1),
        onToggle: (row) => {
          onSelectRow(row.key === selectedRow ? undefined : row);
        },
      }}
      onRowActivate={onSelectRow}
      columns={columns}
      sort={sort}
      onSortChange={(next) => {
        setHeld({ of, sort: next });
      }}
      layout={layout}
      onLayoutChange={onLayoutChange}
      rowsAreImmutable
    />
  );
}

const rowKey = (row: ResultRow): string => row.key;
