import { useChordRoute } from '../chords/router';
import { settingsChordOf } from './chords';
import type { SettingsControl } from './host';

/** Command or Control comma (Control Alt comma in a browser) opens Settings. */
export function useSettingsChords(control: SettingsControl): void {
  useChordRoute('settings', (event, { platform }) => {
    if (settingsChordOf(event, platform) === undefined) {
      return;
    }

    event.preventDefault();
    event.stopImmediatePropagation();
    if (!event.repeat) {
      control.open();
    }
  }, { open: () => control.getSnapshot().open });
}

/** The separate Settings window closes with Escape or Command/Control W. */
export function useSettingsWindowChord(close: () => void, visible: boolean): void {
  useChordRoute('settings-window', (event, { platform }) => {
    if (event.altKey || event.shiftKey) {
      return;
    }

    const primary = platform === 'mac' ? event.metaKey && !event.ctrlKey : event.ctrlKey && !event.metaKey;
    const escape = !event.ctrlKey && !event.metaKey && event.key === 'Escape';
    if (!escape && !(primary && event.key.toLowerCase() === 'w')) {
      return;
    }

    event.preventDefault();
    if (!event.repeat) {
      close();
    }
  }, { enabled: visible });
}
