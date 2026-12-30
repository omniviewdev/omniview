// The object tree as plain functions over data: what the tree takes from the caller's value, which rows are on screen, what a row says and what a search finds.
// No React and no DOM: every rule is a unit test, and the renderer only draws the answers.
//
// The caller's value is untrusted: it may be huge, cyclic or hostile, and a plugin page shares the window's realm, so it may be any JavaScript object. One step,
// `admit`, reads it once into the tree's own snapshot: plain entries, linked to their parent, within fixed budgets. Nothing after it touches the caller's value:
// rows, search and copy read the snapshot. Admission reads own enumerable data properties only and never runs a getter, `toJSON` or an iterator. A Proxy runs its
// traps when it is read (no read of a Proxy can avoid them); a trap that throws makes that member an unreadable leaf.
import type { TreeRow } from '../../tree';
import type { SensitiveValueProps } from '../SensitiveValue';
import type { Matcher, MatchRange } from '../Highlight';

/** Where a value is in the object: a member name for each object it goes through (a string), an index for each array (a number). */
export type ObjectPath = ReadonlyArray<string | number>;

/** What the field model says of one path. Every member is optional: a field the model describes without a type is still described. */
export type ObjectField = {
  /** The type words of the field ("string", "integer", or several for a field that may be more than one). Drawn as the model has them. */
  readonly type?: string | readonly string[] | undefined;
  /** What the field is for: in its tip, and after its name to a screen reader. */
  readonly description?: string | undefined;
  /** The values the field may have. */
  readonly enum?: ReadonlyArray<string | number | boolean | null> | undefined;
  /** The field must be present: a mark after its name. */
  readonly required?: boolean | undefined;
  /** The field is not the person's to change: a lock after its row. */
  readonly readOnly?: boolean | undefined;
  /** The members that tell the elements of an array of objects apart (its list keys): an array that has them draws as a table, these columns first. */
  readonly listKeys?: readonly string[] | undefined;
};

/** What a person asked to copy: the path of a row (`path` is it as segments, `text` is it as a JSON Pointer) or its whole value (`text`). */
export type ObjectCopy = {
  readonly kind: 'path' | 'value';
  readonly text: string;
  readonly path: ObjectPath;
  /** The value has concealed values, which `text` leaves as their mask: the value is one (`all`, and there is nothing to write to a clipboard), or it holds some. Say so to the person. */
  readonly hidden?: 'all' | 'some' | undefined;
};

/**
 * What an entry is. A group (`object`, `array`) holds entries; every other kind is a leaf with one text, drawn on its row and copied as it is:
 * `bigint` as its digits and `n`, `number` as JavaScript writes it (`-0`, `NaN`, `Infinity`), `date` as its ISO time, `typed-array` as its type, length and first
 * hundred elements, `function` as `ƒ name()`, `symbol` as `Symbol(description)`. The marks say what the tree did not read: `circular` (a group that holds a group
 * above it), `accessor` (a getter, never run), `unreadable` (a Proxy trap threw), `more` (members not shown, over a budget), `omitted` (a leaf that is not a string,
 * past the text budget: shown and copied as `[not shown: N characters]`, never cut).
 */
export type ObjectKind =
  | 'null'
  | 'boolean'
  | 'number'
  | 'string'
  | 'bigint'
  | 'undefined'
  | 'symbol'
  | 'function'
  | 'date'
  | 'typed-array'
  | 'object'
  | 'array'
  | 'circular'
  | 'accessor'
  | 'unreadable'
  | 'more'
  | 'omitted'
  | 'concealed';

/** A value that the tree does not hold until a person asks for it: what `SensitiveValue` takes to read it, and to cover it again when `resetKey` changes. */
export type ConcealedValue = Pick<SensitiveValueProps, 'reveal' | 'resetKey'>;

/** What the tree draws, searches and copies where a concealed value is. */
const CONCEALED = '••••••••';

const concealments = new WeakMap<WeakKey, ConcealedValue>();

/**
 * What to put in a value of `ObjectTree` where a value may be secret. The row draws a mask with Reveal, as `SensitiveValue` does: the tree reads the value by `reveal` when the person presses it, and keeps it out of its rows, its names,
 * its search and what it copies.
 */
export function concealedValue(secret: ConcealedValue): Readonly<Record<string, never>> {
  const held = Object.freeze({});
  concealments.set(held, secret);
  return held;
}

/**
 * How much of a value the tree reads. Past a budget, what is left is a `more` entry: `[not shown: N more]` in a group it was reading, `[not shown]` in a group it
 * did not read (once a budget is spent, nothing more is read, not even to count). A string past the text budget is kept to its start and says how much it lost.
 */
export type ObjectTreeBudgets = {
  /** The most members read (each is one entry). */
  readonly nodes: number;
  /** The most levels below the top. A group at the last level is shown, and not read. */
  readonly depth: number;
  /** The most characters (UTF-16 code units) of names and leaf texts kept, all together. */
  readonly text: number;
};

/** The budgets of `ObjectTree`: 50,000 entries, 64 levels and 2,097,152 characters (4 MiB) of text. */
export const OBJECT_TREE_BUDGETS: ObjectTreeBudgets = Object.freeze({
  nodes: 50_000,
  depth: 64,
  text: 2_097_152,
});

/** The most characters of a value a row draws. The rest is `…`: the whole value is what copy gives. */
export const CLIP_AT = 160;

