import { useChordRoute } from '../chords/router';
import type { TabsStore } from '../core/tabs';

/**
 * The tab chords, on the document for as long as the shell is mounted (ch16 S41, S47, S52): Command or Control W closes the tab on screen, 1 to 8 jump to the Nth tab and 9 to the
 * last, Command Shift T reopens the tab closed last (Control Option Shift T alone in the app's own window on Windows and Linux, whose menu owns Control Shift T), Control Tab and Control Shift Tab show the next and the previous, and the web alternates (Control Option) do the same where a browser keeps the first for itself. `core/chords.ts` holds the rules. A key something else already took, in a
 * text field or a page, is theirs. A close that would discard unsaved changes asks before closing. With no tab on screen the close chord has
 * no tab to close and, on a Mac, closes the window instead, when the host can (decision A17: the empty window is not a trap; the Close Window item of the app menu is Command Shift W).
 * Elsewhere it does nothing there: the main window hides when it closes, only macOS has a way to bring it back (the Dock icon), and on Windows and Linux nothing in the app does yet, so the
 * chord must not hide the only window the user has (docs/ui-next/status/S2a.md, Backend catalog).
 */
export function useTabChords(store: TabsStore, onCloseWindow: (() => void) | undefined): void {
  useChordRoute('tabs', (event, { platform, keymap }) => {
    const hit = keymap.route('tabs', event);
    if (hit === undefined) {
      return;
    }

    event.preventDefault();
    const action = hit.command.slice('host.tab.'.length);
    if (action === 'close') {
      if (store.getSnapshot().active !== null) {
        store.close();
      } else if (platform === 'mac') {
        onCloseWindow?.();
      }
    } else if (action.startsWith('jump.')) {
      store.goto(Number(action.slice('jump.'.length)));
    } else if (action === 'reopen' || action === 'next' || action === 'previous' || action === 'last') {
      store[action]();
    }
  });
}
