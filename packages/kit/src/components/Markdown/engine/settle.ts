// The last block of a text that is still being written, as it will most likely read when it is whole. Without this a half-written mark shows
// as its characters and then turns into what it means: a link jumps, a table starts as a line of pipes, a dash turns the paragraph above it
// into a heading.
import type { BlockKind } from './blocks';
import { DEEPEST } from './limits';
import { linkAt, LONGEST_HELD, tagAt } from './unfinished';

/** What is read again for links that are none, in lengths of the text. Past it they are words. */
const MOST_AGAIN = 4;

/** A last line of marks alone, which can still become a list, a rule, a heading or a fence. */
const MARKS_ALONE = /(^|\n)[ \t>]*(?:[-=*+_#`~|:]{1,3}|\d{1,9}[.)]?)[ \t]*$/;
/** The box of a task, or the kind of an alert, before the words it stands in front of. */
const BOX = /((?:^|\n)[ \t>]*(?:[-+*]|\d{1,9}[.)])[ \t]+)\[[ xX]?\]?[ \t]*$/;
const ALERT = /((?:^|\n)[ \t]*>[ \t]*)\[!?[a-z]*\]?$/i;

const BEGINS_DEFINITION = /^ {0,3}\[[^\][\n]+\]:/;

/** The start of the last run of lines. */
const lastRun = (text: string) => {
  const empty = text.lastIndexOf('\n\n');
  return empty < 0 ? 0 : empty + 2;
};

/** A row for the line under the heading of a table, as wide as the heading. */
function delimiterOf(heading: string): string {
  const cells = heading.replaceAll(/\\./g, '').trim().replace(/^\|/, '').replace(/\|$/, '');
  return `|${' - |'.repeat(cells.split('|').length)}`;
}

function settleTable(text: string): string {
  const start = lastRun(text);
  const lines = text.slice(start).split('\n');
  const [heading = '', under] = lines;
  if (!/^ {0,3}\|/.test(heading) || lines.length > 2) {
    return text;
  }

  // The heading is shown when it is whole, so that a column never appears one letter at a time.
  if (under === undefined) {
    return text.slice(0, start);
  }

  return /^[ \t|:-]*$/.test(under)
    ? `${text.slice(0, start)}${heading}\n${delimiterOf(heading)}`
    : text;
}

/** Closes what the last run of text leaves open. */
function settleLine(text: string): string {
  const open: string[] = [];
  let bracket = -1;
  let picture = false;
  let again = 0;
  let at = lastRun(text);
  while (at < text.length) {
    const character = text[at]!;
    if (character === '\\') {
      at += 2;
      continue;
    }

    if (character === '`') {
      let end = at;
      while (text[end] === '`') {
        end += 1;
      }

      const mark = text.slice(at, end);
      let close = text.indexOf(mark, end);
      while (close >= 0 && (text[close + mark.length] === '`' || text[close - 1] === '`')) {
        close = text.indexOf(mark, close + mark.length + 1);
      }

      if (close < 0) {
        return end === text.length
          ? text.slice(0, at) + closing(open)
          : text + mark + closing(open);
      }

      at = close + mark.length;
      continue;
    }

    if (character === '[') {
      bracket = at;
      picture = text[at - 1] === '!';
    } else if (character === ']' && bracket >= 0) {
      const next = text[at + 1];
      let end = at;
      let isHeld = next === undefined;
      if (next === '(' && again <= MOST_AGAIN * text.length) {
        const link = linkAt(text, at + 1);
        isHeld = link === 'held';
        end = typeof link === 'number' ? link : at;
        again += link === undefined ? Math.max(text.slice(at).search(/\s|$/), 1) : 0;
      } else if (next === '[') {
        end = text.indexOf(']', at + 1);
        isHeld = end < 0 && text.length - at <= LONGEST_HELD;
      }

      if (isHeld) {
        // The address is still being written: the words stand without it.
        return picture
          ? text.slice(0, bracket - 1) + closing(open)
          : text.slice(0, bracket) + text.slice(bracket + 1, at) + closing(open);
      }

      at = Math.max(end, at);
      bracket = -1;
    } else if (character === '<') {
      const tag = tagAt(text, at);
      if (tag === 'held') {
        return text.slice(0, at) + closing(open);
      }

      if (tag !== undefined) {
        at = tag;
        continue;
      }
    } else if (character === '*' || character === '_' || character === '~') {
      let end = at;
      while (text[end] === character) {
        end += 1;
      }

      const mark = text.slice(at, end);
      const before = text[at - 1] ?? ' ';
      const after = text[end] ?? ' ';
      const inWord = character === '_' && /\w/.test(before) && /\w/.test(after);
      const isItem =
        character === '*' &&
        end - at === 1 &&
        /(?:^|\n)[ \t>]*$/.test(text.slice(Math.max(0, at - 80), at));
      const isPart = open.at(-1)?.startsWith(mark) === true && open.at(-1) !== mark;
      if (end === text.length && (isPart || !/\S/.test(before))) {
        // The first character of a mark, or half of the one that closes.
        return text.slice(0, at).trimEnd() + closing(open);
      }

      if (!inWord && !(isItem && /\s/.test(after)) && end - at <= 3) {
        if (open.at(-1) === mark && /\S/.test(before)) {
          open.pop();
        } else if (/\S/.test(after) && end < text.length && (character !== '~' || mark === '~~')) {
          open.push(mark);
        }
      }

      at = end;
      continue;
    }

    at += 1;
  }

  if (bracket >= 0 && !(picture && text.length - bracket > LONGEST_HELD)) {
    return picture
      ? text.slice(0, bracket - 1) + closing(open)
      : text.slice(0, bracket) + text.slice(bracket + 1) + closing(open);
  }

  // A closing mark that stands behind a space closes nothing.
  return open.length === 0 ? text : text.trimEnd() + closing(open);
}

/** Marks that stand open in greater number are no text that somebody writes, and each is one more level to draw. */
const closing = (open: readonly string[]) =>
  open.length > DEEPEST ? '' : open.toReversed().join('');

/** Whether the text ends in a fence that stands in a quote or an item. */
function endsInFence(text: string): boolean {
  let open: string | undefined;
  for (const line of text.split('\n')) {
    const mark = /^(?:[ \t>]|[-+*][ \t]|\d{1,9}[.)][ \t])*(`{3,}|~{3,})/.exec(line)?.[1];
    if (mark !== undefined) {
      if (open === undefined) {
        open = mark;
      } else if (mark.startsWith(open)) {
        open = undefined;
      }
    }
  }

  return open !== undefined;
}

export function settle(text: string, kind: BlockKind): string {
  if (kind === 'indented' || kind === 'rule') {
    return text;
  }

  if (kind === 'note') {
    const words = text.indexOf(']:') + 2;
    return words < 2 ? text : text.slice(0, words) + settle(text.slice(words), 'quote');
  }

  if (kind === 'fence') {
    const last = text.lastIndexOf('\n');
    // The marks that close it are not a line of the code while they are written.
    return last > 0 && /^[ \t]*[`~]+[ \t]*$/.test(text.slice(last + 1))
      ? text.slice(0, last)
      : text;
  }

  if (kind === 'html') {
    const open = text.lastIndexOf('<');
    // Nothing of a comment is drawn, so all of it waits.
    const isHeld =
      open >= 0 &&
      (/[!?]/.test(text.charAt(open + 1))
        ? !text.includes('>', open)
        : tagAt(text, open) === 'held');
    return isHeld ? text.slice(0, open) : text;
  }

  if (kind === 'list' || kind === 'quote') {
    const last = text.lastIndexOf('\n') + 1;
    if (last > 0 && endsInFence(text.slice(0, last))) {
      // The marks that close the code are no line of it while they are written.
      const isPart = /^[ \t>]*(?:`{1,2}|~{1,2})$/.test(text.slice(last));
      return isPart ? text.slice(0, last - 1) : text;
    }

    if (endsInFence(text)) {
      return text;
    }
  }

  const kept = text.endsWith('\n')
    ? text
    : text.replace(MARKS_ALONE, '$1').replace(BOX, '$1').replace(ALERT, '$1');
  const line = kept.lastIndexOf('\n') + 1;
  const definition = /^ {0,3}\[[^\][\n]+\]:[ \t]*(\S*)([^]*)$/.exec(kept.slice(line));
  if (
    kind === 'paragraph' &&
    definition !== null &&
    // Only what stands among definitions is one.
    kept
      .slice(0, line)
      .split('\n')
      .every((before) => before === '' || BEGINS_DEFINITION.test(before))
  ) {
    // It draws nothing when it is whole. Until then its title, which makes a paragraph of it, waits.
    const [whole, address = '', rest = ''] = definition;
    if (address === '' || (rest === '' && /^<[^>]*$/.test(address))) {
      return kept.slice(0, line);
    }

    const title = rest.trim();
    if (title === '') {
      return kept;
    }

    const close = title.startsWith('(') ? ')' : title.charAt(0);
    if (/^["'(]/.test(title) && !title.includes(close, 1)) {
      return kept.slice(0, line) + whole.slice(0, whole.length - rest.length);
    }
  }

  const table = settleTable(kept);
  if (kind === 'table' || table !== kept) {
    const cell = table.lastIndexOf('|') + 1;
    return table.slice(0, cell) + settleLine(table.slice(cell));
  }

  return settleLine(kept);
}
