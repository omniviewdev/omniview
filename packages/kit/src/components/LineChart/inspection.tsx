import { useCallback, useLayoutEffect, useRef, useState } from 'react';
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
  /** At most 32, with unique IDs. Two events may share an instant. Of more than four, the latest three labels stand under the plot, and a button shows the others. */
  readonly items: readonly ChartAnnotation[];
  /** Isolate one visible annotation. null shows the whole set. */
  readonly selectedId: string | null;
  readonly onSelect: (id: string | null) => void;
};

/** How many labels stand while the others are folded. One fold saves no room, so it takes two. */
const STANDING = 3;

type EventLabelsProps = { readonly label: string; readonly events: readonly ChartAnnotation[]; readonly chosen: ChartAnnotation | undefined; readonly onSelect: ChartAnnotations['onSelect'] };

function EventLabels({ label, events, chosen, onSelect }: EventLabelsProps) {
  const [open, setOpen] = useState(false);
  // The label pressed last: it has the focus, so it stays when it is let go.
  const [pressed, setPressed] = useState<string>();
  const folds = events.length > STANDING + 1;
  const standing = new Set(folds && !open ? [...events].sort((a, b) => a.startMs - b.startMs).slice(-STANDING) : events);
  for (const event of events) {
    if (event === chosen || event.id === pressed) {
      standing.add(event);
    }
  }

  return (
    <RovingGroup label={`${label} annotations`} wrap gap={4}>
      {events.filter(event => standing.has(event)).map(event => (
        <button key={event.id} className={`${styles.series} ${styles.annotation}`} type="button" data-ov-tone={event.tone} data-ov-band={event.endMs === undefined ? undefined : true}
          data-ov-hidden={chosen && chosen !== event ? true : undefined} aria-pressed={chosen === event} onClick={() => {
            setPressed(event.id);
            onSelect(chosen === event ? null : event.id);
          }}>
          {event.label}
        </button>
      ))}
      {folds && (
        <button key="more" className={`${styles.annotation} ${styles.more}`} type="button" aria-expanded={open} onClick={() => {
          setOpen(!open);
        }}>
          {open ? 'Show fewer' : `${String(events.length - standing.size)} more`}
        </button>
      )}
    </RovingGroup>
  );
}

