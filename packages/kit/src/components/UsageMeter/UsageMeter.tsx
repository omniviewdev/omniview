import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Icon } from '../Icon';
import { Meter, type MeterMark } from '../Meter';
import { MissingValue } from '../MissingValue';
import { tip } from '../TooltipHost';
import styles from './UsageMeter.module.css';

/** An amount that a usage is read against, under the name the consumer gives it ("Limit", "Quota", "Request"). */
export type UsageReference = {
  /** `ceiling`: the usage should not or cannot pass it. `target`: what was set aside or aimed at, which it may pass. */
  readonly role: 'ceiling' | 'target';
  readonly name: string;
  readonly value: number;
};

export type UsageMeterProps = {
  /** What is measured ("Memory"). */
  readonly label: string;
  /** What is used now. Without it and without `missing` it is still being read. */
  readonly value?: number | undefined;
  /** Why there is no value: a dash with this reason, never a zero. */
  readonly missing?: string | undefined;
  /** An amount in words ("214 MiB"): the usage and every reference are said through it. */
  readonly format: (value: number) => string;
  /**
   * The bar is scaled to the ceiling, else to the target, else it has no scale. Where several share a role the first is taken, and one that is not a positive number is none. A sum over several parts has a ceiling only when every part has one:
   * that is the consumer's to say.
   */
  readonly references?: readonly UsageReference[] | undefined;
  /** How long ago a value that may no longer be true was read ("2 min ago"): it is dimmed, with a clock. */
  readonly age?: string | undefined;
} & DataAttributes;

/** A share of a ceiling from which the usage is toned. */
const WARNING = 0.7;
const ERROR = 0.9;

/**
 * What something uses of what bounds it, in the two lines of a table row: the number over a 4 px bar. It has one shape while it is read, with a value, over its bound and with an old value, so nothing beside it moves; the number is in figures of
 * one width. The marks stand at the references and move only when those change: a usage beyond the scale fills the bar and draws an end past it, hatched over a ceiling and an arrow over a target. It names no kind of system: the consumer says
 * what a reference is called. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon ruler
 */
export function UsageMeter({ label, value, missing, format, references, age, ...rest }: UsageMeterProps) {
  if (value === undefined && missing !== undefined) {
    return (
      <span {...dataAttributes(rest)} className={styles.root} data-ov-part="usage-meter">
        <span className={styles.number}>
          <MissingValue name={`No ${label.toLowerCase()}`} reason={missing} />
        </span>
      </span>
    );
  }

  if (value === undefined) {
    return (
      <span {...dataAttributes(rest)} className={styles.root} data-ov-part="usage-meter">
        <span className={styles.number} aria-hidden="true">
          <span className={styles.reading} />
        </span>
        <Meter label={`${label}, reading`} max={1} parts={[]} size="micro" cap="reserved" />
      </span>
    );
  }

  const bounds = references?.filter((reference) => Number.isFinite(reference.value) && reference.value > 0) ?? [];
  const ceiling = bounds.find(({ role }) => role === 'ceiling');
  const target = bounds.find(({ role }) => role === 'target');
  const scale = ceiling ?? target;
  const used = scale === undefined ? undefined : value / scale.value;
  const tone = ceiling === undefined || used === undefined || used < WARNING ? undefined : used >= ERROR ? 'error' : 'warning';
  const over = used !== undefined && used > 1;

  const amount = format(value);
  const of = scale === undefined || used === undefined ? undefined : `${String(Math.round(used * 100))}% of ${scale.name.toLowerCase()}`;
  const read = age === undefined ? undefined : `read ${age}`;
  const words = [amount, of, read].filter((word) => word !== undefined).join(', ');
  // Marks are drawn against a ceiling: a target alone is the end of an open track.
  const marks: MeterMark[] = ceiling === undefined ? [] : [target, ceiling].flatMap((reference) => (reference === undefined ? [] : [{ at: reference.value, label: `${reference.name} ${format(reference.value)}` }]));
  const lines = [amount, ...bounds.map((reference) => `${reference.name} ${format(reference.value)}`), ...(of === undefined ? [] : [of]), ...(age === undefined ? [] : [`Read ${age}`])];

  return (
    <span {...dataAttributes(rest)} {...dataAttributes(tip(lines.join('\n')))} className={styles.root} data-ov-part="usage-meter" data-ov-tone={tone} data-ov-old={age === undefined ? undefined : 'true'}>
      {/* The meter's name says the amount. */}
      <span className={styles.number} data-ov-part="number" aria-hidden="true">
        {amount}
        {age === undefined ? null : <Icon name="clock" />}
      </span>
      <Meter
        label={`${label}, ${words}`}
        max={scale?.value ?? 1}
        parts={scale === undefined ? [] : [{ value, label: amount, ...(tone === undefined ? {} : { tone }) }]}
        marks={marks}
        size="micro"
        end={scale === undefined ? 'none' : ceiling === undefined ? 'open' : 'closed'}
        cap={over ? (ceiling === undefined ? 'neutral' : 'error') : 'reserved'}
      />
    </span>
  );
}
