import type { IdentityRef } from '../../shared/identityRef';
import type { IconName } from '../Icon';
import type { StatusRefinement, StatusRole } from '../Status';

/** An option's status is a word and a glyph, never colour alone. */
export type ScopePickerState = {
  readonly role: StatusRole;
  readonly word: string;
  readonly refinement?: StatusRefinement | undefined;
};

export type ScopePickerOption = {
  /** A unique id without NUL characters. It is not drawn. */
  readonly id: string;
  readonly label: string;
  /** The connection the option is: its tile stands in place of the picker's glyph. */
  readonly identity?: IdentityRef | undefined;
  /** Secondary text, also searched. A reason takes its line when both are given. */
  readonly detail?: string | undefined;
  readonly state: ScopePickerState;
  /** Why this option could not be used, shown under its label. */
  readonly reason?: string | undefined;
  /** An attempt to use this option is in progress. It cannot be chosen again yet. */
  readonly busy?: boolean | undefined;
  /** Keep the option visible and searchable, but do not let a press change its selection. */
  readonly disabled?: boolean | undefined;
};

/** Selection is controlled. Pressing a row applies its change without closing the popup. */
export type ScopePickerMany = {
  /** The label of the first row, which means every value and clears the explicit selection. */
  readonly all: string;
  /** The ids explicitly chosen. Empty means every value, not no values. */
  readonly chosen: readonly string[];
  /** Receives the whole next selection, not a difference. Empty means every value. */
  readonly onChange: (ids: readonly string[]) => void;
  /** Offer typed text that is not an existing option's label as a new value. */
  readonly accept?: boolean | undefined;
};

/** A command about the current choice. */
export type ScopePickerAction = {
  readonly label: string;
  readonly icon: IconName;
  readonly onSelect: () => void;
};

export type ScopePickerModel = {
  /** Names the search field and list. */
  readonly title: string;
  readonly placeholder: string;
  /** What the list says when no options are available. */
  readonly empty: string;
  readonly icon: IconName;
  readonly options: readonly ScopePickerOption[];
  /** A note above the list, also read as the search field's description. */
  readonly note?: string | undefined;
} & (
  | {
      readonly many?: undefined;
      /** The single choice now, which starts active. Undefined when no choice is known. */
      readonly current: string | undefined;
      /** The popup stays open while the consumer applies the choice. */
      readonly onChoose: (id: string) => void;
      /** A command about the current choice, as the last row of the list while nothing is typed. Choosing it closes the popup and runs it. */
      readonly action?:
        | { readonly label: string; readonly icon: IconName; readonly onSelect: () => void }
        | undefined;
      /** Several of them, after it. */
      readonly actions?: readonly ScopePickerAction[] | undefined;
    }
  | {
      readonly many: ScopePickerMany;
      readonly current?: undefined;
      readonly onChoose?: undefined;
      readonly action?: undefined;
      readonly actions?: undefined;
    }
);

export type ScopePickerProps = {
  readonly picker: ScopePickerModel;
  /** The popup aligns with this button and gives it focus back on close if focus was lost. */
  readonly anchor: HTMLElement;
  /** The popup's id, named by the trigger's aria-controls while open. */
  readonly id: string;
  /** Close by unmounting the popup. */
  readonly onClose: () => void;
  /** The menu of an option, by the id `useMenu` answers and with the option's own id as the context key: a right click on the option opens it, and the Menu key or Shift+F10 on the active one. Absent: options have none. */
  readonly menu?: string | undefined;
  /** Optional focus fallback when the trigger cannot take focus, for example after navigation. */
  readonly onFocusLost?: ((anchor: HTMLElement) => void) | undefined;
};
