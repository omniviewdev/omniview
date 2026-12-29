// The widths of the columns of a table that is drawn in parts. Each part is a table of its own, which knows only its own rows: what all of
// them have is counted here from the text, so that their columns meet and leave room for the same words.
import { LONGEST_WHOLE } from './limits';

/** The characters of a cell that ask for room. */
const LONGEST_CELL = 80;
/** What stands between the text of two cells. A mark behind a backslash is text. */
const BETWEEN = /(?<!\\)\|/;
/** The line under the heading, and an empty one. */
const NO_WORDS = /^[\s|:>-]*$/;
/** What a cell is written with and not drawn: marks, and the address of a link. */
const MARKS = /\]\([^\s()\]]*\)|<[a-z/][^<>]*>|[*`[\]\\]/gi;

export class Columns {
  /** The longest word and the longest text in each. A word that is broken anyway counts as one that is not. */
  readonly #words: number[];
  readonly #cells: number[];
  #widths: readonly number[] | undefined;

  /** `count`: those of the heading. What a row has beyond them asks for no room. */
  constructor(count: number) {
    this.#words = Array.from({ length: count }, () => 0);
    this.#cells = Array.from({ length: count }, () => 0);
  }

  /**
   * The characters that each column has room for. One of short cells has room for all of them, and one of text for its longest word: what is left goes to the one with the longest text. The same array while nothing changes.
   */
  readonly widths = (): readonly number[] =>
    (this.#widths ??= this.#words.map((word, at) => {
      const text = this.#cells[at] ?? 0;
      return text <= LONGEST_WHOLE ? text : word;
    }));

  /** The column that takes the room that is left. */
  get widest(): number {
    return this.#cells.reduce(
      (widest, text, at) => (text >= (this.#cells[widest] ?? 0) ? at : widest),
      0,
    );
  }

  add(text: string) {
    for (const row of text.split('\n')) {
      if (!NO_WORDS.test(row)) {
        const cells = row.trim().replace(/^\|/, '').split(BETWEEN, this.#words.length);
        for (const [at, cell] of cells.entries()) {
          this.#addCell(at, cell.replaceAll(MARKS, '').trim());
        }
      }
    }
  }

  #addCell(at: number, cell: string) {
    let word = 0;
    let all = -1;
    for (const { length } of cell.split(/\s+/)) {
      const long = Math.min(length, LONGEST_WHOLE);
      word = Math.max(word, long);
      all += long + 1;
    }

    const text = Math.min(all, LONGEST_CELL);
    if (word > (this.#words[at] ?? 0) || text > (this.#cells[at] ?? 0)) {
      this.#words[at] = Math.max(word, this.#words[at] ?? 0);
      this.#cells[at] = Math.max(text, this.#cells[at] ?? 0);
      this.#widths = undefined;
    }
  }
}
