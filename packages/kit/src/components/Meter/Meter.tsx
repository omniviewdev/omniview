import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import type { ChipTone } from '../Chip';
import { Icon } from '../Icon';
import { tip } from '../TooltipHost';
import styles from './Meter.module.css';

export type MeterPart = {
  /** The amount, in the unit of the scale (`max`). Clamped to what is left of the track: a part never leaves it. */
  readonly value: number;
  /** What the part is, in words with its number ("Request 250 mCPU"): a part of the accessible name and the part's tip. */
  readonly label: string;
  /** The state or the data hue of the fill, accent by default. The label identifies the amount without colour. */
  readonly tone?: ChipTone | DataColor | undefined;
  /** The amount is derived or assumed, not stated: the fill is drawn as stripes of its colour. */
  readonly hatch?: boolean | undefined;
  /** A word printed inside the part of a `tall` meter, while the part is wide enough for it. */
  readonly text?: string | undefined;
};

export type MeterMark = {
  /** Where the mark stands, in the unit of the scale. A mark past an end of the track stands on that end. */
  readonly at: number;
  /** What the mark is, in words with its number ("Limit 1 core"): a part of the accessible name and the mark's tip. */
  readonly label: string;
  readonly tone?: ChipTone | undefined;
  /** A line of dashes, for a mark that is a bound that is not met yet, or derived. */
  readonly dashed?: boolean | undefined;
};

export type MeterProps = {
  /** What is measured ("Memory"). The meter is an image, so it has a name and draws no text of it. */
  readonly label: string;
  /** The value of a full track. Callers that compare meters pass the same one, so that equal amounts are equally long. */
  readonly max: number;
  /** The amounts, stacked from zero in the order given. */
  readonly parts: readonly MeterPart[];
  /** Lines across the track: a bound, a peak. A `micro` meter draws the first two. */
  readonly marks?: readonly MeterMark[] | undefined;
  /** `open`: the track fades out at its end, because the quantity has no upper bound. `none`: the track is dashed, because there is no scale to draw on. Default: `closed`. */
  readonly end?: 'closed' | 'open' | 'none' | undefined;
  /**
   * The room past the end of the track, for an amount that is beyond it. `reserved` keeps the room empty, so that the track has one length whether the amount is beyond it or not; `error` draws a hatched end, `neutral` an arrow. Without it the
   * track takes the room.
   */
  readonly cap?: 'reserved' | 'error' | 'neutral' | undefined;
  /** The track is 4, 12 or 24 px high. A `micro` meter has at most two marks and prints nothing inside; only a `tall` one prints a part's `text`. Default: `standard`. */
  readonly size?: 'micro' | 'standard' | 'tall' | undefined;
  /**
   * Where the value stands. `above`: on a line of its own over the bar, 20 px in all with a `micro` one, the two lines of a table row; without a `valueText` the value is still being read, and a block stands where it will. Default: `end`.
   */
  readonly valuePlace?: 'end' | 'above' | undefined;
  /** How long ago a value that may no longer be true was read ("2 min ago"): it is dimmed, with a clock. */
  readonly age?: string | undefined;
  /** The value beside the bar, in the caller's words and unit ("250 mCPU / 1 core"). It is also in the accessible name. */
  readonly valueText?: string | undefined;
  /** The least width of the value column, in characters of its figures (4, 10 or 18). Meters in one column pass the same, so that their tracks end at one place whatever each value says; a longer value widens its column and is never cut. */
  readonly valueWidth?: 4 | 10 | 18 | undefined;
} & DataAttributes;

const MICRO_MARKS = 2;

/** A share of a ceiling from which a usage is toned. */
const WARNING = 0.7;
const ERROR = 0.9;

/** An amount that a usage is read against, under the name the consumer gives it ("Limit", "Quota", "Request"). */
export type MeterReference = {
  /** `ceiling`: the usage should not or cannot pass it. `target`: what was set aside or aimed at, which it may pass. */
  readonly role: 'ceiling' | 'target';
  readonly name: string;
  readonly value: number;
};

/**
 * The scale of a `Meter` that draws a usage against its references: the ceiling, else the target, else none (a dashed track). Where several share a role the first is taken, and one that is not a positive number is none; a sum over several
 * parts has a ceiling only when every part has one, which is the consumer's to say. The marks stand at the references and move only when those change: a usage beyond the scale fills the bar and draws an end past it, hatched over a
 * ceiling and an arrow over a target. A ceiling tones the fill from 70% and from 90% of it. The track keeps one length, also while the value is not known.
 */
