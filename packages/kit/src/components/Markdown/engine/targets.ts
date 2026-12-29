// Addresses that are longer than any browser opens, such as a picture that carries its own data. They lead nowhere and are never drawn, so
// they must not count against the limits of the block that they stand in, which would then be drawn as it is written.
import { LONGEST_ADDRESS } from './limits';

/** What stands in their place: an address that nothing is loaded from. */
export const NOTHING = 'data:,';

/** The target of a link or a picture, of a definition, and of a tag. It goes over each character once. */
const TARGET = /(\]\(\s*<?|\]:\s*<?|\b(?:src|href)\s*=\s*["']?)([^\s<>"'()]+)/gi;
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

/** The text of a block without the addresses that are too long to be one. What stands in code stays. */
export function withoutLongTargets(text: string): string {
  if (text.length <= LONGEST_ADDRESS || HAS_CODE.test(text)) {
    return text;
  }

  let spans: ReturnType<typeof spansIn> | undefined;
  return text.replace(TARGET, (whole: string, before: string, address: string, at: number) => {
    if (address.length <= LONGEST_ADDRESS) {
      return whole;
    }

    spans ??= spansIn(text);
    const isCode =
      spans.some(([start, end]) => start < at && at < end) ||
      CODE_INDENT.test(text.slice(text.lastIndexOf('\n', at) + 1, at));
    // Behind a bracket or a quote of its own it goes on.
    const isWhole = !/[(<]/.test(text.charAt(at + whole.length));
    return isCode || !isWhole ? whole : before + NOTHING;
  });
}
