import { useCallback, useLayoutEffect, useMemo, useRef } from 'react';
import { Notice } from '../Notice';
import { RovingGroup } from '../RovingGroup';
import styles from './LineChart.module.css';

type Plot = {
  readonly start: number;
  readonly end: number;
  readonly scale: number;
  readonly xOf: (timeMs: number) => number;
};

/** One event, or a nonempty interval if endMs is present. Labels include the time or span. */
export type ChartAnnotation = {
  readonly id: string;
  readonly label: string;
  readonly startMs: number;
  readonly endMs?: number | undefined;
  readonly tone: 'info' | 'warning' | 'error';
};

export type ChartAnnotations = {
  /** At most 32, with unique IDs. Two events may share an instant. */
  readonly items: readonly ChartAnnotation[];
  /** Isolate one visible annotation. null shows the whole set. */
  readonly selectedId: string | null;
  readonly onSelect: (id: string | null) => void;
};

export function annotationLayers(label: string, { items, selectedId, onSelect }: ChartAnnotations, { start, end, scale, xOf }: Plot) {
  if (items.length > 32) {
    return { key: <Notice tone="warning" title="Too many annotations. Show at most 32." /> };
  }

  const ids = new Set<string>();
  const visible: ChartAnnotation[] = [];
  for (const item of items) {
    const { id, startMs, endMs } = item;
    if (!id.trim() || !item.label.trim() || ids.has(id) || !Number.isFinite(startMs) || (endMs !== undefined && (!Number.isFinite(endMs) || endMs <= startMs))) {
      return { key: <Notice tone="warning" title="Invalid annotations. Check labels, IDs and times." /> };
    }

    ids.add(id);
    if (endMs === undefined ? startMs >= start && startMs <= end : startMs < end && endMs > start) {
      visible.push(item);
    }
  }

  if (!visible.length) {
    return undefined;
  }

  const chosen = visible.find(item => item.id === selectedId);
  const instants = new Set<number>();
  return {
    overlay: (
      <svg className={styles.annotations} data-ov-part="annotations" viewBox={`0 0 ${String(scale)} 1`} preserveAspectRatio="none" aria-hidden="true">
        {(chosen ? [chosen] : visible).map(({ id, tone, startMs, endMs }) => {
          const x = xOf(Math.max(start, startMs));
          if (endMs !== undefined) {
            return <rect key={id} className={styles.series} data-ov-tone={tone} x={x} width={xOf(Math.min(end, endMs)) - x} height={1} vectorEffect="non-scaling-stroke" />;
          }

          const coincident = instants.has(startMs);
          instants.add(startMs);
          return <line key={id} className={styles.series} data-ov-tone={tone} data-ov-coincident={coincident || undefined} x1={x} x2={x} y2={1} vectorEffect="non-scaling-stroke" />;
        })}
      </svg>
    ),
    key: (
      <RovingGroup label={`${label} annotations`} wrap gap={4}>
        {visible.map(item => (
          <button key={item.id} className={`${styles.series} ${styles.annotation}`} type="button" data-ov-tone={item.tone} data-ov-band={item.endMs === undefined ? undefined : true}
            aria-pressed={chosen === item} onClick={() => {
              onSelect(chosen === item ? null : item.id); 
            }}>
            {item.label}
          </button>
        ))}
      </RovingGroup>
    ),
  };
}

/** An exact reading. Include its time, unit and any gaps in the prepared text. */
export type ChartStop = { readonly timeMs: number; readonly text: string };

export type ChartInspection = {
  /** Accessible description of this window supplied with the readings. */
  readonly summary: string;
  /** In the plot window, strictly increasing. Include explicit stops for absent readings. */
  readonly stops: readonly ChartStop[];
  /** Link charts with matching stop times. If this instant disappears, supply a new common time to restore inspection. */
  readonly timeMs: number;
  /** Share one stable callback across linked plots to coordinate pending pointer input. */
  readonly onChange: (timeMs: number) => void;
};

