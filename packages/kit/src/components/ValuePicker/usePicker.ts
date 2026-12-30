import { useCallback, useLayoutEffect, useRef, useState } from 'react';
import { restoreFocus } from '../../shared/restoreFocus';

/** A lock closes an open list for good. Return focus only if removing the list lost it. */
export function usePicker(locked: boolean) {
  const trigger = useRef<HTMLButtonElement>(null);
  const anchor = useCallback(() => trigger.current, []);
  const [open, setOpen] = useState(false);
  const wasOpen = useRef(false);
  if (open && locked) {
    setOpen(false);
  }

  useLayoutEffect(() => {
    const button = trigger.current;
    if (locked && wasOpen.current && button) {
      restoreFocus(button.ownerDocument, button);
    }

    wasOpen.current = open;
  }, [locked, open]);

  const close = (returnToTrigger: boolean) => {
    if (returnToTrigger) {
      trigger.current?.focus({ preventScroll: true });
    }

    setOpen(false);
  };

  return { trigger, anchor, open, setOpen, close };
}
