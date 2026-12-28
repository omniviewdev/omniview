import { TextInput } from '@omniviewdev/kit';
import type { FieldState, FormStore } from '../../core/fields';
import styles from './SettingRow.module.css';

const HEX = /^#[0-9a-f]{6}$/i;

/** A colour as six hex digits, with the colour itself beside the text: what is typed is the value, the swatch only shows it while it is a colour. */
export function ColorControl({
  field,
  form,
}: {
  readonly field: FieldState;
  readonly form: FormStore;
}) {
  const text = typeof field.value === 'string' ? field.value : '';
  const { id } = field;
  return (
    <div className={styles.color}>
      <span
        className={styles.swatch}
        data-ov-part="swatch"
        data-empty={HEX.test(text) ? undefined : 'true'}
        style={{ '--_color': HEX.test(text) ? text : undefined }}
        aria-hidden="true"
      />
      <TextInput
        value={text}
        width="normal"
        mono
        placeholder={field.placeholder === '' ? '#RRGGBB' : field.placeholder}
        dirty={field.dirty}
        onValueChange={(next) => {
          form.setValue(id, next);
        }}
        onCommit={() => {
          void form.commit(id);
        }}
        onBlur={() => {
          void form.blur(id);
        }}
        onRevert={() => {
          form.revert(id);
        }}
      />
    </div>
  );
}
