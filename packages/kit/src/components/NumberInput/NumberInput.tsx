import { useRef, type FocusEvent, type KeyboardEvent } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { FieldButton } from '../FormControl/FieldButton';
import { useFieldControl } from '../FormControl/useFieldControl';
import { Icon } from '../Icon';
import {
  add,
  compare,
  formatDecimal,
  fromNumber,
  isOnGrid,
  parseDecimal,
  times,
  type Decimal,
} from './decimal';
import styles from './NumberInput.module.css';

export type NumberInputProps = {
  /**
   * The text in the field, as it was typed: a number, or what is not one yet. The part never clamps, rounds or reads it for the caller. A number is
   * the field model's (`ui-next/shell/core/fields/values.ts`: an optional sign, digits with an optional point, an optional exponent: `12`, `.5`,
   * `1e-7`) of at most 1,000 digits; any other text is not a number the field can hold.
   */
  readonly value: string;
  /** Called at once with the whole text after every change, and with the next number as text when a step moves it. */
  readonly onValueChange: (value: string) => void;
  /** Enter, or a step by the arrows, Page Up, Page Down or a stepper: apply the text (design S125). Called with the text it applies. */
  readonly onCommit?: ((value: string) => void) | undefined;
  /** The number a step begins at while the field is empty, where one is known (what the server uses). Without it the steps are off while the field is empty: a step never invents where it starts. */
  readonly start?: string | undefined;
  /** Enter was pressed in the field: what a form does with Enter in a field. A step is not this. */
  readonly onEnter?: (() => void) | undefined;
  /** Focus left the control (not for another part of it), and no composition is open. */
  readonly onBlur?: (() => void) | undefined;
  /** Escape while the field has a draft: put the applied value back. With no draft Escape goes on to the dialog or page. */
  readonly onRevert?: (() => void) | undefined;
  /** The draft differs from the applied value: Escape reverts it, and stops there. */
  readonly dirty?: boolean | undefined;
  readonly min?: number | undefined;
  readonly max?: number | undefined;
  /** The step of the arrows and the steppers, and the grid a valid number sits on (it starts at `min`, else 0). One by default. */
  readonly step?: number | undefined;
  /** A muted word after the number: "px", "digits", "×". */
  readonly unit?: string | undefined;
  /** What the field is for, shown until there is text: the value the server uses when none is set. Not a label, and never the value. */
  readonly placeholder?: string | undefined;
  /** The accessible name when the field has no Field around it; inside a Field the Field's label names it. */
  readonly label?: string | undefined;
  readonly invalid?: boolean | undefined;
  /** A fact that cannot be changed: read-only, not dimmed (design 14 F-4); the steppers do nothing. */
  readonly readOnly?: boolean | undefined;
  /** Why the field cannot change. It stays focusable and selectable with `aria-disabled`, and so do its steppers; this is its description. Print the same reason in the lane (design P2, 04 DR1). */
  readonly disabledReason?: string | undefined;
} & DataAttributes;

const ZERO: Decimal = { digits: 0n, scale: 0 };
const ONE: Decimal = { digits: 1n, scale: 0 };

/**
 * A number in the mock's stepper (`H.stepper` with `commit: 'reject'` and `oneStop`, design 14 P6, 16 S125, A18): a field with a decrease and an
 * increase step, in one face. The field is the one tab stop; the arrows step it, Page Up and Page Down step it by a tenth of its range, and
 * Decrease and Increase are shortcuts for the pointer that take no focus and are no tab stops. The text stays as it was typed until the
 * caller applies it: an empty, unreadable, out of range or off-grid number is never corrected here, the model says what is wrong. The one
 * correction is the pointer's: Decrease and Increase land inside the bounds, as the mock's `to(d)` does (`core.js:1033` clamps the next number
 * to the minimum and the maximum), so a step from a draft outside them is a way back; the keys do nothing past a bound.
 * The arithmetic is exact (`./decimal.ts`): whether a number is on the grid of its step, and the next number, are read from its digits, with no
 * tolerance, so 10000000.03 is on the grid of 0.01 and 10000000.035 is not, and 0.1 + 0.2 is 0.3. Numbers are written as plain decimals.
 * Props are closed: no `className`, no `style`; `data-*` passes through to the group.
 * @category Inputs
 * @icon plus
 */
