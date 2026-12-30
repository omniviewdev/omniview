import { fadeOut } from '@omniviewdev/kit';
import { useEffectEvent, useLayoutEffect, useRef } from 'react';
import { rememberFocus, restoreFocus, type Remembered } from './palette/focus';

/** A mounted native dialog owns focus until removal. Capture the original opener once, including
 * Strict Mode's effect replay. A caller can snapshot its outcome on close and choose the return target
 * after removal, when the document is no longer inert. */
export function useModalFocus(
  initial: string,
  leaving?: (dialog: HTMLDialogElement, opener: Remembered) => () => void,
) {
  const dialog = useRef<HTMLDialogElement>(null);
  const opener = useRef<Remembered | null>(null);
  const onLeave = useEffectEvent(
    (element: HTMLDialogElement, remembered: Remembered) =>
      leaving?.(element, remembered) ??
      (() => {
        restoreFocus(remembered);
      }),
  );

  useLayoutEffect(() => {
    const element = dialog.current;
    if (!element) {
      return undefined;
    }

    const remembered = opener.current ?? rememberFocus();
    opener.current = remembered;
    if (!element.open) {
      element.showModal();
    }

    element.querySelector<HTMLElement>(initial)?.focus({ preventScroll: true });
    return () => {
      fadeOut(element);
      const restore = onLeave(element, remembered);
      queueMicrotask(() => {
        if (!element.isConnected) {
          restore();
        }
      });
    };
  }, [initial]);

  return dialog;
}
