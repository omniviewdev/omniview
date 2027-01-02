import { useId, useMemo, useRef } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { isTyping, typeahead, type Typed } from '../../shared/typeahead';
import { FacetLabel, type FacetVisual } from '../FacetLabel';
import faceStyles from '../FormControl/control.module.css';
import { useFieldControl } from '../FormControl/useFieldControl';
import { Icon } from '../Icon';
import { tip } from '../TooltipHost';
import { usePicker } from '../ValuePicker/usePicker';
import type { IdentityRef } from '../../shared/identityRef';
import { reasonOf, ValuePickerPopup } from '../ValuePicker/ValuePickerPopup';
import styles from './RichSelect.module.css';

export type RichSelectOption = {
  /** What the select holds when this option is chosen. It is also the option's key, so it is unique in a select. */
  readonly value: string;
  /** What the option says: plain text (an option holds no markup). */
  readonly label: string;
  /** What stands before the label, in the row and in the closed select: a registered glyph in a hue, or the identity's own image (`FacetLabel`). */
  readonly visual?: FacetVisual | undefined;
  /** The connection the option is: its tile stands before the label, in place of `visual`. */
  readonly identity?: IdentityRef | undefined;
  /** A second line under the label, muted: when any option has one, every row is two lines high. */
  readonly description?: string | undefined;
  /** A few muted words at the end of the option (the kind of a thing, where it is), in its row and in the closed select, where they give way before the label does. */
  readonly meta?: string | undefined;
  /** Why the option cannot be chosen. It stays in the list and the arrows reach it, it is `aria-disabled` and never chosen, and the reason is what its row says in its second line and in its tooltip. An empty reason is no reason. */
  readonly disabledReason?: string | undefined;
};

export type RichSelectProps = {
  /** The value of the option that is chosen. The caller owns it. */
  readonly value: string;
  /** Called with the value of the option that was chosen: a choice applies at once, and the list closes. */
  readonly onValueChange: (value: string) => void;
  readonly options: readonly RichSelectOption[];
  /** What the select says while nothing is chosen (the value is empty, or none of the options): a muted word that cannot be chosen. */
  readonly placeholder?: string | undefined;
  /** Gives the list a search field with this name ("Search targets"); an empty text gives none: for options that are too many to read. It narrows the list to the options whose label or second line holds the words. */
  readonly search?: string | undefined;
  /** The accessible name when the select has no Field around it; inside a Field the Field's label names it, and the list. */
  readonly label?: string | undefined;
  readonly invalid?: boolean | undefined;
  /** The value is a fact that cannot be changed: it does not open and does not change (design 14 F-4). */
  readonly readOnly?: boolean | undefined;
  /** Why the select cannot change. It stays focusable with `aria-disabled`, does not open, and has this as its description. Print the same reason in the lane (design P2, 04 DR1). */
  readonly disabledReason?: string | undefined;
} & DataAttributes;

/**
 * A single choice among a few options that have a face of their own: a mark, a name and, if the owner says, a second line. The `Select` is the native select, and its options are text, as the platform draws them; this is
 * for the choice whose options are things a person knows by their mark (a plugin by its icon, a kind of credential by its glyph), so each option draws its `visual` before its label, in the closed select as in the list.
 * It has the face of a field (the `Select`'s) and the keys of a select: the arrows open it, then move through the list, Home and End go to the ends, Enter and Space choose, Escape closes it and gives the focus back; typing the start of an
 * option's words moves to the option that starts with it (closed, it chooses it, as a closed select does; open, it moves to it, and Enter chooses), passing over an option that cannot be chosen, and a key that moves the active row ends the words. With `search` the list has a field for the words, which takes the focus and narrows the list: every character is the field's, a Space too, the arrows move the active row and Enter chooses it. A lock that arrives while it is open closes it and gives the focus back. It is a Tab stop of its own in every engine:
 * it names `tabindex` 0, as the kit's Button does, because WebKit leaves a button that names none out of the Tab order.
 *
 * The list is the value picker's (the same popup, in one-choice mode): in the top layer, so it works inside a dialog, placed against the select, with the focus in the list and its active row named by `aria-activedescendant`;
 * it opens on the chosen row, or on the first row that can be chosen, and the chosen row is ticked. Inside a Field the Field's label names the select and the list, and its help and lane describe the select. Controlled: the
 * list changes nothing itself. Props are closed: no `className`, no `style`; `data-*` passes through to the select.
 * @category Pickers
 * @icon layout-list
 */