/** The most characters of a name (a member name, or the list keys of a table row) a row draws. */
export const KEY_AT = 120;

/** The most matches marked in one text of a row. */
export const MAX_MARKS = 16;

/** The most columns a list-keyed array draws; its other members open under the row. */
export const MAX_COLUMNS = 6;

/** The elements of a list-keyed array whose members choose its columns. */
export const TABLE_SCAN = 100;

/** The elements of a typed array its text lists. */
export const TYPED_AT = 100;

/** The mark that says a text was cut. */
export const CLIP_MARK = '…';

/** The characters of a text a row looks at for each character it draws: what bounds the work of a line, whatever the text. */
const SCAN = 4;

/**
 * One thing the tree can draw: a member of an object, an element of an array, a leaf that marks what was not read. Made once, by `admit`, and kept until the
 * value changes, so a row that is drawn again gets the same entry and a memoised row can tell nothing changed.
 */
export type ObjectEntry = {
  /** Unique in the snapshot: its place in `Snapshot.entries`. */
  readonly id: string;
  readonly parent: ObjectEntry | undefined;
  /** The member name or array index under the parent. `undefined` for the top and for a `more` mark. */
  readonly segment: string | number | undefined;
  readonly kind: ObjectKind;
  /** A leaf's text: the whole string (or its start, past the text budget), or the stated text of any other kind. Empty for a group. */
  readonly text: string;
  /** A group's entries in the value's order, ending with a `more` mark when some are not shown. */
  readonly kids: readonly ObjectEntry[] | undefined;
  /** A group: the members it holds, shown or not (an array: its length); `undefined` for a group the tree did not read. */
  readonly size: number | undefined;
  /** A `more` mark: the members it stands for (0: not counted). A string: the characters past the text budget. An `omitted` leaf: its characters. */
  readonly omitted: number;
  /** A `concealed` leaf: how its value is read. */
  readonly secret?: ConcealedValue | undefined;
};

/** A value as the tree holds it: the entry at the top, and every entry in the order it was read (an entry's `id` is its place here). */
export type Snapshot = { readonly top: ObjectEntry; readonly entries: readonly ObjectEntry[] };

export type ObjectRow = TreeRow<ObjectEntry>;

type Draft = {
  id: string;
  parent: Draft | undefined;
  segment: string | number | undefined;
  kind: ObjectKind;
  text: string;
  kids: Draft[] | undefined;
  size: number | undefined;
  omitted: number;
  secret: ConcealedValue | undefined;
};

/** The members of a group of the caller's, listed once for each object however many places hold it: names, or an array's present indices and its length. */
type Listing = {
  readonly keys: ReadonlyArray<string | number>;
  readonly length: number | undefined;
};

/** An object of the caller's: read only through `Reflect` and the built-ins below. */
type Source = Readonly<Record<PropertyKey, unknown>>;

type Read = {
  readonly kind: ObjectKind;
  readonly text: string;
  readonly source?: Source;
  readonly secret?: ConcealedValue;
};

const CIRCULAR: Read = { kind: 'circular', text: '[circular]' };
const ACCESSOR: Read = { kind: 'accessor', text: '[accessor]' };
const UNREADABLE: Read = { kind: 'unreadable', text: '[unreadable]' };
// A concealed value is a mark too: a spent text budget does not turn its mask into another kind.
const MARKS: Partial<Record<ObjectKind, true>> = {
  circular: true,
  accessor: true,
  unreadable: true,
  more: true,
  concealed: true,
};

// The built-ins admission calls, taken when the module loads: a value cannot replace them for itself.
const TYPED_PROTOTYPE = Reflect.getPrototypeOf(Uint8Array.prototype) ?? Uint8Array.prototype;
const typedLength = Reflect.getOwnPropertyDescriptor(TYPED_PROTOTYPE, 'length')?.get as
  | ((this: unknown) => number)
  | undefined;
const typedName = Reflect.getOwnPropertyDescriptor(TYPED_PROTOTYPE, Symbol.toStringTag)?.get as
  | ((this: unknown) => string)
  | undefined;
const dateTime = Date.prototype.getTime;
const dateIso = Date.prototype.toISOString;
/** One past the largest array index. */
const INDEX_END = 4_294_967_295;

/** Whether an entry holds entries: an object or an array. */
export function isGroup(entry: ObjectEntry): boolean {
  return entry.kind === 'object' || entry.kind === 'array';
}

function numberText(value: number): string {
  return Object.is(value, -0) ? '-0' : String(value);
}

/** A data property's value, or `undefined` for an accessor. The descriptor is the engine's own object, so reading it runs no code of the value. */
function dataOf(descriptor: PropertyDescriptor): { readonly value: unknown } | undefined {
  return Object.hasOwn(descriptor, 'value') ? { value: descriptor.value as unknown } : undefined;
}

function functionText(fn: Source): string {
  const name = Reflect.getOwnPropertyDescriptor(fn, 'name');
  const data = name === undefined ? undefined : dataOf(name);
  return `ƒ ${typeof data?.value === 'string' ? data.value : ''}()`;
}

