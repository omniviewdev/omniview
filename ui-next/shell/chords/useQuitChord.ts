import { useEffect } from 'react';
import { ignoresChord } from '../core/chords';
import { withinChordTarget } from './router';

const TERMINAL = '.xterm, [data-shell-part="terminalBody"], [data-shell-part="terminalScreen"]';

/** Control Q is the chord of Linux alone: a Mac quits from its application menu, and Windows from the File menu and the palette. */
export const quitsByChord = (scope: Window): boolean =>
  scope.navigator.platform.startsWith('Linux');

/**
 * Control Q quits on Linux. A terminal that has the focus keeps it, for it is XON there: the menu's Control Shift Q quits from a terminal. It is heard at the window, after everything else has had the key,
 * and a key that something has taken is left.
 */
export function useQuitChord(quit: (() => void) | undefined): void {
  useEffect(() => {
    if (quit === undefined || !quitsByChord(window)) {
      return undefined;
    }

    const keydown = (event: KeyboardEvent): void => {
      const plain = event.ctrlKey && !event.altKey && !event.metaKey && !event.shiftKey;
      if (
        !plain ||
        event.key.toLowerCase() !== 'q' ||
        event.defaultPrevented ||
        event.repeat ||
        ignoresChord(event)
      ) {
        return;
      }

      const [origin] = event.composedPath();
      if (origin instanceof Element && withinChordTarget(origin, TERMINAL)) {
        return;
      }

      event.preventDefault();
      quit();
    };

    window.addEventListener('keydown', keydown);
    return () => {
      window.removeEventListener('keydown', keydown);
    };
  }, [quit]);
}
