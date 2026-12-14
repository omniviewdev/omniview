import type { DataTableLayout } from '@omniviewdev/kit';
import { fitsUtf8, isPlainObject } from '../../shell/core/tabs/json';

// What the host keeps of the columns a person chose for each of their lists: ONE document for each plugin, under one key of the plugin's own saved data (`pluginData`, the runtime's compare-and-swap store), holding every
// list of that plugin by its scope. Shape: `{ version: 1, lists: { [scope]: { columns: [{ id, hidden?, width? }] } } }`. The position of a column in `columns` is its place in the order, `hidden: true` is a column the
// person took off, `width` is the width the person gave it in px (padding included, the unit of `DataTableColumn.width`). A column that is in the list is a column the person HAS SEEN: one the list does not name is
// new to them, and the table gives it the default its column declares. The shape is the one the composable views' `list` document will carry, so a move to it is a change of storage.
//
// What is read is not believed: the text is whatever an older build, a newer one or a person left, so a column that is not `{ id, hidden?, width? }` is dropped alone, never the list and never the document, and a document
// of another version is neither read nor written over (it is what a newer build left). What is written keeps every part this code does not own: the lists of other scopes are written back as they were read.

/** The key of the plugin's saved data that holds its lists' column choices. */
export const LAYOUT_KEY = 'host.table-layout.v1';

/** The document is at most this many bytes of UTF-8 as JSON: half of the 512 KiB the runtime's `pluginData` sends for a key, and far more than the lists of any plugin need, so a document near it is a fault and not a choice. */
export const LAYOUT_LIMIT = 256 * 1024;

const VERSION = 1;
/** A column id is the plugin's own word for a column (or the host's word for a key column); a longer text is not one. */
export const MAX_ID = 256;
/** The most columns one list keeps a choice for: the declared ones and the ones a person added, with room to spare. */
export const MAX_COLUMNS = 512;
/** The most characters a scope has: a resource type's visual key is at most 1,024 bytes. */
const MAX_SCOPE = 1100;
/** No table is wider than this for one column: a width over it is cut to it. */
const MAX_WIDTH = 8192;

export type StoredColumn = {
  readonly id: string;
  readonly hidden?: true | undefined;
  readonly width?: number | undefined;
};

export type StoredList = { readonly columns: readonly StoredColumn[] };

export type StoredDocument = {
  /** The lists that could be read, by scope. */
  readonly lists: ReadonlyMap<string, StoredList>;
  /** A newer build's document: nothing in it is read, and nothing may be written over it. */
  readonly foreign: boolean;
  /** How many columns, lists or whole documents were dropped as unreadable; 0 for a document that was read as written. */
  readonly dropped: number;
};

const NO_LISTS: ReadonlyMap<string, StoredList> = new Map();

/** A width the table can use: a positive whole number of px, cut at the widest column a table has. Anything else is no width. */
function widthOf(value: unknown): number | undefined {
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    return undefined;
  }

  const px = Math.round(value);
  return px > 0 ? Math.min(px, MAX_WIDTH) : undefined;
}

/** One list of columns as stored, with what is not a column dropped and a repeated id kept once (the first). `dropped` counts what was left out. */
function readList(value: unknown): { readonly list: StoredList | undefined; readonly dropped: number } {
  if (!isPlainObject(value) || !Array.isArray(value.columns)) {
    return { list: undefined, dropped: 1 };
  }

  const seen = new Set<string>();
  const columns: StoredColumn[] = [];
  let dropped = 0;
  for (const entry of value.columns as readonly unknown[]) {
    if (!isPlainObject(entry) || typeof entry.id !== 'string' || entry.id === '' || entry.id.length > MAX_ID || seen.has(entry.id) || columns.length >= MAX_COLUMNS) {
      dropped += 1;
      continue;
    }

    seen.add(entry.id);
    const width = widthOf(entry.width);
    columns.push({ id: entry.id, ...(entry.hidden === true ? { hidden: true as const } : {}), ...(width === undefined ? {} : { width }) });
  }

  return { list: columns.length === 0 ? undefined : { columns }, dropped };
}

/**
 * The lists a stored value holds. Nothing stored is no lists. A document of another version is `foreign`. Anything else that is not this document (a text, a list, a document with no version) holds no list, and the
 * first write replaces it: it is not what any build of this code wrote.
 */
