import { useChordRoute } from '../chords/router';
import type { SettingsControl } from './host';

/** The chord of `host.settings.open` (Command or Control comma, and Control Alt comma in a browser, unless a person chose another) opens Settings. */
export function useSettingsChords(control: SettingsControl): void {
  useChordRoute(
    'settings',
    (event, { keymap }) => {
      if (keymap.route('settings', event) === undefined) {
        return;
      }

      event.preventDefault();
      event.stopImmediatePropagation();
      if (!event.repeat) {
        control.open();
      }
    },
    { open: () => control.getSnapshot().open },
  );
}

/** The separate Settings window closes with Escape or Command/Control W. */
export function useSettingsWindowChord(close: () => void, visible: boolean): void {
  useChordRoute(
    'settings-window',
    (event, { keymap }) => {
      if (keymap.route('settings-window', event) === undefined) {
        return;
      }

      event.preventDefault();
      if (!event.repeat) {
        close();
      }
    },
    { enabled: visible },
  );
}
