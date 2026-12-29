// How much of a text is drawn at once. It counts characters, and knows nothing of what a browser is slow at.

/** Characters that set the direction. Browsers follow 125 of them into each other, and past that isolate nothing any more. */
const MOST_CONTROLS = 60;
const CONTROLS = /[\u061C\u200E\u200F\u202A-\u202E\u2066-\u2069]|&(?:#|[lr]lm)/g;

/** Whether a text turns the direction more often than a browser can follow, so that it isolates nothing in it any more. */
export const isTurning = (text: string) => (text.match(CONTROLS)?.length ?? 0) > MOST_CONTROLS;

/** The first characters of a text. */
export function cutAt(text: string, most: number): string {
  if (text.length <= most) {
    return text;
  }

  const end = most - 1;
  return `${text.slice(0, /[\uD800-\uDBFF]/.test(text.charAt(end - 1)) ? end - 1 : end)}\u2026`;
}

/** The characters of a piece, and of a line that has none. */
const PIECE = 1024;
const WHOLE = 4 * PIECE;
const FOREIGN = /[^\0-\u02FF]/;

/** Whether code takes too long to lay out as one text, which only code in more than one font does: it is laid out all at once, and never broken. */
export const isEndless = (code: string) =>
  code.length > WHOLE &&
  FOREIGN.test(code) &&
  (code.length > 4 * WHOLE || code.split('\n').some((line) => line.length > WHOLE));

export type Piece = {
  readonly text: string;
  /** Another line follows. Its end is no part of the text. */
  readonly endsLine: boolean;
};

/**
 * A text in pieces of whole lines, and a line that is longer in pieces of its own. Code that is not endless is one piece.
 */
export function piecesOf(text: string): readonly Piece[] {
  if (!isEndless(text)) {
    return [{ text, endsLine: false }];
  }

  const pieces: Piece[] = [];
  let isWithin = false;
  for (let at = 0; at < text.length;) {
    const most = at + PIECE;
    // What is left of a long line stands beside its beginning, and nothing else with it.
    if (!isWithin && most >= text.length) {
      pieces.push({ text: text.slice(at), endsLine: false });
      break;
    }

    const line = isWithin ? text.indexOf('\n', at) : text.lastIndexOf('\n', most);
    if (line >= at && line <= most) {
      pieces.push({ text: text.slice(at, line), endsLine: true });
      at = line + 1;
      isWithin = false;
    } else if (most >= text.length) {
      pieces.push({ text: text.slice(at), endsLine: false });
      at = text.length;
    } else {
      const end = /[\uD800-\uDBFF]/.test(text.charAt(most - 1)) ? most + 1 : most;
      pieces.push({ text: text.slice(at, end), endsLine: false });
      at = end;
      isWithin = true;
    }
  }

  return pieces;
}
