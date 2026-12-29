// The kit's DataTable as it is built (the package `ui-next` ships), given visibility and order the only way a caller that owns its columns gives
// them: a new, memoised `columns` array. Its widths are the table's own: a layout that holds the widths and `onLayoutChange` (so the header ends in
// resize handles, P-B: the drag writes the plan to the `<col>`s and renders no row), kept in state here as an owner keeps it. The same `onLayoutChange` makes
// the headers draggable (CO-DRAG): a drop writes an `order` into that layout, and the table draws it, so the order the page tells the runner is read from the
// layout the table was given. With `?via=layout` (config `sl`) the owner keeps visibility and order in that layout too, as the Columns chooser writes them, and
// hands the table every column: the path a person's choice takes in the product; without it (`s`) they are the caller's memoised `columns` array, the only way
// the table took them before the column work. With `?via=none` (config `sn`) the table is given no layout and no `onLayoutChange` at all, as a caller that uses none
// of the column features gives it: no handle in the header and no draggable header, the columns the caller's array. The same table is measured on the narrow set (`?cols=narrow`) and on the wide one (the default), in plain or real cells.
import '@omniviewdev/kit/styles.css';
import {
  DataTable,
  resolveColumns,
  ThemeProvider,
  type DataTableLayout,
  type DataTableSelection,
  type DataTableSort,
} from '@omniviewdev/kit';
import { useCallback, useMemo, useRef, useState } from 'react';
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
const via = new URLSearchParams(window.location.search).get('via');
const byLayout = via === 'layout';
const bare = via === 'none';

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
  // `sl`: every column is in the layout's `order`, none hidden, which is what the chooser's first change would write.
  const everything = useMemo<DataTableLayout>(
    () =>
      byLayout ? { order: all.map((column) => column.id), hidden: [], widths: {} } : NO_WIDTHS,
    [all],
  );
  const [owned, setOwned] = useState<DataTableLayout>(everything);
  const [selected, setSelected] = useState<ReadonlySet<string>>(NO_SELECTION);
  // What the table tells its owner at the release of a drag is the whole next layout; the owner keeps it, in the same event.
  const keep = useCallback((next: DataTableLayout) => {
    setOwned(next);
  }, []);
  const forward = useRef(true);
  const toggleInLayout = useCallback(() => {
    setOwned((current) => {
      const hidden = new Set(current.hidden ?? []);
      if (!hidden.delete(targets.toggle)) {
        hidden.add(targets.toggle);
      }

      return { ...current, hidden: [...hidden] };
    });
  }, []);
  const moveInLayout = useCallback(() => {
    const direction = forward.current ? 1 : -1;
    forward.current = !forward.current;
    setOwned((current) => {
      const order = current.order ?? all.map((column) => column.id);
      const from = order.indexOf(targets.move);
      if (from < 0) {
        return current;
      }

      // The identity column stays first; a move never takes a column past either end.
      const to = Math.min(order.length - 1, Math.max(1, from + direction * targets.distance));
      const next = order.slice();
      next.splice(from, 1);
      next.splice(to, 0, targets.move);
      return { ...current, order: next };
    });
  }, [all]);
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
  const drawn = useMemo(
    () => resolveColumns(layout.columns, bare ? undefined : owned).map((column) => column.id),
    [layout.columns, owned],
  );
  const api = useMemo<ColumnsApi>(
    () => ({
      ids: () => drawn,
      // The selection column leads: its header is the first cell.
      header: (id) => headerAt(drawn.indexOf(id) + 1),
      handle: (id) =>
        document.querySelector<HTMLElement>(`[data-bench-scroller] thead [data-ov-resize="${id}"]`),
      reset: () => {
        layout.reset();
        forward.current = true;
        setOwned(everything);
      },
      // CO-DRAG drags the header of `move` across `distance` places: the runner reads which, here, from the same query string the page was given.
      facts: () => ({
        variant: 'kit',
        strategy: byLayout ? 'dom+layout' : bare ? 'none' : 'dom',
        set: targets.set,
        columns: drawn.length,
        headerDrag: !bare,
        move: targets.move,
        distance: targets.distance,
      }),
    }),
    [layout, drawn, everything],
  );
  useColumnsApi(api);
  return (
    <ThemeProvider>
      <BenchControls
        onToggle={byLayout ? toggleInLayout : layout.toggle}
        onMove={byLayout ? moveInLayout : layout.move}
      />
      <div className="stage">
        <DataTable
          data-bench-scroller=""
          data-bench-tick={tick}
          label="Pods"
          rows={rows}
          getRowKey={getRowKey}
          columns={layout.columns}
          layout={bare ? undefined : owned}
          onLayoutChange={bare ? undefined : keep}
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
