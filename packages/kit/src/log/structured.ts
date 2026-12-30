// A line that is JSON, as a row says it: its message, then its other fields. It is read only for the rows that are drawn and for the lines a search looks into. Only the usual names are looked for, and a line that does not answer to them is
// left as it was written. A value is the line's own text: a number is not read and printed again, which would say another number than the line does.
import { detectLevel } from './detectLevel';
import { instantOf, lineInstant } from './time';
import type { LineEntry } from './types';

const MESSAGE_NAMES: readonly string[] = ['msg', 'message'];
const LEVEL_NAMES: readonly string[] = ['level', 'severity', 'lvl'];
const TIME_NAMES: readonly string[] = ['time', 'ts', 'timestamp', '@timestamp'];

/** A line's own time that is this near to the time of the log, in ms, is the same time said twice. */
const SAME_TIME = 1000;

/** A longer line is left as written: reading it would cost the frame it is drawn in. */
const LONGEST_READ = 16_384;
/** A name or a value that needs no quotes to be told from the next. */
const BARE = /^[^\s"=]+$/;
/** A character that would act on the row and not be read in it: a control, a line break, a mark that turns the direction of the text. */
const ACTING = /[\p{Cc}\p{Bidi_Control}\u2028\u2029]/gu;
const SPACE = /\s/;

export type Structured = { readonly message: string; readonly fields: string };

const read = new WeakMap<LineEntry, Structured | null>();

/** `said` with every character that would act on the row written as the escape that names it. */
const escaped = (said: string): string =>
  said.replace(ACTING, (character) =>
    character === '\n'
      ? '\\n'
      : character === '\r'
        ? '\\r'
        : character === '\t'
          ? '\\t'
          : `\\u${character.charCodeAt(0).toString(16).padStart(4, '0')}`,
  );

const pastSpace = (text: string, from: number): number => {
  let at = from;
  while (SPACE.test(text.charAt(at))) {
    at += 1;
  }

  return at;
};

/** Past the closing quote of the string that opens at `from`. */
function pastString(text: string, from: number): number {
  let at = from + 1;
  while (text[at] !== '"') {
    at += text[at] === '\\' ? 2 : 1;
  }

  return at + 1;
}

/** Past the value that begins at `from`, a member of the outermost object. */
function pastValue(text: string, from: number): number {
  let at = from;
  let depth = 0;
  for (;;) {
    const character = text[at];
    if (character === '"') {
      at = pastString(text, at);
      if (depth === 0) {
        return at;
      }
    } else if (character === '{' || character === '[') {
      depth += 1;
      at += 1;
    } else if (depth > 0) {
      depth -= character === '}' || character === ']' ? 1 : 0;
      at += 1;
      if (depth === 0) {
        return at;
      }
    } else if (character === ',' || character === '}') {
      return at;
    } else {
      at += 1;
    }
  }
}

/** The members of the object `text` is, which `JSON.parse` has read, each with its value as written; undefined when a name stands twice. */
function membersOf(text: string): ReadonlyMap<string, string> | undefined {
  const members = new Map<string, string>();
  let at = pastSpace(text, 1);
  while (text[at] !== '}') {
    const nameEnd = pastString(text, at);
    const name = JSON.parse(text.slice(at, nameEnd)) as string;
    const from = pastSpace(text, text.indexOf(':', nameEnd) + 1);
    const to = pastValue(text, from);
    if (members.has(name)) {
      return undefined;
    }

    members.set(name, text.slice(from, to).trimEnd());
    at = pastSpace(text, to);
    at = text[at] === ',' ? pastSpace(text, at + 1) : at;
  }

  return members;
}

function parse(entry: LineEntry): Structured | null {
  const { text } = entry;
  // A line with colours of its own keeps them, and so its text.
  if (
    entry.runs !== undefined ||
    !text.startsWith('{') ||
    !text.endsWith('}') ||
    text.length > LONGEST_READ
  ) {
    return null;
  }

  try {
    JSON.parse(text);
  } catch {
    return null;
  }

  const members = membersOf(text);
  const messageName = MESSAGE_NAMES.find((name) => members?.get(name)?.startsWith('"') === true);
  if (members === undefined || messageName === undefined) {
    return null;
  }

  const at = lineInstant(entry);
  let message = '';
  let fields = '';
  for (const [name, written] of members) {
    const word = written.startsWith('"') ? (JSON.parse(written) as string) : undefined;
    if (name === messageName) {
      message = escaped(word ?? '');
      continue;
    }

    // The level and the time the row says in its own columns are not said again: a line says when it was made, and the log when it took it, a moment later.
    if (
      word !== undefined &&
      ((LEVEL_NAMES.includes(name) &&
        entry.level !== undefined &&
        detectLevel(`level=${word}`) === entry.level) ||
        (TIME_NAMES.includes(name) &&
          at !== undefined &&
          Math.abs((instantOf(word) ?? Number.NaN) - at) <= SAME_TIME))
    ) {
      continue;
    }

    const value = word === undefined ? written : BARE.test(word) ? word : JSON.stringify(word);
    fields += `${fields === '' ? '' : ' '}${escaped(BARE.test(name) ? name : JSON.stringify(name))}=${escaped(value)}`;
  }

  return { message, fields };
}

/** How a row says `entry`, or undefined when it says it as written. Kept for the line: a row is drawn again and again. */
export function structuredOf(entry: LineEntry): Structured | undefined {
  let found = read.get(entry);
  if (found === undefined) {
    found = parse(entry);
    read.set(entry, found);
  }

  return found ?? undefined;
}

/** The text of a row that says `entry` as its message and fields. */
export const textOf = ({ message, fields }: Structured): string =>
  fields === '' ? message : `${message} ${fields}`;

/** What a search looks into beside the written line: the text a row would draw, read and not kept, since a search reads every line a log holds. */
export function drawnText(entry: LineEntry): string | undefined {
  const found = read.get(entry) ?? parse(entry);
  return found === null ? undefined : textOf(found);
}
