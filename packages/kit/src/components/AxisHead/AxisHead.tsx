import { useLayoutEffect, useMemo, useRef } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { timeTicks } from '../LineChart/timeTicks';
import { timeWords } from '../LineChart/timeWords';
import styles from './AxisHead.module.css';
import { lanes } from './lanes';
import type { AxisCursor } from './useAxisCursor';

export type AxisHeadProps = {
  readonly cursor: AxisCursor;
  /** What the keys move ("Time in the run"): the name of the control. */
  readonly label: string;
} & DataAttributes;

/** A tick within this share of an end is aligned to it, so that it stays inside the column. */
const END_SHARE = 0.1;
/** The least room between two times of the axis, in px. */
const TICK_ROOM = 8;
/** A key moves the cursor by this share of the axis, ten times as far with Shift. */
const STEP = 0.01;

/** The words of an instant of the axis: the time of day, with seconds on a short axis, and the date when the axis holds more than one. */
function wordsOf({ domain: [start, end], timeZone }: AxisCursor): (time: number) => string {
  const fine = end - start < 10_000 ? 1 : end - start < 600_000 ? 1_000 : 60_000;
  // The ends on whole units, so that an axis that starts between two says no finer time than its length asks; and an instant off the day's start, so
  // that an axis from midnight to midnight still speaks of times.
  const whole = (time: number) => Math.floor(time / fine) * fine;
  const { text } = timeWords([whole(start), whole(end), whole(start) + fine], timeZone);
  return text;
}

/**
 * The line and the readout of a cursor, drawn from the DOM it stands in: the header cell of a `DataTable` column, inside the table's
 * region. Nothing here renders when the cursor moves. Returns how to stop.
 */