// Each controlled group owns at most one queued hover. A key press wins even at an endpoint.
const pending = new WeakMap<ChartInspection['onChange'], () => void>();

function nearest(stops: readonly ChartStop[], time: number) {
  let low = 0;
  let high = stops.length - 1;
  while (low < high) {
    const mid = (low + high) >>> 1;
    if (stops[mid]!.timeMs < time) {
      low = mid + 1;
    } else {
      high = mid;
    }
  }

  return low > 0 && time - stops[low - 1]!.timeMs <= stops[low]!.timeMs - time ? low - 1 : low;
}

type CursorProps = { readonly label: string; readonly plot: Plot; readonly inspection: ChartInspection };

export function Cursor({ label, plot, inspection }: CursorProps) {
  const { start, end, xOf, scale } = plot;
  const { stops, timeMs, onChange } = inspection;
  const valid = useMemo(() => stops.length > 0 && stops.every((stop, i) => stop.timeMs >= start && stop.timeMs <= end && (i === 0 || stop.timeMs > stops[i - 1]!.timeMs) && stop.text.trim() !== ''), [stops, start, end]);
  const frame = useRef<number | null>(null);
  const clientX = useRef(0);
  const cancel = useCallback(() => {
    if (frame.current !== null) {
      cancelAnimationFrame(frame.current);
      frame.current = null;
      pending.delete(onChange);
    }
  }, [onChange]);
  useLayoutEffect(() => cancel, [cancel, timeMs, stops, start, end]);

  const index = valid ? nearest(stops, timeMs) : -1;
  const stop = stops[index];
  if (!stop || stop.timeMs !== timeMs) {
    return null;
  }

  const last = stops.length - 1;
  const select = (next: number) => {
    if (next !== index) {
      onChange(stops[next]!.timeMs);
    }
  };

  const point = (element: HTMLElement, x: number) => {
    const box = element.getBoundingClientRect();
    if (box.width > 0) {
      select(nearest(stops, start + (x - box.left) / box.width * (end - start)));
    }
  };

  const at = xOf(timeMs) / scale;
  return (
    <div role="slider" tabIndex={0} className={styles.cursor} aria-label={`${label} time`} aria-valuemin={0} aria-valuemax={last} aria-valuenow={index} aria-valuetext={stop.text}
      onKeyDown={event => {
        if (event.defaultPrevented || event.nativeEvent.isComposing || event.altKey || event.ctrlKey || event.metaKey || event.shiftKey) {
          return;
        }

        let next: number;
        switch (event.key) {
          case 'Home': next = 0; break;
          case 'End': next = last; break;
          case 'ArrowLeft':
          case 'ArrowDown': next = Math.max(0, index - 1); break;
          case 'ArrowRight':
          case 'ArrowUp': next = Math.min(last, index + 1); break;
          default: return;
        }

        event.preventDefault();
        pending.get(onChange)?.();
        select(next);
      }}
      onPointerDown={event => {
        pending.get(onChange)?.();
        event.currentTarget.focus({ preventScroll: true });
        point(event.currentTarget, event.clientX);
      }}
      onPointerMove={event => {
        clientX.current = event.clientX;
        if (frame.current === null) {
          pending.get(onChange)?.();
          pending.set(onChange, cancel);
          const element = event.currentTarget;
          frame.current = requestAnimationFrame(() => {
            frame.current = null;
            pending.delete(onChange);
            point(element, clientX.current);
          });
        }
      }}
      onPointerUp={event => {
        if (event.pointerType === 'touch' || frame.current !== null) {
          cancel();
          point(event.currentTarget, event.clientX);
        }
      }}
      onPointerLeave={cancel} onPointerCancel={cancel}>
      <span className={styles.guide} style={{ '--_at': at }} />
      <span className={styles.reading} data-ov-edge={at < 0.5 ? 'end' : 'start'}>{stop.text}</span>
    </div>
  );
}
