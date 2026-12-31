import { Button, Disclosure, Field, Select, TextInput } from '@omniviewdev/kit';
import { isThemeColor, type CompileThemeFamily } from '@omniviewdev/kit/theme';
import { useState } from 'react';
import { useHeldDraft } from '../../useHeldDraft';
import { ThemeColorField } from './ThemeColorField';
import { usedPaletteColor, validPaletteName, type DraftEdits, type HexColor } from './themeDraft';
import styles from './CustomizeThemes.module.css';

function PaletteFields({
  family,
  sample,
  edits,
  names,
  name,
  setName,
  value,
  setValue,
}: {
  readonly family: CompileThemeFamily;
  readonly sample: string;
  readonly edits: DraftEdits;
  readonly names: readonly string[];
  /** The name of a color that is typed and not added. */
  readonly name: string;
  readonly setName: (name: string) => void;
  /** Its color, as it is typed. */
  readonly value: string;
  readonly setValue: (value: string) => void;
}) {
  const [selected, setSelected] = useState('');
  const color = family.palette?.[selected];
  const inputKey = `palette:${selected}`;
  const invalid = edits.invalid.get(inputKey);
  const nameError =
    name === ''
      ? undefined
      : !validPaletteName(name)
        ? 'Use lowercase letters, numbers and hyphens. Start with a letter.'
        : names.includes(name)
          ? 'This palette name is already used.'
          : undefined;
  const valueValid = isThemeColor(value);
  const full = names.length >= 256;
  const addReason =
    edits.disabledReason ??
    (full
      ? 'Palette holds at most 256 colors.'
      : name === ''
        ? 'Enter a palette name.'
        : (nameError ?? (!valueValid ? 'Enter a valid color.' : undefined)));
  const used = color !== undefined && usedPaletteColor(family, selected);
  const removeReason =
    edits.disabledReason ??
    (used ? 'Unlink this color from all roles before deleting it.' : undefined);

  const add = () => {
    if (addReason !== undefined) {
      return;
    }

    edits.change((current) => ({
      ...current,
      palette: { ...current.palette, [name]: value as HexColor },
    }));
    setSelected(name);
    setName('');
  };

  return (
    <div className={styles.paletteFields}>
      {names.length > 0 ? (
        <Field label="Palette entry" layout="stacked">
          <Select
            value={selected}
            placeholder="Choose a color to edit"
            options={names.map((key) => ({ value: key, label: key }))}
            onValueChange={setSelected}
          />
        </Field>
      ) : null}
      {color ? (
        <div className={styles.paletteEntry}>
          <ThemeColorField
            key={inputKey}
            label={`Color for palette ${selected}`}
            value={invalid ?? color}
            resolved={color}
            invalid={invalid !== undefined}
            disabledReason={edits.disabledReason}
            onChange={(text) => {
              edits.color(inputKey, text, (current, hex) => ({
                ...current,
                palette: { ...current.palette, [selected]: hex },
              }));
            }}
            onRevert={() => {
              edits.color(inputKey, color);
            }}
          />
          <Button
            size="row"
            variant="ghost"
            tone="danger"
            disabledReason={removeReason}
            onClick={() => {
              edits.color(inputKey, color, (current) => {
                const { [selected]: _removed, ...palette } = current.palette ?? {};
                return { ...current, palette };
              });
              setSelected('');
            }}
          >
            Delete palette color
          </Button>
          {used ? <p className={styles.note}>{removeReason}</p> : null}
        </div>
      ) : null}
      <div className={styles.paletteNew}>
        <Field
          label="Palette name"
          layout="stacked"
          message={nameError ? { kind: 'error', text: nameError } : undefined}
        >
          <TextInput
            value={name}
            onValueChange={setName}
            placeholder="ocean-500"
            mono
            maxLength={64}
            disabledReason={edits.disabledReason}
          />
        </Field>
        <ThemeColorField
          label="Palette color"
          value={value}
          resolved={valueValid ? value : sample}
          invalid={!valueValid}
          disabledReason={edits.disabledReason}
          onChange={setValue}
        />
        <Button size="row" disabledReason={addReason} onClick={add}>
          Add palette color
        </Button>
        {full ? <p className={styles.note}>{addReason}</p> : null}
      </div>
    </div>
  );
}

export function ThemePaletteEditor({
  family,
  sample,
  edits,
}: {
  readonly family: CompileThemeFamily;
  readonly sample: string;
  readonly edits: DraftEdits;
}) {
  const names = Object.keys(family.palette ?? {}).sort();
  // Held here: a section that is folded draws nothing of what is in it.
  const [name, setName] = useState('');
  const [value, setValue] = useState<string | undefined>(undefined);
  useHeldDraft(name === '' ? undefined : `Palette color ${name}`);
  return (
    <Disclosure title="Palette" count={names.length}>
      <PaletteFields
        family={family}
        sample={sample}
        names={names}
        edits={edits}
        name={name}
        setName={setName}
        value={value ?? sample}
        setValue={setValue}
      />
    </Disclosure>
  );
}
