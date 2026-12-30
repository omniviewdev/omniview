import { Badge, DataTable, Notice, Sheet, Text, type DataTableColumn } from '@omniviewdev/kit';
import { useMemo, useState } from 'react';
import type { PreviewState } from '../useReport';
import type { PreviewFile } from '../types';
import { Highlight } from './Highlight';
import styles from './Report.module.css';

/** The most of a value that its row draws: a row is one line, and opening it shows all of the value. */
const ROW_CHARS = 400;
/** The height a file's rows scroll at, in px. */
const TABLE_HEIGHT = 480;
/** The columns that keep a width; the others share what is left, and the first of them opens the row. */
const WIDTHS: Readonly<Record<string, number>> = {
  Time: 112,
  Level: 80,
  Severity: 80,
  Detail: 112,
};

type Row = { readonly key: string; readonly cells: readonly string[]; readonly depth: number };

const inRow = (value: string): string => value.slice(0, ROW_CHARS);

/** A file of any kind as columns and rows: the records of a table, the spans of a tree, the lines of a text. */
function rowsOf(file: PreviewFile): {
  readonly columns: readonly string[];
  readonly rows: readonly Row[];
} {
  if (file.kind === 'table') {
    return {
      columns: file.columns,
      rows: file.rows.map((cells, index) => ({ key: String(index), cells, depth: 0 })),
    };
  }

  if (file.kind === 'tree') {
    return {
      columns: ['Span', 'Detail'],
      rows: file.tree.map((span, index) => ({
        key: String(index),
        cells: [span.label, span.detail],
        depth: span.depth,
      })),
    };
  }

  const lines = file.text.split('\n');
  if (lines.at(-1) === '') {
    lines.pop();
  }

  return {
    columns: ['Line'],
    rows: lines.map((line, index) => ({ key: String(index), cells: [line], depth: 0 })),
  };
}

const rowKey = (row: Row): string => row.key;

/** The rows of one file, only those in view mounted, and the one the person opened, whole. */
function FileRows({ file }: { readonly file: PreviewFile }) {
  const [open, setOpen] = useState<Row>();
  const { columns, rows } = useMemo(() => rowsOf(file), [file]);
  const drawn = useMemo(() => {
    const opener = columns.findIndex((name) => WIDTHS[name] === undefined);
    return columns.map((name, at): DataTableColumn<Row> => ({
      id: name,
      header: name,
      hideHeader: file.kind === 'text',
      fit: WIDTHS[name] === undefined ? 'flex' : 'fixed',
      width: WIDTHS[name],
      resizable: WIDTHS[name] === undefined ? undefined : false,
      text: (row) => inRow(row.cells[at] ?? ''),
      cell:
        at === opener
          ? (row) => (
              <button
                type="button"
                className={styles.open}
                style={{ '--_depth': row.depth }}
                onClick={() => {
                  setOpen(row);
                }}
              >
                <Highlight text={inRow(row.cells[at] ?? '')} />
              </button>
            )
          : (row) => <Highlight text={inRow(row.cells[at] ?? '')} />,
    }));
  }, [columns, file.kind]);

  return (
    <>
      <div className={styles.rows}>
        <DataTable
          label={`${file.name} contents`}
          rows={rows}
          getRowKey={rowKey}
          columns={drawn}
          maxHeight={TABLE_HEIGHT}
          onRowActivate={setOpen}
          rowsAreImmutable
        />
      </div>
      {open === undefined ? null : (
        <Sheet
          title={file.name}
          size="wide"
          onClose={() => {
            setOpen(undefined);
          }}
        >
          {columns.map((name, at) =>
            (open.cells[at] ?? '') === '' ? null : (
              <section key={name} className={styles.previewFile} aria-label={name}>
                <Text variant="caption" tone="muted">
                  {name}
                </Text>
                <pre className={styles.whole}>
                  <Highlight text={open.cells[at]} />
                </pre>
              </section>
            ),
          )}
        </Sheet>
      )}
    </>
  );
}

/** What an item holds, all of it as it will be sent: its records, spans and lines as rows, each opened whole. The replacements are highlighted. */
export function PreviewSheet({
  state,
  onClose,
}: {
  readonly state: PreviewState;
  readonly onClose: () => void;
}) {
  const { preview, error } = state;
  return (
    <Sheet
      title={state.title}
      meta="Exactly what the bundle holds. Replaced text is highlighted."
      size="wide"
      actions={
        preview?.namesMayBeLeft === true ? (
          <Badge icon="triangle-alert" tone="warning" label="Connection names may be left" />
        ) : undefined
      }
      onClose={onClose}
    >
      {error === undefined ? null : (
        <Notice tone="error" live="alert">
          {error}
        </Notice>
      )}
      {preview === undefined && error === undefined ? <Text tone="muted">Loading…</Text> : null}
      {preview?.files.length === 0 ? (
        <Text tone="muted">{preview.note === '' ? 'This item holds nothing.' : preview.note}</Text>
      ) : null}
      {preview?.files.map((file) => (
        <section key={file.name} className={styles.previewFile} aria-label={file.name}>
          <Text variant="caption" tone="muted">
            {file.name}
          </Text>
          <FileRows file={file} />
        </section>
      ))}
    </Sheet>
  );
}
