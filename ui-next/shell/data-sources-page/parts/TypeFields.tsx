import { Field, SegmentedControl, Select, TextInput } from '@omniviewdev/kit';
import { nameOf, type ProductField } from '../model';

const ON_OFF = [
  { value: 'false', label: 'Off' },
  { value: 'true', label: 'On' },
] as const;

/** One field of a source's form, in the plugin's words and as the kind of value it takes. */
export function TypeField({
  field,
  value,
  onChange,
  onBlur,
  error,
}: {
  readonly field: ProductField;
  readonly value: string;
  readonly onChange: (value: string) => void;
  readonly onBlur?: (() => void) | undefined;
  readonly error?: string | undefined;
}) {
  const label = nameOf(field.display);
  return (
    <Field
      label={label}
      required={field.required}
      help={field.help || undefined}
      message={error === undefined ? undefined : { kind: 'error', text: error }}
    >
      {field.type === 'boolean' ? (
        <SegmentedControl
          label={label}
          value={value === 'true' ? 'true' : 'false'}
          onValueChange={onChange}
          options={ON_OFF}
        />
      ) : field.type === 'choice' ? (
        <Select
          value={value}
          onValueChange={onChange}
          options={field.choices.map((choice) => ({ value: choice, label: choice }))}
          placeholder="Choose"
        />
      ) : (
        <TextInput
          label={label}
          value={value}
          onBlur={onBlur}
          onValueChange={(next) => {
            // An address is often pasted with the spaces or the newline around it, which it cannot hold.
            onChange(field.type === 'url' ? next.trim() : next);
          }}
          mono={field.type !== 'string' && field.type !== 'text'}
          placeholder={field.example || undefined}
        />
      )}
    </Field>
  );
}
