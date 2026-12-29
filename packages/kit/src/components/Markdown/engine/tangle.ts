// A browser lays out a text in runs of one direction and one font. Where a line may end within a word, WebKit tries every place in it, which
// for letters that join or go from right to left takes a quarter of a millisecond each and more: a page of them holds it for minutes. And the
// time for the runs of one block grows with the square of their number: 200 KB of Latin and Chinese letters in turn hold Chromium for
// seconds. So in a block of such words a line ends only between them, and a text that has no limit of its own is drawn in pieces.

/** Real words are shorter, and those that are not are seldom next to each other. */
const LONGEST_WORD = 64;
/** The characters of such words that are no letters from right to left. Whatever they are, they can be a run of their own. */
const MOST_BETWEEN = 3000;
/** Characters that set the direction. Browsers follow 125 of them into each other, and past that isolate nothing any more. */
const MOST_CONTROLS = 60;
/** The characters of a piece, and of a text or a line that has none. */
const PIECE = 1024;
const WHOLE = 4 * PIECE;

const FOREIGN = /[^\0-\u02FF]/;
/** Letters that stand by themselves wherever they are. Any other character, or an entity that can stand for one, is one that may not. */
const INVOLVED =
  /[^\0-\u02FF\u0370-\u052F\u1E00-\u1FFF\u2010-\u2027\u2030-\u205E\u2070-\u20CF\u2100-\uA4CF\uAC00-\uD7A3\uF900-\uFAFF\uFF00-\uFFEF\u{1F000}-\u{1F3FA}\u{1F400}-\u{1FAFF}\u{20000}-\u{3FFFF}]|&(?:#|[lr]lm)/u;
/** The blocks of Unicode for what goes from right to left, and the characters that set the direction. */
const TURNING =
  /[\u0590-\u08FF\uFB1D-\uFDFF\uFE70-\uFEFF\u200E\u200F\u202A-\u202E\u2066-\u2069\u{10800}-\u{10FFF}\u{1E800}-\u{1EFFF}]|&(?:#|[lr]lm)/u;
const BETWEEN =
  /[^\p{L}]|[^\u0590-\u08FF\uFB1D-\uFDFF\uFE70-\uFEFF\u{10800}-\u{10FFF}\u{1E800}-\u{1EFFF}]/gu;
const CONTROL = /[\u061C\u200E\u200F\u202A-\u202E\u2066-\u2069]|&(?:#|[lr]lm)/g;

/** A picture with what belongs to it: how it is shown, the colour of its skin, and the pictures that it is joined with. A family has seven. */
const PICTURE =
  /\p{Extended_Pictographic}(?:\uFE0F|[\u{1F3FB}-\u{1F3FF}])?(?:\u200D\p{Extended_Pictographic}(?:\uFE0F|[\u{1F3FB}-\u{1F3FF}])?){0,7}|[#*\d]\uFE0F?\u20E3/gu;
const withPlainPictures = (text: string) =>
  INVOLVED.test(text) ? text.replaceAll(PICTURE, '\u263A') : text;

/** Whether a text has letters that join, stack or turn. */
export const isInvolved = (text: string) => INVOLVED.test(withPlainPictures(text));

/** The first characters of a text. */
export function cutAt(text: string, most: number): string {
  if (text.length <= most) {
    return text;
  }

  const end = most - 1;
  return `${text.slice(0, /[\uD800-\uDBFF]/.test(text.charAt(end - 1)) ? end - 1 : end)}\u2026`;
}

/** Whether a text has letters of any other script than Latin. */
export const isForeign = (text: string) => FOREIGN.test(text);

/** Whether the words of a text take a browser too long to break, or its characters turn the direction more often than it can follow. */
export function isTangled(source: string): boolean {
  const text = withPlainPictures(source);
  if (!INVOLVED.test(text)) {
    return false;
  }

  let between = 0;
  let controls = 0;
  for (const [word] of text.matchAll(/[^\0- ]+/g)) {
    if (word.length > LONGEST_WORD && INVOLVED.test(word)) {
      return true;
    }

    if (TURNING.test(word)) {
      between += word.match(BETWEEN)?.length ?? 0;
      controls += word.match(CONTROL)?.length ?? 0;
      if (between > MOST_BETWEEN || controls > MOST_CONTROLS) {
        return true;
      }
    }
  }

  return false;
}

/** Whether code has a line that is too long to be one piece. */
export const hasEndlessLine = (code: string) =>
  code.length > WHOLE &&
  FOREIGN.test(code) &&
  code.split('\n').some((line) => line.length > WHOLE && FOREIGN.test(line));

const SKIN = /\uD83C[\uDFFB-\uDFFF]/;
/** The colour of a skin behind something that is no picture. */
const LOOSE_SKIN =
  /(?<![\u261D\u26F9\u270A-\u270D\u{1F000}-\u{1F3FA}\u{1F400}-\u{1FAFF}]\uFE0F?)[\u{1F3FB}-\u{1F3FF}]/gu;
const MOST_LOOSE = 64;

/**
 * A text without the colours of skin that belong to no picture, when it has many. Chromium looks through all fonts for each of them, and no
 * way to draw them is quick. A text that explains them has a few.
 */
export function withoutLooseSkin(text: string): string {
  return SKIN.test(text) && (text.match(LOOSE_SKIN)?.length ?? 0) > MOST_LOOSE
    ? text.replaceAll(LOOSE_SKIN, '\uFFFD')
    : text;
}

export type Piece = {
  readonly text: string;
  /** Another line follows. Its end is no part of the text. */
  readonly endsLine: boolean;
};

/**
 * A text in pieces of whole lines, and a line that is longer in pieces of its own. A text that is short, or in one font, is one piece.
 */
export function piecesOf(text: string): readonly Piece[] {
  if (text.length <= WHOLE || !FOREIGN.test(text)) {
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
