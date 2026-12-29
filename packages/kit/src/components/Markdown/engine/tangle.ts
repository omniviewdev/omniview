// A browser lays out a text in runs of one direction and one font. Ordinary text of any script is quick, however long its words are. What is not
// is a text whose characters take turns between the directions: WebKit takes the square of the turns in a paragraph, and in a word that it
// has to break far more, up to minutes for one page. No one writes such a text, so it is drawn as it is written, in pieces. Everything else is
// left alone. The numbers were measured with 16 KB of words of 32 to 16,384 characters in fifteen scripts and in their mixtures.

/** The turns of a word that a line can break. An address or a name in letters of two directions has a few. */
const MOST_IN_WORD = 16;
/** The scraps of a script that joins or stacks its letters, among those of other scripts and signs in one word. A word of any language has more than three letters. */
const MOST_SCRAPS_IN_WORD = 32;
const LONGEST_SCRAP = 3;
/** The letters and marks of such a script, or one from right to left, in one word. The longest names have half as many. */
const MOST_INVOLVED_IN_WORD = 128;
/** The same without a space, in the languages that have none between their words. */
const MOST_WITHOUT_SPACE = 6000;
/** Of so many letters of these languages in a row a sentence uses many. Where they are few no word is found in them, and each one is a place to look for the end of a line. */
const ROW = 500;
const FEWEST_IN_ROW = 12;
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
/** What goes from left to right and is no letter: Roman numerals, Braille, and letters in a circle or a square. */
const LEFT = /[\p{Nl}\u2800-\u28FF\u249C-\u24E9\u3200-\u33FF]/u;
/** Those of any script, and the signs of Arabic that stand in front of one. */
const NUMBER = /[\p{Nd}\u0600-\u0605\u06DD]/u;
/** What tells how the picture or the ideograph in front of it is shown. */
const SHOWN = /[\uFE00-\uFE0F]/;
const PICTURE = /[\p{Extended_Pictographic}#*\d\u2E80-\uFAFF\u{20000}-\u{3FFFF}]/u;

/** Letters that stand by themselves wherever they are. */
const SIMPLE =
  /[\0-\u02FF\u0370-\u052F\u1E00-\u1FFF\u2000-\uA4CF\uAC00-\uD7A3\uF900-\uFAFF\uFF00-\uFFEF\u{1F000}-\u{3FFFF}]/u;
/** Where the scripts of involved letters end in Unicode: those from right to left are one, and each of the others is one. */
const SCRIPT_ENDS = [
  0x58f, 0x8ff, 0x97f, 0x9ff, 0xa7f, 0xaff, 0xb7f, 0xbff, 0xc7f, 0xcff, 0xd7f, 0xdff, 0xe7f, 0xeff,
  0xfff, 0x109f, 0x10ff, 0x11ff, 0x139f, 0x13ff, 0x167f, 0x177f, 0x17ff, 0x18ff, 0xfaff, 0xfeff,
  0x10ffff,
];
/** The marks that go with the letters of any script. */
const COMMON_MARK =
  /[\u0300-\u036F\u1AB0-\u1AFF\u1DC0-\u1DFF\u20D0-\u20FF\u3099\u309A\uFE00-\uFE0F\uFE20-\uFE2F\u{E0100}-\u{E01EF}]/u;
const SPACELESS =
  /[\p{Script=Thai}\p{Script=Lao}\p{Script=Khmer}\p{Script=Myanmar}\p{Script=Tibetan}]/u;
/** Letters of the languages without spaces, and pictures. A line can break between them, so they are no part of a long word. */
const BREAKABLE =
  /[\p{Script=Thai}\p{Script=Lao}\p{Script=Khmer}\p{Script=Myanmar}\p{Script=Tibetan}\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\uAC00-\uD7A3\p{Emoji_Presentation}]/u;

/** What a character is to the lines and the runs of a browser. */
type Kind = {
  readonly isSpace: boolean;
  readonly isLetter: boolean;
  readonly isMark: boolean;
  /** One that goes with the letters of any script. */
  readonly isCommonMark: boolean;
  readonly isControl: boolean;
  /** It tells how the picture in front of it is shown. */
  readonly isShown: boolean;
  readonly isPicture: boolean;
  readonly isSpaceless: boolean;
  readonly isBreakable: boolean;
  /** Which of the scripts that join, stack or turn, and -1 for all other characters. */
  readonly script: number;
  /** A number behind a letter from left to right belongs to it, but for those of Arabic. */
  readonly direction: 'left' | 'right' | 'number' | 'arabic number' | undefined;
};

function readKind(character: string): Kind {
  const code = character.codePointAt(0) ?? 0;
  const isLetter = LETTER.test(character);
  const isMark = MARK.test(character);
  const isTurning = TURNING.test(character);
  let direction: Kind['direction'];
  if (NUMBER.test(character)) {
    direction = isTurning ? 'arabic number' : 'number';
  } else if (isTurning) {
    direction = 'right';
  } else if (isLetter || LEFT.test(character)) {
    direction = 'left';
  }

  return {
    isSpace: code <= 32,
    isLetter,
    isMark,
    isCommonMark: isMark && COMMON_MARK.test(character),
    isControl: CONTROL.test(character),
    isShown: SHOWN.test(character),
    isPicture: PICTURE.test(character),
    isSpaceless: SPACELESS.test(character),
    // A mark is no place for a line to break, whatever its language: only the letter in front of it is.
    isBreakable: !isMark && BREAKABLE.test(character),
    script: isMark || !SIMPLE.test(character) ? SCRIPT_ENDS.findIndex((end) => code <= end) : -1,
    direction,
  };
}

/** A page is written in a few hundred characters. */
const MOST_KINDS = 8192;
const kinds = new Map<string, Kind>();

function kindOf(character: string): Kind {
  let kind = kinds.get(character);
  if (kind === undefined) {
    if (kinds.size >= MOST_KINDS) {
      kinds.clear();
    }

    kind = readKind(character);
    kinds.set(character, kind);
  }

  return kind;
}

/** Counts the turns in the words of one paragraph, which can come in parts. */
export class Turns {
  #before: 'left' | 'right' | 'number' | undefined;
  #last: Kind | undefined;
  #word = 0;
  #all = 0;
  /** The involved characters of the word, its scraps of them, and the letters of the one that goes on. */
  #involved = 0;
  #scraps = 0;
  #scrap = 0;
  #script = -1;
  #spaceless = 0;
  /** The letters without spaces in a row, over the spaces that are there, and the different ones. */
  #row = 0;
  readonly #inRow = new Set<Kind>();

  /** Reads on. The answer: it turns more often than a browser can lay out quickly. */
  isTooMany(text: string): boolean {
    if (!FOREIGN.test(text) && this.#all === 0 && (this.#before ?? 'left') === 'left') {
      this.#last = undefined;
      if (/[\0- ]/.test(text)) {
        this.#endWord();
      } else {
        this.#endScrap();
      }

      this.#before = 'left';
      return false;
    }

    for (const character of text) {
      const kind = kindOf(character);
      if (kind.isSpace) {
        this.#endWord();
      } else {
        this.#involve(kind);
        const turns = this.#turnsOf(kind);
        this.#word += turns;
        this.#all += turns;
      }

      this.#last = kind;
      if (
        this.#word >= MOST_IN_WORD ||
        this.#all > MOST_IN_PARAGRAPH ||
        this.#involved > MOST_INVOLVED_IN_WORD ||
        this.#spaceless > MOST_WITHOUT_SPACE ||
        this.#isMonotonous(kind) ||
        this.#scraps > MOST_SCRAPS_IN_WORD
      ) {
        return true;
      }
    }

    return false;
  }

  #isMonotonous(kind: Kind): boolean {
    if (!kind.isSpaceless) {
      if (!kind.isSpace && this.#row > 0) {
        this.#row = 0;
        this.#inRow.clear();
      }

      return false;
    }

    this.#row += 1;
    this.#inRow.add(kind);
    if (this.#row < ROW) {
      return false;
    }

    const { size } = this.#inRow;
    this.#row = 0;
    this.#inRow.clear();
    return size < FEWEST_IN_ROW;
  }

  #endWord() {
    this.#word = 0;
    this.#involved = 0;
    this.#spaceless = 0;
    this.#scraps = 0;
    this.#scrap = 0;
    this.#script = -1;
  }

  #endScrap() {
    this.#scraps += this.#scrap > 0 && this.#scrap <= LONGEST_SCRAP ? 1 : 0;
    this.#scrap = 0;
    this.#script = -1;
  }

  /** Counts what a word has of letters that join, stack or go from right to left. */
  #involve(kind: Kind) {
    if (kind.isBreakable) {
      this.#involved = 0;
      this.#spaceless += kind.isSpaceless ? 1 : 0;
    } else if (kind.script >= 0) {
      this.#involved += 1;
    }

    if (kind.isCommonMark) {
      // The letters of the languages without spaces have marks of their own, and never one of these.
      this.#scraps += this.#last?.isSpaceless === true ? 1 : 0;
      return;
    }

    if (kind.isMark && kind.script !== this.#last?.script) {
      // A mark without a letter of its own script.
      this.#scraps += 1;
    }

    if (kind.script !== this.#script) {
      this.#endScrap();
      this.#script = kind.script;
    }

    this.#scrap += kind.script >= 0 && kind.isLetter ? 1 : 0;
  }

  #turnsOf({ isControl, isMark, isShown, direction: own }: Kind): number {
    if (isShown) {
      return this.#last?.isPicture === true ? 0 : 1;
    }

    if (isControl) {
      return 1;
    }

    // What has no direction of its own takes that of what is around it.
    if (isMark || own === undefined) {
      return 0;
    }

    let direction = own === 'arabic number' ? 'number' : own;
    if (own === 'number' && this.#before === 'left') {
      direction = 'left';
    }

    if (direction === this.#before) {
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

/** Whether code takes too long to lay out as one text: a browser takes the time of all its lines together, and more for a long one. */
export const isEndless = (code: string) =>
  code.length > WHOLE &&
  FOREIGN.test(code) &&
  (code.length > 4 * WHOLE || code.split('\n').some((line) => line.length > WHOLE));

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
