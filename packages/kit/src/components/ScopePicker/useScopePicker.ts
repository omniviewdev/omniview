import { useCallback, useId, useRef, useState, type KeyboardEvent, type MouseEvent } from 'react';
import type { ScopePickerModel, ScopePickerProps } from './types';

export type ScopePickerControl = {
  /** Opens the list at `anchor`, the trigger, for a request that did not come through it. */
  readonly show: (anchor: HTMLButtonElement) => void;
  readonly triggerProps: {
    readonly 'aria-haspopup': 'listbox';
    readonly 'aria-expanded': boolean;
    readonly 'aria-controls': string | undefined;
    readonly onPointerDown: () => void;
    readonly onClick: (event: MouseEvent<HTMLButtonElement>) => void;
    readonly onKeyDown: (event: KeyboardEvent<HTMLButtonElement>) => void;
  };
  readonly popupProps: ScopePickerProps | null;
};

/** What the popup was opened on: its trigger and the single value it showed then. */
type Opened = { readonly anchor: HTMLButtonElement; readonly current: string | undefined };

/**
 * Connects a native button (or kit Button) to a ScopePicker. Spread `triggerProps` on the button and mount the popup only when `popupProps` is not null.
 * Click, Enter, Space and ArrowDown open it. A change of the single choice closes it; a change of a multi-selection does not.
 */
export function useScopePicker(picker: ScopePickerModel, onOpen?: () => void): ScopePickerControl {
  const id = useId();
  const [opened, setOpened] = useState<Opened | null>(null);
  // Light dismiss can close the popup between pointer-down and click. The click must close it, never open it again.
  const pressedOpen = useRef<boolean | null>(null);
  const close = useCallback(() => {
    setOpened(null);
  }, []);

  if (opened !== null && picker.many === undefined && opened.current !== picker.current) {
    setOpened(null);
  }

  const open = (anchor: HTMLButtonElement): void => {
    onOpen?.();
    setOpened({ anchor, current: picker.current });
  };

  return {
    show: open,
    triggerProps: {
      'aria-haspopup': 'listbox',
      'aria-expanded': opened !== null,
      'aria-controls': opened === null ? undefined : id,
      onPointerDown: () => {
        pressedOpen.current = opened !== null;
      },
      onClick: (event) => {
        const wasOpen =
          event.detail > 0 && pressedOpen.current !== null ? pressedOpen.current : opened !== null;
        pressedOpen.current = null;
        if (wasOpen) {
          close();
        } else {
          open(event.currentTarget);
        }
      },
      onKeyDown: (event) => {
        if (
          event.key === 'ArrowDown' &&
          !event.altKey &&
          !event.ctrlKey &&
          !event.metaKey &&
          !event.shiftKey
        ) {
          event.preventDefault();
          if (opened === null) {
            open(event.currentTarget);
          }
        }
      },
    },
    popupProps: opened === null ? null : { id, picker, anchor: opened.anchor, onClose: close },
  };
}
