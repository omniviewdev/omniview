import { useId, useState, type KeyboardEvent } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import type { DataColor } from '../../theme/dataColor';
import type { KindTileTone } from '../KindTile';
import { useFieldControl } from '../FormControl/useFieldControl';
import { Icon } from '../Icon';
import { tip } from '../TooltipHost';
import styles from './SwatchPicker.module.css';

export type SwatchOption<Color extends string = DataColor> = {
  readonly color: Color;
  /** The colour's name, for assistive technology and the tooltip: "Blue", never its hex value. */
  readonly label: string;
  /** Why the colour cannot be chosen. It stays in the group, reachable by the arrows, `aria-disabled`, with this as its tooltip and its description; choosing it does nothing. */
  readonly disabledReason?: string | undefined;
};

export type SwatchPickerProps<Color extends DataColor | KindTileTone = DataColor> = {
  /** The accessible name of the group when no `Field` names it. Inside a `Field` the Field's label names it. */
  readonly label?: string | undefined;
  readonly options: ReadonlyArray<SwatchOption<Color>>;
  /** The chosen colour. `null` is the default colour: none of `options` is checked (`auto` is, when given). The caller owns it. */
  readonly value: Color | null;
  /** Called with the colour the user chooses, by the pointer or by Enter or Space. Choosing the colour that is already chosen does not call it. */
  readonly onValueChange: (color: Color) => void;
  /**
   * A first choice for "no colour of its own", drawn as the colour that is then in force with its word beside it ("Auto"). It is checked
   * while `value` is `null`, and choosing it calls `onSelect`.
   */
  readonly auto?:
    | { readonly color: Color; readonly label: string; readonly onSelect: () => void }
    | undefined;
  /** `data` (default) is the data palette; `tone` the eight tones of a visual (`KindTileTone`), `identity` the same eight as the fills of an `Avatar`. */
  readonly palette?: 'data' | 'tone' | 'identity' | undefined;
  /** Why nothing of it can be chosen. It stays reachable, `aria-disabled`, with this as its description. */
  readonly disabledReason?: string | undefined;
} & DataAttributes;

/**
 * A choice of one colour out of a few, as a row of swatches: a radiogroup of native buttons with the radio role. The chosen swatch has a ring
 * and a check mark, so the choice is never the colour alone. It is one Tab stop (the chosen swatch, else the first that can be chosen); the
 * arrows, Home and End move the focus along the row and wrap, and Enter or Space (or a click) chooses: moving never chooses. A swatch that is
 * unavailable for a reason stays reachable. Inside a `Field` it is named, described and locked by the Field. Props are closed: no `className`,
 * no `style`; `data-*` passes through.
 * @category Pickers
 * @icon paintbrush
 */
export function SwatchPicker<Color extends DataColor | KindTileTone = DataColor>({
  label,
  options,
  value,
  onValueChange,
  auto,
  palette,
  disabledReason,
  ...rest
}: SwatchPickerProps<Color>) {
  const control = useFieldControl({
    label,
    invalid: undefined,
    readOnly: undefined,
    disabledReason,
  });
  const base = useId();
  // The swatch the focus last was on is the Tab stop while the focus stays in the group; once it leaves, the chosen swatch is the stop again.
  const [focused, setFocused] = useState<Color | '' | null>(null);

  const all: ReadonlyArray<SwatchOption<Color> & { readonly auto?: boolean }> =
    auto === undefined
      ? options
      : [{ color: auto.color, label: auto.label, auto: true }, ...options];
  const isChecked = (option: (typeof all)[number]) =>
    option.auto === true ? value === null : option.color === value;
  const keyOf = (option: (typeof all)[number]) => (option.auto === true ? '' : option.color);
  // The reason a swatch is unavailable, from its option or from the Field; the swatch stays in the group and reachable.
  const reasons = all.map((option) =>
    option.disabledReason === undefined || option.disabledReason.trim() === ''
      ? control.reason
      : option.disabledReason,
  );
  // The Tab stop: the swatch the focus last was on, else the chosen one, else the first that can be chosen, else the first.
  const focusedAt = all.findIndex((option) => keyOf(option) === focused);
  const chosenAt = all.findIndex(isChecked);
  const stop =
    focusedAt >= 0
      ? focusedAt
      : chosenAt >= 0
        ? chosenAt
        : Math.max(
            0,
            reasons.findIndex((reason) => reason === undefined),
          );

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    // A key that something else took, a composition, and a chord are not the group's.
    if (
      event.defaultPrevented ||
      event.nativeEvent.isComposing ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      event.shiftKey
    ) {
      return;
    }

    const { key } = event;
    if (
      key !== 'ArrowLeft' &&
      key !== 'ArrowRight' &&
      key !== 'ArrowUp' &&
      key !== 'ArrowDown' &&
      key !== 'Home' &&
      key !== 'End'
    ) {
      return;
    }

    const swatches = [...event.currentTarget.querySelectorAll<HTMLElement>('[role="radio"]')];
    const at = swatches.indexOf(event.target as HTMLElement);
    if (at < 0) {
      return;
    }

    event.preventDefault();
    const last = swatches.length - 1;
    const to =
      key === 'Home'
        ? 0
        : key === 'End'
          ? last
          : key === 'ArrowLeft' || key === 'ArrowUp'
            ? (at + last) % swatches.length
            : (at + 1) % swatches.length;
    swatches[to]?.focus();
  };

  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      role="radiogroup"
      data-ov-palette={palette}
      aria-label={control.ariaLabel}
      aria-labelledby={control.labelId}
      aria-describedby={control.describedBy}
      aria-invalid={control.invalid ? 'true' : undefined}
      aria-required={control.required ? 'true' : undefined}
      aria-readonly={control.readOnly ? 'true' : undefined}
      onKeyDown={onKeyDown}
      onBlur={(event) => {
        if (!event.currentTarget.contains(event.relatedTarget)) {
          setFocused(null);
        }
      }}
    >
      {all.map((option, index) => {
        const reason = reasons[index];
        const checked = isChecked(option);
        const reasonId = `${base}-${index}`;
        return (
          <button
            key={keyOf(option)}
            {...dataAttributes(tip(reason ?? option.label))}
            type="button"
            role="radio"
            className={styles.option}
            data-ov-color={option.color}
            data-ov-auto={option.auto === true ? '' : undefined}
            aria-checked={checked}
            aria-label={option.label}
            aria-disabled={reason === undefined ? undefined : 'true'}
            aria-describedby={reason === undefined ? undefined : reasonId}
            tabIndex={index === stop ? 0 : -1}
            onFocus={() => {
              setFocused(keyOf(option));
            }}
            onClick={() => {
              if (reason === undefined && !control.readOnly && !checked) {
                if (option.auto === true) {
                  auto?.onSelect();
                } else {
                  onValueChange(option.color);
                }
              }
            }}
          >
            <span className={styles.dot} data-ov-part="dot">
              {checked ? <Icon name="check" size={12} /> : null}
            </span>
            {option.auto === true ? <span aria-hidden="true">{option.label}</span> : null}
            {reason === undefined ? null : (
              <span id={reasonId} hidden>
                {reason}
              </span>
            )}
          </button>
        );
      })}
      {control.reasonId === undefined ? null : (
        <span id={control.reasonId} hidden>
          {control.reason}
        </span>
      )}
    </div>
  );
}
