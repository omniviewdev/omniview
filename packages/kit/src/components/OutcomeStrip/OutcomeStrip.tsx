import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { countsByState } from '../../shared/severity';
import { useSlots } from '../../shared/useSlots';
import { HEIGHT, PITCH, stripPaths, type OutcomeItem } from './paths';
import styles from './OutcomeStrip.module.css';

export type OutcomeStripProps = {
  /** What the samples are of ("Recent runs of parse"): the start of the accessible name of the one image the strip is. */
  readonly label: string;
  /** How many places the strip has, whatever it holds: strips with the same number line up. */
  readonly slots: number;
  /** Oldest first. The newest is in the last place; places before the oldest stay empty. */
  readonly items: readonly OutcomeItem[];
  /** The value of a full bar. Default: 1, so that a value is a height from 0 to 1. */
  readonly max?: number | undefined;
  /** Takes a sample, by a click or by the keys (the strip is then a slider): the sample and its place in `items`. */
  readonly onSelect?: ((item: OutcomeItem, index: number) => void) | undefined;
} & DataAttributes;

/**
 * The outcomes of the last samples of one thing: a bar a sample, its colour the state and its height the figure. A zero is a line on the
 * baseline, a figure that was not recorded is a hollow bar, and a place with no sample is a dot: three different things. A ring marks a
 * sample. However many places, the strip is one path for each state. Its tip is the label of the sample under the pointer. Props are
 * closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon chart-column
 */
export function OutcomeStrip({
  label,
  slots,
  items,
  max = 1,
  onSelect,
  ...rest
}: OutcomeStripProps) {
  const places = Number.isFinite(slots) ? Math.max(0, Math.floor(slots)) : 0;
  const { tones, rings, empty } = stripPaths(items, places, max);
  const shown = Math.min(items.length, places);
  const lead = places - shown;
  // The place of the first one drawn, in `items`.
  const first = items.length - shown;
  const samples = items.slice(first);
  const counts = countsByState(samples.map((item) => item.tone));
  const unrecorded = samples.filter(
    (item) => item.value === undefined || Number.isNaN(item.value),
  ).length;
  const said = [counts, unrecorded > 0 ? `${String(unrecorded)} not recorded` : '']
    .filter((part) => part !== '')
    .join(', ');
  const name =
    shown === 0
      ? `${label}: no samples`
      : `${label}: ${String(shown)} of ${String(places)}: ${said}, latest ${samples.at(-1)!.label}`;
  const strip = useSlots(
    name,
    places,
    PITCH,
    (slot) => (slot < lead ? 'No sample' : samples[slot - lead]?.label),
    onSelect === undefined
      ? undefined
      : (slot) => {
          const item = samples[slot - lead];
          if (item !== undefined) {
            onSelect(item, first + slot - lead);
          }
        },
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
      data-ov-part="outcome-strip"
    >
      <svg width={Math.max(0, places * PITCH - 1)} height={HEIGHT} aria-hidden="true">
        {empty === '' ? null : <path className={styles.empty} data-ov-part="empty" d={empty} />}
        {tones.map(([tone, d]) => (
          <path key={tone} className={styles.bars} data-ov-tone={tone} fillRule="evenodd" d={d} />
        ))}
        {rings === '' ? null : (
          <path className={styles.ring} data-ov-part="ring" fillRule="evenodd" d={rings} />
        )}
      </svg>
    </span>
  );
}
