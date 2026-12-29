// Addresses that are longer than any browser opens, such as a picture that carries its own data. They lead nowhere and are never drawn, so
// they must not count against the limits of the block that they stand in, which would then be drawn as it is written.
import { LONGEST_ADDRESS } from './limits';

/** What stands in their place: an address that nothing is loaded from. */
export const NOTHING = 'data:,';

/** What can have a target: the end of a link or a picture, a definition at the start of a line, and a tag. */
const BEFORE =
  /\]\(\s*|(?:^|\n)(?:[ \t>]|[-+*][ \t]|\d{1,9}[.)][ \t])*\[(?!\^)[^\]\n]{1,999}\]:\s*|<[a-z][a-z\d-]*(?=\s)/gi;
const ATTRIBUTE = /\s+([a-z][\w:.-]*)(?:\s*=\s*(["']?))?/iy;
const TAG_END = /\s*\/?>/y;
const OPEN_TAG_END = /\s*\/?(?:>|$)/y;
/** What can follow the address of a link, and that of a definition. */
const LINK_GOES_ON = /\s*(?:\)|["'(])/y;
const DEFINITION_GOES_ON = /[ \t]*(?:$|\n|["'(])/y;
/** What is read again behind a tag or an address that is never closed, in lengths of the text. */
const MOST_AGAIN = 4;
/** The characters that are left of a value that is no address. What draws one cuts it there too. */
const LONGEST_VALUE = 300;
/** Code that is no span: a fence in a list or a quote, and the tags for code. */
const HAS_CODE =
  /(?:^|\n)(?:[ \t>]|[-+*][ \t]|\d{1,9}[.)][ \t])*(?:`{3}|~{3})|<(?:pre|script|style)\b/i;
/** The indent that makes a line of a list code, whatever the mark of its item. */
const CODE_INDENT = /^(?:[ >]{0,5}\t|[ >]{6})/;

/** The code spans of a text, in order: where each begins and ends. */
function spansIn(text: string): ReadonlyArray<readonly [start: number, end: number]> {
  const runs = [...text.matchAll(/`+/g)];
  /** For each run, the next one of its length. */
  const closing: Array<number | undefined> = [];
  const next = new Map<number, number>();
  for (let at = runs.length - 1; at >= 0; at -= 1) {
    const { length } = runs[at]![0];
    closing[at] = next.get(length);
    next.set(length, at);
  }

  const spans: Array<readonly [number, number]> = [];
  for (let at = 0; at < runs.length; at += 1) {
    const close = closing[at];
    if (close !== undefined) {
      spans.push([runs[at]!.index, runs[close]!.index]);
      at = close;
    }
  }

  return spans;
}

/** Where a pattern is found next, or the end of the text. */
function find(pattern: RegExp, text: string, start: number): number {
  const from = new RegExp(pattern, 'g');
  from.lastIndex = start;
  return from.exec(text)?.index ?? text.length;
}

/** The end of the target of a link: brackets in it have to be paired. */
export function targetEnd(text: string, start: number): number {
  let depth = 0;
  for (const { 0: character, index } of text.slice(start).matchAll(/[()\s]/g)) {
    depth += character === '(' ? 1 : -1;
    if (depth < 0 || (character !== '(' && character !== ')')) {
      return start + index;
    }
  }

  return text.length;
}

const goesOn = (pattern: RegExp, text: string, at: number) => {
  const here = new RegExp(pattern);
  here.lastIndex = at;
  return here.test(text);
};

/** Whether a mark in front of `at` makes a word of what stands there. */
function isMarked(text: string, at: number): boolean {
  let from = at;
  while (text[from - 1] === '\\') {
    from -= 1;
  }

  return (at - from) % 2 === 1;
}

/** Whether the bracket at `close` has one that opens it. Words as long as no address can be have none. */
function isOpened(text: string, close: number): boolean {
  let depth = 0;
  for (let at = close - 1; at >= 0 && close - at <= LONGEST_ADDRESS; at -= 1) {
    if ((text[at] === '[' || text[at] === ']') && !isMarked(text, at)) {
      depth += text[at] === ']' ? 1 : -1;
      if (depth < 0) {
        return true;
      }
    }
  }

  return false;
}

type Shorter = { readonly start: number; readonly end: number; readonly value: string };

/** What is cut from a tag whose name ends at `start`, and where it ends: nowhere when it is never closed. */
function readTag(text: string, start: number, isOpen: boolean) {
  const cuts: Shorter[] = [];
  const attribute = new RegExp(ATTRIBUTE);
  let at = start;
  attribute.lastIndex = at;
  for (let named = attribute.exec(text); named !== null; named = attribute.exec(text)) {
    const [, name = '', quote] = named;
    at = attribute.lastIndex;
    if (quote !== undefined) {
      const end = find(quote === '' ? /[\s>]/ : quote === '"' ? /"/ : /'/, text, at);
      if (end - at > LONGEST_ADDRESS) {
        const isAddress = /^(?:src|href)$/i.test(name);
        cuts.push({
          start: at,
          end,
          value: isAddress ? NOTHING : text.slice(at, at + LONGEST_VALUE),
        });
      }

      if (end === text.length) {
        return { cuts, at: end, isClosed: isOpen };
      }

      at = end + quote.length;
      attribute.lastIndex = at;
    }
  }

  return { cuts, at, isClosed: goesOn(isOpen ? OPEN_TAG_END : TAG_END, text, at) };
}

/** The same for the target of a link, a picture or a definition, which begins at `start`. */
function readTarget(text: string, start: number, isLink: boolean, isOpen: boolean) {
  const isAngled = text[start] === '<';
  const from = start + (isAngled ? 1 : 0);
  const end = isAngled
    ? find(/[<>\n]/, text, from)
    : isLink
      ? targetEnd(text, from)
      : find(/\s/, text, from);
  const behind = isAngled && text[end] === '>' ? end + 1 : end;
  const isWhole =
    (!isAngled || behind > end) && goesOn(isLink ? LINK_GOES_ON : DEFINITION_GOES_ON, text, behind);
  const cuts = end - from > LONGEST_ADDRESS ? [{ start: from, end, value: NOTHING }] : [];
  return { cuts, at: end, isClosed: isWhole || (isOpen && goesOn(/\s*$/y, text, behind)) };
}

/**
 * The text of a block without the addresses that are too long to be one. What stands in code stays, and so does what is never closed, as it is
 * no address but words. `isOpen`: the text still grows, so that its end can be closed later.
 */
export function withoutLongTargets(text: string, isOpen = false): string {
  if (text.length <= LONGEST_ADDRESS || HAS_CODE.test(text)) {
    return text;
  }

  let spans: ReturnType<typeof spansIn> | undefined;
  const isCode = (at: number) =>
    (spans ??= spansIn(text)).some(([start, end]) => start < at && at < end) ||
    CODE_INDENT.test(text.slice(text.lastIndexOf('\n', at) + 1, at));
  /** Whether the `<` or the brackets before `at` are words, by a mark in front of them. */
  const isEscaped = (at: number, opener: string) =>
    isMarked(text, at) || (opener === ']' && !isOpened(text, at));
  let left = '';
  let done = 0;
  let again = 0;
  const before = new RegExp(BEFORE);
  for (let found = before.exec(text); found !== null; found = before.exec(text)) {
    const start = before.lastIndex;
    const { cuts, at, isClosed } = found[0].startsWith('<')
      ? readTag(text, start, isOpen)
      : readTarget(text, start, found[0].startsWith(']('), isOpen);
    if (isClosed) {
      for (const cut of cuts) {
        if (!isCode(cut.start) && !isEscaped(found.index, found[0].charAt(0))) {
          left += text.slice(done, cut.start) + cut.value;
          done = cut.end;
        }
      }

      before.lastIndex = at;
    } else {
      // The space behind it was read as well.
      again += find(/\S/, text, at) - start;
      if (again > MOST_AGAIN * text.length) {
        break;
      }
    }
  }

  return left + text.slice(done);
}

/** The same for the rows of a table, each of which is read by itself. */
export const rowsWithoutLongTargets = (rows: string, isOpen = false): string =>
  rows.length <= LONGEST_ADDRESS
    ? rows
    : rows.replaceAll(/[^\n]*\n|[^\n]+/g, (row) =>
        withoutLongTargets(row, isOpen && !row.endsWith('\n')),
      );
