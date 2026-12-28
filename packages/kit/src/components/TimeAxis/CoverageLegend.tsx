import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Button } from '../Button';
import layers from './layers.module.css';
import { PatternDefs, usePatternIds } from './patterns';
import styles from './CoverageLegend.module.css';
import { WORDS } from './words';

/** What a key entry names: each state of the coverage band, the change bars, and the bars of changes found after a gap. */
export type CoverageLegendEntry =
  | 'observed'
  | 'partial'
  | 'not-observed'
  | 'before-start'
  | 'changes'
  | 'undated-changes';

/** The default key: observed, not observed, before history starts, changes, and changes found after a gap. */
export const DEFAULT_LEGEND_ENTRIES: readonly CoverageLegendEntry[] = [
  'observed',
  'not-observed',
  'before-start',
  'changes',
  'undated-changes',
];

export type CoverageLegendProps = {
  /** The entries to name, in order. Name only what the strip shows: a key that lists a state nobody can see is noise. */
  readonly entries?: readonly CoverageLegendEntry[] | undefined;
  /** The name of the key for assistive technology. `Key to the time axis` when left out. */
  readonly label?: string | undefined;
  /** Set: a button after the key asks for the same facts as a list, for a person who cannot use the strip. Called when it is pressed. */
  readonly onToggleList?: (() => void) | undefined;
  /** Whether that list is showing: the button says so (`aria-expanded`) and its words change. */
  readonly listShown?: boolean | undefined;
  /** The `id` of the element that holds the list, for the button's `aria-controls`. */
  readonly listId?: string | undefined;
} & DataAttributes;

const WORD: Readonly<Record<CoverageLegendEntry, string>> = {
  observed: WORDS.observed,
  partial: WORDS.partlyObserved,
  'not-observed': WORDS.notObserved,
  'before-start': WORDS.beforeStart,
  changes: WORDS.changes,
  'undated-changes': WORDS.undatedChanges,
};

/** The small drawing of one entry: the same shape, line and fill the strip uses for it, so the key is read by pattern and not by colour alone. */
function Swatch({ entry }: { readonly entry: CoverageLegendEntry }) {
  const ids = usePatternIds();
  const bar = entry === 'changes' || entry === 'undated-changes';
  const width = bar ? 6 : 16;
  const swatch = (className: string | undefined, fill?: string) => (
    <rect className={className} fill={fill} x={0.5} y={0.5} width={width - 1} height={9} />
  );
  return (
    <svg
      className={styles.swatch}
      width={width}
      height={10}
      viewBox={`0 0 ${width} 10`}
      aria-hidden="true"
      focusable="false"
    >
      <PatternDefs ids={ids} />
      {entry === 'observed' ? swatch(layers.observed) : null}
      {entry === 'partial' ? swatch(layers.partial, `url(#${ids.partial})`) : null}
      {entry === 'not-observed' ? swatch(layers.gap) : null}
      {entry === 'before-start' ? swatch(layers.before, `url(#${ids.before})`) : null}
      {entry === 'changes' ? swatch(layers.bar) : null}
      {entry === 'undated-changes' ? swatch(layers.barUndated, `url(#${ids.undated})`) : null}
    </svg>
  );
}

/**
 * The key to a coverage strip: a swatch and a name for each pattern it uses (observed, not observed, before history starts, changes, and
 * changes found after a gap), and optionally the button that shows the same facts as a list. Each swatch is drawn with the strip's own
 * fills and hatches. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function CoverageLegend({
  entries = DEFAULT_LEGEND_ENTRIES,
  label = WORDS.keyToStrip,
  onToggleList,
  listShown,
  listId,
  ...rest
}: CoverageLegendProps) {
  return (
    <div {...dataAttributes(rest)} className={styles.root} data-ov-part="coverage-legend">
      <ul className={styles.items} aria-label={label}>
        {entries.map((entry) => (
          <li key={entry} className={styles.item}>
            <Swatch entry={entry} />
            {WORD[entry]}
          </li>
        ))}
      </ul>
      {onToggleList === undefined ? null : (
        <Button
          variant="ghost"
          size="compact"
          aria-expanded={listShown === true}
          aria-controls={listShown === true ? listId : undefined}
          onClick={onToggleList}
        >
          {listShown === true ? WORDS.hideList : WORDS.showAsList}
        </Button>
      )}
    </div>
  );
}
