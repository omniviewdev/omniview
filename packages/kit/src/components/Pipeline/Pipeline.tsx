import { memo, useState, type KeyboardEvent, type ReactElement } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { StatusRole } from '../Status';
import { hasStatusGlyph } from '../Status/roles';
import { StatusGlyph, statusPaintClass } from '../Status/StatusGlyph';
import styles from './Pipeline.module.css';

export type PipelineStage = {
  /** Stable and unique across the pipeline. */
  readonly id: string;
  readonly label: string;
  /** The state in the caller's own words. Its role supplies the glyph and tint. */
  readonly status: string;
  readonly role: StatusRole;
  /** Progress waiting to start: a clock rather than the loader. */
  readonly queued?: boolean | undefined;
  /** A formatted duration, when known. */
  readonly elapsed?: string | undefined;
  /** IDs in the preceding column. Omit to join all its stages; an empty list draws no incoming lines. */
  readonly from?: readonly string[] | undefined;
};

export type PipelineProps = {
  /** The accessible name of the group. */
  readonly label: string;
  /** Columns in dependency order, with parallel stages listed from top to bottom. */
  readonly columns: ReadonlyArray<readonly PipelineStage[]>;
  readonly selectedId?: string | undefined;
  readonly onSelect: (id: string) => void;
  /** Enable motion for live work. At most three loaders turn, in reading order. Omit while paused or showing history. */
  readonly live?: boolean | undefined;
} & DataAttributes;

type Columns = PipelineProps['columns'];

const isQueued = (stage: PipelineStage) => stage.role === 'progress' && stage.queued === true;
const connects = (source: PipelineStage, target: PipelineStage) => target.from === undefined || target.from.includes(source.id);

// Each column's grid divides its height into equal tracks. Both the curves and horizontal navigation use their midpoints.
const midpoint = (row: number, count: number) => (row + 0.5) * 100 / count;

function moveFocus(event: KeyboardEvent<HTMLButtonElement>, previous: ColumnProps['previous'], next: ColumnProps['next'], stage: PipelineStage, y: number) {
  if (event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) {
    return;
  }

  const button = event.currentTarget;
  let target: Element | null | undefined;
  if (event.key === 'ArrowUp' || event.key === 'ArrowDown') {
    target = event.key === 'ArrowUp' ? button.previousElementSibling : button.nextElementSibling;
  } else if (event.key === 'ArrowLeft' || event.key === 'ArrowRight') {
    const isForward = event.key === 'ArrowRight';
    const adjacent = isForward ? next : previous;
    if (!adjacent?.length) {
      return;
    }

    // Prefer a connected stage. An independent branch is still reachable by its position.
    let closest = Math.floor(y * adjacent.length / 100);
    let distance = Infinity;
    for (const [slot, peer] of adjacent.entries()) {
      const delta = Math.abs(midpoint(slot, adjacent.length) - y);
      if (delta < distance && (isForward ? connects(stage, peer) : connects(peer, stage))) {
        closest = slot;
        distance = delta;
      }
    }

    const column = isForward ? button.parentElement?.nextElementSibling : button.parentElement?.previousElementSibling;
    target = column?.children[closest];
  }

  if (target instanceof HTMLButtonElement) {
    event.preventDefault();
    event.stopPropagation();
    target.focus();
  }
}

/** No change (undefined) leaves a signal alone. A new layout or batch update (null) resets it instead of lighting up a whole path. */
function singleChange(before: Columns, after: Columns): string | null | undefined {
  if (before.length !== after.length) {
    return null;
  }

  let changed: string | undefined;
  for (const [index, column] of after.entries()) {
    const previous = before[index];
    if (previous === column) {
      continue;
    }

    if (previous?.length !== column.length) {
      return null;
    }

    for (const [row, stage] of column.entries()) {
      const old = previous[row];
      if (old?.id !== stage.id) {
        return null;
      }

      if (old.role !== stage.role || old.status !== stage.status || isQueued(old) !== isQueued(stage)) {
        if (changed !== undefined || isQueued(stage)) {
          return null;
        }

        changed = stage.id;
      }
    }
  }

  return changed;
}

type Signal = { readonly columns: Columns | undefined; readonly id: string | null; readonly serial: number };

function useStageSignal(columns: Columns | undefined) {
  const [signal, setSignal] = useState<Signal>(() => ({ columns, id: null, serial: 0 }));
  if (signal.columns !== columns) {
    const id = signal.columns === undefined || columns === undefined ? null : singleChange(signal.columns, columns);
    if (id !== undefined) {
      setSignal({ columns, id, serial: signal.serial + 1 });
    }
  }

  return signal;
}

