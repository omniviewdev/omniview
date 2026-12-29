// Addresses that are longer than any browser opens, such as a picture that carries its own data. They lead nowhere and are never drawn, so
// they must not count against the limits of the block that they stand in, which would then be drawn as it is written.
import { LONGEST_ADDRESS } from './limits';

/** What stands in their place: an address that nothing is loaded from. */
export const NOTHING = 'data:,';

/** What can have a target: the end of a link or a picture, a definition at the start of a line, and a tag. */
const BEFORE =
  /\]\(\s*|(?:^|\n)(?:[ \t>]|[-+*][ \t]|\d{1,9}[.)][ \t])*\[(?!\^)[^\]\n]{1,999}\]:\s*|<[a-z][a-z\d-]*(?=\s)/gi;
const ATTRIBUTE = /\s+([a-z][\w:.-]*)(?:\s*=\s*(["']?))?/iy;
/** The characters that are left of a value that is no address. What draws one cuts it there too. */
const LONGEST_VALUE = 300;
/** Code that is no span: a fence in a list or a quote, and the tags for code. */
const HAS_CODE =
  /(?:^|\n)(?:[ \t>]|[-+*][ \t]|\d{1,9}[.)][ \t])*(?:`{3}|~{3})|<(?:pre|code|script|style)\b/i;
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
function targetEnd(text: string, start: number): number {
  let depth = 0;
  for (const { 0: character, index } of text.slice(start).matchAll(/[()\s]/g)) {
    depth += character === '(' ? 1 : -1;
    if (depth < 0 || (character !== '(' && character !== ')')) {
      return start + index;
    }
  }

  return text.length;
}

/** The text of a block without the addresses that are too long to be one. What stands in code stays. */
export function withoutLongTargets(text: string): string {
  if (text.length <= LONGEST_ADDRESS || HAS_CODE.test(text)) {
    return text;
  }

  let spans: ReturnType<typeof spansIn> | undefined;
  const isCode = (at: number) =>
    (spans ??= spansIn(text)).some(([start, end]) => start < at && at < end) ||
    CODE_INDENT.test(text.slice(text.lastIndexOf('\n', at) + 1, at));
  let left = '';
  let done = 0;
  const shorten = (start: number, end: number, value: string) => {
    if (end - start > LONGEST_ADDRESS && !isCode(start)) {
      left += text.slice(done, start) + value;
      done = end;
    }
  };

  // Each search goes on behind what the last one read, so that no character is read again.
  const before = new RegExp(BEFORE);
  for (let found = before.exec(text); found !== null; found = before.exec(text)) {
    let at = before.lastIndex;
    if (found[0].startsWith('<')) {
      const attribute = new RegExp(ATTRIBUTE);
      attribute.lastIndex = at;
      for (let named = attribute.exec(text); named !== null; named = attribute.exec(text)) {
        const [, name = '', quote] = named;
        at = attribute.lastIndex;
        if (quote !== undefined) {
          const end = find(quote === '' ? /[\s>]/ : quote === '"' ? /"/ : /'/, text, at);
          const isAddress = /^(?:src|href)$/i.test(name);
          shorten(at, end, isAddress ? NOTHING : text.slice(at, at + LONGEST_VALUE));
          at = Math.min(end + quote.length, text.length);
          attribute.lastIndex = at;
        }
      }
    } else {
      const isAngled = text[at] === '<';
      at += isAngled ? 1 : 0;
      const isLink = found[0].startsWith('](');
      const end = isAngled
        ? find(/[>\n]/, text, at)
        : isLink
          ? targetEnd(text, at)
          : find(/\s/, text, at);
      shorten(at, end, NOTHING);
      at = end;
    }

    before.lastIndex = at;
  }

  return left + text.slice(done);
}
