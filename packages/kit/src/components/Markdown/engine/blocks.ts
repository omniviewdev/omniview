// Cuts a Markdown text into its top-level blocks by its lines alone. A block is parsed when it is drawn, so this pass is all that a long
// document costs before its first screen, and a text that grows is read again only from its last block.
//
// The cut must agree with the parser about one thing: a cut never lies inside a block. Where the lines alone do not tell, two blocks stay
// in one piece, which costs a little time and changes nothing on screen.
import {
  DEEPEST,
  LONGEST,
  LONGEST_ADDRESS,
  LONGEST_HEAD,
  LONGEST_HTML,
  marksIn,
  MOST_MARKS,
  MOST_TAGS,
  WIDEST,
} from './limits';
import { withoutLongTargets } from './targets';

export type BlockKind =
  | 'paragraph'
  | 'heading'
  | 'rule'
  | 'fence'
  | 'indented'
  | 'html'
  | 'quote'
  | 'list'
  | 'table'
  | 'note';

/** One block, or a part of a list or a table that is too long to be drawn as one. */
export type Cut = {
  readonly kind: BlockKind;
  readonly start: number;
  readonly end: number;
  /** The block is past a limit (`limits.ts`) and is shown as it is written. */
  readonly plain: boolean;
  /** The number of the first item of a numbered list. A part goes on where the one before it ended. */
  readonly ordinal: number | undefined;
  /** How a list goes on in the next part: the number of its next item, and the mark that its items have. Another mark begins another list. */
  readonly next: { readonly ordinal: number | undefined; readonly mark: string } | undefined;
  /** An empty line stands between items of the list. */
  readonly loose: boolean;
  readonly marks: number;
  /** The table that this is a part of: the text of its heading, which all parts share, and its columns. */
  readonly table:
    | { readonly start: number; readonly head: string; readonly columns: number }
    | undefined;
  /** The list or the table goes on in the next block. */
  readonly continues: boolean;
};

/** Where a long fence or comment that is not closed was read to, so that one that grows is not read again from its start. */
export type OpenMark = { start: number; at: number };

const LIST_PART = 4 * 1024;
const LIST_ITEMS = 400;
const TABLE_PART = 24 * 1024;
/** The rows and the marks of a part of a table. */
const TABLE_ROWS = 800;
const TABLE_MARKS = 2400;
const DEFINITIONS_PART = 4 * 1024;

const FENCE = / {0,3}(`{3,}(?=[^`\n]*(?:\n|$))|~{3,})/y;
const HEADING = / {0,3}#{1,6}(?:[ \t]|\n|$)/y;
const RULE = / {0,3}(?:(?:\*[ \t]*){3,}|(?:-[ \t]*){3,}|(?:_[ \t]*){3,})(?:\n|$)/y;
const SETEXT = / {0,3}(?:=+|-+)[ \t]*(?:\n|$)/y;
const ITEM = /( {0,3})([-+*]|(\d{1,9})[.)])(?:([ \t]+)|(?=\n|$))/y;
const NOTE = / {0,3}\[\^[^\]\s]{1,999}\]:/y;
const DEFINITION = / {0,3}\[(?!\^)[^\]\n]{1,999}\]:/y;
const HTML_UNTIL: ReadonlyArray<readonly [RegExp, RegExp]> = [
  [/ {0,3}<(?:script|pre|style|textarea)(?:[\s>]|$)/iy, /<\/(?:script|pre|style|textarea)>/i],
  [/ {0,3}<!--/y, /-->/],
  [/ {0,3}<\?/y, /\?>/],
  [/ {0,3}<![a-z]/iy, />/],
  [/ {0,3}<!\[CDATA\[/y, /\]\]>/],
];
const HTML_BLOCK =
  / {0,3}<\/?(?:address|article|aside|base|basefont|blockquote|body|caption|center|col|colgroup|dd|details|dialog|dir|div|dl|dt|fieldset|figcaption|figure|footer|form|frame|frameset|h[1-6]|head|header|hr|html|iframe|legend|li|link|main|menu|menuitem|nav|noframes|ol|optgroup|option|p|param|search|section|summary|table|tbody|td|tfoot|th|thead|title|tr|track|ul)(?:[\s>]|\/>|$)/iy;
