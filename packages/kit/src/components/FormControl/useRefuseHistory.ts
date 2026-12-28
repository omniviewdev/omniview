import { useEffect, type RefObject } from 'react';

/**
 * A field of several lines that takes no undo and no redo. A paste goes in through `setRangeText` (the engine's own paste changes the end of a key and
 * is slow in a masked field), which is not an editing step, so the engine's undo then splices text it deleted before the paste back in beside it:
 * measured in Chromium (`XYZ` pasted over a deleted `old-text`, undone: `XYZold-text`) and in WebKit, and for a secret that is a corrupted value the
 * person cannot see. No undo is the safe choice; the person who needs the earlier text puts it back from the model's Escape. `beforeinput` is the
 * one cancelable event of both, in Chromium and WebKit.
 */
export function useRefuseHistory(
  field: RefObject<HTMLInputElement | HTMLTextAreaElement | null>,
  enabled = true,
): void {
  useEffect(() => {
    const element = field.current;
    if (!enabled || element === null) {
      return undefined;
    }

    const refuse = (event: Event) => {
      if (
        event instanceof InputEvent &&
        (event.inputType === 'historyUndo' || event.inputType === 'historyRedo')
      ) {
        event.preventDefault();
      }
    };

    element.addEventListener('beforeinput', refuse);
    return () => {
      element.removeEventListener('beforeinput', refuse);
    };
  }, [field, enabled]);
}
