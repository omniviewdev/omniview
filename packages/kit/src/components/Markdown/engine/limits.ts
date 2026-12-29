// What a document may cost. Its text is a stranger's, so the time and the memory it takes have to follow from its size and from nothing else.
//
//   - Every pass over the text (the cut, the names, the outline, the end of a text that grows, the colours) looks at a character a fixed number
//     of times. A pattern is used only where it cannot go back over what it has read; anything else is a loop.
//   - The Markdown parser takes the square of the marks in what it is given, and the stack of the browser is finite. So it is only ever given
//     a unit: a text within the limits below, counted with whatever is written in front of it, in the one place that calls it (`parser.ts`).
//     There is no kind of block that is exempt. A block past them is shown as it is written.
//   - Two totals hold whatever the limits of the parts miss: all that is parsed for a document is a few times its length (`parser.ts`), and
//     the elements that are really on the page are counted while it is mounted (`useWindow.ts`).
//   - What is parsed before it is drawn, for the outline and the notes, has a budget for the whole document.
//   - A text that many parts share, such as the heading of a table, is one string that they refer to.

/** The characters of a unit. */
export const LONGEST = 16 * 1024;
/** The marks of a unit: the characters that make the parser look back or start something. */
export const MOST_MARKS = 1000;
/** The quotes, lists and notes of a unit that stand one in the other. */
export const DEEPEST = 16;
/** The columns of a table. A row has all of them, however few it names. */
export const WIDEST = 120;
/** The characters of the heading of a table, which each of its parts is parsed with. */
export const LONGEST_HEAD = 4 * 1024;
/** What is parsed for a document, with all that is repeated: so many times its length, and so many characters more. */
export const MOST_TIMES = 8;
export const SPARE = 256 * 1024;
/** What is parsed in one go: for the outline and the notes when the text is read, where the budgets below come first, and for blocks that are drawn together. */
export const MOST_READ_AT_ONCE = 320 * 1024;
export const MOST_DRAWN_AT_ONCE = 256 * 1024;
/** The elements of one block, and how deep they stand in each other, counted when it has been read. */
export const MOST_IN_BLOCK = 8000;
export const DEEPEST_DRAWN = 64;
/** Those of code, for each of its lines: short codes stand many in one view. */
export const MOST_ON_LINE = 1000;
/** The characters and the tags of an HTML block. It is read without the parser. */
export const LONGEST_HTML = 128 * 1024;
export const MOST_TAGS = 6000;
/** The characters of an address. Browsers and servers refuse longer ones. They do not count in a block (`targets.ts`). */
export const LONGEST_ADDRESS = 8 * 1024;
/** The coloured pieces of one code. Each is an element of the page, and what follows them is plain. */
export const MOST_PIECES = 10_000;
/** Those of one line. It does not wrap, so many such lines can stand in one view, with most of each out of sight. */
export const MOST_IN_LINE = 200;
/**
 * A document within these is mounted whole, so that selecting, copying, finding and the Tab key reach all of it. Of a longer one only what is
 * near the view is mounted. The characters are those a person can count. The elements are guessed to begin with, and then counted.
 * Past it a fast wheel can lose a step in WebKit where it goes up into parts that were never measured: their height moves the position, which
 * takes the place of a scroll that is on its way.
 */
export const MOUNTED_WHOLE = 200 * 1024;
export const MOST_ELEMENTS = 60_000;
/** A part with fewer is mounted whole, whatever else the page has. */
export const FEWEST_WINDOWED = 1000;
/** What is mounted in one go behind the first screen: characters, and elements as far as what is mounted already tells how many there will be. */
export const LONGEST_SLICE = 32 * 1024;
export const MOST_IN_SLICE = 6000;

/** The budgets for what is parsed before it is drawn, in the unit of `weightOf`: about a tenth of a second each. */
export const READ_TITLES = 160 * 1024;
export const READ_DEFINITIONS = 128 * 1024;

const MARKS = new Uint8Array(128);
for (const mark of '[]*_~`<&|@') {
  MARKS[mark.charCodeAt(0)] = 1;
}

export function marksIn(text: string, from = 0, to = text.length): number {
  let marks = 0;
  for (let at = from; at < to; at += 1) {
    marks += MARKS[text.charCodeAt(at)] ?? 0;
  }

  return marks;
}

/** What one more block takes, when some are parsed together. */
const START = 32;

/** What the parser takes for a text, as the length of a text without marks that takes as long. */
export const weightOf = (size: number, marks: number) => START + size + (marks * marks) / 32;
/** The characters of a name that a `#link` finds. A longer one of a heading is cut, in the link too, and one that an author gave is none. */
export const LONGEST_NAME = 256;

/** The characters of a word in the cell of a table that is never broken: a key of ordinary length. */
export const LONGEST_WHOLE = 40;
