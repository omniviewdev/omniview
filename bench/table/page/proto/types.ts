import type { CSSProperties } from 'react';
import type { DataAttributes } from '../../../../packages/kit/src/shared/dataAttributes';
import type {
  DataTableColumn,
  DataTableSelection,
  DataTableSort,
} from '../../../../packages/kit/src/components/DataTable/types';

export type { DataTableColumn, DataTableSelection, DataTableSort };

/** A `style` with custom properties (the kit types its own `--_*` on `CSSProperties`; the bench types any). */
export type Style = CSSProperties & { [custom: `--${string}`]: string | undefined };

/**
 * How a drag on a header's edge reaches the screen: the one thing the prototypes differ in.
 *   none      no handle at all: the fork as a control, to be compared with the built kit
 *   state     P-A  the widths are React state of the table, set once per animation frame while the pointer moves
 *   dom       P-B  the planner runs outside React and the result is written to the `<col>`s and the `<table>` once per frame; React commits once, at the end
 *   tanstack  P-C  TanStack Table v9's own column sizing and resizing (`onChange` mode), the table subscribed to no state, the widths in CSS variables written by a layout effect
 *   end       P-D  only a guide line moves while the pointer does; React commits once, at the end
 *   columns   P-E  the naive caller: every step goes through the `columns` array the parent hands the table (a column of the width the drag asks for)
 */
export type ResizeStrategy = 'none' | 'state' | 'dom' | 'tanstack' | 'end' | 'columns';

export type ProtoTableProps<TRow> = {
  readonly label: string;
  readonly rows: readonly TRow[];
  readonly getRowKey: (row: TRow) => string;
  readonly columns: ReadonlyArray<DataTableColumn<TRow>>;
  readonly lines?: 1 | 2 | undefined;
  readonly sort?: DataTableSort | undefined;
  readonly onSortChange?: ((sort: DataTableSort) => void) | undefined;
  readonly selection?: DataTableSelection<TRow> | undefined;
  readonly rowsAreImmutable?: boolean | undefined;
  readonly resize: ResizeStrategy;
  /** `state` only: commit each step inside the animation frame that asked for it (`flushSync`), instead of leaving it to React's scheduler. */
  readonly flush?: 'sync' | 'async' | undefined;
  /** `content-visibility: auto` with an intrinsic size on the rows, or on the cells (the orthogonal toggle). */
  readonly contentVisibility?: 'row' | 'cell' | undefined;
  /** `columns` only: the parent owns the widths; a drag asks for one by this call. */
  readonly onColumnWidth?: ((id: string, width: number) => void) | undefined;
} & DataAttributes;
