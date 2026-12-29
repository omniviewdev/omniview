import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import type { ChipTone } from '../Chip';
import { Legend } from '../Legend';
import { Meter, type MeterPart } from '../Meter';
import styles from './StackBar.module.css';

export type StackBarPart = {
  /** Identifies the part to `onSelect` and `selected`. Default: the label. */
  readonly id?: string | undefined;
  /** The amount, in the unit every part shares (tasks, nodes, addresses). A part of zero or less draws no segment; it stays in the legend with its figure. */
  readonly value: number;
  /** What the part is ("On-demand", "zone-a"): its tip, its words in the bar's name and its item of the legend. */
  readonly label: string;
  /** The fill of its segment and the mark of its item of the legend: parts are told apart by it, and by their words. */
  readonly tone: ChipTone | DataColor;
  /** The amount in the caller's words and unit ("62 tasks"), for the tip, the name and the legend. Default: the amount, grouped by thousands. */
  readonly valueText?: string | undefined;
};

export type StackBarProps = {
  /** What the bar divides ("Capacity mix"): the start of its accessible name. */
  readonly label: string;
  /** The parts, in the order they are drawn from the start of the track. */
  readonly parts: readonly StackBarPart[];
  /** The value of a full track. Default: the total of the parts, so that the bar is their proportions; a larger value leaves the rest of the track empty (7 of 10 nodes placed). */
  readonly max?: number | undefined;
  /** The track: `standard` (12 px, the default) or `micro` (4 px, for a cell). */
  readonly size?: 'standard' | 'micro' | undefined;
  /** A key under the bar: each part's mark, words and figure, on lines that wrap (`row`), on one line that never wraps (`line`: what is under the bar never moves) or one a row with the figure at its end (`column`). Default: none. */
  readonly legend?: 'row' | 'line' | 'column' | undefined;
  /** The parts are still being read: the empty track, and a line's room for the key, so that a bar with a `line` key has its final height from the first frame. */
  readonly pending?: boolean | undefined;
  /** Makes each item of the key a toggle: the id of the part that was pressed (`Legend`). Needs a `legend`. */
  readonly onSelect?: ((id: string) => void) | undefined;
  /** The id of the part in force (`Legend`). */
  readonly selected?: string | null | undefined;
} & DataAttributes;

/** Thousands are grouped with a comma, as the kit's counts are, the same in every locale of the window. */
const NUMBER = new Intl.NumberFormat('en-US');

/**
 * Whole percents of `total` that add up to 100: each share rounded down, and what that leaves given one by one to the shares that lost the most (the
 * largest remainder), so the shares a bar names add up as its segments do.
 */
export function shares(values: readonly number[], total: number): number[] {
  const exact = values.map((value) => (value / total) * 100);
  const whole = exact.map((share) => Math.floor(share));
  let left = 100 - whole.reduce((sum, share) => sum + share, 0);
  const byRemainder = exact
    .map((share, index) => ({ index, remainder: share - Math.floor(share) }))
    .sort((a, b) => b.remainder - a.remainder);
  for (const { index } of byRemainder) {
    if (left <= 0) {
      break;
    }

    whole[index] = (whole[index] ?? 0) + 1;
    left -= 1;
  }

  return whole;
}

const figureOf = (part: StackBarPart): string => part.valueText ?? NUMBER.format(part.value);

/** The segments of the parts that have an amount, each named by its words, its figure and its share. Kit-internal (not exported from the package): a cell says the same names in its tip. */
export function segmentsOf(parts: readonly StackBarPart[]): {
  readonly segments: readonly MeterPart[];
  readonly total: number;
} {
  const drawn = parts.filter((part) => Number.isFinite(part.value) && part.value > 0);
  const total = drawn.reduce((sum, part) => sum + part.value, 0);
  const percents = shares(
    drawn.map((part) => part.value),
    total,
  );
  const segments = drawn.map((part, index): MeterPart => {
    const percent = percents[index] ?? 0;
    return {
      value: part.value,
      tone: part.tone,
      label: `${part.label} ${figureOf(part)} (${percent === 0 ? '<1' : String(percent)}%)`,
    };
  });
  return { segments, total };
}

/**
 * The parts of a whole in one bar (the mock's `H.stackbar` with its `H.legend`): a segment for each part, as long as its share of the total (or of `max`), in its
 * tone, on the track of a `Meter`. The bar is one image named by `label` and each part's words, figure and share ("Capacity mix: On-demand 14 nodes (45%); Spot
 * 11 nodes (35%); …"), and each segment's tip says the same; the legend repeats every part as text with its mark, so no part is told by colour alone. A part of
 * zero has no segment and keeps its item of the legend; parts that add up to zero draw an empty track. With a `line` key the part has one height whatever it holds, also while it is `pending`. Props are closed: no `className`, no `style`; `data-*`
 * passes through.
 * @category Charts & metrics
 */
export function StackBar({
  label,
  parts,
  max,
  size = 'standard',
  legend,
  pending = false,
  onSelect,
  selected,
  ...rest
}: StackBarProps) {
  const { segments, total } = segmentsOf(pending ? [] : parts);

  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-part="stack-bar"
      aria-busy={pending ? 'true' : undefined}
    >
      <Meter label={label} max={max ?? total} parts={segments} size={size} />
      {legend === undefined ? null : pending || (legend === 'line' && parts.length === 0) ? (
        <div className={styles.room} data-ov-part="room" />
      ) : (
        <Legend
          layout={legend}
          items={parts.map((part) => ({
            id: part.id,
            label: part.label,
            tone: part.tone,
            value: figureOf(part),
          }))}
          onSelect={onSelect}
          selected={selected}
        />
      )}
    </div>
  );
}
