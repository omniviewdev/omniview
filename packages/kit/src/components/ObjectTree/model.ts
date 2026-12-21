// The object tree as plain functions over data: which entries a value has, which rows are on screen, what a row says and what a search finds.
// No React and no DOM: every rule is a unit test, and the renderer only draws the answers. Entries are made when a group is opened, never for
// a value nobody looked at, so a tree of ten thousand nodes costs what its open groups cost.
import type { TreeRow } from '../../tree';
import type { Matcher } from '../Highlight';

/** A value of the kind JSON holds: what an object tree draws. */
export type ObjectValue = null | boolean | number | string | readonly ObjectValue[] | { readonly [key: string]: ObjectValue };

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

/** What a person asked to copy: the path of a row (`path` is it as segments, `text` is it as a JSON Pointer) or its whole value (`text`, whatever the row shows of it). */
export type ObjectCopy = {
  readonly kind: 'path' | 'value';
  readonly text: string;
  readonly path: ObjectPath;
};

export type ObjectKind = 'null' | 'boolean' | 'number' | 'string' | 'object' | 'array';

/** The most characters of a value a row draws. The rest is `…`: the whole value is what copy gives. */
export const CLIP_AT = 160;

/** The most columns a list-keyed array draws; its other members open under the row. */
export const MAX_COLUMNS = 6;

/** The mark that says a text was cut. */
export const CLIP_MARK = '…';

export type Describe = ((path: ObjectPath) => ObjectField | undefined) | undefined;

type Context = { readonly describe: Describe };

/**
 * One thing the tree can draw: a member of an object, an element of an array, or (for a list-keyed array) a row of its table. Entries are made once, when their parent is opened, and kept
 * until the value changes, so a row that is drawn again gets the same entry and a memoised row can tell nothing changed.
 */
export type ObjectEntry = {
  /** The JSON Pointer of the path: unique in the tree, and the key of everything that is about one place (the open set, a field error, a menu). */
  readonly id: string;
  readonly path: ObjectPath;
  /** The words of the row: the member name, `[n]` for an element, the list keys' values for a table row. */
  readonly key: string;
  readonly value: ObjectValue;
  readonly kind: ObjectKind;
  readonly field: ObjectField | undefined;
  /** An array drawn as a table: the names of its members that are columns. */
  readonly columns: readonly string[] | undefined;
  /** A row of a table: its members that are columns, in the order of the columns, `undefined` where the member is absent. */
  readonly cells: ReadonlyArray<ObjectValue | undefined> | undefined;
  /** A row of a table: the names its cells hold, which are not its children. */
  readonly inCells: ReadonlySet<string> | undefined;
  readonly context: Context;
  /** The entries under this one, made on first use. */
  kids: readonly ObjectEntry[] | undefined;
};

export type ObjectRow = TreeRow<ObjectEntry>;

export function kindOf(value: ObjectValue): ObjectKind {
  if (value === null) {
    return 'null';
  }

  if (Array.isArray(value)) {
    return 'array';
  }

  return typeof value === 'object' ? 'object' : (typeof value as 'boolean' | 'number' | 'string');
}

const isGroup = (value: ObjectValue): value is readonly ObjectValue[] | Readonly<Record<string, ObjectValue>> => typeof value === 'object' && value !== null;
const isPlain = (value: ObjectValue | undefined): value is Readonly<Record<string, ObjectValue>> => typeof value === 'object' && value !== null && !Array.isArray(value);

/** One segment of a JSON Pointer (RFC 6901): `~` and `/` are escaped. */
export function pointerSegment(segment: string | number): string {
  return String(segment).replaceAll('~', '~0').replaceAll('/', '~1');
}

/** The JSON Pointer of a path: empty for the whole value, the notation field errors and patches name a place in. */
export function pointerOf(path: ObjectPath): string {
  return path.map((segment) => `/${pointerSegment(segment)}`).join('');
}

/** A text cut to `at` characters, with the mark where it was cut; never between the two halves of a character. */
export function clipText(text: string, at: number = CLIP_AT): string {
  if (text.length <= at) {
    return text;
  }

  const last = text.charCodeAt(at - 1);
  const end = last >= 0xd8_00 && last <= 0xdb_ff ? at - 1 : at;
  return `${text.slice(0, end)}${CLIP_MARK}`;
}

/** What a scalar says on its row: one line, cut when long. An empty string is drawn as `""`, so that it is not mistaken for an absent value. */
export function scalarText(value: null | boolean | number | string): string {
  if (typeof value === 'string') {
    return value === '' ? '""' : clipText(value.replaceAll(/\s*[\n\r]+\s*/g, ' ↵ '));
  }

  return String(value);
}

/** The words a scalar is searched by: the whole of it, not what its row shows. */
function searchText(value: null | boolean | number | string): string {
  return String(value);
}

