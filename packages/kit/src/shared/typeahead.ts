/** What a person has typed to find an option, and when the last key was pressed (milliseconds, as `Date.now()` says). */
export type Typed = { readonly text: string; readonly at: number };

/** Where a typed key goes: what is typed now, and the index of the option it moves to (-1 where no option starts with it). */
export type Found = { readonly typed: Typed; readonly index: number };

/** The keys of one word are one text while each comes less than this long after the one before, as a select reads them. */
export const TYPING_MS = 500;

/** The parts of a key event that decide whether it is typing. */
export type TypingKey = {
  readonly key: string;
  readonly ctrlKey: boolean;
  readonly metaKey: boolean;
  readonly altKey: boolean;
};

/**
 * Whether a key is typing to find an option: one character that is no command (Ctrl, Alt and Cmd make a shortcut; Shift only makes a capital), and a Space only in the middle of the text, because a Space that starts it
 * belongs to the control (it opens the list, or chooses).
 */
export function isTyping(event: TypingKey, typed: Typed | undefined, now: number): boolean {
  return (
    event.key.length === 1 &&
    !event.ctrlKey &&
    !event.metaKey &&
    !event.altKey &&
    (event.key !== ' ' || (typed !== undefined && now - typed.at <= TYPING_MS))
  );
}

/**
 * Where a typed key goes, as a select takes it. The key joins what was typed less than half a second ago, or starts the text. The option it goes to is the first one, from the chosen or active one on and all the way
 * round, whose words start with the text and that can be chosen. One letter, or the same letter again and again, goes to the next option that starts with it, not the one it is on; more letters keep to the option they
 * still spell. `from` is that option's index (-1 for none), `labels` the words of each option in the order of the list, and `off` says which cannot be chosen.
 */
export function typeahead(
  typed: Typed | undefined,
  key: string,
  now: number,
  labels: readonly string[],
  off: (index: number) => boolean,
  from: number,
): Found {
  const text = typed !== undefined && now - typed.at <= TYPING_MS ? `${typed.text}${key}` : key;
  const first = text.charAt(0).toLowerCase();
  const repeated = [...text].every((letter) => letter.toLowerCase() === first);
  const start = repeated ? first : text.toLowerCase();
  const begin = start.length === 1 ? from + 1 : Math.max(from, 0);
  for (let step = 0; step < labels.length; step += 1) {
    const index = (begin + step) % labels.length;
    if (!off(index) && (labels[index] ?? '').trimStart().toLowerCase().startsWith(start)) {
      return { typed: { text, at: now }, index };
    }
  }

  return { typed: { text, at: now }, index: -1 };
}
