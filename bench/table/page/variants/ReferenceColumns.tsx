// R for the column workloads: the table the product ships today (`@omniviewdev/base-ui` 0.17.3 `DataTable`, mounted as the host mounts it, as in
// Reference.tsx), with its own TanStack column state: `columnVisibility`, `columnOrder`, `columnPinning` and, through the `columnResizing` feature
// flag, TanStack's resizing in `onChange` mode with its handle in every header cell. This is the OLD-UI reference the new table's column features
// are read against: visibility, order and width are the library's state, and a change of any of them goes through the table's context to the body.
// The same sixteen data columns as the wide set (`columnsWide.tsx`) with the same ids and the same derived values; the identity is pinned beside
// the selection column, as the new table's planner pins it. The widths are the old table's fixed sizes (it has no planner).
import '@omniviewdev/base-ui/styles.css';
import { Checkbox, DataTable, useDataTable, type DataTableColumnDef, type DataTableFeatureFlags } from '@omniviewdev/base-ui';
import { compactAge } from '@omniviewdev/kit';
import { useMemo, useState } from 'react';
import { BenchControls } from '../BenchControls';
import { columnTargets, createColumnSet, derive, useColumnLayout, WIDE_IDS } from '../columnsWide';
import { headerAt, useColumnsApi } from '../columnsApi';
import type { ColumnsApi, Probe, Row } from '../harness';
import type { VariantProps } from '../variant';

const NOW = Date.now();
const FEATURES: DataTableFeatureFlags = { sorting: true, filtering: true, globalFilter: true, rowSelection: 'multi', columnResizing: true };
const TABLE_META = { dataTableImmutableRows: true } as const;
const CELL_META = { dataTableCellDependencies: 'data' } as const;
const ROW_HEIGHT = 30;
const getRowId = (row: Row) => row.key;
const text = (value: unknown) => (typeof value === 'string' || typeof value === 'number' ? String(value) : '');
const targets = columnTargets(new URLSearchParams(window.location.search));

const data = (id: string, header: string, size: number, read: (row: Row) => string | number | undefined): DataTableColumnDef<Row> => ({
  id,
  header,
  size,
  accessorFn: read,
  meta: CELL_META,
  cell: (info) => text(info.getValue()),
});

// The columns keep their identity: a table input must (register T-32). One entry for each id of the wide set; the narrow set is the first, third and fifth to seventh.
const BY_ID: Record<string, DataTableColumnDef<Row>> = {
  name: data('name', 'Name', 340, (row) => row.name),
  namespace: data('namespace', 'Namespace', 180, (row) => row.namespace),
  ready: data('ready', 'Ready', 80, (row) => (row.ready === undefined ? '' : `${row.ready.ready}/${row.ready.total}`)),
  status: data('status', 'Status', 160, (row) => row.status?.word ?? ''),
  restarts: data('restarts', 'Restarts', 90, (row) => row.restarts),
  age: data('age', 'Age', 80, (row) => (row.createdAt === undefined ? '' : compactAge(new Date(row.createdAt), NOW).text)),
  node: data('node', 'Node', 160, (row) => row.node ?? '—'),
  ip: data('ip', 'IP', 140, (row) => row.ip ?? '—'),
  controller: data('controller', 'Controller', 260, (row) => derive(row).controller),
  created: data('created', 'Created', 170, (row) => derive(row).created),
  selector: data('selector', 'Selector', 340, (row) => derive(row).selector),
  qos: data('qos', 'QoS class', 120, (row) => derive(row).qos),
  cpu: data('cpu', 'CPU', 80, (row) => derive(row).cpu),
  memory: data('memory', 'Memory', 90, (row) => derive(row).memory),
  priority: data('priority', 'Priority', 80, (row) => derive(row).priority),
  scheduler: data('scheduler', 'Scheduler', 160, () => 'default-scheduler'),
};
const NARROW_IDS = ['name', 'namespace', 'ready', 'status', 'restarts', 'age'] as const;
const IDS: readonly string[] = targets.set === 'narrow' ? NARROW_IDS : WIDE_IDS;
const COLUMNS: Array<DataTableColumnDef<Row>> = [
  // The host's select cell is the library's Checkbox.
  { id: 'select', header: '', size: 44, enableSorting: false, meta: CELL_META, cell: () => <Checkbox aria-label="Select row" /> },
  ...IDS.flatMap((id) => BY_ID[id] ?? []),
];
const COLUMN_PINNING = { start: ['select', 'name'], end: [] as string[] };

export const probe: Probe = {
  scroller: () => document.querySelector<HTMLElement>('[data-bench-scroller]'),
  body: () => document.querySelector<HTMLElement>('[data-bench-scroller] tbody'),
  indexAttribute: 'data-index',
  headerHeight: () => document.querySelector('[data-bench-scroller] thead')?.getBoundingClientRect().height ?? 0,
  sortControl: () => [...document.querySelectorAll<HTMLElement>('[data-bench-scroller] thead button')].find((button) => button.textContent?.startsWith('Name')) ?? null,
};

export default function ReferenceColumnsVariant({ rows, cells, count }: VariantProps) {
  // Which columns are shown, and in what order, as the caller's two pieces of state (`useColumnLayout`), handed to TanStack as ITS state.
  const all = useMemo(() => createColumnSet(targets.set, cells, count), [cells, count]);
  const layout = useColumnLayout(all, targets);
  const columnVisibility = useMemo(() => Object.fromEntries(IDS.filter((id) => !layout.ids.includes(id)).map((id) => [id, false])), [layout.ids]);
  const columnOrder = useMemo(() => ['select', ...layout.ids], [layout.ids]);
  const [sorting, setSorting] = useState([{ id: 'name', desc: false }]);
  const table = useDataTable<Row>({
    data: rows as Row[],
    columns: COLUMNS,
    meta: TABLE_META,
    features: FEATURES,
    enableMultiSort: true,
    getRowId,
    onSortingChange: setSorting,
    state: { sorting, columnPinning: COLUMN_PINNING, columnVisibility, columnOrder },
  });
  const api = useMemo<ColumnsApi>(
    () => ({
      ids: () => layout.ids,
      header: (id) => headerAt(columnOrder.indexOf(id)),
      handle: (id) => headerAt(columnOrder.indexOf(id))?.querySelector<HTMLElement>('[role="separator"]') ?? null,
      reset: () => {
        layout.reset();
        table.setColumnSizing({});
      },
      facts: () => ({ variant: 'old-table', strategy: 'tanstack-onChange (base-ui)', set: targets.set, columns: layout.ids.length }),
    }),
    [layout, columnOrder, table],
  );
  useColumnsApi(api);
  return (
    <>
      <BenchControls onToggle={layout.toggle} onMove={layout.move} />
      <div className="stage">
        <DataTable.Root table={table} features={FEATURES} hoverable style={{ height: '100%' }}>
          <DataTable.Container data-bench-scroller="" aria-label="Pods" height="100%">
            <DataTable.Header />
            <DataTable.VirtualBody<Row> estimateRowSize={ROW_HEIGHT} fixedRowHeight />
          </DataTable.Container>
        </DataTable.Root>
      </div>
    </>
  );
}
