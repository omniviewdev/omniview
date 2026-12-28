import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { SegmentedControl } from '../SegmentedControl';
import { Select } from '../Select';
import styles from './controls.module.css';
import { WORDS } from './words';

/** One way to say how much time the strip shows: its value, and the words on its button. */
export type RangePresetOption = { readonly value: string; readonly label: string };

/** The default presets: a day, a week, everything there is. */
export const DEFAULT_RANGE_PRESETS: readonly RangePresetOption[] = [
  { value: '24h', label: '24 h' },
  { value: '7d', label: '7 d' },
  { value: 'all', label: 'All' },
];

export type RangePresetsProps = {
  /** The value of the preset that is in force. The caller owns it: it also decides what range and data the strip is given. */
  readonly value: string;
  /** Called with the value of the preset the person chose. A preset changes how much is shown; it never moves the chosen time. */
  readonly onValueChange: (value: string) => void;
  /** The presets, in order. `24 h`, `7 d` and `All` when left out. */
  readonly options?: readonly RangePresetOption[] | undefined;
  /** The name of the control for assistive technology. `Range shown` when left out. */
  readonly label?: string | undefined;
  /** Draw the presets as a select instead of a row of buttons, for a place too narrow for the row. */
  readonly select?: boolean | undefined;
} & DataAttributes;

/**
 * Presets for how much time a strip shows: a row of joined buttons (one Tab stop, the arrows choose), or a select when the room is narrow.
 * Built from the kit's `SegmentedControl` and `Select`. Props are closed: no `className`, no `style`; `data-*` passes through.
 */
export function RangePresets({
  value,
  onValueChange,
  options = DEFAULT_RANGE_PRESETS,
  label = WORDS.rangeShown,
  select,
  ...rest
}: RangePresetsProps) {
  if (select === true) {
    return (
      <span {...dataAttributes(rest)} className={styles.select} data-ov-part="range-presets">
        <Select
          label={label}
          value={value}
          options={options.map((option) => ({ value: option.value, label: option.label }))}
          onValueChange={onValueChange}
          width="fill"
        />
      </span>
    );
  }

  return (
    <SegmentedControl
      {...dataAttributes(rest)}
      label={label}
      value={value}
      options={options.map((option) => ({ value: option.value, label: option.label }))}
      onValueChange={onValueChange}
    />
  );
}
