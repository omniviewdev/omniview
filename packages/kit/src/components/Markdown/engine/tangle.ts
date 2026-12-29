// A browser lays out a text in runs of one direction and one font. Ordinary text of any script is quick, however long its words are. What is not
// is a text whose characters take turns between the directions: WebKit takes the square of the turns in a paragraph, and in a word that it
// has to break far more, up to minutes for one page. No one writes such a text, so it is drawn as it is written, in pieces. Everything else is
// left alone. The numbers were measured with 16 KB of words of 32 to 16,384 characters in fifteen scripts and in their mixtures.

/** The turns of a word that a line can break. An address or a name in letters of two directions has a few. */
const MOST_IN_WORD = 16;
/** The changes, one or two letters apart, between Latin letters and those of a script that joins or stacks its letters, in one word. */
const MOST_SCRIPTS_IN_WORD = 64;
/** The letters and marks of such a script, or one from right to left, in one word. The longest names have half as many. */
const MOST_INVOLVED_IN_WORD = 128;
/** The same without a space, in the languages that have none between their words. */
const MOST_WITHOUT_SPACE = 6000;
/** The turns of a paragraph. In 16 KB of Hebrew with an English word behind each of its own there are fewer. */
const MOST_IN_PARAGRAPH = 2000;
/** Characters that set the direction. Browsers follow 125 of them into each other, and past that isolate nothing any more. */
const MOST_CONTROLS = 60;
/** The characters of a piece, and of a text or a line that has none. */
const PIECE = 1024;
const WHOLE = 4 * PIECE;

const FOREIGN = /[^\0-\u02FF]/;
/** The blocks of Unicode for what goes from right to left, and the characters that set the direction. */
const TURNING =
  /[\u0590-\u08FF\uFB1D-\uFDFF\uFE70-\uFEFF\u200E\u200F\u202A-\u202E\u2066-\u2069\u{10800}-\u{10FFF}\u{1E800}-\u{1EFFF}]/u;
const CONTROL = /[\u061C\u200E\u200F\u202A-\u202E\u2066-\u2069]/;
const CONTROLS = /[\u061C\u200E\u200F\u202A-\u202E\u2066-\u2069]|&(?:#|[lr]lm)/g;
const MARK = /\p{M}/u;
const LETTER = /\p{L}/u;
/** Those of any script, and the signs of Arabic that stand in front of one. */
const NUMBER = /[\p{Nd}\u0600-\u0605\u06DD]/u;
/** What tells how the picture or the ideograph in front of it is shown, and the letters that it does not go with. */
const SHOWN = /[\uFE00-\uFE0F]/;
const FOLLOWED = /(?![\u2E80-\uFAFF\u{20000}-\u{3FFFF}])\p{L}/u;

/** Letters that stand by themselves wherever they are. */
const SIMPLE =
  /[\0-\u02FF\u0370-\u052F\u1E00-\u1FFF\u2000-\uA4CF\uAC00-\uD7A3\uF900-\uFAFF\uFE00-\uFE0F\uFF00-\uFFEF\u{1F000}-\u{3FFFF}]/u;
const SPACELESS =
  /[\p{Script=Thai}\p{Script=Lao}\p{Script=Khmer}\p{Script=Myanmar}\p{Script=Tibetan}]/u;
/** Letters of the languages without spaces, and pictures. A line can break between them, so they are no part of a long word. */
const BREAKABLE =
  /[\p{Script=Thai}\p{Script=Lao}\p{Script=Khmer}\p{Script=Myanmar}\p{Script=Tibetan}\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}\p{Extended_Pictographic}]/u;

type Direction = 'left' | 'right' | 'number';

/** Counts the turns in the words of one paragraph, which can come in parts. */
export class Turns {
  #before: Direction | undefined;
  #last = '';
  #word = 0;
  #all = 0;
  /** The involved characters of the word, how often it goes to them and back, and whether the last letter was one. */
  #involved = 0;
  #scripts = 0;
  #run = 0;
  #wasInvolved = false;
  #spaceless = 0;