export function readDocument(value: unknown): StoredDocument {
  if (value === undefined) {
    return { lists: NO_LISTS, foreign: false, dropped: 0 };
  }

  if (!isPlainObject(value) || !('version' in value)) {
    return { lists: NO_LISTS, foreign: false, dropped: 1 };
  }

  if (value.version !== VERSION) {
    return { lists: NO_LISTS, foreign: true, dropped: 0 };
  }

  if (!isPlainObject(value.lists)) {
    return { lists: NO_LISTS, foreign: false, dropped: value.lists === undefined ? 0 : 1 };
  }

  const lists = new Map<string, StoredList>();
  let dropped = 0;
  for (const [scope, stored] of Object.entries(value.lists)) {
    if (scope === '' || scope.length > MAX_SCOPE) {
      dropped += 1;
      continue;
    }

    const read = readList(stored);
    dropped += read.dropped;
    if (read.list !== undefined) {
      lists.set(scope, read.list);
    }
  }

  return { lists, foreign: false, dropped };
}

/** The layout the kit's table takes for what is stored: the order is the document's, and `hidden` and `widths` are left out when nothing is hidden or sized. `undefined` for a scope with no list. */
export function layoutOf(list: StoredList | undefined): DataTableLayout | undefined {
  if (list === undefined) {
    return undefined;
  }

  const order: string[] = [];
  const hidden: string[] = [];
  const widths: Record<string, number> = {};
  let sized = false;
  for (const { id, hidden: off, width } of list.columns) {
    order.push(id);
    if (off === true) {
      hidden.push(id);
    }

    if (width !== undefined) {
      widths[id] = width;
      sized = true;
    }
  }

  return { order, ...(hidden.length === 0 ? {} : { hidden }), ...(sized ? { widths } : {}) };
}

/**
 * What a layout of the kit's table is stored as. The order is the columns the person has seen, in their order; a column that is only hidden or only sized is seen as well and follows them. Anything that is not an id is dropped,
 * a width is made a positive whole number, and a layout that says nothing is no list (`undefined`), which takes the scope out of the document. A list may hold `MAX_COLUMNS` columns: the caller refuses what has more.
 */
export function listOf(layout: DataTableLayout): StoredList | undefined {
  const columns = new Map<string, { hidden: boolean; width: number | undefined }>();
  const place = (id: unknown): { hidden: boolean; width: number | undefined } | undefined => {
    if (typeof id !== 'string' || id === '' || id.length > MAX_ID) {
      return undefined;
    }

    let column = columns.get(id);
    if (column === undefined) {
      column = { hidden: false, width: undefined };
      columns.set(id, column);
    }

    return column;
  };

  for (const id of layout.order ?? []) {
    place(id);
  }

  for (const id of layout.hidden ?? []) {
    const column = place(id);
    if (column !== undefined) {
      column.hidden = true;
    }
  }

  for (const [id, width] of Object.entries(layout.widths ?? {})) {
    const column = place(id);
    if (column !== undefined) {
      column.width = widthOf(width);
    }
  }

  if (columns.size === 0) {
    return undefined;
  }

  return { columns: Array.from(columns, ([id, { hidden, width }]): StoredColumn => ({ id, ...(hidden ? { hidden: true as const } : {}), ...(width === undefined ? {} : { width }) })) };
}

/** Whether two lists say the same: the same columns in the same order, hidden alike and of the same width. */
export function sameList(a: StoredList | undefined, b: StoredList | undefined): boolean {
  if (a === b) {
    return true;
  }

  if (a === undefined || b === undefined) {
    return false;
  }

  if (a.columns.length !== b.columns.length) {
    return false;
  }

  return a.columns.every((column, index) => {
    const other = b.columns[index];
    return other?.id === column.id && (column.hidden === true) === (other.hidden === true) && column.width === other.width;
  });
}

/** The document to write: what was stored, with the lists of `changes` set (`null`: taken out), and `version` set. Every other member is written back as it was read, so a list this code could not read, or a member a later build added, is not lost to it. */
export function writeDocument(stored: unknown, changes: ReadonlyMap<string, StoredList | null>): Record<string, unknown> {
  const base = isPlainObject(stored) && stored.version === VERSION ? stored : {};
  const lists = new Map<string, unknown>(isPlainObject(base.lists) ? Object.entries(base.lists) : []);
  for (const [scope, list] of changes) {
    if (list === null) {
      lists.delete(scope);
    } else {
      lists.set(scope, { columns: list.columns });
    }
  }

  return { ...base, version: VERSION, lists: Object.fromEntries(lists) };
}

/** Whether the document is small enough to be written (`LAYOUT_LIMIT`), and every text in it is well-formed. */
export function fitsLimit(document: Record<string, unknown>): boolean {
  return fitsUtf8(JSON.stringify(document), LAYOUT_LIMIT);
}

/** Whether a scope is one a list can be filed under. */
export function isScope(scope: string): boolean {
  return scope !== '' && scope.length <= MAX_SCOPE;
}
