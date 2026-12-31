/** What acts on what has the focus. The arrows move, and Escape only closes. */
const ACTS: ReadonlySet<string> = new Set(['Enter', ' ', 'Delete', 'Backspace']);
/** Where a held Enter writes lines. A terminal and an editor have such a field. */
const WRITES = 'textarea, [contenteditable]:not([contenteditable="false"])';

/**
 * A key that is held says one thing, and to what had the focus when it went down. What it did there can put the focus on something else, a list, a question or the tab beside, and the repeats of the key were never meant for that:
 * they are not heard before it is let go. Nor is a held Enter heard again where it was pressed, but where it writes lines: it would open and close, or start and end. Two presses are two, and both act.
 *
 * The Enter that takes the word of an input method acts on nothing either. WebKit tells of it once the word is there, as no part of the composition; the key code alone says whose it was. A field of several lines sees it, for an editor and a terminal
 * follow the composition by their keys.
 *
 * Every window has it from its start (`main.tsx`, `ConsentPage.tsx`). Returns the way to stop.
 */
export function guardHeldKeys(win: Window): () => void {
  const pressed = new Map<string, EventTarget | null>();
  const writes = ({ target }: Event): boolean =>
    target instanceof Element && target.matches(WRITES);
  const down = (event: KeyboardEvent): void => {
    const { key, repeat, target } = event;
    if (event.keyCode === 229) {
      if (key === 'Enter' && !writes(event)) {
        event.stopImmediatePropagation();
      }

      return;
    }

    if (!ACTS.has(key)) {
      return;
    }

    if (!repeat) {
      pressed.set(key, target);
    } else if (pressed.get(key) !== target || (key === 'Enter' && !writes(event))) {
      event.preventDefault();
      event.stopImmediatePropagation();
    }
  };

  const up = ({ key }: KeyboardEvent): void => {
    pressed.delete(key);
  };

  win.addEventListener('keydown', down, true);
  win.addEventListener('keyup', up, true);
  return () => {
    win.removeEventListener('keydown', down, true);
    win.removeEventListener('keyup', up, true);
  };
}
