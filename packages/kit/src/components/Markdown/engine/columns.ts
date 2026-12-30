// The widths of the columns of a table that is drawn in parts. Each part is a table of its own, which knows only its own rows: what all of
// them have is counted here from the text, so that their columns meet and leave room for the same words.
import { LONGEST_WHOLE } from './limits';

/** What stands between the text of two cells. A mark behind a backslash is text. */
const BETWEEN = /(?<!\\)\|/;
/** The line under the heading, and an empty one. */
const NO_WORDS = /^[\s|:>-]*$/;
/** The address of a link, and a tag. */
const UNSEEN = /\]\([^\s()\]]*(?:\s+"[^"\n]*")?\)|<[a-z/][^<>]*>/gi;
/** The tags of what is drawn as code. */
const CODE_TAGS = /<\/?(?:code|kbd|samp)>/gi;
/** The marks that a word is written with. */
const MARKS = /[*`[\]\\]/g;

/** The width of a character of code, and of the edges of code, where 1 is 0.8 of a digit. */
const CODE = 1.24;
const EDGES = 1.3;
/** How much wider bold words are. */
const BOLD = 1.05;
/** The characters of ordinary words and a few signs by their width, as measured in both engines, in the face of the kit and in that of a Mac: the wider of the two. */
const WIDTHS = new Map(
  (
    [
      [1.9, '@MWmw%'],
      [1.5, 'CDGHNOQU'],
      [0.8, '"()[]{}/^_-\\frt'],
      [0.6, "!',.:;|Iijl"],
      [1.22, 'aceghknopqsuvxyz1?*'],
      [2, '—→©'],
      // It makes an emoji of the sign before it.
      [1.4, '\uFE0F'],
    ] as const
  ).flatMap(([width, characters]) => [...characters].map((character) => [character, width])),
);
/** The others: of ASCII as wide as a digit at the most, beyond it as most letters of other alphabets. */
const DIGIT = 1.35;
const LETTER = 1.55;
/** Those that a line can end after anywhere, and that are wider in code as well. */
const EMOJI = /\p{Emoji_Presentation}/u;
const EAST_ASIAN =
  /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}\u3000-\u303F\uFF01-\uFF60]/u;
const BREAKS = new RegExp(`${EMOJI.source}|${EAST_ASIAN.source}`, 'u');
/** What stands on the character before it, or is not drawn. */
const NO_WIDTH = /[\p{M}\p{Cf}]/u;

/** What a column of text has at the least: a line of a few words. */
const LEAST_TEXT = 24;
/** What a column asks for at the most. No cell of ordinary words comes near it. */
const MOST = 120;
function widthOf(character: string): number {
  const known = WIDTHS.get(character);
  if (known !== undefined || character < '\u0080') {
    return known ?? DIGIT;
  }

  if (EMOJI.test(character)) {
    return 2.95;
  }

  return EAST_ASIAN.test(character) ? 2.05 : NO_WIDTH.test(character) ? 0 : LETTER;
}

function sizeOf(text: string, inCode: boolean): number {
  let size = 0;
  for (const character of text) {
    size += inCode && character < '\u0080' ? CODE : widthOf(character);
  }

  return size;
}

type Room = {
  /** The characters of the longest text, where one that a line can end after is two. */
  length: number;
  /** What it takes, and what the longest word takes, in small letters. */
  text: number;
  word: number;
};

export class Columns {
  /** What the cells of each ask for. */
  readonly #rooms: readonly Room[];
  #widths: readonly number[] | undefined;
  #isHead = true;

  /** `count`: those of the heading. What a row has beyond them asks for no room. */
  constructor(count: number) {
    this.#rooms = Array.from({ length: count }, () => ({ length: 0, text: 0, word: 0 }));
  }

  /**
   * The characters that each column has room for. One of short cells has room for all of them, and one of text for its longest word and a few others: what is left goes to the one with the longest text. The same array while nothing changes.
   */
  readonly widths = (): readonly number[] =>
    (this.#widths ??= this.#rooms.map(({ length, text, word }) =>
      Math.min(MOST, Math.ceil(length <= LONGEST_WHOLE ? text : Math.max(word, LEAST_TEXT))),
    ));

  /** The column that takes the room that is left. */
  get widest(): number {
    return this.#rooms.reduce(
      (widest, { length }, at) => (length >= (this.#rooms[widest]?.length ?? 0) ? at : widest),
      0,
    );
  }

  /** Counts the rows of a part. The first one that is counted is the heading. */
  add(text: string) {
    for (const row of text.split('\n')) {
      if (!NO_WORDS.test(row)) {
        const cells = row.trim().replace(/^\|/, '').split(BETWEEN, this.#rooms.length);
        for (const [at, cell] of cells.entries()) {
          this.#addCell(this.#rooms[at]!, cell);
        }

        this.#isHead = false;
      }
    }
  }

  #addCell(room: Room, cell: string) {
    let isCode = false;
    let isBold = this.#isHead;
    let length = -1;
    let text = -1;
    let word = 0;
    for (const written of cell
      .replaceAll(CODE_TAGS, '`')
      .replaceAll(UNSEEN, '')
      .trim()
      .split(/\s+/)) {
      // A mark can begin in one word and end in another one.
      const ticks = written.split('`').length - 1;
      const stars = written.split('**').length - 1;
      const drawn = written.replaceAll(MARKS, '');
      const inCode = isCode || ticks > 0;
      const wide = isBold || stars > 0 ? BOLD : 1;
      isCode = isCode !== (ticks % 2 === 1);
      isBold = this.#isHead || isBold !== (stars % 2 === 1);
      // One that breaks anyway asks for as much as a line of text.
      const sizeIn = (piece: string) =>
        inCode ? sizeOf(piece, true) + EDGES * Math.max(1, ticks / 2) : sizeOf(piece, false) * wide;
      const size = drawn.length > LONGEST_WHOLE ? LEAST_TEXT : sizeIn(drawn);
      const pieces = drawn.split(BREAKS);
      if (pieces.length > 1) {
        for (const piece of pieces) {
          word = Math.max(word, Math.min(size, sizeIn(piece)));
        }
      } else {
        word = Math.max(word, size);
      }

      length += drawn.length + pieces.length;
      text += size + 1;
    }

    if (length > room.length || text > room.text || word > room.word) {
      room.length = Math.max(length, room.length);
      room.text = Math.max(text, room.text);
      room.word = Math.max(word, room.word);
      this.#widths = undefined;
    }
  }
}
