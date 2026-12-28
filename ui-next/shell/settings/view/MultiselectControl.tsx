import { Checkbox, useField } from '@omniviewdev/kit';
import type { FieldState, Scalar } from '../../core/fields';
import styles from './SettingRow.module.css';

/** A multiple choice: one checkbox for each option the host offers. The value keeps the options' order, whatever order the boxes were ticked in, and each change applies at once. */
export function MultiselectControl({
  field,
  choose,
}: {
  readonly field: FieldState;
  readonly choose: (value: readonly Scalar[]) => void;
}) {
  const binding = useField();
  const options = field.options ?? [];
  const chosen: readonly unknown[] = Array.isArray(field.value) ? field.value : [];
  const locked = field.readonly ? 'Read-only.' : undefined;

  return (
    <div
      className={styles.choices}
      role="group"
      id={binding?.controlId}
      aria-labelledby={binding?.labelId}
      aria-describedby={binding?.describedBy}
    >
      {options.map((option) => {
        const on = chosen.includes(option.value);
        return (
          <Checkbox
            key={String(option.value)}
            label={option.label}
            checked={on}
            disabledReason={
              locked ??
              (typeof option.disabled === 'string'
                ? option.disabled
                : option.disabled === true
                  ? 'Unavailable.'
                  : undefined)
            }
            onCheckedChange={(next) => {
              const wanted = new Set(chosen);
              if (next) {
                wanted.add(option.value);
              } else {
                wanted.delete(option.value);
              }

              choose(
                options
                  .filter((candidate) => wanted.has(candidate.value))
                  .map((candidate) => candidate.value),
              );
            }}
          />
        );
      })}
    </div>
  );
}