function typedText(view: Source): string | undefined {
  if (typedLength === undefined || typedName === undefined) {
    return undefined;
  }

  let length: number;
  try {
    length = Reflect.apply(typedLength, view, []);
  } catch {
    // A DataView: no elements, drawn as an object.
    return undefined;
  }

  const name = Reflect.apply(typedName, view, []);
  const shown = Math.min(length, TYPED_AT);
  const parts: string[] = [];
  for (let index = 0; index < shown; index += 1) {
    // An element of a typed array is its data: reading it runs no code.
    const element: unknown = Reflect.get(view, index);
    parts.push(typeof element === 'number' ? numberText(element) : `${String(element)}n`);
  }

  if (length > shown) {
    parts.push(`${CLIP_MARK} ${String(length - shown)} more`);
  }

  return `${name}(${String(length)}) [${parts.join(', ')}]`;
}

/** A date's text, by the built-in's own brand check (no prototype chain is walked), or `undefined` for an object that is no date. */
function dateText(date: Source): string | undefined {
  try {
    const time = Reflect.apply(dateTime, date, []);
    return Number.isNaN(time) ? 'Invalid Date' : Reflect.apply(dateIso, date, []);
  } catch {
    return undefined;
  }
}

/** What a value is, read without running its code (a Proxy runs its traps). Throws what a trap throws. */
function readOf(value: unknown): Read {
  const secret = typeof value === 'object' && value !== null ? concealments.get(value) : undefined;
  if (secret !== undefined) {
    return { kind: 'concealed', text: CONCEALED, secret };
  }

  switch (typeof value) {
    case 'string':
      return { kind: 'string', text: value };
    case 'number':
      return { kind: 'number', text: numberText(value) };
    case 'boolean':
      return { kind: 'boolean', text: value ? 'true' : 'false' };
    case 'bigint':
      return { kind: 'bigint', text: `${value.toString()}n` };
    case 'undefined':
      return { kind: 'undefined', text: 'undefined' };
    case 'symbol':
      return { kind: 'symbol', text: String(value) };
    case 'function':
    case 'object':
      break;
  }

  if (value === null) {
    return { kind: 'null', text: 'null' };
  }

  // Every primitive returned above: what is left is an object or a function.
  const source = value as Source;
  if (typeof value === 'function') {
    return { kind: 'function', text: functionText(source) };
  }

  if (Array.isArray(source)) {
    return { kind: 'array', text: '', source };
  }

  // `ArrayBuffer.isView` and the typed array getters are brand checks: they read no member and walk no prototype chain. A date is told when its group is read.
  if (ArrayBuffer.isView(source)) {
    const text = typedText(source);
    if (text !== undefined) {
      return { kind: 'typed-array', text };
    }
  }

  return { kind: 'object', text: '', source };
}

/** An array's length, from its own data property. */
function lengthOf(array: Source): number {
  const descriptor = Reflect.getOwnPropertyDescriptor(array, 'length');
  const length = descriptor === undefined ? undefined : dataOf(descriptor)?.value;
  return typeof length === 'number' && Number.isSafeInteger(length) && length > 0 ? length : 0;
}

/** The members of a group: an object's own string names, an array's own indices (the elements it has, in order) and its length. Throws what a trap throws. */
function listingOf(source: Source, array: boolean): Listing {
  const own = Reflect.ownKeys(source);
  const keys: Array<string | number> = [];
  for (const key of own) {
    if (typeof key !== 'string') {
      continue;
    }

    if (!array) {
      keys.push(key);
      continue;
    }

    const index = Number(key);
    if (Number.isInteger(index) && index >= 0 && index < INDEX_END && String(index) === key) {
      keys.push(index);
    }
  }

  return { keys, length: array ? lengthOf(source) : undefined };
}

/** The end of the first `at` characters of a text, moved back one where it would cut a character in two. */
function cutAt(text: string, at: number): number {
  const last = text.charCodeAt(at - 1);
  return last >= 0xd8_00 && last <= 0xdb_ff ? at - 1 : at;
}

/**
 * Reads a value into the tree's own snapshot, level by level (no recursion), within the budgets. A group that holds a group above it is a `circular` leaf there;
 * a getter is an `accessor` leaf and never runs; a member whose read throws (a Proxy trap) is `unreadable`; an array's holes are not entries. The budget is asked
 * before a group is listed, and an object held in many places is listed once. Past a budget, a group that has members left gets a `more` entry.
 */
