import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import type { ChipTone } from '../Chip';
import { tip } from '../TooltipHost';
import styles from './Legend.module.css';

/** The shape of an item's mark: a square swatch (the default), a dot, a line for a line series, the same line dashed (a forecast, a limit) or a hollow ring (a threshold, an outline series). */
export type LegendMark = 'square' | 'circle' | 'line' | 'dashed' | 'ring';

export type LegendItem = {
  /** Identifies the item to `onSelect` and `selected`. Default: the label. */
  readonly id?: string | undefined;
  /** What the mark stands for ("On-demand", "Ingress"). The words name the item: the mark is decoration, so the key never relies on colour alone. */
  readonly label: string;
  /** The colour of the mark: a state tone or a data hue, the one its series or its part is drawn in. Default: `neutral`. */
  readonly tone?: ChipTone | DataColor | undefined;
  /** A figure after the label ("62 tasks", 7): tabular, in the plain text colour. A number is grouped by thousands. */
  readonly value?: string | number | undefined;
  /** Default: `square`. */
  readonly mark?: LegendMark | undefined;
};

export type LegendProps = {
  readonly items: readonly LegendItem[];
  /** Names the list, when the heading of what it explains does not ("Placement by zone"). */
  readonly label?: string | undefined;
  /**
   * `row` (default): the items flow on lines that wrap. `line`: one line, always, so that what is under the key never moves when an item comes or a word gets longer; the words give way with an ellipsis (whole in the tip) and the
   * figures stay. `column`: one item a row, its value at the end of the row, as a key beside a chart.
   */
  readonly layout?: 'row' | 'line' | 'column' | undefined;
  /** Makes each item a toggle: the id of the one that was pressed. The key is controlled: it changes nothing itself, and whether a second press clears the choice is the caller's rule. */
  readonly onSelect?: ((id: string) => void) | undefined;
  /** The id of the item in force: it is pressed, and the others stand back. Absent or null, none is. */
  readonly selected?: string | null | undefined;
} & DataAttributes;

/** Thousands are grouped with a comma, as the kit's counts are, the same in every locale of the window. */
const NUMBER = new Intl.NumberFormat('en-US');

/**
 * The key of a chart (the mock's `H.legend`): a mark in the colour of each series or part, its words, and an optional figure after them, in muted 12/16 on
 * lines that wrap, on one line that never wraps, or in one column with the figures at the end of the rows. The marks are decoration: each item is named by its
 * words, so the key reads without colour. A native list, named by `label` when there is one; with `onSelect` each item is a toggle, for a key that also filters
 * what it explains. No item draws nothing. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Charts & metrics
 * @icon list-ordered
 */
export function Legend({ items, label, layout = 'row', onSelect, selected, ...rest }: LegendProps) {
  if (items.length === 0) {
    return null;
  }

  const chosen = items.some((item) => (item.id ?? item.label) === selected) ? selected : null;
  return (
    <ul
      {...dataAttributes(rest)}
      className={styles.root}
      role="list"
      aria-label={label}
      data-ov-part="legend"
      data-ov-layout={layout}
    >
      {items.map((item, index) => {
        const id = item.id ?? item.label;
        // By its name, so that the focus stays on it when one before it leaves; two of one name stand in their order.
        const same = items.slice(0, index).filter((other) => (other.id ?? other.label) === id);
        // The words that may be cut, whole: anywhere on the item, and where the keyboard is.
        const whole = layout === 'line' ? tip(item.label) : {};
        const cells = (
          <>
            <span
              className={styles.mark}
              aria-hidden="true"
              data-ov-part="mark"
              data-ov-mark={item.mark ?? 'square'}
              data-ov-tone={item.tone ?? 'neutral'}
            />
            <span className={styles.label} data-ov-part="label">
              {item.label}
            </span>
            {item.value === undefined || item.value === '' ? null : (
              <span className={styles.value} data-ov-part="value">
                {typeof item.value === 'number' ? NUMBER.format(item.value) : item.value}
              </span>
            )}
          </>
        );
        return (
          <li
            {...dataAttributes(onSelect === undefined ? whole : {})}
            key={`${same.length}:${id}`}
            className={styles.item}
            data-ov-part="legend-item"
            data-ov-dimmed={chosen !== null && chosen !== id ? 'true' : undefined}
          >
            {onSelect === undefined ? (
              cells
            ) : (
              <button
                {...dataAttributes(whole)}
                type="button"
                tabIndex={0}
                className={styles.toggle}
                aria-pressed={chosen === id}
                onClick={() => {
                  onSelect(id);
                }}
              >
                {cells}
              </button>
            )}
          </li>
        );
      })}
    </ul>
  );
}
