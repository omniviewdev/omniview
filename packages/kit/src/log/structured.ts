// A line that is JSON, as a row says it: its message, then its other fields. It is read only for the rows that are drawn, never for the lines a log holds, and once for a line. Only the usual names are looked for, and a line that does not
// answer to them is left as it was written.
import { detectLevel } from './detectLevel';
import { matchRanges } from './runs';
import { instantOf, lineInstant } from './time';
import type { LineEntry } from './types';

const MESSAGE_NAMES: readonly string[] = ['msg', 'message'];
const LEVEL_NAMES: readonly string[] = ['level', 'severity', 'lvl'];
const TIME_NAMES: readonly string[] = ['time', 'ts', 'timestamp', '@timestamp'];

/** A longer line is left as written: reading it would cost the frame it is drawn in. */
const LONGEST_READ = 16_384;
/** A whole number this long may not survive being read, and a row does not say another number than the line does. */
const LONG_NUMBER = /[:[,]\s*-?\d{16}/;
/** A field's text that needs no quotes to be told from the next. */
const BARE = /^[^\s"=]+$/;
/** How far a line's own time may be from the time of its row to be the same moment, in milliseconds. */
const SAME_MOMENT_MS = 5000;

export type Structured = { readonly message: string; readonly fields: string };

const read = new WeakMap<LineEntry, Structured | null>();

function parse(entry: LineEntry): Structured | null {
  const { text } = entry;
  // A line with colours of its own keeps them, and so its text.
  if (entry.runs !== undefined || !text.startsWith('{') || !text.endsWith('}') || text.length > LONGEST_READ || LONG_NUMBER.test(text)) {
    return null;
  }

  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return null;
  }

  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    return null;
  }

  const object = value as Readonly<Record<string, unknown>>;
  const messageName = MESSAGE_NAMES.find((name) => typeof object[name] === 'string');
  if (messageName === undefined) {
    return null;
  }

  const at = lineInstant(entry);
  let fields = '';
  for (const [name, field] of Object.entries(object)) {
    // The level and the time the row says in its own columns are not said again.
    if (name === messageName || (typeof field === 'string' && ((LEVEL_NAMES.includes(name) && entry.level !== undefined && detectLevel(`level=${field}`) === entry.level)
      || (TIME_NAMES.includes(name) && at !== undefined && Math.abs((instantOf(field) ?? Number.NaN) - at) <= SAME_MOMENT_MS)))) {
      continue;
    }

    const said = typeof field !== 'string' ? JSON.stringify(field) : BARE.test(field) ? field : JSON.stringify(field);
    fields += `${fields === '' ? '' : ' '}${name}=${said}`;
  }

  // A row is one line: a break in the message is said as it was written.
  return { message: (object[messageName] as string).replace(/\r\n?|\n/g, '\\n'), fields };
}

/**
 * How a row says `entry`, or undefined when it says it as written. A search (`pattern`, given only for a line it matches) is shown where it matched: a line whose fields do not hold every match the written line has is said as written.
 */
export function structuredOf(entry: LineEntry, pattern: RegExp | undefined): Structured | undefined {
  let found = read.get(entry);
  if (found === undefined) {
    found = parse(entry);
    read.set(entry, found);
  }

  if (found === null) {
    return undefined;
  }

  return pattern !== undefined && matchRanges(found.message, pattern).length + matchRanges(found.fields, pattern).length !== matchRanges(entry.text, pattern).length ? undefined : found;
}
