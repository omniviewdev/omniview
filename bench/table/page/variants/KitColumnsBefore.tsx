// The BEFORE of the column workloads: the kit's DataTable as it is built (the package `ui-next` ships), given visibility and order the only way
// it takes them today: a new, memoised `columns` array from the caller. It has no resize handle and no width override, so the resize workloads
// (CR) have no baseline here. The same table is measured on the narrow set
// (`?cols=narrow`) and on the wide one (the default), in plain or real cells.
import '@omniviewdev/kit/styles.css';
import {
  DataTable,
  ThemeProvider,
  type DataTableSelection,
  type DataTableSort,
} from '@omniviewdev/kit';
import { useMemo, useState } from 'react';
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

export const probe: Probe = {
  scroller: () => document.querySelector<HTMLElement>('[data-bench-scroller]'),
  body: () => document.querySelector<HTMLElement>('[data-bench-scroller] tbody'),
  indexAttribute: 'data-ov-index',
  headerHeight: () =>
    document.querySelector('[data-bench-scroller] thead')?.getBoundingClientRect().height ?? 0,
  sortControl: () =>
    [...document.querySelectorAll<HTMLElement>('[data-bench-scroller] thead th button')].find(
      (button) => button.textContent?.startsWith('Name'),
    ) ?? null,
};

export default function KitColumnsVariant({ rows, cells, count, tick }: VariantProps) {
  const all = useMemo(() => createColumnSet(targets.set, cells, count), [cells, count]);
  const layout = useColumnLayout(all, targets);
  const [sort, setSort] = useState<DataTableSort | undefined>({
    column: 'name',
    direction: 'ascending',
  });
  const [selected, setSelected] = useState<ReadonlySet<string>>(NO_SELECTION);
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
  const api = useMemo<ColumnsApi>(
    () => ({
      ids: () => layout.ids,
      // The selection column leads: its header is the first cell.
      header: (id) => headerAt(layout.ids.indexOf(id) + 1),
      handle: () => null,
      reset: layout.reset,
      facts: () => ({
        variant: 'kit',
        strategy: 'none',
        set: targets.set,
        columns: layout.ids.length,
      }),
    }),
    [layout],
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
