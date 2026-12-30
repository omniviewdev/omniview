// The resize prototypes (page/proto/): a fork of the kit's DataTable with one strategy for a drag on a header edge, chosen by `?resize=`:
//   none      no handle: the fork as a control, to be read against the built kit (`?variant=kc`)
//   state     P-A  widths are React state, set once per animation frame (`&flush=sync` commits inside the frame)
//   dom       P-B  the planner runs outside React and writes the `<col>`s and the `<table>`; one commit at the end
//   tanstack  P-C  TanStack Table v9 `columnSizingFeature` + `columnResizingFeature`, 'onChange', the table subscribed to no state, CSS variables
//   end       P-D  only a guide line moves; one commit at the end
//   columns   P-E  the naive caller: each step is a new `columns` array (a fixed column of the dragged width). Not for the identity column
// `&cv=row` or `&cv=cell` adds `content-visibility: auto` (with an intrinsic size) to the rows or the cells. Visibility and order go through the
// caller's `columns` array exactly as in the built kit's variant, so every config answers CV, CO and CH the same way.
import '@omniviewdev/kit/styles.css';
import { ThemeProvider, type DataTableSelection, type DataTableSort } from '@omniviewdev/kit';
import { useMemo, useState } from 'react';
import { BenchControls } from '../BenchControls';
import { columnTargets, createColumnSet, useColumnLayout } from '../columnsWide';
import { useColumnsApi } from '../columnsApi';
import type { ColumnsApi, Probe, Row } from '../harness';
import { DataTable } from '../proto/DataTable';
import type { ResizeStrategy } from '../proto/types';
import { NO_WIDTHS, withWidth } from '../proto/widths';
import type { VariantProps } from '../variant';

const getRowKey = (row: Row) => row.key;
const NO_SELECTION: ReadonlySet<string> = new Set<string>();
const noop = () => undefined;
const label = (row: Row) => `Select ${row.name}`;
const fixed: DataTableSelection<Row> = { selected: NO_SELECTION, onToggle: noop, label };
const params = new URLSearchParams(window.location.search);
const targets = columnTargets(params);
const STRATEGIES: readonly ResizeStrategy[] = [
  'none',
  'state',
  'dom',
  'tanstack',
  'end',
  'columns',
];
const strategy = STRATEGIES.find((candidate) => candidate === params.get('resize')) ?? 'none';
const flush = params.get('flush') === 'sync' ? 'sync' : 'async';
const contentVisibility =
  params.get('cv') === 'row' ? 'row' : params.get('cv') === 'cell' ? 'cell' : undefined;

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

/**
 * What the engine skipped of what it was told it may (`content-visibility: auto`): the mounted rows, and the eighth cell of each (a column that is
 * out of view when the table scrolls sideways and, for rows below the fold, out of view vertically). A table row and a table cell are not boxes a
 * browser can contain, so on a native `<table>` the toggle is expected to skip nothing: the facts say whether the engine did.
 */
function skipped() {
  const rows = [
    ...document.querySelectorAll<HTMLElement>('[data-bench-scroller] tbody tr[data-ov-index]'),
  ];
  const hidden = (element: HTMLElement | null) =>
    element !== null && !element.checkVisibility({ contentVisibilityAuto: true });
  return {
    rows: rows.filter((row) => hidden(row)).length,
    cells: rows.filter((row) => hidden(row.querySelector<HTMLElement>('td:nth-child(8)'))).length,
    mounted: rows.length,
  };
}

export default function KitColumnsProtoVariant({ rows, cells, count, tick }: VariantProps) {
  const all = useMemo(() => createColumnSet(targets.set, cells, count), [cells, count]);
  const layout = useColumnLayout(all, targets);
  const [widths, setWidths] = useState<ReadonlyMap<string, number>>(NO_WIDTHS);
  // Remounting the table is how widths are put back: the prototypes keep them in the table.
  const [epoch, setEpoch] = useState(0);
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
  // `columns` strategy only: the caller's own way to a width, the declared width of a fixed column.
  const columns = useMemo(
    () =>
      strategy === 'columns' && widths.size > 0
        ? layout.columns.map((column) => {
            const width = widths.get(column.id);
            return width === undefined ? column : { ...column, fit: 'fixed' as const, width };
          })
        : layout.columns,
    [layout.columns, widths],
  );
  const api = useMemo<ColumnsApi>(
    () => ({
      ids: () => layout.ids,
      header: (id) =>
        document.querySelector<HTMLElement>(
          `[data-bench-scroller] thead th[data-ov-column="${id}"]`,
        ),
      handle: (id) =>
        document.querySelector<HTMLElement>(
          `[data-bench-scroller] thead th[data-ov-column="${id}"] [data-ov-resize]`,
        ),
      reset: () => {
        layout.reset();
        setWidths(NO_WIDTHS);
        setEpoch((current) => current + 1);
      },
      facts: () => ({
        variant: 'proto',
        strategy,
        flush,
        contentVisibility: contentVisibility ?? null,
        set: targets.set,
        columns: layout.ids.length,
        skippedByContentVisibility: skipped(),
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
          key={epoch}
          data-bench-scroller=""
          data-bench-tick={tick}
          label="Pods"
          rows={rows}
          getRowKey={getRowKey}
          columns={columns}
          lines={2}
          sort={sort}
          onSortChange={setSort}
          selection={count ? live : fixed}
          rowsAreImmutable
          resize={strategy}
          flush={flush}
          contentVisibility={contentVisibility}
          onColumnWidth={(id, width) => {
            setWidths((current) => withWidth(current, id, width));
          }}
        />
      </div>
    </ThemeProvider>
  );
}
