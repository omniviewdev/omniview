import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { tip } from '../TooltipHost';
import { Meter, usageScale, type MeterReference } from './Meter';
import styles from './MeterStrip.module.css';

/** One amount in use and what it is read against. */
export type MeterStripItem = {
  /** Its place in the strip: the same item keeps its id. */
  readonly id: string;
  /** What is measured ("Memory"). */
  readonly label: string;
  /** The amount in use. Absent while it is not known: it is then a dash, never a zero. */
  readonly value?: number | undefined;
  /** What the amount is read against, as `usageScale` takes them. */
  readonly references?: readonly MeterReference[] | undefined;
  /** An amount in words with its unit ("512 MiB"). */
  readonly format: (value: number) => string;
  /** How long ago a value that may no longer be true was read ("2 min ago"): it is dimmed, with a clock. */
  readonly age?: string | undefined;
  /** The value is still being read: a block stands where it will. */
  readonly pending?: boolean | undefined;
  /** The line under the bar, in place of the words of the share and the references: why there is no value, or that nothing bounds it. */
  readonly note?: string | undefined;
};

export type MeterStripProps = {
  /** The accessible name of the group. */
  readonly label: string;
  readonly items: readonly MeterStripItem[];
} & DataAttributes;

function Item({
  item: { label, value, references = [], format, age, pending, note },
}: {
  readonly item: MeterStripItem;
}) {
  const known = value !== undefined && Number.isFinite(value);
  const { max, parts, marks, end, cap } = usageScale(value, references, format);
  const share = parts[0]?.label;
  // With a value the share names the scale, so what follows it is what else bounds the amount: the marks before the ceiling's.
  const words =
    note ??
    (share === undefined
      ? references
          .filter((reference) => reference.value > 0 && Number.isFinite(reference.value))
          .map((reference) => `${reference.name} ${format(reference.value)}`)
      : [share, ...(marks ?? []).slice(0, -1).map((mark) => mark.label)]
    ).join(' · ');

  return (
    <div className={styles.item} data-ov-part="meter-strip-item">
      <span className={styles.label} data-ov-part="meter-strip-label">
        {label}
      </span>
      <Meter
        label={label}
        valuePlace="above"
        valueText={known ? format(value) : pending === true ? undefined : '—'}
        age={known ? age : undefined}
        max={max}
        parts={parts}
        marks={marks}
        end={end}
        cap={cap}
      />
      <span
        {...dataAttributes(tip(words))}
        className={styles.words}
        data-ov-part="meter-strip-words"
      >
        {words}
      </span>
    </div>
  );
}

/**
 * How much of what is bounded is in use, for one object: a `Meter` an item, in columns as they fit at 220 px, each under its label and over one line with the share of its limit and what else bounds it. An item keeps its three lines and its
 * scale while its value is read, when there is none and when it is old, so that nothing under the strip moves. A group named by `label`; no item draws nothing. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon ruler
 */
export function MeterStrip({ label, items, ...rest }: MeterStripProps) {
  if (items.length === 0) {
    return null;
  }

  return (
    <div
      {...dataAttributes(rest)}
      className={styles.strip}
      role="group"
      aria-label={label}
      data-ov-part="meter-strip"
    >
      {items.map((item) => (
        <Item key={item.id} item={item} />
      ))}
    </div>
  );
}