export function admit(value: unknown, budgets: ObjectTreeBudgets = OBJECT_TREE_BUDGETS): Snapshot {
  const entries: Draft[] = [];
  const sources = new Map<Draft, Source>();
  const listings = new Map<Source, Listing>();
  const queue: Array<{ readonly entry: Draft; readonly source: Source; readonly depth: number }> =
    [];
  let reads = 0;
  let text = 0;

  /** A leaf's text within the text budget: a string keeps its start, any other leaf is whole or an `omitted` mark. */
  const leaf = (
    read: Read,
  ): { readonly kind: ObjectKind; readonly text: string; readonly omitted: number } => {
    const room = Math.max(0, budgets.text - text);
    if (read.text.length <= room) {
      text += read.text.length;
      return { kind: read.kind, text: read.text, omitted: 0 };
    }

    if (read.kind !== 'string') {
      return {
        kind: 'omitted',
        text: `[not shown: ${String(read.text.length)} characters]`,
        omitted: read.text.length,
      };
    }

    const end = room === 0 ? 0 : cutAt(read.text, room);
    text += end;
    return { kind: 'string', text: read.text.slice(0, end), omitted: read.text.length - end };
  };

  const make = (
    parent: Draft | undefined,
    segment: string | number | undefined,
    read: Read,
  ): Draft => {
    const kept =
      read.source === undefined && MARKS[read.kind] !== true
        ? leaf(read)
        : { kind: read.kind, text: read.text, omitted: 0 };
    const entry: Draft = {
      id: String(entries.length),
      parent,
      segment,
      kind: kept.kind,
      text: kept.text,
      kids: read.source === undefined ? undefined : [],
      size: 0,
      omitted: kept.omitted,
      secret: read.secret,
    };
    entries.push(entry);
    parent?.kids?.push(entry);
    return entry;
  };

  const add = (
    parent: Draft | undefined,
    segment: string | number | undefined,
    raw: unknown,
    depth: number,
  ): Draft => {
    let read: Read;
    try {
      read = readOf(raw);
    } catch {
      read = UNREADABLE;
    }

    const { source } = read;
    if (source !== undefined) {
      for (let above = parent; above !== undefined; above = above.parent) {
        if (sources.get(above) === source) {
          return make(parent, segment, CIRCULAR);
        }
      }
    }

    const entry = make(parent, segment, read);
    if (source !== undefined) {
      sources.set(entry, source);
      queue.push({ entry, source, depth });
    }

    return entry;
  };

  /** Reads one member. A member that is not enumerable (or no longer there) makes no entry. */
  const member = (parent: Draft, source: Source, key: string | number, depth: number): void => {
    let descriptor: PropertyDescriptor | undefined;
    try {
      descriptor = Reflect.getOwnPropertyDescriptor(source, key);
    } catch {
      make(parent, key, UNREADABLE);
      return;
    }

    if (descriptor?.enumerable !== true) {
      return;
    }

    const data = dataOf(descriptor);
    if (data === undefined) {
      make(parent, key, ACCESSOR);
    } else {
      add(parent, key, data.value, depth);
    }
  };

  const more = (group: Draft, rest: number): void => {
    const mark = make(group, undefined, {
      kind: 'more',
      text: rest === 0 ? '[not shown]' : `[not shown: ${String(rest)} more]`,
    });
    mark.omitted = rest;
  };

  /** A group read as a leaf: a date, or unreadable. */
  const turn = (group: Draft, read: Read): void => {
    const kept =
      MARKS[read.kind] === true ? { kind: read.kind, text: read.text, omitted: 0 } : leaf(read);
    group.kind = kept.kind;
    group.text = kept.text;
    group.omitted = kept.omitted;
    group.kids = undefined;
  };

  const open = (group: Draft, source: Source, depth: number): void => {
    // A spent budget stops all reading: the group is not listed, not even to count its members.
    if (depth >= budgets.depth || reads >= budgets.nodes) {
      group.size = undefined;
      more(group, 0);
      return;
    }

    let listing = listings.get(source);
    try {
      listing ??= listingOf(source, group.kind === 'array');
    } catch {
      turn(group, UNREADABLE);
      return;
    }

    listings.set(source, listing);
    const { keys } = listing;
    if (group.kind === 'object' && keys.length === 0) {
      const date = dateText(source);
      if (date !== undefined) {
        turn(group, { kind: 'date', text: date });
        return;
      }
    }

    let at = 0;
    for (; at < keys.length && reads < budgets.nodes; at += 1) {
      const key = keys[at] ?? '';
      if (typeof key === 'string') {
        if (key.length > budgets.text - text) {
          break;
        }

        text += key.length;
      }

      reads += 1;
      member(group, source, key, depth + 1);
    }

    group.size = listing.length ?? keys.length;
    if (at < keys.length) {
      more(group, keys.length - at);
    }
  };

  const top = add(undefined, undefined, value, 0);
  // The queue grows as groups are read: level by level, with no recursion.
  for (const item of queue) {
    open(item.entry, item.source, item.depth);
  }

  return { top, entries };
}

/** One segment of a JSON Pointer (RFC 6901): `~` and `/` are escaped. */
export function pointerSegment(segment: string | number): string {
  return String(segment).replaceAll('~', '~0').replaceAll('/', '~1');
}

/** The JSON Pointer of a path: empty for the whole value, the notation field errors and patches name a place in. */
export function pointerOf(path: ObjectPath): string {
  return path.map((segment) => `/${pointerSegment(segment)}`).join('');
}

/** The path of an entry, made from its parents when it is asked for. A `more` mark has its group's path. */
export function pathOf(entry: ObjectEntry): ObjectPath {
  const path: Array<string | number> = [];
  for (let at: ObjectEntry | undefined = entry; at !== undefined; at = at.parent) {
    if (at.segment !== undefined) {
      path.push(at.segment);
    }
  }

  return path.reverse();
}

/** A text cut to `at` characters, with the mark where it was cut; never between the two halves of a character. */
export function clipText(text: string, at: number = CLIP_AT): string {
  return text.length <= at ? text : `${text.slice(0, cutAt(text, at))}${CLIP_MARK}`;
}

const isBreak = (code: number): boolean =>
  code === 0x0a || code === 0x0d || code === 0x20_28 || code === 0x20_29;
const isSpace = (code: number): boolean =>
  code === 0x20 || (code >= 0x09 && code <= 0x0d) || code === 0x20_28 || code === 0x20_29;