/** What copying a value gives: the whole value. A string is itself, not quoted; a group is JSON, indented. */
export function valueText(value: ObjectValue): string {
  return typeof value === 'string' ? value : (JSON.stringify(value, null, 2) ?? 'null');
}

/** What a group says on its row, in place of a value: how many it holds. */
export function summaryText(value: ObjectValue): string {
  if (Array.isArray(value)) {
    return `${String(value.length)} ${value.length === 1 ? 'item' : 'items'}`;
  }

  const count = isPlain(value) ? Object.keys(value).length : 0;
  return `${String(count)} ${count === 1 ? 'field' : 'fields'}`;
}

/** The type words a row shows: the model's, else none. */
export function typeText(field: ObjectField | undefined): string | undefined {
  const type = field?.type;
  const words = type === undefined ? '' : (typeof type === 'string' ? type : type.join(' | '));
  const parts = [words, field?.enum === undefined ? '' : 'enum'].filter((part) => part !== '');
  return parts.length === 0 ? undefined : parts.join(' ');
}

/** The tip of a field: what it is for, and the values it may have. */
export function tipText(field: ObjectField | undefined): string | undefined {
  if (field === undefined) {
    return undefined;
  }

  const choices = field.enum === undefined ? undefined : `One of: ${field.enum.slice(0, 12).map(String).join(', ')}${field.enum.length > 12 ? `, ${CLIP_MARK}` : ''}`;
  const lines = [field.description === undefined ? undefined : clipText(field.description, 600), choices].filter((line) => line !== undefined);
  return lines.length === 0 ? undefined : lines.join('\n');
}

function entryAt(context: Context, path: ObjectPath, id: string, key: string, value: ObjectValue, cells?: Pick<ObjectEntry, 'cells' | 'inCells'>): ObjectEntry {
  const field = context.describe?.(path);
  return {
    id,
    path,
    key,
    value,
    kind: kindOf(value),
    field,
    columns: Array.isArray(value) ? columnsOf(value as readonly ObjectValue[], field?.listKeys) : undefined,
    cells: cells?.cells,
    inCells: cells?.inCells,
    context,
    kids: undefined,
  };
}

function entryOf(context: Context, parent: ObjectPath, parentId: string, segment: string | number, value: ObjectValue): ObjectEntry {
  return entryAt(context, [...parent, segment], `${parentId}/${pointerSegment(segment)}`, typeof segment === 'number' ? `[${String(segment)}]` : segment, value);
}

/**
 * The columns of an array of objects that has list keys, or `undefined` for an array that is not a table: every element is an object, and the array has at least one. The list keys come first, then every other member that
 * is a scalar wherever it is present, in the order they are first met, up to `MAX_COLUMNS`. Every other member opens under its row.
 */
export function columnsOf(elements: readonly ObjectValue[], listKeys: readonly string[] | undefined): readonly string[] | undefined {
  if (listKeys === undefined || listKeys.length === 0 || elements.length === 0 || !elements.every((element) => isPlain(element))) {
    return undefined;
  }

  const seen = new Map<string, boolean>();
  for (const element of elements) {
    if (isPlain(element)) {
      for (const [name, member] of Object.entries(element)) {
        seen.set(name, (seen.get(name) ?? true) && !isGroup(member));
      }
    }
  }

  const first = listKeys.filter((name) => seen.get(name) === true);
  const rest = [...seen].filter(([name, scalar]) => scalar && !first.includes(name)).map(([name]) => name);
  const columns = [...first, ...rest].slice(0, MAX_COLUMNS);
  return columns.length === 0 ? undefined : columns;
}

function tableRow(context: Context, parent: ObjectEntry, index: number, element: ObjectValue): ObjectEntry {
  const members = isPlain(element) ? element : {};
  const columns = parent.columns ?? [];
  const name = (parent.field?.listKeys ?? []).map((key) => members[key]).filter((part) => part !== undefined && !isGroup(part)).map((part) => searchText(part as null | boolean | number | string)).join(', ');
  return entryAt(context, [...parent.path, index], `${parent.id}/${String(index)}`, name === '' ? `[${String(index)}]` : name, element, {
    cells: columns.map((column) => members[column]),
    inCells: new Set(columns),
  });
}

/** The entries under an entry, in the order of the value. Made on first use and kept. */
export function kidsOf(entry: ObjectEntry): readonly ObjectEntry[] {
  if (entry.kids !== undefined) {
    return entry.kids;
  }

  const { context, value } = entry;
  let kids: ObjectEntry[] = [];
  if (Array.isArray(value)) {
    const elements = value as readonly ObjectValue[];
    kids = entry.columns === undefined
      ? elements.map((element, index) => entryOf(context, entry.path, entry.id, index, element))
      : elements.map((element, index) => tableRow(context, entry, index, element));
  } else if (isPlain(value)) {
    for (const name of Object.keys(value)) {
      if (entry.inCells?.has(name) !== true) {
        kids.push(entryOf(context, entry.path, entry.id, name, value[name] as ObjectValue));
      }
    }
  }

  entry.kids = kids;
  return kids;
}

