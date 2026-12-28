// The column sets of the COLUMN workloads (bench/table/columns.mjs: CR resize, CV visibility, CO reorder, CH horizontal scroll), and the
// caller-side state that visibility and reorder are today.
//
//   narrow  the five columns of `columns.tsx` (Name with its namespace, Ready, Status, Restarts, Age): the table never scrolls sideways
//   wide    sixteen columns: those five plus eleven more, so that the table is wider than its 1,117 px stage and scrolls sideways.
//           Seven are `fixed` (Ready, Status, Restarts, Age, CPU, Memory, Priority), eight `flex` (Namespace, Node, IP, Controller,
//           Created, Selector, QoS class, Scheduler) and one is the identity (`id`, pinned by the planner together with the selection column)
//
// The rows are the real Pod rows of the corpus, which carry ten fields. The columns that read a field the corpus has (Namespace, Node, IP)
// show it ("—" when the Pod has none: 5,000 of the 5,025 Pods are Pending and have no node or address). The others are DERIVED from them,
// once per row object and kept in a WeakMap, so that `text` and `sortKey` are O(1) after the first read, as the kit requires of a column
// (the fit and the sort read them for every row): Controller is the name without its generated tail, Created the creation time as text,
// Selector a label selector built from the controller, QoS class, CPU, Memory and Priority are a stable hash of the key. A derived column
// is real in cost (a cell, a text to measure, a key to sort) and invented in content: a measurement on it is diagnostic, like the corpus.
import { type DataTableColumn } from '@omniviewdev/kit';
import { useCallback, useMemo, useRef, useState } from 'react';
import { createColumns } from './columns';
import type { Row } from './harness';

export type ColumnSet = 'narrow' | 'wide';
type Cells = 'plain' | 'real';
export type Derived = {
  readonly controller: string;
  readonly created: string;
  readonly selector: string;
  readonly qos: string;
  readonly cpu: string;
  readonly memory: string;
  readonly priority: number;
};

const QOS = [
  'BestEffort',
  'BestEffort',
  'BestEffort',
  'BestEffort',
  'BestEffort',
  'Burstable',
  'Burstable',
  'Guaranteed',
] as const;

/** FNV-1a over the row's key: the same row gives the same derived values in every run and every engine. */
function hash(text: string): number {
  let value = 0x811c9dc5;
  for (let index = 0; index < text.length; index += 1) {
    value ^= text.charCodeAt(index);
    value = Math.imul(value, 0x01000193);
  }

  return value >>> 0;
}

const derivedOf = new WeakMap<Row, Derived>();

export function derive(row: Row): Derived {
  let derived = derivedOf.get(row);
  if (derived === undefined) {
    const stem = row.name.slice(0, row.name.length - row.nameTail);
    const bits = hash(row.key);
    derived = {
      controller: stem,
      created:
        row.createdAt === undefined
          ? ''
          : new Date(row.createdAt).toISOString().slice(0, 19).replace('T', ' '),
      selector: `app.kubernetes.io/name=${stem}`,
      qos: QOS[bits % QOS.length] ?? 'BestEffort',
      cpu: `${(bits >>> 4) % 400}m`,
      memory: `${((bits >>> 12) % 900) + 4}Mi`,
      priority: bits % 16 === 0 ? 1000 : 0,
    };
    derivedOf.set(row, derived);
  }

  return derived;
}

/** The ids of the wide set, in their order. */
export const WIDE_IDS = [
  'name',
  'namespace',
  'ready',
  'status',
  'restarts',
  'age',
  'node',
  'ip',
  'controller',
  'created',
  'selector',
  'qos',
  'cpu',
  'memory',
  'priority',
  'scheduler',
] as const;

/**
 * The columns of a set, built once per page (a table input must keep its identity). `count` counts every cell's render into
 * `window.__cellRenders`; the identity cell counts into `window.__cellCalls` too (columns.tsx), which is one call per row rendered.
 */