/** How a character that would not be seen, or that would reorder the text around it, is drawn: a tab as `\t`, the rest as `\uXXXX`. */
function escapeOf(code: number): string | undefined {
  if (code === 0x09) {
    return String.raw`\t`;
  }

  const hidden =
    code < 0x20 ||
    (code >= 0x7f && code <= 0x9f) ||
    code === 0x06_1c ||
    code === 0x20_0e ||
    code === 0x20_0f ||
    (code >= 0x20_2a && code <= 0x20_2e) ||
    (code >= 0x20_66 && code <= 0x20_69);
  return hidden ? `\\u${code.toString(16).toUpperCase().padStart(4, '0')}` : undefined;
}

/**
 * A text as one line of at most `at` characters: a run of white space that holds a line break is ` ↵ `, a control or bidi formatting character is its escape,
 * and the line is cut with the mark (`cut`). It looks at no more than `at * 4` characters of the text, so its work does not grow with the text.
 */
function lineOf(text: string, at: number): { readonly line: string; readonly cut: boolean } {
  const limit = Math.min(text.length, at * SCAN);
  let line = '';
  let index = 0;
  while (index < limit && line.length <= at) {
    const code = text.charCodeAt(index);
    if (isSpace(code)) {
      let end = index;
      let broken = false;
      while (end < limit && isSpace(text.charCodeAt(end))) {
        broken ||= isBreak(text.charCodeAt(end));
        end += 1;
      }

      if (broken) {
        line += ' ↵ ';
      } else {
        for (let scan = index; scan < end && line.length <= at; scan += 1) {
          line += escapeOf(text.charCodeAt(scan)) ?? text.charAt(scan);
        }
      }

      index = end;
      continue;
    }

    line += escapeOf(code) ?? text.charAt(index);
    index += 1;
  }

  const cut = index < text.length || line.length > at;
  return {
    line: cut ? `${line.slice(0, cutAt(line, Math.min(at, line.length)))}${CLIP_MARK}` : line,
    cut,
  };
}

/** A text as one line of at most `at` characters (see `lineOf`). */
export function lineText(text: string, at: number = CLIP_AT): string {
  return lineOf(text, at).line;
}

/**
 * What a leaf says on its row (`line`: one line, cut when long) and whether that is less than all of it (`cut`), so that its tip says more. An empty string is
 * drawn as `""`, so that it is not mistaken for an absent value.
 */
export function leafLine(entry: ObjectEntry): { readonly line: string; readonly cut: boolean } {
  if (entry.kind === 'string' && entry.text === '' && entry.omitted === 0) {
    return { line: '""', cut: false };
  }

  const { line, cut } = lineOf(entry.text, CLIP_AT);
  return entry.kind === 'string' && entry.omitted > 0 && !cut
    ? { line: `${line}${CLIP_MARK}`, cut: true }
    : { line, cut };
}

/** What a group says on its row, in place of a value: how many it holds. */
export function summaryText(entry: ObjectEntry): string {
  const { size } = entry;
  if (size === undefined) {
    return 'not read';
  }

  return entry.kind === 'array'
    ? `${String(size)} ${size === 1 ? 'item' : 'items'}`
    : `${String(size)} ${size === 1 ? 'field' : 'fields'}`;
}

const SHORT_ESCAPES: Readonly<Record<number, string>> = {
  0x08: String.raw`\b`,
  0x09: String.raw`\t`,
  0x0a: String.raw`\n`,
  0x0c: String.raw`\f`,
  0x0d: String.raw`\r`,
  0x22: String.raw`\"`,
  0x5c: '\\\\',
};

/** A text as a JSON string, written by the tree (no `JSON.stringify` of anything the caller made). A lone half of a character is escaped. */
export function jsonString(text: string): string {
  let out = '"';
  let from = 0;
  for (let index = 0; index < text.length; index += 1) {
    const code = text.charCodeAt(index);
    let escape: string | undefined;
    if (code < 0x20 || code === 0x22 || code === 0x5c) {
      escape = SHORT_ESCAPES[code] ?? `\\u${code.toString(16).padStart(4, '0')}`;
    } else if (code >= 0xd8_00 && code <= 0xdf_ff) {
      const next = text.charCodeAt(index + 1);
      if (code <= 0xdb_ff && next >= 0xdc_00 && next <= 0xdf_ff) {
        index += 1;
        continue;
      }

      escape = `\\u${code.toString(16)}`;
    }

    if (escape !== undefined) {
      out += `${text.slice(from, index)}${escape}`;
      from = index + 1;
    }
  }

  return `${out}${text.slice(from)}"`;
}

/** The whole text of a leaf, as copy gives it: a string past the text budget says how much it lost. */
function wholeText(entry: ObjectEntry): string {
  return entry.kind === 'string' && entry.omitted > 0
    ? `${entry.text}${CLIP_MARK}[not shown: ${String(entry.omitted)} more characters]`
    : entry.text;
}

function jsonLeaf(entry: ObjectEntry): string {
  if (
    entry.kind === 'null' ||
    entry.kind === 'boolean' ||
    (entry.kind === 'number' && Number.isFinite(Number(entry.text)))
  ) {
    return entry.text;
  }

  return jsonString(wholeText(entry));
}

