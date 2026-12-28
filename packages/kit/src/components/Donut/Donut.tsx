import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import type { ChipTone } from '../Chip';
import { Legend } from '../Legend';
import { shares } from '../StackBar/StackBar';
import { tip } from '../TooltipHost';
import styles from './Donut.module.css';

export type DonutPart = {
  /** The amount, in the unit every part shares. A part of zero or less, or that is not a number, has no arc; it keeps its item of the legend. */
  readonly value: number;
  /** What the part is ("Healthy"): its tip, its words in the donut's name and its item of the legend. */
  readonly label: string;
  /** The colour of its arc and of its mark in the legend: parts are told apart by it, and by their words. */
  readonly tone: ChipTone | DataColor;
  /** The amount in the caller's words and unit ("18 targets"). Default: the amount, grouped by thousands. */
  readonly valueText?: string | undefined;
};

/** The diameters of the closed scale, in px. The ring is 10, 14 or 16 px thick. */
export type DonutSize = 96 | 128 | 160;

export type DonutProps = {
  /** What the donut divides ("Targets by health"): the start of its accessible name. */
  readonly label: string;
  /** The parts, clockwise from the top in the order given. */
  readonly parts: readonly DonutPart[];
  /** The figure in the middle ("18/22"): the whole, or the part that matters. */
  readonly center?: string | undefined;
  /** A muted word under the figure ("healthy"). */
  readonly centerNote?: string | undefined;
  /** Default: 128. */
  readonly size?: DonutSize | undefined;
  /** A key: beside the donut with each figure at the end of its row (`column`), or under it on lines that wrap (`row`). Default: none. */
  readonly legend?: 'column' | 'row' | undefined;
} & DataAttributes;

/** Thousands are grouped with a comma, as the kit's counts are, the same in every locale of the window. */
const NUMBER = new Intl.NumberFormat('en-US');

const RING: Readonly<Record<DonutSize, number>> = { 96: 10, 128: 14, 160: 16 };

/** The space left between two arcs, in px along the ring, so that two parts of one tone are still two. */
const GAP = 2;

const round = (value: number) => Math.round(value * 1000) / 1000;

/**
 * The parts of a whole in a ring (the mock's `H.donut` with its `H.legend`): an arc for each part, as long as its share, in its tone, clockwise from the top, 2 px apart, on an empty
 * track, with a figure and a muted word in the middle. It is one image named by `label`, the figure and each part's words, figure and share (whole percents that add up to 100); each
 * arc's tip says the same, and the key repeats every part as text, so no part is told by colour alone. A part of zero has no arc and keeps its item of the key; parts that add up to
 * nothing draw the empty track. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon circle
 */
export function Donut({
  label,
  parts,
  center,
  centerNote,
  size = 128,
  legend,
  ...rest
}: DonutProps) {
  // The figure of a part is the same words in the donut's name, in its arc's tip and in the key.
  const figured = parts.map((part) => ({
    part,
    figure: part.valueText ?? NUMBER.format(part.value),
  }));
  const drawn = figured.filter(({ part }) => Number.isFinite(part.value) && part.value > 0);
  const total = drawn.reduce((sum, { part }) => sum + part.value, 0);
  const percents = shares(
    drawn.map(({ part }) => part.value),
    total,
  );
  const thick = RING[size];
  const radius = (size - thick) / 2;
  const circumference = 2 * Math.PI * radius;
  const middle = size / 2;
  const arcs: Array<{
    readonly tone: DonutPart['tone'];
    readonly words: string;
    readonly dash: string;
    readonly offset: number;
  }> = [];
  let travelled = 0;
  for (const [index, { part, figure }] of drawn.entries()) {
    const length = (part.value / total) * circumference;
    const percent = percents[index] ?? 0;
    // One part is the whole ring; an arc too short to give up its gap keeps its length.
    const visible = drawn.length > 1 && length > GAP * 2 ? length - GAP : length;
    arcs.push({
      tone: part.tone,
      words: `${part.label} ${figure} (${percent === 0 ? '<1' : String(percent)}%)`,
      dash: `${String(round(visible))} ${String(round(circumference - visible))}`,
      offset: round(-travelled),
    });
    travelled += length;
  }

  const middleWords = [center, centerNote]
    .filter((text): text is string => text !== undefined && text !== '')
    .join(' ');
  const name = `${label}${middleWords === '' ? '' : `, ${middleWords}`}${arcs.length === 0 ? '' : `: ${arcs.map((arc) => arc.words).join('; ')}`}`;

  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-part="donut"
      data-ov-legend={legend}
    >
      <div
        className={styles.figure}
        role="img"
        aria-label={name}
        data-ov-part="donut-figure"
        data-ov-size={size}
      >
        <svg
          className={styles.ring}
          viewBox={`0 0 ${String(size)} ${String(size)}`}
          aria-hidden="true"
        >
          <circle
            className={styles.track}
            cx={middle}
            cy={middle}
            r={radius}
            strokeWidth={thick}
            data-ov-part="track"
          />
          {arcs.map((arc, index) => (
            <circle
              key={index}
              {...dataAttributes(tip(arc.words))}
              className={styles.arc}
              cx={middle}
              cy={middle}
              r={radius}
              strokeWidth={thick}
              strokeDasharray={arc.dash}
              strokeDashoffset={arc.offset}
              transform={`rotate(-90 ${String(middle)} ${String(middle)})`}
              data-ov-part="arc"
              data-ov-tone={arc.tone}
            />
          ))}
        </svg>
        {middleWords === '' ? null : (
          <span className={styles.center} data-ov-part="center">
            {center === undefined || center === '' ? null : (
              <b className={styles.value}>{center}</b>
            )}
            {centerNote === undefined || centerNote === '' ? null : (
              <span className={styles.note}>{centerNote}</span>
            )}
          </span>
        )}
      </div>
      {legend === undefined ? null : (
        <Legend
          layout={legend}
          items={figured.map(({ part, figure }) => ({
            label: part.label,
            tone: part.tone,
            value: figure,
          }))}
        />
      )}
    </div>
  );
}