export function createColumnSet(
  set: ColumnSet,
  cells: Cells,
  count: boolean,
): ReadonlyArray<DataTableColumn<Row>> {
  const narrow = createColumns(cells, count);
  const countedAll = (cell: DataTableColumn<Row>['cell']): DataTableColumn<Row>['cell'] =>
    count
      ? (row) => {
          window.__cellRenders = (window.__cellRenders ?? 0) + 1;
          return cell(row);
        }
      : cell;
  const counted = narrow.map((column) => ({ ...column, cell: countedAll(column.cell) }));
  if (set === 'narrow') {
    return counted;
  }

  const real = cells === 'real';
  const textCell = (read: (row: Row) => string): DataTableColumn<Row>['cell'] =>
    countedAll(real ? (row) => <span>{read(row)}</span> : read);
  const byId = new Map(counted.map((column) => [column.id, column]));
  const pick = (id: string): DataTableColumn<Row> => {
    const column = byId.get(id);
    if (column === undefined) {
      throw new Error(`no narrow column ${id}`);
    }

    return column;
  };
  const flex = (
    id: string,
    header: string,
    read: (row: Row) => string,
    sortable = true,
  ): DataTableColumn<Row> => ({
    id,
    header,
    fit: 'flex',
    ...(sortable ? { sortKey: read } : {}),
    text: read,
    cell: textCell(read),
  });
  const metric = (
    id: string,
    header: string,
    width: number,
    read: (row: Row) => string,
    key: (row: Row) => number,
  ): DataTableColumn<Row> => ({
    id,
    header,
    fit: 'fixed',
    width,
    align: 'end',
    sortKey: key,
    sortKind: 'number',
    cell: textCell(read),
  });
  const parts: Record<string, DataTableColumn<Row>> = {
    name: pick('name'),
    namespace: flex('namespace', 'Namespace', (row) => row.namespace),
    ready: pick('ready'),
    status: pick('status'),
    restarts: pick('restarts'),
    age: pick('age'),
    node: flex('node', 'Node', (row) => row.node ?? '—'),
    ip: flex('ip', 'IP', (row) => row.ip ?? '—'),
    controller: flex('controller', 'Controller', (row) => derive(row).controller),
    created: flex('created', 'Created', (row) => derive(row).created),
    selector: flex('selector', 'Selector', (row) => derive(row).selector, false),
    qos: flex('qos', 'QoS class', (row) => derive(row).qos),
    cpu: metric(
      'cpu',
      'CPU',
      80,
      (row) => derive(row).cpu,
      (row) => Number.parseInt(derive(row).cpu, 10),
    ),
    memory: metric(
      'memory',
      'Memory',
      88,
      (row) => derive(row).memory,
      (row) => Number.parseInt(derive(row).memory, 10),
    ),
    priority: metric(
      'priority',
      'Priority',
      88,
      (row) => String(derive(row).priority),
      (row) => derive(row).priority,
    ),
    scheduler: flex('scheduler', 'Scheduler', () => 'default-scheduler'),
  };
  return WIDE_IDS.map((id) => {
    const column = parts[id];
    if (column === undefined) {
      throw new Error(`no wide column ${id}`);
    }

    return column;
  });
}

/** What each workload operates on, from the page's query string (the runner passes it; the defaults are the wide set's). */
export type ColumnTargets = {
  readonly set: ColumnSet;
  /** The column CV hides and shows. */
  readonly toggle: string;
  /** The column CO moves, and by how many positions (forward, then back). */
  readonly move: string;
  readonly distance: number;
};

export function columnTargets(params: URLSearchParams): ColumnTargets {
  const set: ColumnSet = params.get('cols') === 'narrow' ? 'narrow' : 'wide';
  const narrow = set === 'narrow';
  return {
    set,
    toggle: params.get('toggle') ?? (narrow ? 'status' : 'controller'),
    move: params.get('move') ?? (narrow ? 'ready' : 'status'),
    distance: Number(params.get('distance') ?? (narrow ? 3 : 5)),
  };
}

export type ColumnLayout = {
  /** The visible columns in order: the array a caller hands to the table. It is a new array when, and only when, visibility or order changed. */
  readonly columns: ReadonlyArray<DataTableColumn<Row>>;
  /** The ids of `columns`, in order. */
  readonly ids: readonly string[];
  /** One CV operation: hide the target column, or show it again. */
  readonly toggle: () => void;
  /** One CO operation: move the target `distance` positions forward, then back, alternately. */
  readonly move: () => void;
  readonly reset: () => void;
};

const NONE: ReadonlySet<string> = new Set<string>();

/**
 * Visibility and order as a caller owns them today: two pieces of state and a memoised array of the columns that are shown, in order. This is
 * the ONLY way the kit's table takes either: a change of the array re-renders every mounted row, and the fit starts again.
 */
export function useColumnLayout(
  all: ReadonlyArray<DataTableColumn<Row>>,
  targets: ColumnTargets,
): ColumnLayout {
  const initial = useMemo(() => all.map((column) => column.id), [all]);
  const [hidden, setHidden] = useState<ReadonlySet<string>>(NONE);
  const [order, setOrder] = useState<readonly string[]>(initial);
  const byId = useMemo(() => new Map(all.map((column) => [column.id, column])), [all]);
  const columns = useMemo(() => {
    const shown: Array<DataTableColumn<Row>> = [];
    for (const id of order) {
      const column = byId.get(id);
      if (column !== undefined && !hidden.has(id)) {
        shown.push(column);
      }
    }

    return shown;
  }, [order, hidden, byId]);
  const ids = useMemo(() => columns.map((column) => column.id), [columns]);
  const forward = useRef(true);
  const toggle = useCallback(() => {
    setHidden((current) => {
      const next = new Set(current);
      if (!next.delete(targets.toggle)) {
        next.add(targets.toggle);
      }

      return next;
    });
  }, [targets.toggle]);
  const move = useCallback(() => {
    const direction = forward.current ? 1 : -1;
    forward.current = !forward.current;
    setOrder((current) => {
      const from = current.indexOf(targets.move);
      if (from < 0) {
        return current;
      }

      // The identity column stays first; a move never takes a column past either end.
      const to = Math.min(current.length - 1, Math.max(1, from + direction * targets.distance));
      const next = current.slice();
      next.splice(from, 1);
      next.splice(to, 0, targets.move);
      return next;
    });
  }, [targets.move, targets.distance]);
  const reset = useCallback(() => {
    forward.current = true;
    setHidden(NONE);
    setOrder(initial);
  }, [initial]);
  return { columns, ids, toggle, move, reset };
}
