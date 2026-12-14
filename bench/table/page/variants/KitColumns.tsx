// The kit's DataTable as it is built (the package `ui-next` ships), given visibility and order the only way a caller that owns its columns gives
// them: a new, memoised `columns` array. Its widths are the table's own: a layout that holds the widths and `onLayoutChange` (so the header ends in
// resize handles, P-B: the drag writes the plan to the `<col>`s and renders no row), kept in state here as an owner keeps it. The same `onLayoutChange` makes
// the headers draggable (CO-DRAG): a drop writes an `order` into that layout, and the table draws it, so the order the page tells the runner is read from the
// layout the table was given. The old table (`ReferenceColumns`, `?variant=rc`) is the resize workloads' reference. The same table is measured on the narrow
// set (`?cols=narrow`) and on the wide one (the default), in plain or real cells.
import '@omniviewdev/kit/styles.css';
import { DataTable, resolveColumns, ThemeProvider, type DataTableLayout, type DataTableSelection, type DataTableSort } from '@omniviewdev/kit';
import { useCallback, useMemo, useState } from 'react';
import { BenchControls } from '../BenchControls';
import { columnTargets, createColumnSet, useColumnLayout } from '../columnsWide';
import { headerAt, useColumnsApi } from '../columnsApi';
import type { ColumnsApi, Probe, Row } from '../harness';
import type { VariantProps } from '../variant';

const getRowKey = (row: Row) => row.key;
const NO_SELECTION: ReadonlySet<string> = new Set<string>();
const noop = () => undefined;
const label = (row: Row) => `Select ${row.name}`;
const fixed: DataTableSelection<Row> = { selected: NO_SELECTION, onToggle: noop, label };
const targets = columnTargets(new URLSearchParams(window.location.search));
const NO_WIDTHS: DataTableLayout = { widths: {} };

export const probe: Probe = {
  scroller: () => document.querySelector<HTMLElement>('[data-bench-scroller]'),
  body: () => document.querySelector<HTMLElement>('[data-bench-scroller] tbody'),
  indexAttribute: 'data-ov-index',
  headerHeight: () => document.querySelector('[data-bench-scroller] thead')?.getBoundingClientRect().height ?? 0,
  sortControl: () => [...document.querySelectorAll<HTMLElement>('[data-bench-scroller] thead th button')].find((button) => button.textContent?.startsWith('Name')) ?? null,
};

export default function KitColumnsVariant({ rows, cells, count, tick }: VariantProps) {
  const all = useMemo(() => createColumnSet(targets.set, cells, count), [cells, count]);
  const layout = useColumnLayout(all, targets);
  const [sort, setSort] = useState<DataTableSort | undefined>({ column: 'name', direction: 'ascending' });
  // What the table tells its owner at the release of a drag is the whole next layout; the owner keeps it, in the same event.
  const [owned, setOwned] = useState<DataTableLayout>(NO_WIDTHS);
  const [selected, setSelected] = useState<ReadonlySet<string>>(NO_SELECTION);
  const keep = useCallback((next: DataTableLayout) => {
    setOwned(next);
  }, []);
  const live = useMemo<DataTableSelection<Row>>(
    () => ({
      selected,
      label,
      onToggle: (row) => {
        setSelected((current) => {
          const next = new Set(current);
          if (!next.delete(row.key)) {
            next.add(row.key);
          }

          return next;
        });
      },
    }),
    [selected],
  );
  // What the table draws: the caller's columns as the layout it was given chooses them (a drop of a header writes an `order`).
  const drawn = useMemo(() => resolveColumns(layout.columns, owned).map((column) => column.id), [layout.columns, owned]);
  const api = useMemo<ColumnsApi>(
    () => ({
      ids: () => drawn,
      // The selection column leads: its header is the first cell.
      header: (id) => headerAt(drawn.indexOf(id) + 1),
      handle: (id) => document.querySelector<HTMLElement>(`[data-bench-scroller] thead [data-ov-resize="${id}"]`),
      reset: () => {
        layout.reset();
        setOwned(NO_WIDTHS);
      },
      // CO-DRAG drags the header of `move` across `distance` places: the runner reads which, here, from the same query string the page was given.
      facts: () => ({ variant: 'kit', strategy: 'dom', set: targets.set, columns: drawn.length, headerDrag: true, move: targets.move, distance: targets.distance }),
    }),
    [layout, drawn],
  );
  useColumnsApi(api);
  return (
    <ThemeProvider>
      <BenchControls onToggle={layout.toggle} onMove={layout.move} />
      <div className="stage">
        <DataTable
          data-bench-scroller=""
          data-bench-tick={tick}
          label="Pods"
          rows={rows}
          getRowKey={getRowKey}
          columns={layout.columns}
          layout={owned}
          onLayoutChange={keep}
          lines={2}
          sort={sort}
          onSortChange={setSort}
          selection={count ? live : fixed}
          rowsAreImmutable
        />
      </div>
    </ThemeProvider>
  );
}