/** Whether what `valueText` writes of an entry has concealed values left as their mask: the whole of it, or some. */
export function hiddenIn(entry: ObjectEntry): 'all' | 'some' | undefined {
  if (entry.kind === 'concealed') {
    return 'all';
  }

  const stack = [...(entry.kids ?? [])];
  for (let kid = stack.pop(); kid !== undefined; kid = stack.pop()) {
    if (kid.kind === 'concealed') {
      return 'some';
    }

    for (const under of kid.kids ?? []) {
      stack.push(under);
    }
  }

  return undefined;
}

/**
 * What copying an entry gives, written from the snapshot: a leaf is its text (a string is itself, not quoted); a group is indented JSON, in which a leaf JSON
 * cannot hold (`bigint`, `NaN`, `Infinity`, `undefined`, a date, a typed array, a function, a symbol, a mark) is a JSON string of its text, an array holds the
 * elements it has (no holes), and a `more` mark is the member `"…"`.
 */
export function valueText(entry: ObjectEntry): string {
  if (!isGroup(entry)) {
    return wholeText(entry);
  }

  const out: string[] = [];
  const stack: Array<{ readonly entry: ObjectEntry; at: number }> = [];
  const start = (group: ObjectEntry) => {
    const array = group.kind === 'array';
    if ((group.kids?.length ?? 0) === 0) {
      out.push(array ? '[]' : '{}');
      return;
    }

    out.push(array ? '[' : '{');
    stack.push({ entry: group, at: 0 });
  };

  start(entry);
  for (let frame = stack.at(-1); frame !== undefined; frame = stack.at(-1)) {
    const kids = frame.entry.kids ?? [];
    const kid = kids[frame.at];
    if (kid === undefined) {
      stack.pop();
      out.push(`\n${'  '.repeat(stack.length)}${frame.entry.kind === 'array' ? ']' : '}'}`);
      continue;
    }

    out.push(`${frame.at > 0 ? ',' : ''}\n${'  '.repeat(stack.length)}`);
    frame.at += 1;
    if (frame.entry.kind === 'object') {
      out.push(`${jsonString(typeof kid.segment === 'string' ? kid.segment : CLIP_MARK)}: `);
    }

    if (isGroup(kid)) {
      start(kid);
    } else {
      out.push(jsonLeaf(kid));
    }
  }

  return out.join('');
}

/** The type words a row shows: the model's, else none. */
export function typeText(field: ObjectField | undefined): string | undefined {
  const type = field?.type;
  const words = type === undefined ? '' : typeof type === 'string' ? type : type.join(' | ');
  const parts = [words, field?.enum === undefined ? '' : 'enum'].filter((part) => part !== '');
  return parts.length === 0 ? undefined : parts.join(' ');
}

/** The tip of a field: what it is for, and the values it may have. */
export function tipText(field: ObjectField | undefined): string | undefined {
  if (field === undefined) {
    return undefined;
  }

  const choices =
    field.enum === undefined
      ? undefined
      : `One of: ${field.enum.slice(0, 12).map(String).join(', ')}${field.enum.length > 12 ? `, ${CLIP_MARK}` : ''}`;
  const lines = [
    field.description === undefined ? undefined : clipText(field.description, 600),
    choices,
  ].filter((line) => line !== undefined);
  return lines.length === 0 ? undefined : lines.join('\n');
}

export type Describe = ((path: ObjectPath) => ObjectField | undefined) | undefined;

/**
 * What the tree knows of a snapshot beyond its data: the field model and the label. What it works out from them (a field, a table's columns, a row's name) is
 * worked out the first time a row needs it and kept for the entry, so a closed group costs nothing.
 */
export type View = {
  readonly describe: Describe;
  readonly label: string;
  readonly fields: WeakMap<ObjectEntry, { readonly field: ObjectField | undefined }>;
  readonly columns: WeakMap<ObjectEntry, { readonly columns: readonly string[] | undefined }>;
  readonly cells: WeakMap<ObjectEntry, ReadonlyArray<ObjectEntry | undefined>>;
  readonly rest: WeakMap<ObjectEntry, readonly ObjectEntry[]>;
  readonly labels: WeakMap<ObjectEntry, string>;
  /** The words the caller says a member by. */
  readonly words: ((path: ObjectPath) => string | undefined) | undefined;
};

export function viewOf(describe: Describe, label: string, words?: View['words']): View {
  return {
    describe,
    label,
    words,
    fields: new WeakMap(),
    columns: new WeakMap(),
    cells: new WeakMap(),
    rest: new WeakMap(),
    labels: new WeakMap(),
  };
}

/** What the field model says of an entry's path, asked once. A `more` mark has no field. */
export function fieldOf(view: View, entry: ObjectEntry): ObjectField | undefined {
  if (view.describe === undefined || entry.kind === 'more') {
    return undefined;
  }

  let known = view.fields.get(entry);
  if (known === undefined) {
    known = { field: view.describe(pathOf(entry)) };
    view.fields.set(entry, known);
  }

  return known.field;
}

const NO_ENTRIES: readonly ObjectEntry[] = [];

/** The member of an object entry with a name: its own member, never one it inherits. */
function memberOf(entry: ObjectEntry, name: string): ObjectEntry | undefined {
  return entry.kids?.find((kid) => kid.segment === name);
}

/**
 * The columns of an array whose field has list keys, or `undefined` for an array that is not a table: it has elements and the first `TABLE_SCAN` of them are all
 * objects. The list keys come first, then every other member of those elements that is no group wherever it is present, in the order they are first met, up to
 * `MAX_COLUMNS`. Worked out when the array's rows are first drawn, and kept.
 */