export function RichSelect({
  value,
  onValueChange,
  options,
  placeholder,
  search,
  label,
  invalid,
  readOnly,
  disabledReason,
  ...rest
}: RichSelectProps) {
  const control = useFieldControl({
    label,
    invalid,
    readOnly,
    disabledReason: disabledReason ?? (readOnly === true ? 'Read-only.' : undefined),
  });
  const { trigger, anchor, open, setOpen, close } = usePicker(control.locked);
  const listId = useId();
  /** What was typed while the select is closed, to choose the option that starts with it. */
  const typed = useRef<Typed | undefined>(undefined);

  const rows = useMemo(
    () =>
      options.map(({ meta, ...option }) =>
        meta === undefined || meta === '' ? option : { ...option, countLabel: meta },
      ),
    [options],
  );

  // A value that matches no option is not another option's: the placeholder stands, whatever the caller holds.
  const chosen = options.find((option) => option.value === value);

  return (
    <span className={styles.root} data-ov-part="rich-select">
      <button
        {...dataAttributes(rest)}
        {...dataAttributes(tip(control.reason))}
        ref={trigger}
        id={control.id}
        type="button"
        tabIndex={0}
        role="combobox"
        className={`${faceStyles.face} ${styles.trigger}`}
        data-ov-validation={control.warning ? 'warning' : undefined}
        aria-label={control.ariaLabel}
        aria-haspopup="listbox"
        aria-expanded={open}
        aria-controls={open ? listId : undefined}
        aria-describedby={control.describedBy}
        aria-invalid={control.invalid ? 'true' : undefined}
        aria-required={control.required ? 'true' : undefined}
        aria-disabled={control.locked ? 'true' : undefined}
        onClick={() => {
          if (control.locked) {
            return;
          }

          if (open) {
            close(true);
          } else {
            setOpen(true);
          }
        }}
        onKeyDown={(event) => {
          if (control.locked || open) {
            return;
          }

          // The arrows open it, as they open a select; Enter and Space are the button's own click.
          if (
            (event.key === 'ArrowDown' || event.key === 'ArrowUp') &&
            !event.ctrlKey &&
            !event.metaKey &&
            !event.shiftKey &&
            !event.altKey
          ) {
            event.preventDefault();
            typed.current = undefined;
            setOpen(true);
            return;
          }

          // The start of an option's words chooses it without opening the list, as a closed select does; what cannot be chosen is passed over.
          const now = Date.now();
          if (isTyping(event, typed.current, now)) {
            event.preventDefault();
            const found = typeahead(
              typed.current,
              event.key,
              now,
              options.map((option) => option.label),
              (index) => reasonOf(options[index]) !== undefined,
              options.findIndex((option) => option.value === value),
            );
            typed.current = found.typed;
            const next = options[found.index];
            if (next !== undefined && next.value !== value) {
              onValueChange(next.value);
            }
          }
        }}
      >
        <span className={styles.value} data-ov-part="value">
          {chosen === undefined ? (
            <span className={styles.placeholder}>{placeholder}</span>
          ) : (
            <FacetLabel visual={chosen.visual} identity={chosen.identity}>
              {chosen.label}
            </FacetLabel>
          )}
        </span>
        {chosen?.meta === undefined || chosen.meta === '' ? null : (
          <>
            {' '}
            <span className={styles.meta} data-ov-part="meta">
              {chosen.meta}
            </span>
          </>
        )}
        <span className={styles.chevron} aria-hidden="true">
          <Icon name="chevron-down" size={12} />
        </span>
      </button>
      {open ? (
        <ValuePickerPopup
          anchor={anchor}
          listId={listId}
          name={control.name ?? label ?? ''}
          options={rows}
          selection={{
            kind: 'single',
            value,
            onChoose: (next) => {
              onValueChange(next);
              close(true);
            },
          }}
          searchable={search !== undefined && search !== ''}
          searchName={search}
          onClose={(reason) => {
            close(reason !== 'outside');
          }}
        />
      ) : null}
      {control.reasonId === undefined ? null : (
        <span id={control.reasonId} hidden>
          {control.reason}
        </span>
      )}
    </span>
  );
}
