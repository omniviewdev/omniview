/** What acts on what has the focus. The arrows move, and Escape only closes. */
const ACTS: ReadonlySet<string> = new Set(['Enter', ' ', 'Delete', 'Backspace']);
/** Where a held Enter writes lines: a text, an editor and a terminal have such a field. */
const LINES = 'textarea, [contenteditable]:not([contenteditable="false"])';

/**
 * A key that is held says one thing, and to what had the focus when it went down. What it did there can put the focus on something else, a list, a question or the tab beside, and the repeats of the key were never meant for that:
 * they are not heard before it is let go. Nor is a held Enter heard again where it was pressed, but where it writes lines: it would open and close, or start and end. In its own field a held key writes and deletes as it always does.
 *
 * Only a repeat is ever kept back, never a press: a key whose end nobody told (the app was left with it, a tool for access sends none) is no longer held at the next press.
 *
 * The Enter that takes the word of an input method acts on nothing either. WebKit tells of it once the word is there, as no part of the composition; the key code alone says whose it was. A field of several lines sees it, for an editor and a terminal
 * follow the composition by their keys.
 *
 * Every window that `main.tsx` starts has it. The page of an agent's request does not: it takes no module but its own (`vite.consent.ts`), and arms its buttons itself. Returns the way to stop.
 */
export function guardHeldKeys(win: Window): () => void {
  /** By the key itself: an input method gives it another name while it composes. */
  const pressed = new Map<string, EventTarget | undefined>();
  /** Went down with Command or Control, which sends what was written: they may be let go before it. */
  const sent = new Set<string>();
  const down = (event: KeyboardEvent): void => {
    const { code, key, repeat } = event;
    // The field itself, also in a shadow tree of a plugin.
    const [target] = event.composedPath();
    const isLines = target instanceof Element && target.matches(LINES);
    if (!repeat) {
      pressed.set(code, target);
      if (event.metaKey || event.ctrlKey) {
        sent.add(code);
      } else {
        sent.delete(code);
      }
    }

    if (event.keyCode === 229) {
      if (key === 'Enter' && !isLines) {
        event.stopImmediatePropagation();
      }
    } else if (
      repeat &&
      ACTS.has(key) &&
      (pressed.get(code) !== target ||
        (key === 'Enter' && (!isLines || event.metaKey || event.ctrlKey || sent.has(code))))
    ) {
      event.preventDefault();
      event.stopImmediatePropagation();
    }
  };

  const up = ({ code }: KeyboardEvent): void => {
    pressed.delete(code);
    sent.delete(code);
  };

  const leave = (event: FocusEvent): void => {
    if (event.target === win) {
      pressed.clear();
      sent.clear();
    }
  };

  win.addEventListener('keydown', down, true);
  win.addEventListener('keyup', up, true);
  win.addEventListener('blur', leave, true);
  return () => {
    win.removeEventListener('keydown', down, true);
    win.removeEventListener('keyup', up, true);
    win.removeEventListener('blur', leave, true);
  };
}