// Consume a finished signal even under reduced motion. A later preference change must not replay an old verdict.
function StageChange() {
  const [done, setDone] = useState(false);
  return done ? null : (
    <span
      className={styles.change}
      data-ov-part="change"
      onAnimationEnd={() => {
        setDone(true);
      }}
    />
  );
}

type ColumnProps = {
  readonly column: readonly PipelineStage[];
  readonly previous: readonly PipelineStage[] | undefined;
  readonly next: readonly PipelineStage[] | undefined;
  readonly selectedId: string | undefined;
  readonly signal: Signal | undefined;
  readonly lastMovingRow: number;
  readonly onSelect: PipelineProps['onSelect'];
};

// Neighbours determine incoming curves and horizontal navigation. No other column affects this one.
const Column = memo(function Column({ column, previous, next, selectedId, signal, lastMovingRow, onSelect }: ColumnProps) {
  const curves: ReactElement[] = [];
  const buttons: ReactElement[] = [];
  for (const [row, stage] of column.entries()) {
    let sources = '';
    if (previous !== undefined && stage.from?.length !== 0) {
      const to = midpoint(row, column.length);
      for (const [slot, source] of previous.entries()) {
        if (!connects(source, stage)) {
          continue;
        }

        sources += sources === '' ? source.label : `, ${source.label}`;
        const from = midpoint(slot, previous.length);
        curves.push(
          <path key={`${slot}:${row}`} data-ov-role={source.role} vectorEffect="non-scaling-stroke" d={`M0 ${from} C60 ${from} 40 ${to} 100 ${to}`} />,
        );
      }
    }

    buttons.push(
      <button
        key={stage.id}
        type="button"
        className={styles.stage}
        aria-pressed={stage.id === selectedId}
        aria-description={sources === '' ? undefined : `Depends on: ${sources}`}
        data-ov-part="stage"
        data-ov-active={stage.role === 'progress' && !stage.queued}
        onClick={() => {
          onSelect(stage.id);
        }}
        onKeyDown={(event) => {
          moveFocus(event, previous, next, stage, midpoint(row, column.length));
        }}
      >
        {hasStatusGlyph(stage.status) ? (
          <span className={statusPaintClass(styles.marker, stage.role, true)} data-ov-role={stage.role} aria-hidden="true">
            <StatusGlyph role={stage.role} queued={stage.queued} motion={row <= lastMovingRow ? 'auto' : 'still'} />
            {signal?.id === stage.id ? <StageChange key={signal.serial} /> : null}
          </span>
        ) : null}
        <span className={styles.words}>
          <span className={styles.name} data-ov-clip="">{stage.label}</span>{' '}
          <span className={styles.status} data-ov-clip="">{stage.status}</span>{' '}
          {stage.elapsed ? <span className={styles.elapsed} data-ov-clip="">{stage.elapsed}</span> : null}
        </span>
      </button>,
    );
  }

  return (
    <div className={styles.column}>
      {buttons}
      {curves.length > 0 ? (
        <svg className={styles.connections} data-ov-part="connections" aria-hidden="true" viewBox="0 0 100 100" preserveAspectRatio="none">
          {curves}
        </svg>
      ) : null}
    </div>
  );
});

// Parallel work keeps its words, tint and glyph even beyond the motion budget.
const MAX_SPINNERS = 3;

/**
 * Selectable stages in dependency order. Up and down move within a column; left and right follow the nearest branch. Each stage is also a Tab stop.
 * Only a live status change signals its stage, never a selection or an elapsed-time tick.
 * @category Status & feedback
 * @icon route
 */
export function Pipeline({ label, columns, selectedId, onSelect, live = false, ...rest }: PipelineProps) {
  const signal = useStageSignal(live ? columns : undefined);
  const parts: ReactElement[] = [];
  let remaining = live ? MAX_SPINNERS : 0;
  for (const [index, column] of columns.entries()) {
    if (column.length === 0) {
      continue;
    }

    let lastMovingRow = -1;
    let selected: string | undefined;
    let change: Signal | undefined;
    for (const [row, stage] of column.entries()) {
      if (stage.id === selectedId) {
        selected = selectedId;
      }

      if (stage.id === signal.id) {
        change = signal;
      }

      if (remaining > 0 && stage.role === 'progress' && !stage.queued && hasStatusGlyph(stage.status)) {
        lastMovingRow = row;
        remaining--;
      }
    }

    parts.push(
      <Column
        key={index}
        column={column}
        previous={columns[index - 1]}
        next={columns[index + 1]}
        selectedId={selected}
        signal={change}
        lastMovingRow={lastMovingRow}
        onSelect={onSelect}
      />,
    );
  }

  return parts.length === 0 ? null : (
    <div {...dataAttributes(rest)} className={styles.root} role="group" aria-label={label} data-ov-part="pipeline" data-ov-live={live}>
      {parts}
    </div>
  );
}