function track(root: HTMLElement, cursor: AxisCursor, words: (time: number) => string): () => void {
  const region = root.closest<HTMLElement>('[data-ov-scroll-region]');
  const line = root.querySelector<HTMLElement>('[data-ov-part="cursor"]')!;
  const readout = root.querySelector<HTMLElement>('[data-ov-part="readout"]')!;
  const slider = root.querySelector<HTMLElement>('[role="slider"]')!;
  const [start, end] = cursor.domain;
  let pointer: { readonly x: number; readonly y: number } | undefined;
  // Where the pointer last was: an engine says a move after a scroll that no hand made.
  let last: { readonly x: number; readonly y: number } | undefined;
  let frame = 0;
  // The row the keys read, by its key: the one that last had the focus, or the one Up and Down chose. Its place among the rows changes under it.
  let row: string | undefined;

  // What of the column is in view: its box, less what the pinned columns and the pinned commands of the region cover.
  const view = () => {
    const box = root.getBoundingClientRect();
    if (region === null) {
      return { box, left: box.left, right: box.right, bottom: box.bottom };
    }

    const around = region.getBoundingClientRect();
    const covered = (name: string) => Number.parseFloat(region.style.getPropertyValue(name)) || 0;
    const table = region.querySelector(':scope > table')?.getBoundingClientRect();
    return {
      box,
      left: Math.max(box.left, around.left + covered('--_cover-start')),
      right: Math.min(box.right, around.left + region.clientWidth - covered('--_cover-end')),
      bottom: Math.min(around.top + region.clientHeight, table?.bottom ?? Infinity),
    };
  };

  // The rows of the body that are drawn and have a lane in this column, in their order.
  const laneRows = () => {
    const column = root.closest('th')!.cellIndex;
    return Array.from(
      region?.querySelectorAll<HTMLTableRowElement>(':scope > table > tbody > tr[data-ov-index]') ??
        [],
    ).flatMap((element) => {
      const lane = element.cells[column]?.querySelector(
        '[data-ov-part="lane-cell"], [data-ov-part="span-cell"]',
      );
      const reader = lane == null ? undefined : lanes.get(lane);
      return reader === undefined ? [] : [{ element, reader }];
    });
  };

  // A row that is gone, or scrolled out of what is drawn, has no lane to read.
  const chosen = () => laneRows().find(({ reader }) => reader.row === row);

  // While the slider has the focus, the row it reads is marked.
  const mark = (element: Element | undefined) => {
    region
      ?.querySelector(':scope > table > tbody > [data-ov-axis-row]')
      ?.removeAttribute('data-ov-axis-row');
    element?.setAttribute('data-ov-axis-row', '');
  };

  const ticks = Array.from(root.querySelectorAll<HTMLElement>('[data-ov-part="tick"]'));
  // Where each drawn time stands, from the start of the column.
  let spans: ReadonlyArray<{
    readonly tick: HTMLElement;
    readonly left: number;
    readonly right: number;
  }> = [];

  // Every time where there is room, else every second one, or third: the fewest left out with which no two touch.
  const fit = () => {
    for (const tick of ticks) {
      tick.hidden = false;
    }

    const from = root.getBoundingClientRect().left;
    const boxes = ticks.map((tick) => {
      const { left, right } = tick.getBoundingClientRect();
      return { tick, left: left - from, right: right - from };
    });
    let every = 1;
    while (
      every < boxes.length &&
      boxes.some(
        (each, index) =>
          index >= every &&
          index % every === 0 &&
          each.left < boxes[index - every]!.right + TICK_ROOM,
      )
    ) {
      every += 1;
    }

    boxes.forEach(({ tick }, index) => {
      tick.hidden = index % every !== 0;
    });
    spans = boxes.filter((_, index) => index % every === 0);
  };

  // The time at the cursor stands in the place of the times it would cover: half a time beside it is not readable.
  const cover = (from: number, to: number) => {
    for (const { tick, left, right } of spans) {
      tick.style.visibility = left < to && right > from ? 'hidden' : '';
    }
  };

  const draw = (value: number | undefined, seen = view()) => {
    const { box, left, right, bottom } = seen;
    const x =
      value === undefined || !(end > start)
        ? undefined
        : ((value - start) / (end - start)) * box.width;
    const shown = x !== undefined && box.left + x >= left - 0.5 && box.left + x <= right + 0.5;
    line.hidden = !shown;
    readout.hidden = !shown;
    slider.setAttribute('aria-valuenow', String(Math.round(value ?? start)));
    const said = value === undefined ? 'No time' : words(value);
    const read = slider.ownerDocument.activeElement === slider ? chosen() : undefined;
    mark(read?.element);
    const here =
      read === undefined
        ? ''
        : `, ${read.reader.label}${value === undefined ? '' : `: ${read.reader.at(value)}`}`;
    slider.setAttribute('aria-valuetext', `${said}${here}`);
    if (value === undefined || !shown) {
      cover(Infinity, -Infinity);
    }

    if (value === undefined) {
      return;
    }

    if (shown) {
      // A change of the text node's own value, which the table's observer of its rows' controls does not watch.
      readout.firstChild!.nodeValue = said;
      line.style.height = `${String(Math.max(0, bottom - box.top))}px`;
      line.style.transform = `translateX(${String(Math.min(x, box.width - 1))}px)`;
      // The readout starts at the line in the first half and ends at it in the second, and is held inside the column: in one narrower than its words it
      // ends at the column's end.
      const wide = readout.getBoundingClientRect().width;
      const from = Math.min(Math.max(x > box.width / 2 ? x - wide : x, 0), box.width - wide);
      readout.style.transform = `translateX(${String(from)}px)`;
      cover(from, from + wide);
    }
  };

  // A time the keys put where the column is scrolled out of view, or under a pinned column, is scrolled to.
  const reveal = (value: number) => {
    const { box, left, right } = view();
    if (region === null || !(end > start) || !(box.width > 0)) {
      return;
    }

    const x = box.left + ((value - start) / (end - start)) * box.width;
    if (x < left) {
      region.scrollLeft -= left - x + 8;
    } else if (x > right) {
      region.scrollLeft += x - right + 8;
    }
  };

  const read = () => {
    frame = 0;
    if (pointer === undefined) {
      draw(cursor.value());
      return;
    }

    const seen = view();
    const { box, left, right, bottom } = seen;
    const over =
      pointer.x >= left &&
      pointer.x <= right &&
      pointer.y >= box.top &&
      pointer.y <= bottom &&
      box.width > 0;
    const value = over ? start + ((pointer.x - box.left) / box.width) * (end - start) : undefined;
    if (value === cursor.value()) {
      draw(value, seen);
    } else {
      // `subscribe` below draws it.
      cursor.set(value);
    }
  };

  const schedule = () => {
    frame ||= requestAnimationFrame(read);
  };

  const move = (event: PointerEvent) => {
    if (event.clientX === last?.x && event.clientY === last.y) {
      return;
    }

    last = { x: event.clientX, y: event.clientY };
    pointer = last;
    schedule();
  };

  // The pointer takes away only what the pointer put there.
  const leave = () => {
    last = undefined;
    if (pointer === undefined) {
      return;
    }

    pointer = undefined;
    cancelAnimationFrame(frame);
    frame = 0;
    cursor.set(undefined);
  };

  // Up and Down take the row above or below; with none chosen, the first in view. The table scrolls to it.
  const choose = (by: -1 | 1) => {
    const rows = laneRows();
    const top =
      (region?.getBoundingClientRect().top ?? 0) +
      root.closest('th')!.getBoundingClientRect().height;
    const at = rows.findIndex(({ reader }) => reader.row === row);
    const inView = rows.findIndex(({ element }) => element.getBoundingClientRect().top >= top - 1);
    const next =
      rows[at < 0 ? Math.max(0, inView) : Math.min(rows.length - 1, Math.max(0, at + by))];
    if (next === undefined) {
      return;
    }

    row = next.reader.row;
    const box = next.element.getBoundingClientRect();
    if (region !== null && box.height > 0) {
      const bottom = region.getBoundingClientRect().top + region.clientHeight;
      if (box.top < top) {
        region.scrollTop -= top - box.top;
      } else if (box.bottom > bottom) {
        region.scrollTop += box.bottom - bottom;
      }
    }

    draw(cursor.value());
  };

  const onKey = (event: KeyboardEvent) => {
    const step = (end - start) * STEP * (event.shiftKey ? 10 : 1);
    const value = cursor.value();
    if (event.altKey || event.ctrlKey || event.metaKey) {
      return;
    }

    if (event.key === 'Enter') {
      if (value !== undefined) {
        event.preventDefault();
        chosen()?.reader.select(value);
      }

      return;
    }

    if (event.key === 'ArrowUp' || event.key === 'ArrowDown') {
      event.preventDefault();
      choose(event.key === 'ArrowUp' ? -1 : 1);
      return;
    }

    const next = {
      ArrowLeft: value === undefined ? end : value - step,
      ArrowRight: value === undefined ? start : value + step,
      Home: start,
      End: end,
      Escape: undefined,
    };
    // An Escape with no cursor is left to what stands around the table.
    if (!Object.hasOwn(next, event.key) || (event.key === 'Escape' && value === undefined)) {
      return;
    }

    event.preventDefault();
    event.stopPropagation();
    // The keys have the cursor now: a resting pointer does not take it back.
    pointer = undefined;
    cursor.set(next[event.key as keyof typeof next]);
    const set = cursor.value();
    if (set !== undefined) {
      reveal(set);
    }
  };

  const onRowFocus = (event: Event) => {
    const element = (event.target as Element).closest('tbody > tr[data-ov-index]');
    row = laneRows().find((each) => each.element === element)?.reader.row ?? row;
  };

  const onSliderFocus = () => {
    draw(cursor.value());
  };

  const onSliderBlur = () => {
    mark(undefined);
  };

  const scroll = () => {
    if (cursor.value() !== undefined || pointer !== undefined) {
      schedule();
    }
  };

  const stop = cursor.subscribe((value) => {
    draw(value);
  });
  fit();
  draw(cursor.value());
  const area = region ?? root;
  area.addEventListener('pointermove', move);
  area.addEventListener('pointerleave', leave);
  area.addEventListener('scroll', scroll, { passive: true });
  area.addEventListener('focusin', onRowFocus);
  slider.addEventListener('keydown', onKey);
  slider.addEventListener('focus', onSliderFocus);
  slider.addEventListener('blur', onSliderBlur);
  // Rows that open or close, and a region that changes its size, move the end of the line with no move of the pointer.
  const table = region?.querySelector(':scope > table');
  const sizes = typeof ResizeObserver === 'undefined' ? undefined : new ResizeObserver(scroll);
  // A column made narrower or wider has room for other times. A drag of its edge does this with no render.
  const column =
    typeof ResizeObserver === 'undefined'
      ? undefined
      : new ResizeObserver(() => {
          fit();
          draw(cursor.value());
        });
  column?.observe(root);
  sizes?.observe(area);
  if (table != null) {
    sizes?.observe(table);
  }

  return () => {
    stop();
    sizes?.disconnect();
    column?.disconnect();
    cancelAnimationFrame(frame);
    area.removeEventListener('pointermove', move);
    area.removeEventListener('pointerleave', leave);
    area.removeEventListener('scroll', scroll);
    area.removeEventListener('focusin', onRowFocus);
    slider.removeEventListener('keydown', onKey);
    slider.removeEventListener('focus', onSliderFocus);
    slider.removeEventListener('blur', onSliderBlur);
  };
}

