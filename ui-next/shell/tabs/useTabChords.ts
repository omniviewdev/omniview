import { useChordRoute } from '../chords/router';
import type { PanelStore } from '../core/panel';
import type { TabsStore } from '../core/tabs';
import { enterPage, stepHistory } from './pageFocus';

/**
 * The tab chords, on the document for as long as the shell is mounted (ch16 S41, S47, S52): Command or Control T opens an empty tab, Command or Control W closes the tab on screen, each once for a key that is held, 1 to 8 jump to the Nth tab and 9 to the
 * last, Command Shift T reopens the tab closed last (Control Option Shift T alone in the app's own window on Windows and Linux, whose menu owns Control Shift T), Command with [ and ], where a key makes them, go back and forward on a Mac, one page for a key that is held, Control Tab and Control Shift Tab show the next and the previous, and the web alternates (Control Option) do the same where a browser keeps the first for itself. `core/chords.ts` holds the rules. A key something else already took, in a
 * text field or a page, is theirs. A close that would discard unsaved changes asks before closing. With no tab on screen it does
 * nothing: the window is closed by the Close Window item of the app menu (Command Shift W).
 * A chord that changed the tab, or asked for the one on screen, is the person's own move: the keyboard goes to the page with them (`enterPage`).
 */
export function useTabChords(store: TabsStore, panel?: PanelStore, onNewTab?: () => void): void {
  const enter = (went: string | undefined) => {
    if (went === 'done' || went === 'noop') {
      // Once React has drawn the page the tab shows: it draws a change of the model in a microtask that was queued before this one.
      queueMicrotask(() => {
        enterPage(panel);
      });
    }
  };

  useChordRoute('tabs', (event, { keymap }) => {
    const hit = keymap.route('tabs', event);
    if (hit === undefined) {
      return;
    }

    event.preventDefault();
    const action = hit.command.slice('host.tab.'.length);
    let went: string | undefined;
    if (action === 'new') {
      // The empty tab takes the keyboard itself, for its field.
      if (!event.repeat) {
        onNewTab?.();
      }
    } else if (action === 'close') {
      if (!event.repeat && store.getSnapshot().active !== null) {
        went = store.close().status;
      }
    } else if (action.startsWith('jump.')) {
      went = store.goto(Number(action.slice('jump.'.length))).status;
    } else if (
      action === 'reopen' ||
      action === 'next' ||
      action === 'previous' ||
      action === 'last'
    ) {
      went = store[action]().status;
    } else if ((action === 'back' || action === 'forward') && !event.repeat) {
      stepHistory(store, action, ({ status }) => {
        enter(status);
      });
    }

    enter(went);
  });
}
