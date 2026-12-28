import { fieldsOf, settingOf, typeOf, type Source } from './model';
import type { Edit } from './state';
import type { Datasource } from './types';

// What a change of a saved source would save, and whether that is another source: said the same way wherever it is shown.

/** The source as it would be saved with what was changed. */
export function changed(source: Source, edit: Edit): Datasource {
  const type = typeOf(source.form, source.datasource);
  return {
    ...source.datasource,
    name: edit.name.trim(),
    credentialSlot: edit.slot,
    settings: fieldsOf(source.form, type).flatMap((field) => {
      const value = edit.values.get(field.name) ?? '';
      return value === '' ? [] : [{ name: field.name, value }];
    }),
  };
}

export const differs = (saved: Datasource, now: Datasource): boolean =>
  saved.name !== now.name ||
  saved.credentialSlot !== now.credentialSlot ||
  saved.settings.length !== now.settings.length ||
  now.settings.some((setting) => settingOf(saved, setting.name) !== setting.value);

/** There is a change of the source that is not saved. */
export const unsaved = (source: Source, edit: Edit | undefined): boolean =>
  edit !== undefined && differs(source.datasource, changed(source, edit));
