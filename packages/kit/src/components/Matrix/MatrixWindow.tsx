import { useEffect, useLayoutEffect, useRef, type ReactNode, type RefObject } from 'react';
import { useVirtualRows } from '../../table/useVirtualRows';
import { heightOf, useMeasure } from '../DataTable/useMeasure';
import type { MatrixViewport } from './Matrix';
import { runAt, type RowPlan } from './rowGroups';
import styles from './Matrix.module.css';

const OVERSCAN = 8;

type WindowProps = {
  readonly region: HTMLDivElement | null;
  readonly probe: RefObject<HTMLSpanElement | null>;
  readonly viewport: MatrixViewport;
  readonly plan: RowPlan;
  readonly tail: string | undefined;
  readonly loaded: number;
  readonly span: number;
  readonly children: (start: number, end: number, showRow: (index: number) => void) => ReactNode;
};

function Spacer({
  height,
  span,
  extent,
}: {
  readonly height: number;
  readonly span: number;
  readonly extent?: number;
}) {
  return (
    <tbody aria-hidden="true">
      <tr>
        <td
          className={styles.spacer}
          colSpan={span}
          data-ov-origin={extent === undefined ? undefined : ''}
          style={{
            '--_height': `${height}px`,
            '--_extent': extent === undefined ? undefined : `${extent}px`,
          }}
        />
      </tr>
    </tbody>
  );
}

export function MatrixWindow({
  region,
  probe,
  viewport,
  plan,
  tail,
  loaded,
  span,
  children,
}: WindowProps) {
  const { count } = plan;
  const height = useMeasure(probe, heightOf, 24);
  const { items, scrollToIndex } = useVirtualRows({
    count,
    getScrollElement: () => region,
    rowHeight: height,
    overscan: OVERSCAN,
  });
  const first = Math.min(count, items[0]?.index ?? 0);
  const lastItem = items.at(-1);
  // With no layout yet (including SSR), a fill viewport starts with one overscan block, never the whole inventory.
  const last = Math.min(
    count,
    lastItem === undefined ? (viewport.maxRows ?? OVERSCAN) : lastItem.index + 1,
  );
  const { resetKey, onRangeChange, endKey, onEndReached } = viewport;
  const range = useRef<{ start: number; end: number; collapsed: RowPlan['collapsed'] } | null>(
    null,
  );
  const reported = useRef<{
    key: string | undefined;
    loaded: number;
    tail: string | undefined;
  } | null>(null);
  useLayoutEffect(() => {
    range.current = null;
    reported.current = null;
    if (region !== null && region.scrollTop !== 0) {
      region.scrollTo({ top: 0, behavior: 'instant' });
    }
  }, [region, resetKey]);

  useEffect(() => {
    // When the snapshot changes above the fold, a scroll event will publish the first window. Never request the old tail.
    if (region === null || (first > 0 && region.scrollTop === 0)) {
      return;
    }

    if (onRangeChange === undefined) {
      range.current = null;
    } else {
      const sourceAt = (index: number) => {
        const run = plan.runs.at(runAt(plan.runs, index))!;
        return run.source + index - run.start;
      };

      const start = last > first ? sourceAt(first) : 0;
      const end = last > first ? sourceAt(last - 1) + 1 : 0;
      if (
        range.current?.start !== start ||
        range.current.end !== end ||
        range.current.collapsed !== plan.collapsed
      ) {
        range.current = { start, end, collapsed: plan.collapsed };
        onRangeChange(start, end);
      }
    }

    if (onEndReached === undefined || last < count) {
      return;
    }

    const previous = reported.current;
    if (
      previous !== null &&
      previous.key === endKey &&
      previous.loaded === loaded &&
      previous.tail === tail
    ) {
      return;
    }

    reported.current = { key: endKey, loaded, tail };
    onEndReached();
  }, [
    region,
    resetKey,
    plan,
    first,
    last,
    onRangeChange,
    count,
    endKey,
    loaded,
    onEndReached,
    tail,
  ]);

  const showRow = (index: number) => {
    if (index * height < (region?.scrollTop ?? 0)) {
      scrollToIndex(index, { align: 'start' });
    }
  };

  return (
    <>
      <Spacer height={first * height} span={span} extent={count * height} />
      {children(first, last, showRow)}
      <Spacer height={(count - last) * height} span={span} />
    </>
  );
}
