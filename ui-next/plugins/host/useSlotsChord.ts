import { useEffect } from 'react';
import { platformOf } from '../../shell/core/chords';
import { slotsAnnouncement, slotsChordOf, type SlotSwitch } from './slotSwitch';

/** What the chord asks of the window: whether a modal owns it now, and where what the chord came to is said (the window's live region). One object for the window's life, so the listener is made once. */
export type SlotsChordGuards = {
  readonly blocked: () => boolean;
  readonly say: (text: string) => void;
};

/**
 * The slot overlay's chord, on the window for as long as the host is mounted (EX5b; `extension-runtime-v1.md`, "Extensions page, slot overlay and Plugins card": `Mod+Shift+E`): Command Shift E on a Mac and Control Shift E elsewhere turn the overlay on or off from anywhere, a text field included, and the key is the overlay's alone. A key held down repeats, and a
 * toggle that followed it would undo itself, so only its first press counts; a modal that owns the window keeps the key from the page behind it, and the key is left to whatever is asked then. What the chord comes to is said. The listener is in the capture phase on the window so it sees the
 * key first. It is the one thing the overlay holds while it is off.
 */
export function useSlotsChord(overlay: SlotSwitch, guards: SlotsChordGuards): void {
  useEffect(() => {
    const platform = platformOf(navigator);
    const listener = (event: KeyboardEvent): void => {
      if (!slotsChordOf(event, platform) || guards.blocked()) {
        return;
      }

      event.preventDefault();
      event.stopImmediatePropagation();
      if (!event.repeat) {
        guards.say(slotsAnnouncement(overlay.toggle()));
      }
    };

    window.addEventListener('keydown', listener, true);
    return () => {
      window.removeEventListener('keydown', listener, true);
    };
  }, [overlay, guards]);
}
