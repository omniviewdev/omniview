import {
  useCallback,
  useLayoutEffect,
  useRef,
  useState,
  type RefCallback,
  type RefObject,
} from 'react';
import type { FitInput, FitPlan } from '../TableFit/planFit';
import { createResize, type ResizeFacts } from './resize';
import type { DataTableLayout } from './types';

export type ResizeOptions = Pick<
  ResizeFacts,
  'declared' | 'columns' | 'lead' | 'available' | 'layout'
> & {
  readonly inputs: readonly FitInput[];
  readonly plan: FitPlan;
  /** Without it there is no handle and nothing listens: the table only draws its layout. */
  readonly onLayoutChange: ((next: DataTableLayout) => void) | undefined;
};

export type ColumnResize = {
  /** The ref of the `<table>`: its handles are listened to from there, once for the table. Absent when the table cannot keep a width. */
  readonly table: RefCallback<HTMLTableElement> | undefined;
  /** The ref of the live region where a key says what it did. */
  readonly status: RefObject<HTMLSpanElement | null>;
};

/**
 * The resizing of a table's columns: one controller, listening on the `<table>` (`resize.ts`). It reads the table's facts from a ref that a layout effect
 * writes after every commit that changes them, so that what a drag knows is what the last commit drew and a render never reads the controller. After every commit
 * it is told, so that the first one after a release takes the widths written by hand back.
 */
export function useResize({
  declared,
  columns,
  lead,
  inputs,
  plan,
  available,
  layout,
  onLayoutChange,
}: ResizeOptions): ColumnResize {
  const [resize] = useState(createResize);
  const status = useRef<HTMLSpanElement>(null);
  const facts = useRef<ResizeFacts | null>(null);
  useLayoutEffect(() => {
    facts.current =
      onLayoutChange === undefined
        ? null
        : {
            declared,
            columns,
            lead,
            inputs,
            plan,
            available,
            layout,
            onChange: onLayoutChange,
            status: status.current,
          };
  }, [declared, columns, lead, inputs, plan, available, layout, onLayoutChange]);
  useLayoutEffect(() => {
    resize.settle();
  });
  const table = useCallback(
    (element: HTMLTableElement | null) => {
      if (element === null) {
        return undefined;
      }

      return resize.bind(element, () => facts.current);
    },
    [resize],
  );
  return { table: onLayoutChange === undefined ? undefined : table, status };
}