export function columnsOf(view: View, entry: ObjectEntry): readonly string[] | undefined {
  if (entry.kind !== 'array') {
    return undefined;
  }

  const known = view.columns.get(entry);
  if (known !== undefined) {
    return known.columns;
  }

  let columns: readonly string[] | undefined;
  const listKeys = fieldOf(view, entry)?.listKeys ?? [];
  const elements = (entry.kids ?? NO_ENTRIES)
    .filter((kid) => kid.kind !== 'more')
    .slice(0, TABLE_SCAN);
  if (
    listKeys.length > 0 &&
    elements.length > 0 &&
    elements.every((element) => element.kind === 'object')
  ) {
    const seen = new Map<string, boolean>();
    for (const element of elements) {
      for (const kid of element.kids ?? NO_ENTRIES) {
        if (
          typeof kid.segment === 'string' &&
          (seen.has(kid.segment) || seen.size < MAX_COLUMNS * 8)
        ) {
          seen.set(kid.segment, (seen.get(kid.segment) ?? true) && !isGroup(kid));
        }
      }
    }

    const first = listKeys.filter((name) => seen.get(name) === true);
    const rest = [...seen]
      .filter(([name, scalar]) => scalar && !first.includes(name))
      .map(([name]) => name);
    const all = [...first, ...rest].slice(0, MAX_COLUMNS);
    columns = all.length === 0 ? undefined : all;
  }

  view.columns.set(entry, { columns });
  return columns;
}

/** The table an element is a row of: its array's columns. */
function tableOf(view: View, entry: ObjectEntry): readonly string[] | undefined {
  return typeof entry.segment === 'number' && entry.kind === 'object' && entry.parent !== undefined
    ? columnsOf(view, entry.parent)
    : undefined;
}

/** A table row's cells: its own member for each column, `undefined` where it has none (an absent cell, apart from a member whose value is `undefined`). */
export function cellsOf(
  view: View,
  entry: ObjectEntry,
): ReadonlyArray<ObjectEntry | undefined> | undefined {
  const columns = tableOf(view, entry);
  if (columns === undefined) {
    return undefined;
  }

  let cells = view.cells.get(entry);
  if (cells === undefined) {
    cells = columns.map((column) => memberOf(entry, column));
    view.cells.set(entry, cells);
  }

  return cells;
}

/**
 * The entries under an entry that are rows of their own: a table row's members that are not cells. A member that holds a group is a row of its own even in a
 * column (the columns are chosen from the first elements, and a later one may differ), so that everything under it can be reached.
 */
export function kidsOf(view: View, entry: ObjectEntry): readonly ObjectEntry[] {
  const kids = entry.kids ?? NO_ENTRIES;
  const columns = tableOf(view, entry);
  if (columns === undefined) {
    return kids;
  }

  let rest = view.rest.get(entry);
  if (rest === undefined) {
    rest = kids.filter(
      (kid) => typeof kid.segment !== 'string' || !columns.includes(kid.segment) || isGroup(kid),
    );
    view.rest.set(entry, rest);
  }

  return rest;
}

/** Whether the entry holds any row to open. */
export function hasKids(view: View, entry: ObjectEntry): boolean {
  return isGroup(entry) && kidsOf(view, entry).length > 0;
}

/** The words of a row's name: the label for the top, the member name, `[n]` for an element, the list keys' values for a table row, nothing for a `more` mark. One line, cut at `KEY_AT`. */
export function labelOf(view: View, entry: ObjectEntry): string {
  let label = view.labels.get(entry);
  if (label !== undefined) {
    return label;
  }

  if (entry.parent === undefined) {
    label = lineText(view.label, KEY_AT);
  } else if (typeof entry.segment === 'string') {
    label = lineText(view.words?.(pathOf(entry)) ?? entry.segment, KEY_AT);
  } else if (typeof entry.segment === 'number') {
    const listed =
      tableOf(view, entry) === undefined
        ? []
        : (fieldOf(view, entry.parent)?.listKeys ?? [])
            .map((name) => memberOf(entry, name))
            .filter((kid): kid is ObjectEntry => kid !== undefined && !isGroup(kid));
    label =
      listed.length === 0
        ? `[${String(entry.segment)}]`
        : lineText(listed.map((kid) => lineText(kid.text, KEY_AT)).join(', '), KEY_AT);
  } else {
    label = '';
  }

  view.labels.set(entry, label);
  return label;
}

/**
 * The entries at the top of the tree: the members of an object, the elements of an array. A value that is no group, or an empty one, is one entry. An array
 * that is a table at the top is one entry, named by the label, with its rows under it, so that its column names have a row to stand on.
 */
export function rootsOf(snapshot: Snapshot, view: View): readonly ObjectEntry[] {
  const { top } = snapshot;
  if (columnsOf(view, top) !== undefined) {
    return [top];
  }

  return isGroup(top) && (top.kids?.length ?? 0) > 0 ? (top.kids ?? NO_ENTRIES) : [top];
}

/** What a search found: the entries to draw (the hits and the groups above them), the groups to open (those above a hit), the groups whose every entry is drawn (a group whose own name hit), and how many hit. */
export type Found = {
  readonly shown: ReadonlySet<string>;
  readonly opened: ReadonlySet<string>;
  readonly whole: ReadonlySet<string>;
  readonly hits: number;
};