/** Whether the entry holds anything to open. Answered without making its entries. */
export function hasKids(entry: ObjectEntry): boolean {
  const { value } = entry;
  if (Array.isArray(value)) {
    return value.length > 0;
  }

  if (!isPlain(value)) {
    return false;
  }

  for (const name in value) {
    if (Object.hasOwn(value, name) && entry.inCells?.has(name) !== true) {
      return true;
    }
  }

  return false;
}

/**
 * The entries at the top of the tree: the members of an object, the elements of an array. A value that is no group is one entry. An array that is a table at the top is one entry, named `label`, with its rows under it,
 * so that its column names have a row to stand on.
 */
export function rootsOf(value: ObjectValue, describe: Describe, label: string): readonly ObjectEntry[] {
  const top = entryAt({ describe }, [], '', label, value);
  if (top.columns !== undefined) {
    return [top];
  }

  return isGroup(value) && hasKids(top) ? kidsOf(top) : [top];
}

/** What a search found: the entries to draw (the hits and the groups above them), the groups to open (those above a hit), the groups whose every entry is drawn (a group whose own name hit), and how many hit. */
export type Found = {
  readonly shown: ReadonlySet<string>;
  readonly opened: ReadonlySet<string>;
  readonly whole: ReadonlySet<string>;
  readonly hits: number;
};

const NOTHING: ReadonlySet<string> = new Set();

function selfMatches(entry: ObjectEntry, matcher: Matcher): boolean {
  if (matcher.test(entry.key)) {
    return true;
  }

  if (entry.cells !== undefined) {
    return entry.cells.some((cell) => cell !== undefined && !isGroup(cell) && matcher.test(searchText(cell)));
  }

  return !isGroup(entry.value) && matcher.test(searchText(entry.value));
}

/** The hits of a query among the entries and everything under them: a member name, a scalar's whole text, a cell of a table row. */
export function searchOf(roots: readonly ObjectEntry[], matcher: Matcher): Found {
  const shown = new Set<string>();
  const opened = new Set<string>();
  const whole = new Set<string>();
  let hits = 0;
  const walk = (entry: ObjectEntry): boolean => {
    const self = selfMatches(entry, matcher);
    let below = false;
    for (const kid of kidsOf(entry)) {
      below = walk(kid) || below;
    }

    if (self || below) {
      shown.add(entry.id);
    }

    if (below) {
      opened.add(entry.id);
    }

    if (self) {
      hits += 1;
      if (hasKids(entry)) {
        whole.add(entry.id);
      }
    }

    return self || below;
  };

  for (const root of roots) {
    walk(root);
  }

  return { shown, opened, whole, hits };
}

/**
 * The rows on screen: every entry at the top, and the entries of each open group. With a search, only the entries it found and the groups above them, and all of a group whose own name hit once it is open.
 * One pass over what is visible: an entry is made only when its group is opened.
 */
export function flattenRows(roots: readonly ObjectEntry[], open: ReadonlySet<string>, found?: Found): ObjectRow[] {
  const out: ObjectRow[] = [];
  const walk = (siblings: readonly ObjectEntry[], level: number, parent: string | undefined, entire: boolean): void => {
    const drawn = found === undefined || entire ? siblings : siblings.filter((sibling) => found.shown.has(sibling.id));
    for (let index = 0; index < drawn.length; index += 1) {
      const entry = drawn[index];
      if (entry === undefined) {
        continue;
      }

      const whole = entire || found?.whole.has(entry.id) === true;
      // Without a search, whether a group opens is known without making what is in it.
      const everything = found === undefined || whole;
      const expandable = hasKids(entry) && (everything || kidsOf(entry).some((kid) => found.shown.has(kid.id)));
      const expanded = expandable && open.has(entry.id);
      out.push({ node: entry, id: entry.id, level, parent, expandable, expanded, setSize: drawn.length, position: index + 1 });
      if (expanded) {
        walk(kidsOf(entry), level + 1, entry.id, whole);
      }
    }
  };

  walk(roots, 1, undefined, false);
  return out;
}

/** The groups that start open: every group down to `depth` levels from the top. */
export function openToDepth(roots: readonly ObjectEntry[], depth: number): ReadonlySet<string> {
  const open = new Set<string>();
  const walk = (siblings: readonly ObjectEntry[], level: number): void => {
    if (level > depth) {
      return;
    }

    for (const entry of siblings) {
      if (hasKids(entry)) {
        open.add(entry.id);
        walk(kidsOf(entry), level + 1);
      }
    }
  };

  walk(roots, 1);
  return open.size === 0 ? NOTHING : open;
}