export function NumberInput({
  value,
  onValueChange,
  onCommit,
  onEnter,
  start,
  onBlur,
  onRevert,
  dirty,
  min,
  max,
  step,
  unit,
  placeholder,
  label,
  invalid,
  readOnly,
  disabledReason,
  ...rest
}: NumberInputProps) {
  const control = useFieldControl({ label, invalid, readOnly, disabledReason });
  const input = useRef<HTMLInputElement>(null);
  const composing = useRef(false);
  const by = Math.abs(step ?? 1) || 1;
  const stepBy = fromNumber(by) ?? ONE;
  const lo = min === undefined ? null : fromNumber(min);
  const hi = max === undefined ? null : fromNumber(max);
  const number = parseDecimal(value);
  // What a step goes from: the number in the field, or the known one while the field is empty. None: there is no step.
  const base = number ?? (value.trim() === '' && start !== undefined ? parseDecimal(start) : null);
  // Not a number the field can hold: outside the bounds, or between two steps of the grid (it starts at the minimum, else 0).
  const offGrid =
    number !== null &&
    ((lo !== null && compare(number, lo) < 0) ||
      (hi !== null && compare(number, hi) > 0) ||
      !isOnGrid(number, lo ?? ZERO, stepBy));
  // What assistive technology is told: the number the field holds, also one the bounds or the grid refuse; without it a reader is told 0.
  const written = number !== null ? formatDecimal(number) : undefined;
  const shown =
    written === undefined || !Number.isFinite(Number(written)) ? undefined : Number(written);
  const pageSteps =
    min !== undefined && max !== undefined ? Math.max(1, Math.round((max - min) / by / 10)) : 10;

  const apply = (text: string) => {
    onValueChange(text);
    onCommit?.(text);
  };

  const reasonOf = (direction: 1 | -1): string | undefined => {
    if (control.reason !== undefined) {
      return control.reason;
    }

    if (control.readOnly) {
      return 'Read-only';
    }

    if (base === null) {
      return 'Type a number first';
    }

    if (direction < 0 && lo !== null && compare(base, lo) <= 0) {
      return `Minimum is ${formatDecimal(lo)}`;
    }

    return direction > 0 && hi !== null && compare(base, hi) >= 0
      ? `Maximum is ${formatDecimal(hi)}`
      : undefined;
  };

  /** The next number of a stepper, kept inside the bounds. A step that is off has nowhere to go from and changes nothing. */
  const stepped = (direction: 1 | -1): string => {
    if (base === null) {
      return value;
    }

    const next = add(base, times(stepBy, direction));
    if (hi !== null && compare(next, hi) > 0) {
      return formatDecimal(hi);
    }

    return lo !== null && compare(next, lo) < 0 ? formatDecimal(lo) : formatDecimal(next);
  };

  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (
      event.nativeEvent.isComposing ||
      event.shiftKey ||
      event.altKey ||
      event.metaKey ||
      event.ctrlKey
    ) {
      return;
    }

    const { key } = event;
    if (key === 'ArrowUp' || key === 'ArrowDown' || key === 'PageUp' || key === 'PageDown') {
      event.preventDefault();
      if (control.locked || base === null || offGrid) {
        return;
      }

      const next = add(
        base,
        times(
          stepBy,
          (key === 'ArrowUp' || key === 'PageUp' ? 1 : -1) *
            (key.startsWith('Page') ? pageSteps : 1),
        ),
      );
      // A step past a bound does nothing: the number is never corrected for the user.
      if ((lo === null || compare(next, lo) >= 0) && (hi === null || compare(next, hi) <= 0)) {
        apply(formatDecimal(next));
      }
    } else if (control.locked) {
      // Nothing else of the keyboard changes a field that cannot change.
    } else if (key === 'Enter') {
      event.preventDefault();
      onCommit?.(value);
      onEnter?.();
    } else if (key === 'Escape' && dirty === true) {
      event.preventDefault();
      event.stopPropagation();
      onRevert?.();
    }
  };

  const leaving = (event: FocusEvent<HTMLSpanElement>) => {
    if (
      !composing.current &&
      !control.locked &&
      !event.currentTarget.contains(event.relatedTarget)
    ) {
      onBlur?.();
    }
  };

  return (
    <span
      {...dataAttributes(rest)}
      className={styles.group}
      data-ov-part="stepper"
      role="group"
      aria-label={control.ariaLabel}
      aria-labelledby={control.labelId}
      onBlur={leaving}
    >
      <FieldButton
        label={control.name === undefined ? 'Decrease' : `Decrease ${control.name}`}
        tooltip={control.name === undefined ? 'Decrease' : `Decrease ${control.name}`}
        variant="ghost"
        size="row"
        shape="icon"
        tabStop={false}
        disabledReason={reasonOf(-1)}
        data-ov-slot="decrease"
        onPressStart={() => {
          input.current?.focus();
        }}
        onPress={() => {
          apply(stepped(-1));
        }}
      >
        <Icon name="minus" />
      </FieldButton>
      <input
        ref={input}
        id={control.id}
        className={styles.field}
        type="text"
        inputMode="decimal"
        role="spinbutton"
        value={value}
        placeholder={placeholder}
        // A placeholder is read whole: the field is as wide as it where it is longer than the 6 characters.
        data-ov-wide={placeholder !== undefined && placeholder.length > 6 ? 'true' : undefined}
        readOnly={control.locked}
        required={control.required}
        autoComplete="off"
        spellCheck={false}
        data-ov-mono="true"
        aria-label={control.ariaLabel}
        aria-describedby={control.describedBy}
        aria-invalid={control.invalid ? 'true' : undefined}
        aria-disabled={control.reason === undefined ? undefined : 'true'}
        aria-valuenow={shown}
        aria-valuemin={min}
        aria-valuemax={max}
        aria-valuetext={
          written !== undefined && unit !== undefined && unit !== ''
            ? `${written} ${unit}`
            : undefined
        }
        onChange={(event) => {
          if (!control.locked) {
            onValueChange(event.target.value);
          }
        }}
        onKeyDown={onKeyDown}
        onCompositionStart={() => {
          composing.current = true;
        }}
        onCompositionEnd={() => {
          composing.current = false;
        }}
      />
      {unit === undefined || unit === '' ? null : (
        <span className={styles.unit} data-ov-part="unit" aria-hidden="true">
          {unit}
        </span>
      )}
      <FieldButton
        label={control.name === undefined ? 'Increase' : `Increase ${control.name}`}
        tooltip={control.name === undefined ? 'Increase' : `Increase ${control.name}`}
        variant="ghost"
        size="row"
        shape="icon"
        tabStop={false}
        disabledReason={reasonOf(1)}
        data-ov-slot="increase"
        onPressStart={() => {
          input.current?.focus();
        }}
        onPress={() => {
          apply(stepped(1));
        }}
      >
        <Icon name="plus" />
      </FieldButton>
      {control.reasonId === undefined ? null : (
        <span id={control.reasonId} hidden>
          {control.reason}
        </span>
      )}
    </span>
  );
}
