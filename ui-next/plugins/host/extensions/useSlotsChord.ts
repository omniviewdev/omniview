import { useChordRoute } from '../../../shell/chords/router';
import { slotsAnnouncement } from './slotSwitch';
import { type SlotSwitch } from '../../../shell/slotSwitch';

/** Window guards and the live region that announces a change to the overlay. */
export type SlotsChordGuards = {
  readonly blocked: () => boolean;
  readonly say: (text: string) => void;
};

/** Mod+Shift+E toggles the overlay and announces the result. */
export function useSlotsChord(overlay: SlotSwitch, guards: SlotsChordGuards): void {
  useChordRoute('slots', (event, { keymap }) => {
    if (keymap.route('slots', event) === undefined || guards.blocked()) {
      return;
    }

    event.preventDefault();
    event.stopImmediatePropagation();
    if (!event.repeat) {
      guards.say(slotsAnnouncement(overlay.toggle()));
    }
  });
}
