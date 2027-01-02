import { useMemo, useRef, type PointerEvent } from 'react';
import { slotAt } from '../../shared/slotTip';
import { useSlots } from '../../shared/useSlots';
import { useWidth } from '../../shared/useMeasure';
import { barOf, barPaths, wordsOf, type CountBar } from '../../log/lineCounts';
import { formatStamp } from '../../log/time';
import type { LogFeedCounts, LogTimestamps } from '../../log/types';
import { timeTicks } from '../LineChart/timeTicks';
import { resolveZone } from '../TimeAxis/zone';
import styles from './LogView.module.css';

/** The bars, in px: how high the tallest is, and how far apart two are at the most, so that a log of a few seconds is a few bars and no wall. */
const HEIGHT = 32;
const WIDEST = 24;
/** A label this near an end of the strip stands inside it. */
const EDGE = 28;

/** A time of the strip: with the milliseconds where the steps have some. */
const clockOf = (us: number, stepUs: number, timestamps: LogTimestamps): string => {
  const clock = formatStamp(us / 1000, timestamps);
  return stepUs % 1_000_000 === 0 ? clock.replace(/\.\d{3}/, '') : clock;
};

type CountStripProps = {
  readonly counts: LogFeedCounts;
  /** The minimum level of the list: a line below it is in no bar. */
  readonly minRank: number;
  readonly timestamps: LogTimestamps;
  /** When the first line in view was written and the oldest line that the list has, in ms. */
  readonly at: number | undefined;
  readonly oldest: number | undefined;
  readonly onGo: (us: number) => void;
};

/** How many lines were written when, over the lines: a bar for each step of a round length, with what is a warning and an error on top of the rest. A click or a drag goes to that time, and so do Left and Right, which choose a bar, and Enter. */
export function CountStrip({ counts, minRank, timestamps, at, oldest, onGo }: CountStripProps) {
  const lane = useRef<HTMLDivElement>(null);
  const room = useWidth(lane, 1000);
  const { fromUs, stepUs, steps } = counts;
  const bars = useMemo(() => steps.map((levels) => barOf(levels, minRank)), [steps, minRank]);
  const pitch = Math.min(WIDEST, room / bars.length);
  const width = bars.length * pitch;
  const paths = useMemo(() => barPaths(bars, pitch, HEIGHT), [bars, pitch]);
  const start = fromUs / 1000;
  const span = (stepUs * bars.length) / 1000;
  const zone = resolveZone(timestamps, undefined);
  const ticks = useMemo(() => timeTicks(start, start + span, zone, true), [start, span, zone]);
  const all = bars.reduce<CountBar>(
    (sum, bar) => ({
      quiet: sum.quiet + bar.quiet,
      warnings: sum.warnings + bar.warnings,
      errors: sum.errors + bar.errors,
    }),
    { quiet: 0, warnings: 0, errors: 0 },
  );
  const go = (slot: number) => {
    onGo(fromUs + slot * stepUs);
  };

  const strip = useSlots(
    `Lines over time: ${wordsOf(all)}`,
    bars.length,
    pitch,
    (slot) => {
      const bar = bars[slot];
      const from = fromUs + slot * stepUs;
      return bar === undefined
        ? undefined
        : `${clockOf(from, stepUs, timestamps)} to ${clockOf(from + stepUs, stepUs, timestamps)}: ${wordsOf(bar)}`;
    },
    go,
  );
  const dragged = useRef<number>(undefined);
  const drag = (event: PointerEvent<HTMLSpanElement>) => {
    const slot = Math.min(
      bars.length - 1,
      Math.max(0, slotAt(event.currentTarget, event.clientX, bars.length, pitch)),
    );
    if (slot !== dragged.current) {
      dragged.current = slot;
      go(slot);
    }
  };

  const placeOf = (ms: number) => Math.min(width, Math.max(0, ((ms - start) / span) * width));
  return (
    <div ref={lane} className={styles.counts} data-ov-part="log-counts">
      <span
        ref={strip.ref}
        className={styles.bars}
        role={strip.role}
        aria-label={strip['aria-label']}
        tabIndex={strip.tabIndex}
        aria-valuemin={strip['aria-valuemin']}
        aria-valuemax={strip['aria-valuemax']}
        aria-valuenow={strip['aria-valuenow']}
        aria-valuetext={strip['aria-valuetext']}
        onClick={strip.onClick}
        onPointerDown={(event) => {
          if (event.button === 0) {
            event.currentTarget.setPointerCapture(event.pointerId);
            dragged.current = slotAt(event.currentTarget, event.clientX, bars.length, pitch);
          }
        }}
        onPointerMove={(event) => {
          strip.onPointerMove(event);
          if (event.currentTarget.hasPointerCapture(event.pointerId)) {
            drag(event);
          }
        }}
        onPointerLeave={strip.onPointerLeave}
      >
        <svg width={width} height={HEIGHT} aria-hidden="true">
          <path data-ov-bars="quiet" d={paths.quiet} />
          <path data-ov-bars="warnings" d={paths.warnings} />
          <path data-ov-bars="errors" d={paths.errors} />
          {oldest === undefined || oldest - start < stepUs / 1000 ? null : (
            <rect data-ov-part="gone" width={placeOf(oldest)} height={HEIGHT} />
          )}
          {at === undefined ? null : (
            <rect data-ov-part="at" x={placeOf(at)} width={2} height={HEIGHT} />
          )}
        </svg>
      </span>
      <svg className={styles.axis} width={width} height={16} aria-hidden="true">
        {ticks.map((tick) => {
          const x = tick.at * width;
          return (
            <text
              key={tick.at}
              x={x < EDGE ? 0 : x > width - EDGE ? width : x}
              y={12}
              textAnchor={x < EDGE ? 'start' : x > width - EDGE ? 'end' : 'middle'}
            >
              {tick.text}
            </text>
          );
        })}
      </svg>
    </div>
  );
}
