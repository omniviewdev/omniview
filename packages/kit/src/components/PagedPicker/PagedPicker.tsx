import { useEffect, useEffectEvent, useId, useRef, useState } from 'react';
import commandStyles from '../../shared/command.module.css';
import { dataAttributes } from '../../shared/dataAttributes';
import { Icon } from '../Icon';
import { PagedPickerPopup, type PagedPickerHandle } from './PagedPickerPopup';
import type { PagedPickerProps } from './types';
import styles from './PagedPicker.module.css';

/**
 * A choice among the rows of a catalog that is too long to hold: a button that opens a dialog with a search field, a button for each dimension (with the counts of its values) and a state filter, a list that
 * mounts a window of its rows and asks the catalog for the next page when it is scrolled to its end, and a footer with Select all matching, Clear, a limit and Apply and Cancel. The catalog is never held here:
 * every query and every page is a call (`loadPage`, `loadFacetValues`), each given an abort signal, and an answer that was superseded is dropped.
 *
 * The choice is a selection (rules, rows named, rows left out). The dialog edits a draft of the caller's selection and reports it on Apply, or when it is closed by a press or the focus outside it or by its button;
 * Escape and Cancel report nothing and give the focus back to the button. Every control is a Tab stop, and the list is one of them (the arrows, Home, End and Page move the active row, Space and Enter choose
 * it). Props are closed: no `className`, no `style`; `data-*` passes through to the button.
 * @category Pickers
 * @icon database
 */
export function PagedPicker(props: PagedPickerProps) {
  const { trigger: text, onOpenChange } = props;
  const anchor = useRef<HTMLButtonElement>(null);
  const popup = useRef<PagedPickerHandle>(null);
  const popupId = useId();
  const [open, setOpen] = useState(false);

  const change = (next: boolean) => {
    setOpen(next);
    onOpenChange?.(next);
  };

  // A picker that goes while it is open (the strip that holds it stops drawing it) tells its caller that it closed: the caller was told that it opened.
  const leaving = useEffectEvent(() => {
    if (open) {
      onOpenChange?.(false);
    }
  });
  useEffect(
    () => () => {
      leaving();
    },
    [],
  );

  const close = (restoreFocus: boolean) => {
    if (restoreFocus) {
      anchor.current?.focus({ preventScroll: true });
    }

    change(false);
  };

  return (
    <span className={styles.root} data-ov-part="paged-picker">
      <button
        {...dataAttributes(props)}
        ref={anchor}
        type="button"
        tabIndex={0}
        className={`${commandStyles.root} ${styles.trigger}`}
        data-ov-variant="secondary"
        data-ov-tone="neutral"
        data-ov-size="standard"
        aria-haspopup="dialog"
        aria-expanded={open}
        aria-controls={open ? popupId : undefined}
        onClick={() => {
          if (open) {
            // The button closes the dialog the way a press outside it does: the draft is applied.
            popup.current?.applyAndClose();
          } else {
            change(true);
          }
        }}
      >
        <span className={styles.triggerText}>{text}</span>
        <span className={styles.chevron} aria-hidden="true">
          <Icon name="chevron-down" />
        </span>
      </button>
      {open ? (
        <PagedPickerPopup
          ref={popup}
          anchor={anchor}
          popupId={popupId}
          settings={props}
          onClose={close}
        />
      ) : null}
    </span>
  );
}