  /** Reads on. The answer: it turns more often than a browser can lay out quickly. */
  isTooMany(text: string): boolean {
    if (!FOREIGN.test(text) && this.#all === 0 && (this.#before ?? 'left') === 'left') {
      this.#last = '';
      if (/[\0- ]/.test(text)) {
        this.#endWord();
      } else if (this.#wasInvolved && /[a-z]/i.test(text)) {
        this.#scripts += this.#run < 3 ? 1 : 0;
        this.#run = text.length;
        this.#wasInvolved = false;
      }

      this.#before = 'left';
      return false;
    }

    for (const character of text) {
      const turns = this.#turnsOf(character);
      this.#last = character;
      this.#word += turns;
      this.#all += turns;
      if (
        this.#word >= MOST_IN_WORD ||
        this.#all > MOST_IN_PARAGRAPH ||
        this.#involved > MOST_INVOLVED_IN_WORD ||
        this.#spaceless > MOST_WITHOUT_SPACE ||
        this.#scripts > MOST_SCRIPTS_IN_WORD
      ) {
        return true;
      }
    }

    return false;
  }

  #endWord() {
    this.#word = 0;
    this.#involved = 0;
    this.#spaceless = 0;
    this.#scripts = 0;
    this.#wasInvolved = false;
  }

  /** Counts what a word has of letters that join, stack or go from right to left. */
  #involve(character: string) {
    const isInvolved = !SIMPLE.test(character);
    if (BREAKABLE.test(character)) {
      this.#involved = 0;
      this.#spaceless += SPACELESS.test(character) ? 1 : 0;
    } else {
      this.#involved += isInvolved ? 1 : 0;
    }

    if (isInvolved !== this.#wasInvolved && LETTER.test(character)) {
      // Words of one language among those of another are longer than two letters.
      this.#scripts += this.#run < 3 ? 1 : 0;
      this.#run = 0;
      this.#wasInvolved = isInvolved;
    }

    this.#run += 1;
  }

  #turnsOf(character: string): number {
    const code = character.codePointAt(0) ?? 0;
    if (code <= 32) {
      this.#endWord();
      return 0;
    }

    this.#involve(character);

    if (code >= 0x300) {
      if (SHOWN.test(character)) {
        return FOLLOWED.test(this.#last) ? 1 : 0;
      }

      if (CONTROL.test(character)) {
        return 1;
      }

      if (MARK.test(character)) {
        return 0;
      }
    }

    const isTurning = code >= 0x590 && TURNING.test(character);
    const direction = NUMBER.test(character)
      ? this.#before === 'left'
        ? 'left'
        : 'number'
      : isTurning
        ? 'right'
        : LETTER.test(character)
          ? 'left'
          : undefined;
    // What has no direction of its own takes that of what is around it.
    if (direction === undefined || direction === this.#before) {
      return 0;
    }

    const turns = this.#before === undefined ? 0 : 1;
    this.#before = direction;
    return turns;
  }
}

/** Whether a text turns more often than a browser can lay out quickly. */
export const turnsTooOften = (text: string) => new Turns().isTooMany(text);

/** Whether a text turns the direction more often than a browser can follow, so that it isolates nothing in it any more. */
export const isTangled = (text: string) => (text.match(CONTROLS)?.length ?? 0) > MOST_CONTROLS;

/** Whether a text has letters of any other script than Latin. */
export const isForeign = (text: string) => FOREIGN.test(text);

/** The first characters of a text. */
export function cutAt(text: string, most: number): string {
  if (text.length <= most) {
    return text;
  }

  const end = most - 1;
  return `${text.slice(0, /[\uD800-\uDBFF]/.test(text.charAt(end - 1)) ? end - 1 : end)}\u2026`;
}

/** Whether code has a line that is too long to be one piece. A long code has more of them than a short one can bear. */
export function hasEndlessLine(code: string): boolean {
  const most = code.length > 4 * WHOLE ? PIECE : WHOLE;
  return (
    code.length > WHOLE &&
    FOREIGN.test(code) &&
    code.split('\n').some((line) => line.length > most && FOREIGN.test(line))
  );
}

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
