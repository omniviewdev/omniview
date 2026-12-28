import type { ScopePickerOption, ScopePickerState } from '@omniviewdev/kit';
import type { ShellScopePicker } from '../../../shell';
import type { ScopeDimensionV1, ScopeSelectionV1 } from '@omniviewdev/runtime/ui/pages/v1';
import { compareValues } from './order';
import { isListed, type ScopeValuesState } from './values';

// The picker a scope face opens (SC1), made from what the window knows: the dimension the plugin declared (its words), the values its backend listed and what the person chose. The shell draws it and tells the host what was chosen;
// nothing here draws. The host's own words (what a chosen value that is gone says, why a list is not there) are here, and are neutral: they name no plugin's thing.

/** The id of the first option of a picker of a dimension that takes one: every value. No value has it, because an empty text is not one (`valuesOf`). */
export const ALL_OPTION = '';

/** What a chosen value says that the list, once read, does not hold. */
export const NOT_FOUND = 'Not found. It may be gone.';

/** What an option says of its state: one word for each, so that two states are never told apart by a glyph alone. A value that is chosen says `CHOSEN` whether the list holds it or not; `MISSING` is a chosen value that the read list does not hold. */
const LISTED: ScopePickerState = { role: 'info', word: 'Available' };
const CHOSEN: ScopePickerState = { role: 'info', word: 'Chosen' };
const MISSING: ScopePickerState = { role: 'attention', word: 'Not found' };

const TYPING = ' Type a name to choose it.';

/** What the host says when the list could not be read, by the code of its error. */
function failureNote(code: string | undefined): string {
  switch (code ?? '') {
    case 'RESOURCE_LIMIT':
      return 'The list is too long to show.';
    case 'UNSUPPORTED':
      return 'The list is not offered here.';
    case 'FORBIDDEN':
    case 'UNAUTHORIZED':
      return 'You do not have access to the list.';
    default:
      return 'The list could not be read.';
  }
}

export type ScopePickerInput = {
  readonly dimension: ScopeDimensionV1;
  /** The values the backend listed, with how the read stands. */
  readonly values: ScopeValuesState;
  /** What is chosen of this dimension (`ScopeSelectionStore.get`). */
  readonly selection: ScopeSelectionV1;
  /** The whole choice after a press, never a difference. Empty: every value. */
  readonly onChange: (ids: readonly string[]) => void;
  /** The picker opened: the host reads the values again. */
  readonly onOpen: () => void;
};

/**
 * The picker of a dimension. Options are the listed values and every chosen value the list does not hold, A to Z. A chosen value that a list that was READ does not hold stays chosen and says why (`NOT_FOUND`), whether that list is the answer or is
 * being read again or failed to be read again (the open of a picker reads it again, and the host's watch does when it changes: the value is not drawn as chosen for the frames in between); before any list was read (idle, or loading or failed with none) a chosen
 * value says nothing of the kind, because nothing is known of it. A list that failed takes a typed name (several values) and says why in a note. A dimension that takes one has every value first, and `current` for its choice.
 */
export function pickerOf({
  dimension,
  values,
  selection,
  onChange,
  onOpen,
}: ScopePickerInput): ShellScopePicker {
  const chosen = selection.match === 'oneOf' ? selection.values : [];
  const one = dimension.select === 'one';
  const listed = new Set(values.values);
  const found = isListed(values);
  const picked = new Set(chosen);
  const options: ScopePickerOption[] = [
    ...values.values.map((value): ScopePickerOption => ({
      id: value,
      label: value,
      state: picked.has(value) ? CHOSEN : LISTED,
    })),
    ...chosen
      .filter((value) => !listed.has(value))
      .map((value): ScopePickerOption =>
        found
          ? { id: value, label: value, state: MISSING, reason: NOT_FOUND }
          : { id: value, label: value, state: CHOSEN },
      ),
  ].sort((a, b) => compareValues(a.label, b.label));

  const failed = values.status === 'failed';
  const base = {
    title: dimension.label,
    placeholder: dimension.words.search,
    empty: dimension.words.empty,
    icon: dimension.icon,
    onOpen,
  };

  if (one) {
    return {
      ...base,
      options: [{ id: ALL_OPTION, label: dimension.words.all, state: LISTED }, ...options],
      current: chosen[0] ?? ALL_OPTION,
      onChoose: (id) => {
        onChange(id === ALL_OPTION ? [] : [id]);
      },
      ...(failed ? { note: failureNote(values.code) } : {}),
    };
  }

  return {
    ...base,
    options,
    ...(failed ? { note: `${failureNote(values.code)}${TYPING}` } : {}),
    many: { all: dimension.words.all, chosen, onChange, ...(failed ? { accept: true } : {}) },
  };
}
