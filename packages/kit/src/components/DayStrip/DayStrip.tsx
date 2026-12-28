import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { useSlots } from '../../shared/useSlots';
import { MONTHS } from '../TimeAxis/format';
import { resolveZone } from '../TimeAxis/zone';
import { dayOf, daysUntil } from './days';
import styles from './DayStrip.module.css';

export type DayItem = {
  /** Any instant of the day, in epoch milliseconds. */
  readonly at: number;
  /** How many happened in the day. Absent: not known, which is no data and never a zero. */
  readonly count?: number | undefined;
  /** How many of `count` failed. */
  readonly failed?: number | undefined;
  /** A mark above the day, in words ("Release"): part of its tip. */
  readonly mark?: string | undefined;
  /** Something of this day is still waiting: an outline round the day. */
  readonly waiting?: true | undefined;
};

export type DayStripProps = {
  /** What is counted ("Changes to parse"): the start of the accessible name of the one image the strip is. */
  readonly label: string;
  /** An instant of the last day drawn, in epoch milliseconds. */
  readonly end: number;
  /** How many calendar days are drawn, the last one that of `end`. */
  readonly days: number;
  /** The zone whose calendar the days are of. Default: the viewer's. */
  readonly timeZone?: string | undefined;
  /** What each day has; the items of one day add up. A day with none has no data, which is not zero. */
  readonly items: readonly DayItem[];
  /** Takes a day, by a click or by the keys (the strip is then a slider): the first instant of that day. */
  readonly onSelect?: ((day: number) => void) | undefined;
} & DataAttributes;

const PITCH = 9;
const HEIGHT = 16;
/** A day is 8 by 12 px under the 4 px of its mark. */
const TOP = 4;
const TALL = HEIGHT - TOP;
const STEPS = 5;

const box = (x: number, y: number, width: number, height: number) =>
  `M${String(x)} ${String(y)}h${String(width)}v${String(height)}h${String(-width)}z`;
const frame = (x: number) => box(x, TOP, 8, TALL) + box(x + 1, TOP + 1, 6, TALL - 2);

const known = (value: number | undefined): value is number =>
  value !== undefined && Number.isFinite(value);

/** What a day's items add up to. A figure none of them knows stays unknown; `partly` says that one does not know the count another does. */
type Day = DayItem & { readonly partly?: boolean | undefined };

const plus = (a: number | undefined, b: number | undefined) =>
  known(a) ? (known(b) ? a + Math.max(0, b) : a) : known(b) ? Math.max(0, b) : undefined;

function added(held: Day | undefined, item: DayItem): Day {
  return {
    at: item.at,
    count: plus(held?.count, item.count),
    failed: plus(held?.failed, item.failed),
    mark:
      held?.mark === undefined
        ? item.mark
        : item.mark === undefined
          ? held.mark
          : `${held.mark}, ${item.mark}`,
    waiting: held?.waiting ?? item.waiting,
    partly: held !== undefined && (held.partly === true || known(held.count) !== known(item.count)),
  };
}

const days_ = (count: number) => `${String(count)} ${count === 1 ? 'day' : 'days'}`;

/**
 * One row's calendar days, newest last. A day's shade is its count against the busiest day of this row; the failed share fills it from
 * the bottom in the error tone; one mark stands above it and an outline says something still waits. A day with no data is an empty
 * outline and a day of zero is a filled empty cell. Days are of the zone's calendar, so a day of a clock change is one day.
 *
 * A part of its own and not `Heatmap` (size `micro`): a heatmap cell is one element with one paint, and it holds no share, no mark and
 * no outline; ninety of them in each of thousands of rows is also ninety elements a row. This is at most ten paths a row.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon calendar-clock
 */