const NOTHING: ReadonlySet<string> = new Set();

/**
 * The hits of a query in a snapshot: a member name, or the whole text of a leaf (a cell of a table row is a member, so a column's name and a cell's value hit).
 * One pass over the entries admission made, asking the matcher at most twice for each: bounded by the node budget, whatever the value was.
 */
export function searchOf(snapshot: Snapshot, matcher: Matcher, view?: View): Found {
  const shown = new Set<string>();
  const opened = new Set<string>();
  const whole = new Set<string>();
  let hits = 0;
  for (const entry of snapshot.entries) {
    const group = isGroup(entry);
    const self =
      (typeof entry.segment === 'string' && matcher.test(entry.segment)) ||
      (view?.words !== undefined &&
        entry.parent !== undefined &&
        matcher.test(labelOf(view, entry))) ||
      (!group && matcher.test(entry.text));
    if (!self) {
      continue;
    }

    hits += 1;
    shown.add(entry.id);
    if (group && (entry.kids?.length ?? 0) > 0) {
      whole.add(entry.id);
    }

    for (let above = entry.parent; above !== undefined; above = above.parent) {
      opened.add(above.id);
      if (shown.has(above.id)) {
        break;
      }

      shown.add(above.id);
    }
  }

  return { shown, opened, whole, hits };
}

/**
 * The rows on screen: every entry at the top, and the entries of each open group. With a search, only the entries it found and the groups above them, and all
 * of a group whose own name hit once it is open. One pass over what is visible.
 */
export function flattenRows(
  roots: readonly ObjectEntry[],
  open: ReadonlySet<string>,
  view: View,
  found?: Found,
): ObjectRow[] {
  const out: ObjectRow[] = [];
  const walk = (
    siblings: readonly ObjectEntry[],
    level: number,
    parent: string | undefined,
    entire: boolean,
  ): void => {
    const drawn =
      found === undefined || entire
        ? siblings
        : siblings.filter((sibling) => found.shown.has(sibling.id));
    for (let index = 0; index < drawn.length; index += 1) {
      const entry = drawn[index];
      if (entry === undefined) {
        continue;
      }

      const whole = entire || found?.whole.has(entry.id) === true;
      const expandable =
        hasKids(view, entry) &&
        (found === undefined ||
          whole ||
          kidsOf(view, entry).some((kid) => found.shown.has(kid.id)));
      const expanded = expandable && open.has(entry.id);
      out.push({
        node: entry,
        id: entry.id,
        level,
        parent,
        expandable,
        expanded,
        setSize: drawn.length,
        position: index + 1,
      });
      if (expanded) {
        walk(kidsOf(view, entry), level + 1, entry.id, whole);
      }
    }
  };

  walk(roots, 1, undefined, false);
  return out;
}

/** The groups that start open: every group down to `depth` levels from the top. */
export function openToDepth(
  roots: readonly ObjectEntry[],
  view: View,
  depth: number,
): ReadonlySet<string> {
  const open = new Set<string>();
  const walk = (siblings: readonly ObjectEntry[], level: number): void => {
    if (level > depth) {
      return;
    }

    for (const entry of siblings) {
      if (hasKids(view, entry)) {
        open.add(entry.id);
        walk(kidsOf(view, entry), level + 1);
      }
    }
  };

  walk(roots, 1);
  return open.size === 0 ? NOTHING : open;
}

/** The entry of a new snapshot at the path an entry of the old one had, or `undefined`. `index` keeps the members of each group looked through, by segment. */
function locate(
  id: string,
  from: Snapshot,
  to: Snapshot,
  index: Map<ObjectEntry, Map<string | number, ObjectEntry>>,
): ObjectEntry | undefined {
  const old = from.entries[Number(id)];
  if (old === undefined) {
    return undefined;
  }

  let at: ObjectEntry | undefined = to.top;
  for (const segment of pathOf(old)) {
    let members = index.get(at);
    if (members === undefined) {
      members = new Map();
      for (const kid of at.kids ?? NO_ENTRIES) {
        if (kid.segment !== undefined) {
          members.set(kid.segment, kid);
        }
      }

      index.set(at, members);
    }

    at = members.get(segment);
    if (at === undefined) {
      return undefined;
    }
  }

  return at.kind === old.kind ? at : undefined;
}

/** Entry ids of one snapshot moved to another by path: the groups that stay open, the row that keeps the Tab stop, when the value changes. */
export function carryIds(ids: Iterable<string>, from: Snapshot, to: Snapshot): ReadonlySet<string> {
  const index = new Map<ObjectEntry, Map<string | number, ObjectEntry>>();
  const out = new Set<string>();
  for (const id of ids) {
    const entry = locate(id, from, to, index);
    if (entry !== undefined) {
      out.add(entry.id);
    }
  }

  return out.size === 0 ? NOTHING : out;
}

const NO_RANGES: readonly MatchRange[] = Object.freeze([]);

/** A matcher that marks at most `MAX_MARKS` matches in a text: what a row draws of a search. */
export function markLimited(matcher: Matcher): Matcher {
  return {
    test: (text) => matcher.test(text),
    ranges: (text) => {
      const ranges = matcher.ranges(text);
      return ranges.length === 0 ? NO_RANGES : ranges.slice(0, MAX_MARKS);
    },
  };
}