const HTML_ALONE =
  / {0,3}<(?:\/[a-z][a-z\d-]*[ \t]*|[a-z][a-z\d-]*(?:[ \t]+[a-z_:][\w.:-]*(?:[ \t]*=[ \t]*(?:[^\s"'=<>`]+|'[^'\n]*'|"[^"\n]*"))?)*[ \t]*\/?)>[ \t]*(?:\n|$)/iy;

const matches = (pattern: RegExp, source: string, at: number) => {
  pattern.lastIndex = at;
  return pattern.exec(source);
};

const lineEnd = (source: string, at: number) => {
  const end = source.indexOf('\n', at);
  return end < 0 ? source.length : end + 1;
};

/** The column of the first character that is no space or tab, and its place. */
function indentAt(source: string, at: number): { readonly columns: number; readonly at: number } {
  let columns = 0;
  for (; ; at += 1) {
    const code = source.charCodeAt(at);
    if (code === 32) {
      columns += 1;
    } else if (code === 9) {
      columns += 4 - (columns % 4);
    } else {
      return { columns, at };
    }
  }
}

const isBlank = (source: string, at: number) => at >= source.length || source[at] === '\n';

/** How many quotes, lists and notes a line can stand in, as far as the lines before it tell. */
class Nesting {
  /** The marks that are open. One that stands in another is further to the right. */
  readonly #open: Array<{ readonly column: number; readonly isQuote: boolean }> = [];

  /** Follows one line. The answer: it opens more than are drawn. */
  isTooDeep(source: string, start: number): boolean {
    let { columns, at } = indentAt(source, start);
    let level = 0;
    for (;;) {
      const end = markEnd(source, at);
      if (end === undefined) {
        return false;
      }

      const isQuote = source[at] === '>';
      while ((this.#open[level]?.column ?? Infinity) < columns) {
        level += 1;
      }

      const same = this.#open[level];
      // A quote goes on with every line that has its mark, and what is open in it stays so. Any other mark begins something.
      if (!isQuote || same?.isQuote !== true || same.column !== columns) {
        this.#open.length = level;
        this.#open.push({ column: columns, isQuote });
      }

      level += 1;
      if (this.#open.length > DEEPEST) {
        return true;
      }

      const next = indentAt(source, end);
      columns += end - at + next.columns;
      ({ at } = next);
    }
  }
}

/** The place after a mark that opens a quote, an item or a note. */
export function markEnd(source: string, at: number): number | undefined {
  if (source[at] === '>') {
    return at + 1;
  }

  if (source[at] === '[') {
    return matches(NOTE, source, at) === null ? undefined : NOTE.lastIndex;
  }

  const item = matches(ITEM, source, at);
  return item?.[4] === undefined ? undefined : ITEM.lastIndex - item[4].length;
}

/** The place after an HTML block that ends with a mark, or undefined when the line opens none. */
function htmlUntil(source: string, start: number, mark: OpenMark): number | undefined {
  const until = HTML_UNTIL.find(([open]) => matches(open, source, start) !== null);
  if (until === undefined) {
    return undefined;
  }

  let at = mark.start === start ? mark.at : start;
  while (at < source.length) {
    const end = lineEnd(source, at);
    if (until[1].test(source.slice(at, end))) {
      return end;
    }

    if (end === source.length) {
      break;
    }

    at = end;
  }

  mark.start = start;
  mark.at = at;
  return source.length;
}

/** The kind of a line that closes whatever stands before it, a paragraph too. */
function interrupts(source: string, at: number): boolean {
  switch (source.charAt(at + leading(source, at))) {
    case '`':
    case '~': {
      return matches(FENCE, source, at) !== null;
    }

    case '#': {
      return matches(HEADING, source, at) !== null;
    }

    case '*':
    case '-':
    case '_': {
      return matches(RULE, source, at) !== null;
    }

    case '[': {
      return matches(NOTE, source, at) !== null;
    }

    case '<': {
      return (
        matches(HTML_BLOCK, source, at) !== null ||
        HTML_UNTIL.some(([open]) => matches(open, source, at) !== null)
      );
    }

    default: {
      return false;
    }
  }
}

function leading(source: string, at: number): number {
  let spaces = 0;
  while (spaces < 3 && source.charCodeAt(at + spaces) === 32) {
    spaces += 1;
  }

  return spaces;
}

/** The place after a fenced block. */
function fenceEnd(source: string, start: number, mark: OpenMark): number {
  const open = matches(FENCE, source, start)?.[1] ?? '```';
  const character = open.charCodeAt(0);
  let at = lineEnd(source, start);
  if (mark.start === start && mark.at > at) {
    ({ at } = mark);
  }

  while (at < source.length) {
    let from = at + leading(source, at);
    const first = from;
    while (source.charCodeAt(from) === character) {
      from += 1;
    }

    const end = lineEnd(source, at);
    if (from - first >= open.length && isBlank(source, indentAt(source, from).at)) {
      return end;
    }

    // The last line can still grow, so it is read again.
    if (end === source.length) {
      break;
    }

    at = end;
  }

  mark.start = start;
  mark.at = at;
  return source.length;
}

/** The columns that a line must stand in by to belong to an item. An item that starts with an empty line holds only what follows at once. */
function itemWidth(source: string, at: number, item: RegExpExecArray): number {
  const marker = (item[1]?.length ?? 0) + (item[2]?.length ?? 0);
  const text = indentAt(source, at + marker);
  if (isBlank(source, text.at)) {
    return isBlank(source, indentAt(source, lineEnd(source, at)).at) ? Infinity : marker + 1;
  }

  // A tab counts from the start of its line.
  const gap = columnsBetween(source, at, text.at) - marker;
  return marker + (gap > 4 ? 1 : gap);
}

function columnsBetween(source: string, from: number, to: number): number {
  let columns = 0;
  for (let at = from; at < to; at += 1) {
    columns += source.charCodeAt(at) === 9 ? 4 - (columns % 4) : 1;
  }

  return columns;
}

/** The mark that an item shares with the others of its list. */
const markOf = (item: RegExpExecArray | null) => item?.[2]?.at(-1) ?? '';

const numberOf = (digits: string | undefined) =>
  digits === undefined ? undefined : Number(digits);

function kindAt(source: string, at: number): BlockKind {
  const { columns, at: text } = indentAt(source, at);
  if (columns > 3) {
    return 'indented';
  }

  switch (source.charAt(text)) {
    case '`':
    case '~': {
      return matches(FENCE, source, at) === null ? 'paragraph' : 'fence';
    }

    case '#': {
      return matches(HEADING, source, at) === null ? 'paragraph' : 'heading';
    }

    case '>': {
      return 'quote';
    }

    case '[': {
      return matches(NOTE, source, at) === null ? 'paragraph' : 'note';
    }

    case '<': {
      return interrupts(source, at) || matches(HTML_ALONE, source, at) !== null
        ? 'html'
        : 'paragraph';
    }

    default: {
      if (matches(RULE, source, at) !== null) {
        return 'rule';
      }

      if (matches(ITEM, source, at) !== null) {
        return 'list';
      }

      return tableColumns(source, at) > 0 ? 'table' : 'paragraph';
    }
  }
}

/** The cells of a row, or 0 for a line with no pipe. A pipe at either end borders the row, and one after a backslash is text. */
function cellsIn(source: string, from: number, to: number): number {
  let pipes = 0;
  let last = -1;
  const first = indentAt(source, from).at;
  for (let at = first; at < to; at += 1) {
    const code = source.charCodeAt(at);
    if (code === 92) {
      at += 1;
    } else if (code === 124) {
      pipes += 1;
      last = at;
    }
  }

  if (pipes === 0) {
    return 0;
  }

  const closed = last > first && isBlank(source, indentAt(source, last + 1).at);
  return pipes + 1 - (source[first] === '|' ? 1 : 0) - (closed ? 1 : 0);
}

/** Whether a line is the one under the heading of a table: cells of dashes, with a colon at either end or none. */
function isDelimiter(source: string, start: number): boolean {
  const indent = indentAt(source, start);
  let { at } = indent;
  if (indent.columns > 3) {
    return false;
  }

  if (source[at] === '|') {
    ({ at } = indentAt(source, at + 1));
  }

  for (;;) {
    at += source[at] === ':' ? 1 : 0;
    const dashes = at;
    while (source[at] === '-') {
      at += 1;
    }

    if (at === dashes) {
      return false;
    }

    ({ at } = indentAt(source, at + (source[at] === ':' ? 1 : 0)));
    if (source[at] === '|') {
      ({ at } = indentAt(source, at + 1));
      if (!isBlank(source, at)) {
        continue;
      }
    }

    return isBlank(source, at);
  }
}

/** The columns of the table whose heading starts here, or 0. */
function tableColumns(source: string, at: number): number {
  const next = lineEnd(source, at);
  if (next >= source.length || !isDelimiter(source, next)) {
    return 0;
  }

  const columns = cellsIn(source, at, next);
  return columns === cellsIn(source, next, lineEnd(source, next)) ? columns : 0;
}

/** Whether a line that stands in a paragraph starts a list. An empty item does not, and neither does a number other than one. */
function listInterrupts(source: string, at: number): boolean {
  const item = matches(ITEM, source, at);
  return (
    item?.[4] !== undefined &&
    !isBlank(source, ITEM.lastIndex) &&
    (item[3] === undefined || Number(item[3]) === 1)
  );
}

/**
 * The block that starts at `start`, the start of a line that is not empty. `before` is the block in front of it: a list or a table that was
 * cut goes on in this one.
 */
export function cutAt(source: string, start: number, mark: OpenMark, before?: Cut): Cut {
  const continued = before?.continues === true ? before : undefined;
  const kind = continued?.kind ?? kindAt(source, start);
  const first = lineEnd(source, start);
  const whole = (end: number, isPlain: (marks: number) => boolean): Cut => {
    const marks = marksIn(source, start, end);
    return {
      kind,
      start,
      end,
      plain: isPlain(marks),
      ordinal: undefined,
      next: undefined,
      loose: false,
      marks,
      table: undefined,
      continues: false,
    };
  };

  if (kind === 'heading') {
    return whole(first, (marks) => first - start > LONGEST || marks > MOST_MARKS);
  }

  // These two are never parsed.
  if (kind === 'rule' || kind === 'fence') {
    return whole(kind === 'rule' ? first : fenceEnd(source, start, mark), () => false);
  }

  const until = kind === 'html' ? htmlUntil(source, start, mark) : undefined;
  if (until !== undefined) {
    // Nothing of a comment is drawn, however long it is.
    const isComment = source.startsWith('<!--', indentAt(source, start).at);
    return whole(
      until,
      (marks) => !isComment && (until - start > LONGEST_HTML || marks > MOST_TAGS),
    );
  }

  let item = kind === 'list' ? matches(ITEM, source, start) : null;
  // The list that is read now, which can be another than the one that this part begins with.
  let itemMark = continued?.next?.mark ?? markOf(item);
  let itemNumber = continued === undefined ? numberOf(item?.[3]) : continued.next?.ordinal;
  const ordinal = itemNumber;
  let isLoose = continued?.loose ?? false;
  /** Where the part can end when the item that is read now does not fit. */
  let beforeItem = { last: start, marks: 0, itemMark, itemNumber, isLoose };
  let width = kind === 'list' ? Infinity : 4;
  let gap = false;
  let loose = false;
  let continues = false;
  let count = 0;
  // All marks, and those of the item, the row or the block that is read now.
  let marks = 0;
  let own = 0;
  let ownStart = start;
  let isPlain = false;
  /** The characters of the rows that do not count: those of addresses that are too long to be one. */
  let unread = 0;
  const nesting = new Nesting();
  let defined = kind === 'paragraph' && matches(DEFINITION, source, start) !== null;
  const isDefinitions = defined;
  // The heading of a table and the line under it are one.
  const body = kind === 'table' && continued === undefined ? lineEnd(source, first) : start;
  const table =
    kind === 'table'
      ? (continued?.table ?? {
          start,
          head: source.slice(start, body),
          columns: tableColumns(source, start),
        })
      : undefined;
  // Such a table is one block of text, and has no parts.
  const isTooWide =
    table !== undefined &&
    (table.columns > WIDEST ||
      table.head.length > LONGEST_HEAD ||
      marksIn(table.head) > MOST_MARKS / 4);
  let last = Math.max(first, body);
  for (let at = body; at < source.length;) {
    const next = lineEnd(source, at);
    const { columns, at: text } = indentAt(source, at);
    if (isBlank(source, text)) {
      if (kind !== 'list' && kind !== 'note' && kind !== 'indented') {
        break;
      }

      gap = true;
      at = next;
      continue;
    }

    let isItem = false;
    if (kind === 'list') {
      item =
        columns < width && matches(RULE, source, at) === null ? matches(ITEM, source, at) : null;
      if (item !== null) {
        if (
          count >= LIST_ITEMS ||
          (count > 0 && (at - start >= LIST_PART || marks >= MOST_MARKS / 3))
        ) {
          continues = true;
          break;
        }

        beforeItem = { last, marks, itemMark, itemNumber, isLoose };
        const own = markOf(item);
        if (own !== itemMark) {
          itemMark = own;
          itemNumber = numberOf(item[3]);
        }

        itemNumber = itemNumber === undefined ? undefined : itemNumber + 1;
        isLoose ||= gap && count > 0;
        isItem = true;
        loose = false;
        width = itemWidth(source, at, item);
      }
    }

    if (at > start && !isItem) {
      const inside = columns >= width && (kind === 'list' || kind === 'note');
      if (kind === 'indented') {
        if (columns < 4) {
          break;
        }
      } else if (inside) {
        // A line that stands in by enough belongs to what is open, whatever it holds.
      } else if (gap || (kind === 'table' && columns > 3)) {
        break;
      } else if (kind === 'paragraph') {
        if (columns < 4) {
          if (!isDefinitions && matches(SETEXT, source, at) !== null) {
            last = next;
            break;
          }

          if (source[text] === '>' || interrupts(source, at) || listInterrupts(source, at)) {
            break;
          }
        }

        defined = isDefinitions && defined && matches(DEFINITION, source, at) !== null;
        if (defined && at - start >= DEFINITIONS_PART) {
          break;
        }
      } else if (kind === 'html') {
        // Everything up to the next empty line is HTML.
      } else if (kind === 'quote' && source[text] === '>' && columns < 4) {
        // The quote goes on.
      } else if (columns < 4) {
        // A line that belongs to no item or quote can go on a paragraph in it, or start one: then this line underlines it.
        if (loose && matches(SETEXT, source, at) !== null) {
          last = next;
          break;
        }

        if (
          (kind !== 'quote' && source[text] === '>') ||
          interrupts(source, at) ||
          matches(ITEM, source, at) !== null
        ) {
          break;
        }

        if (
          table !== undefined &&
          !isTooWide &&
          (at - start - unread >= TABLE_PART || count >= TABLE_ROWS || marks >= TABLE_MARKS)
        ) {
          continues = true;
          break;
        }

        loose = kind !== 'table';
      }
    }

    if (isItem || kind === 'table') {
      own = 0;
      ownStart = at;
      count += 1;
    }

    if (kind === 'table' && next - at > LONGEST_ADDRESS) {
      unread += next - at - withoutLongTargets(source.slice(at, next)).length;
    }

    const more = marksIn(source, text, next);
    marks += more;
    own += more;
    isPlain ||=
      kind === 'html'
        ? own > MOST_TAGS || next - ownStart > LONGEST_HTML
        : kind !== 'indented' &&
          (own > MOST_MARKS || next - ownStart > LONGEST || nesting.isTooDeep(source, at));
    if (kind === 'list' && count > 1 && (isPlain || marks > MOST_MARKS || next - start > LONGEST)) {
      ({ last, marks, itemMark, itemNumber, isLoose } = beforeItem);
      isPlain = false;
      continues = true;
      break;
    }

    gap = false;
    last = next;
    at = next;
  }

  return {
    kind,
    start,
    end: last,
    plain: isTooWide || isPlain,
    ordinal,
    next: kind === 'list' ? { ordinal: itemNumber, mark: itemMark } : undefined,
    loose: isLoose,
    marks,
    table,
    continues,
  };
}