export function DayStrip({ label, end, days, timeZone, items, onSelect, ...rest }: DayStripProps) {
  const zone = resolveZone('local', timeZone);
  const places = Number.isFinite(days) ? Math.max(0, Math.floor(days)) : 0;
  const calendar = daysUntil(end, places, zone);
  const slots = Array.from<Day | undefined>({ length: places });
  for (const item of items) {
    const slot = dayOf(calendar, item.at);
    if (slot >= 0) {
      slots[slot] = added(slots[slot], item);
    }
  }

  let busiest = 0;
  let total = 0;
  let failures = 0;
  let unknown = 0;
  let waiting = 0;
  for (const item of slots) {
    if (known(item?.count)) {
      busiest = Math.max(busiest, item.count);
      total += item.count;
    } else {
      unknown += 1;
    }

    failures += item?.failed ?? 0;
    waiting += item?.waiting ? 1 : 0;
  }

  const shades = Array.from({ length: STEPS }, () => '');
  let none = '';
  let zero = '';
  let fail = '';
  let marks = '';
  let waits = '';
  slots.forEach((item, slot) => {
    const x = slot * PITCH;
    const count = item?.count;
    const failed = item?.failed ?? 0;
    if (!known(count)) {
      none += frame(x);
    } else if (count <= 0) {
      zero += box(x, TOP, 8, TALL);
    } else {
      shades[Math.min(STEPS, Math.ceil((count / busiest) * STEPS)) - 1] += box(x, TOP, 8, TALL);
    }

    // A failure that is known is drawn, whatever is known of the count: without one, as a foot of the cell.
    if (failed > 0) {
      const share = known(count) && count > 0 ? Math.min(1, failed / count) : 1 / 3;
      const height = Math.max(2, Math.round(share * TALL));
      fail += box(x, HEIGHT - height, 8, height);
    }

    if (item?.mark !== undefined) {
      marks += `M${String(x + 1)} 0h6l-3 3z`;
    }

    if (item?.waiting) {
      waits += frame(x);
    }
  });

  const words = (slot: number) => {
    const date = new Date(calendar.numbers[slot]! * 86_400_000);
    const item = slots[slot];
    const count = item?.count;
    const failed = item?.failed ?? 0;
    const said = [
      known(count)
        ? `${item?.partly ? 'at least ' : ''}${String(count)}`
        : failed > 0
          ? 'no count'
          : 'no data',
    ];
    if (failed > 0) {
      said.push(`${String(failed)} failed`);
    }

    if (item?.mark !== undefined) {
      said.push(item.mark);
    }

    if (item?.waiting) {
      said.push('waiting');
    }

    return `${MONTHS[date.getUTCMonth()] ?? ''} ${String(date.getUTCDate())}: ${said.join(', ')}`;
  };

  const partly = slots.some((item) => item?.partly);
  const said = [
    unknown === places ? 'no data' : `${partly ? 'at least ' : ''}${String(total)} in all`,
  ];
  if (failures > 0) {
    said.push(`${String(failures)} failed`);
  }

  if (unknown > 0 && unknown < places) {
    said.push(`${days_(unknown)} with no data`);
  }

  if (waiting > 0) {
    said.push(`${days_(waiting)} waiting`);
  }

  const strip = useSlots(
    `${label}, ${days_(places)}: ${said.join(', ')}`,
    places,
    PITCH,
    words,
    onSelect === undefined
      ? undefined
      : (slot) => {
          onSelect(calendar.starts[slot]!);
        },
  );
  const path = (part: string, d: string, step?: number) =>
    d === '' ? null : (
      <path
        key={step ?? part}
        className={styles[part]}
        data-ov-part={part}
        data-ov-step={step}
        fillRule="evenodd"
        d={d}
      />
    );

  return (
    <span
      {...dataAttributes(rest)}
      ref={strip.ref}
      role={strip.role}
      aria-label={strip['aria-label']}
      tabIndex={strip.tabIndex}
      aria-valuemin={strip['aria-valuemin']}
      aria-valuemax={strip['aria-valuemax']}
      aria-valuenow={strip['aria-valuenow']}
      aria-valuetext={strip['aria-valuetext']}
      onClick={strip.onClick}
      onPointerMove={strip.onPointerMove}
      onPointerLeave={strip.onPointerLeave}
      className={styles.root}
      data-ov-part="day-strip"
    >
      <svg width={Math.max(0, places * PITCH - 1)} height={HEIGHT} aria-hidden="true">
        {path('none', none)}
        {path('zero', zero)}
        {shades.map((d, index) => path('shade', d, index + 1))}
        {path('fail', fail)}
        {path('wait', waits)}
        {path('mark', marks)}
      </svg>
    </span>
  );
}