export function annotationLayers(label: string, { items, selectedId, onSelect }: ChartAnnotations, { start, end, scale, xOf }: Plot) {
  if (items.length > 32) {
    return { key: <Notice tone="warning" title="Events are not shown: there are more than 32." /> };
  }

  const ids = new Set<string>();
  const visible: ChartAnnotation[] = [];
  for (const item of items) {
    const { id, startMs, endMs } = item;
    if (!id.trim() || !item.label.trim() || ids.has(id) || !Number.isFinite(startMs) || (endMs !== undefined && (!Number.isFinite(endMs) || endMs <= startMs))) {
      return { key: <Notice tone="warning" title="Events are not shown: one has no label, no ID of its own or no valid time." /> };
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
  const drawn = chosen ? [chosen] : visible;
  // Events at one instant share its line: each draws its own dash of it, so none covers another.
  const shared = new Map<number, { count: number; taken: number }>();
  for (const { startMs, endMs } of drawn) {
    if (endMs === undefined) {
      const at = shared.get(startMs);
      if (at) {
        at.count += 1;
      } else {
        shared.set(startMs, { count: 1, taken: 0 });
      }
    }
  }

  return {
    visible,
    overlay: (
      <svg className={styles.annotations} data-ov-part="annotations" viewBox={`0 0 ${String(scale)} 1`} preserveAspectRatio="none" aria-hidden="true">
        {drawn.map(({ id, tone, startMs, endMs }) => {
          const x = xOf(Math.max(start, startMs));
          if (endMs !== undefined) {
            return <rect key={id} className={styles.series} data-ov-tone={tone} x={x} width={xOf(Math.min(end, endMs)) - x} height={1} vectorEffect="non-scaling-stroke" />;
          }

          const at = shared.get(startMs)!;
          const nth = at.taken;
          at.taken += 1;
          return (
            <line key={id} className={styles.series} data-ov-tone={tone} x1={x} x2={x} y2={1} vectorEffect="non-scaling-stroke"
              strokeDasharray={at.count === 1 ? '4 3' : `4 ${String(5 * at.count - 4)}`} strokeDashoffset={-5 * nth} />
          );
        })}
      </svg>
    ),
    key: <EventLabels label={label} events={visible} chosen={chosen} onSelect={onSelect} />,
  };
}

/** An exact reading. Include its time, unit and any gaps in the prepared text. A line break starts a new line: one line for each series. */
export type ChartStop = { readonly timeMs: number; readonly text: string };

export type ChartInspection = {
  /** Accessible description of this window supplied with the readings. Default: each series' latest, lowest and highest value, as without inspection. */
  readonly summary?: string | undefined;
  /** In the plot window, strictly increasing. Include explicit stops for absent readings. Default: every instant of the series in the window, in the words of `format`. */
  readonly stops?: readonly ChartStop[] | undefined;
  /** The inspected instant, shared by linked charts. `null`, or an instant with no stop here, shows no reading; the next key or pointer move selects one. */
  readonly timeMs: number | null;
  /**
   * The instant under the pointer, or `null` when the pointer leaves. A click or a key holds the instant while the chart has the focus, and Escape lets it go with `null`. Share one stable callback across linked charts: what is
   * held on one is held on all.
   */
  readonly onChange: (timeMs: number | null) => void;
};

/** An inspection with its readings, given or made from the series. */
export type ReadInspection = ChartInspection & { readonly stops: readonly ChartStop[] };

// Each controlled group owns at most one queued hover. A key press wins even at an endpoint.
const pending = new WeakMap<ChartInspection['onChange'], () => void>();
// The cursor of each group that holds its instant, after a click or a key. It holds while it has the focus.
const holders = new WeakMap<ChartInspection['onChange'], HTMLElement>();
const isHeld = (onChange: ChartInspection['onChange']) => {
  const holder = holders.get(onChange);
  return holder?.ownerDocument.activeElement === holder && holder !== undefined;
};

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

const linesOf = (text: string) => text.split('\n').length;

/** The reading that needs the most room (most lines, then most characters), or `null` when a stop is not valid. No stops need none. */
export function tallestReading(stops: readonly ChartStop[], start: number, end: number): string | null {
  let tallest = '';
  let lines = 0;
  let before = -Infinity;
  for (const { timeMs, text } of stops) {
    if (!(timeMs >= start && timeMs <= end && timeMs > before) || text.trim() === '') {
      return null;
    }

    before = timeMs;
    const count = linesOf(text);
    if (count > lines || (count === lines && text.length > tallest.length)) {
      tallest = text;
      lines = count;
    }
  }

  return tallest;
}

/** The stop at the inspected instant, else the nearest one (the last with no instant), which is where a key starts and is not a reading of that instant. */
export function readingAt({ stops, timeMs }: ReadInspection, bucketMs?: number) {
  const near = timeMs === null ? stops.length - 1 : nearest(stops, timeMs);
  if (bucketMs !== undefined && timeMs !== null) {
    // A bucket is the reading of every instant in it, so a finer chart can share its time.
    const index = near > 0 && stops[near]!.timeMs > timeMs ? near - 1 : near;
    const { text, timeMs: from } = stops[index]!;
    return { index, text, exact: from <= timeMs && timeMs < from + bucketMs };
  }

  return { index: near, text: stops[near]!.text, exact: stops[near]!.timeMs === timeMs };
}

type CursorProps = { readonly label: string; readonly plot: Plot; readonly bucketMs?: number | undefined; readonly inspection: ReadInspection; readonly reading: ReturnType<typeof readingAt> };

export function Cursor({ label, plot, bucketMs, inspection, reading: { index, text, exact } }: CursorProps) {
  const { start, end, xOf, scale } = plot;
  const { stops, timeMs, onChange } = inspection;
  const frame = useRef<number | null>(null);
  const clientX = useRef(0);
  const touched = useRef({ x: 0, y: 0 });
  const cancel = useCallback(() => {
    if (frame.current !== null) {
      cancelAnimationFrame(frame.current);
      frame.current = null;
      pending.delete(onChange);
    }
  }, [onChange]);
  useLayoutEffect(() => cancel, [cancel, stops, start, end]);
  // A queued move is answered after the time it was queued at was drawn anew.
  const shown = useRef({ index, exact });
  useLayoutEffect(() => {
    shown.current = { index, exact };
  }, [index, exact]);

  const last = stops.length - 1;
  const select = (next: number) => {
    if (!shown.current.exact || next !== shown.current.index) {
      onChange(stops[next]!.timeMs);
    }
  };

  const point = (element: HTMLElement, x: number) => {
    const box = element.getBoundingClientRect();
    if (box.width > 0) {
      const time = start + (x - box.left) / box.width * (end - start);
      const under = bucketMs === undefined ? undefined : readingAt({ stops, timeMs: time, onChange }, bucketMs);
      select(under?.exact ? under.index : nearest(stops, time));
    }
  };

  // With no reading shown, the first step shows the nearest one.
  const step = (count: number) => (exact ? Math.min(last, Math.max(0, index + count)) : index);

  const at = Math.max(0, xOf(stops[index]!.timeMs) / scale);
  const width = bucketMs === undefined ? undefined : Math.min(1, xOf(Math.min(stops[index]!.timeMs + bucketMs, stops[index + 1]?.timeMs ?? Infinity)) / scale) - at;

  return (
    <div role="slider" tabIndex={0} className={styles.cursor} aria-label={`${label}, time cursor`} aria-valuemin={0} aria-valuemax={last} aria-valuenow={index} aria-valuetext={exact ? text : 'No reading selected'}
      onKeyDown={event => {
        if (event.defaultPrevented || event.nativeEvent.isComposing || event.altKey || event.ctrlKey || event.metaKey) {
          return;
        }

        if (event.key === 'Escape') {
          pending.get(onChange)?.();
          holders.delete(onChange);
          // With nothing to let go the key is the page's.
          if (timeMs !== null) {
            event.preventDefault();
            event.stopPropagation();
            onChange(null);
          }

          return;
        }

        // The keys of a TimeAxis handle: Shift takes ten steps, and a Page key goes further, Page Up to a later time.
        const arrow = event.shiftKey ? 10 : 1;
        const page = Math.max(1, Math.round(last / 10));
        let next: number;
        switch (event.key) {
          case 'Home': next = 0; break;
          case 'End': next = last; break;
          case 'ArrowLeft':
          case 'ArrowDown': next = step(-arrow); break;
          case 'ArrowRight':
          case 'ArrowUp': next = step(arrow); break;
          case 'PageDown': next = step(-page); break;
          case 'PageUp': next = step(page); break;
          default: return;
        }

        event.preventDefault();
        pending.get(onChange)?.();
        holders.set(onChange, event.currentTarget);
        select(next);
      }}
      onPointerDown={event => {
        if (event.button !== 0) {
          return;
        }

        pending.get(onChange)?.();
        // A touch may be the start of a scroll: it selects when it moves across or lifts.
        if (event.pointerType === 'touch') {
          touched.current = { x: event.clientX, y: event.clientY };
          return;
        }

        // Or a drag selects the text beside the chart.
        event.preventDefault();
        const element = event.currentTarget;
        element.focus({ preventScroll: true });
        holders.set(onChange, element);
        // A drag keeps its chart beyond the plot, to the first and the last stop.
        if (typeof element.setPointerCapture === 'function') {
          element.setPointerCapture(event.pointerId);
        }

        point(element, event.clientX);
      }}
      onPointerMove={event => {
        if (event.pointerType === 'touch' && Math.abs(event.clientX - touched.current.x) <= Math.abs(event.clientY - touched.current.y)) {
          return;
        }

        // Only a drag moves a held instant.
        if (event.pointerType !== 'touch' && event.buttons !== 1 && isHeld(onChange)) {
          return;
        }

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
      onPointerLeave={event => {
        if (event.pointerType === 'touch') {
          // The last move inside the plot counts, also when the finger leaves before its frame.
          if (frame.current !== null) {
            cancel();
            point(event.currentTarget, clientX.current);
          }
        } else if (!isHeld(onChange)) {
          cancel();
          onChange(null);
        }
      }}
      onPointerCancel={cancel}>
      {exact ? <span className={styles.guide} style={{ '--_at': at, '--_width': width }} data-ov-part="guide" data-ov-bucket={width === undefined ? undefined : true} /> : null}
    </div>
  );
}
