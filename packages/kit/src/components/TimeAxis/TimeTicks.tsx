import { useMemo } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { millisOf } from './format';
import styles from './layers.module.css';
import { useStrip } from './stripContext';
import { fmt } from './svgPath';
import { planTicks } from './ticks';
import { resolveZone, type TimeZoneMode } from './zone';

export type TimeTicksProps = {
  /** Which wall clock the ticks stand on: a day starts at that clock's midnight. Local by default. */
  readonly zone?: TimeZoneMode | undefined;
  /** The IANA name of the zone `local` means (`America/Chicago`); the viewer's own when left out. */
  readonly timeZone?: string | undefined;
} & DataAttributes;

/**
 * Ticks and labels under the track, at the granularity the room allows: a label for each day when a day is wide enough for one, for each
 * hour or each month as the range gets shorter or longer. Day labels name the weekday (`Sat 21`) and the strip's compact size keeps the
 * number (`21`); a month starts with its name, weekends are set quieter, and labels that would touch are left out. A layer of a `TimeStrip`.
 */
export function TimeTicks({ zone = 'local', timeZone, ...rest }: TimeTicksProps) {
  const { scale, geometry, size } = useStrip();
  const zoneName = resolveZone(zone, timeZone);
  const plan = useMemo(
    () =>
      planTicks({
        fromMillis: millisOf(scale.from),
        toMillis: millisOf(scale.to),
        width: scale.width,
        timeZone: zoneName,
        compact: size === 'compact',
      }),
    [scale, zoneName, size],
  );
  const marks = useMemo(() => {
    let minor = '';
    let major = '';
    for (const mark of plan.marks) {
      const segment = `M${fmt(mark.x)} ${geometry.bottom}v${mark.major ? geometry.majorTickHeight : geometry.tickHeight}`;
      if (mark.major) {
        major += segment;
      } else {
        minor += segment;
      }
    }

    return { minor, major };
  }, [plan, geometry]);

  return (
    <g {...dataAttributes(rest)} data-ov-part="time-ticks" data-ov-unit={plan.unit}>
      <path className={styles.tick} d={marks.minor} />
      <path className={styles.tickMajor} d={marks.major} />
      {plan.labels.map((label) => (
        <text
          key={`${label.x}-${label.text}`}
          className={label.dim ? `${styles.tickText} ${styles.textDim}` : styles.tickText}
          x={label.x}
          y={geometry.labelBaseline}
          textAnchor="middle"
        >
          {label.text}
        </text>
      ))}
    </g>
  );
}