export function usageScale(
  value: number | undefined,
  references: readonly MeterReference[],
  format: (value: number) => string,
): Pick<MeterProps, 'max' | 'parts' | 'marks' | 'end' | 'cap'> {
  const first = (role: MeterReference['role']) =>
    references.find(
      (reference) =>
        reference.role === role &&
        reference.value > 0 &&
        reference.value < Number.POSITIVE_INFINITY,
    );
  const ceiling = first('ceiling');
  const target = first('target');
  const scale = ceiling ?? target;
  if (scale === undefined) {
    return { max: 1, parts: [], end: 'none', cap: 'reserved' };
  }

  // The scale, its marks and its end come from the references alone: a value that goes away and comes back moves none of them.
  const drawn = {
    max: scale.value,
    // Marks are drawn against a ceiling: a target alone is the end of an open track.
    marks:
      ceiling === undefined
        ? []
        : [target, ceiling].flatMap((reference) =>
            reference === undefined
              ? []
              : [{ at: reference.value, label: `${reference.name} ${format(reference.value)}` }],
          ),
    end: ceiling === undefined ? ('open' as const) : ('closed' as const),
  };
  // An amount that is no number is one that is not known.
  if (value === undefined || !Number.isFinite(value)) {
    return { ...drawn, parts: [], cap: 'reserved' };
  }

  const share = value / scale.value;
  const percent = value > 0 && share < 0.005 ? '<1' : String(Math.round(share * 100));
  return {
    ...drawn,
    parts: [
      {
        value,
        label: `${percent}% of ${scale.name.toLowerCase()} (${format(scale.value)})${share > 1 ? ', over' : ''}`,
        tone:
          ceiling === undefined || share < WARNING
            ? undefined
            : share < ERROR
              ? 'warning'
              : 'error',
      },
    ],
    cap: share <= 1 ? 'reserved' : ceiling === undefined ? 'neutral' : 'error',
  };
}

const round = (value: number) => Math.round(value * 1000) / 1000;

/** An amount as a share of the full track, 0 to 100. A scale that is not a positive number has no track to fill. */
function share(value: number, max: number): number {
  if (!(max > 0) || !Number.isFinite(max) || Number.isNaN(value)) {
    return 0;
  }

  return (Math.min(max, Math.max(0, value)) / max) * 100;
}

type Placed = { readonly part: MeterPart; readonly start: number; readonly size: number };

/** The parts one after the other from zero, each cut to what is left of the track. */
function stack(parts: readonly MeterPart[], max: number): Placed[] {
  let cursor = 0;
  return parts.map((part) => {
    const size = Math.min(share(part.value, max), 100 - cursor);
    const placed = { part, start: cursor, size };
    cursor += size;
    return placed;
  });
}

/**
 * A quantity against a scale: a track of 4, 12 or 24 px, amounts stacked from zero, lines across it, and the value beside it. It is an image named by its label, its value and the words of its parts and marks; colour is never the
 * only cue (a derived amount is hatched, a bound is a line, the value is text). Amounts and marks beyond the track stay on it. The caller owns the scale: meters that are compared share one `max` and one `valueWidth`. Props are closed: no `className`,
 * no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon ruler
 */
export function Meter({
  label,
  max,
  parts,
  marks,
  end = 'closed',
  cap,
  size = 'standard',
  valuePlace = 'end',
  age,
  valueText,
  valueWidth,
  ...rest
}: MeterProps) {
  const lines = size === 'micro' ? (marks ?? []).slice(0, MICRO_MARKS) : (marks ?? []);
  const words = [...parts.map((part) => part.label), ...lines.map((mark) => mark.label)];
  const above = valuePlace === 'above';
  const read = age === undefined ? undefined : `Read ${age}`;
  const said = `${valueText === undefined ? (above ? ', reading' : '') : `, ${valueText}`}${read === undefined ? '' : `, ${read.toLowerCase()}`}`;
  const name = `${label}${said}${words.length === 0 ? '' : `: ${words.join('; ')}`}`;
  // In a row the value and the end past the track say what the bar says: the bar alone is 4 px to point at.
  const barTip = above ? parts[0]?.label : undefined;
  const figure =
    valueText === undefined && !above ? null : (
      <span
        {...dataAttributes(tip([barTip, read].filter((words) => words !== undefined).join('\n')))}
        className={styles.value}
        data-ov-part="value"
        data-ov-width={valueWidth}
      >
        {above && valueText !== undefined ? (
          <span className={styles.figure} data-ov-part="figure">
            {valueText}
          </span>
        ) : (
          (valueText ?? <span className={styles.reading} />)
        )}
        {read === undefined ? null : <Icon name="clock" />}
      </span>
    );

  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      role="img"
      aria-label={name}
      data-ov-part="meter"
      data-ov-size={size}
      data-ov-end={end}
      data-ov-cap={cap}
      data-ov-value={above ? 'above' : undefined}
      data-ov-old={age === undefined ? undefined : 'true'}
    >
      {above ? figure : null}
      <span className={styles.track} data-ov-part="track">
        <span className={styles.rail} />
        <span className={styles.fills}>
          {stack(parts, max).map(({ part, start, size: amount }, index) => (
            <span
              key={index}
              {...dataAttributes(tip(part.label))}
              className={styles.part}
              data-ov-part="part"
              data-ov-tone={part.tone}
              data-ov-hatch={part.hatch === true ? 'true' : undefined}
              data-ov-empty={amount === 0 ? 'true' : undefined}
              style={{ '--_start': round(start), '--_size': round(amount) }}
            >
              {size === 'tall' && part.text !== undefined ? (
                <span className={styles.text} data-ov-part="text">
                  {part.text}
                </span>
              ) : null}
            </span>
          ))}
        </span>
        {lines.map((mark, index) => (
          <span
            key={index}
            {...dataAttributes(tip(mark.label))}
            className={styles.mark}
            data-ov-part="mark"
            data-ov-tone={mark.tone}
            data-ov-dashed={mark.dashed === true ? 'true' : undefined}
            style={{ '--_at': round(share(mark.at, max)) }}
          />
        ))}
        {cap === 'error' || cap === 'neutral' ? (
          <span {...dataAttributes(tip(barTip))} className={styles.cap} data-ov-part="cap" />
        ) : null}
      </span>
      {above ? null : figure}
    </div>
  );
}