/**
 * The header of a time column (`DataTableColumn.head`): the axis with its times, and the one line of the cursor over the body of the
 * table at the time under the pointer, with that time in words. A keyboard reaches the same: it is a slider, Left and Right move the line
 * (Shift for more), Home and End go to the ends and Escape takes it away. Up and Down choose a row (at first the one that last had the focus); the slider
 * says its name and what stands in it at the time, and Enter takes the span there. A line the pointer put is gone when the pointer leaves the table, and a line is not drawn where
 * pinned columns cover its time. Its column takes the room it is given (`fit: 'flex'` with a `width`), and its lanes take the column's width.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon ruler
 */
export function AxisHead({ cursor, label, ...rest }: AxisHeadProps) {
  const root = useRef<HTMLSpanElement>(null);
  const [start, end] = cursor.domain;
  const words = useMemo(() => wordsOf(cursor), [cursor]);
  const ticks = useMemo(() => timeTicks(start, end, cursor.timeZone), [start, end, cursor]);
  // Before the paint: a frame must not show every time and then thin them.
  useLayoutEffect(() => track(root.current!, cursor, words), [cursor, words, ticks]);

  return (
    <span {...dataAttributes(rest)} ref={root} className={styles.root} data-ov-part="axis-head">
      {ticks.map((tick) => (
        <span
          key={tick.at}
          className={styles.tick}
          aria-hidden="true"
          data-ov-part="tick"
          data-ov-align={
            tick.at < END_SHARE ? 'start' : tick.at > 1 - END_SHARE ? 'end' : undefined
          }
          style={{ '--_at': tick.at }}
        >
          {tick.text}
        </span>
      ))}
      <span className={styles.readout} data-ov-part="readout" aria-hidden="true" hidden>
        {' '}
      </span>
      <span className={styles.line} data-ov-part="cursor" aria-hidden="true" hidden />
      <span
        className={styles.keys}
        role="slider"
        tabIndex={0}
        aria-label={label}
        aria-valuemin={start}
        aria-valuemax={end}
        aria-valuenow={start}
        aria-valuetext="No time"
        onBlur={() => {
          cursor.set(undefined);
        }}
      />
    </span>
  );
}
