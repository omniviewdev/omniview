import { Badge, DataTable, Link, MissingValue, Text, tip, type DataTableColumn, type DataTableSort } from '@omniviewdev/kit';
import { useState } from 'react';
import type { Cell, Envelope, EnvelopeEnd } from '../core/envelope';
import { cellText, isNumeric, linkOf, placeOf, rangeMarkOf, rowsOf, sentenceOf, sortKeyOf, tipOf, type LinkContext, type Reading, type ResultRow } from '../core/results';
import { CELL, STATEMENT } from '../words';

// The rows of an answer to a statement, as a table whose columns are the answer's. A cell says what it holds in its own way: a resource is a link to it (the Explore view, at the instant the answer is as of), a label recorded by name only is a lock, a value that is not
// there is the dash that is named for what is missing, and a value this version cannot show is a dotted circle. Each glyph is named, and a tip is a name: the one tip of a cell is the kind token of a resource, the word a statement says it by. Nothing is drawn as empty that is not.

/** A resource at an end of a relationship, as the sentence names it: its kind and its name, and where it is, muted. */
function End({ end, read }: { readonly end: EnvelopeEnd; readonly read: Reading }) {
  const place = placeOf(end.scope);
  return (
    <>
      {CELL.resource(read.kindName(end.kind), end.name)}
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
    return (
      <Text as="span" {...tip(tipOf(cell))}>
        {target === undefined ? (
          cell.node.name
        ) : (
          <Link to={target} label={cellText(cell, read)}>
            {cell.node.name}
          </Link>
        )}{' '}
        <Text as="span" tone="muted">
          {CELL.kindAt(read.kindName(cell.node.kind), placeOf(cell.node.scope))}
        </Text>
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

type ResultsProps = {
  /** What the rows answer: the statement that ran and the time it read. Another read of the same statement (Load more, another page size) is the same table, with its order. */
  readonly of: string;
  readonly envelope: Envelope;
  readonly read: Reading;
  readonly link: LinkContext;
};

export function Results({ of, envelope, read, link }: ResultsProps) {
  // The sort is of the statement it was chosen in, whatever page of its rows is shown: another statement is in the order it gave.
  const [held, setHeld] = useState<{ readonly of: string; readonly sort: DataTableSort } | undefined>();
  const sort = held?.of === of ? held.sort : undefined;
  const columns = envelope.columns.map((column, index): DataTableColumn<ResultRow> => {
    const numeric = isNumeric(envelope, index);
    return {
      id: `c${String(index)}`,
      header: column.name,
      fit: index === 0 ? 'id' : 'flex',
      align: numeric ? 'end' : 'start',
      cell: (row) => <CellView cell={row.cells[index]} type={column.type} read={read} link={link} />,
      text: (row) => cellText(row.cells[index] ?? { tag: 'null' }, read),
      sortKey: (row) => sortKeyOf(row.cells[index] ?? { tag: 'null' }, numeric, read),
      sortKind: numeric ? 'number' : 'text',
    };
  });

  return (
    <DataTable
      label={STATEMENT.table}
      rows={rowsOf(envelope)}
      getRowKey={(row) => row.key}
      columns={columns}
      sort={sort}
      onSortChange={(next) => {
        setHeld({ of, sort: next });
      }}
      rowsAreImmutable
    />
  );
}
