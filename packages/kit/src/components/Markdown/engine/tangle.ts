// Letters of two directions that take turns are laid out in as many pieces, and the time a browser takes for them grows with the square of
// their number and more: 8,000 of them in one word hold WebKit for seconds. No one writes such a word. In a block it is drawn in one direction,
// and a text without an end is drawn in pieces.

/** The turns in one word, and in one line of a text that does not wrap. */
const MOST_TURNS = 500;
const MOST_TURNS_IN_LINE = 2000;
/** The characters of a piece, when a text is cut because of them. */
const PIECE = 2 * 1024;

const FOREIGN = /[^\0-\u036f]|&/;

/** `control`: a character that sets the direction. Each one is a turn. */
type Script = 'latin' | 'right-to-left' | 'other' | 'control';

function scriptOf(code: number): Script {
  if (code < 0x370) {
    return 'latin';
  }

  if (
    (code >= 0x590 && code <= 0x8ff) ||
    (code >= 0xfb1d && code <= 0xfdff) ||
    (code >= 0xfe70 && code <= 0xfeff)
  ) {
    return 'right-to-left';
  }

  return (code >= 0x200e && code <= 0x200f) ||
    (code >= 0x202a && code <= 0x202e) ||
    (code >= 0x2066 && code <= 0x2069)
    ? 'control'
    : 'other';
}

/** Whether a word changes its script more often than words do, or a line when the text `isUnwrapped`. */
export function isTangled(text: string, isUnwrapped = false): boolean {
  if (!FOREIGN.test(text)) {
    return false;
  }

  let inWord = 0;
  let inLine = 0;
  let last: Script = 'latin';
  for (let at = 0; at < text.length; at += 1) {
    const code = text.charCodeAt(at);
    if (code <= 32) {
      inWord = 0;
      inLine = code === 10 ? 0 : inLine;
    } else {
      const script = scriptOf(code);
      // An `&` can stand for a letter of any script.
      const turns = code === 38 ? 2 : script !== last || script === 'control' ? 1 : 0;
      last = script;
      inWord += turns;
      inLine += turns;
      if (inWord > MOST_TURNS || (isUnwrapped && inLine > MOST_TURNS_IN_LINE)) {
        return true;
      }
    }
  }

  return false;
}

/** A text in pieces that end with a line where they can. */
export function piecesOf(text: string): readonly string[] {
  const pieces: string[] = [];
  for (let at = 0; at < text.length;) {
    let end = Math.min(at + PIECE, text.length);
    const line = text.lastIndexOf('\n', end - 1) + 1;
    if (end < text.length && line > at) {
      end = line;
    } else if (/[\uD800-\uDBFF]/.test(text.charAt(end - 1)) && end < text.length) {
      end += 1;
    }

    pieces.push(text.slice(at, end));
    at = end;
  }

  return pieces;
}
