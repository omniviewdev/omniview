import type { DataTableLayout } from '@omniviewdev/kit';
import { cleanText } from '../../shell/core/fields/text';
import { fitsUtf8, isPlainObject } from '../../shell/core/tabs/json';

// What the host keeps of the arrangements a person chose: ONE document for the whole window, the host's settings category `layout` (`internal/settings/layout.go` guards its envelope; this file is the only code that reads or writes what is
// in it). Shape: `{ version: 1, revision, lists: { [<owner>/<scope>]: { columns: [{ id, hidden?, width? }] } }, details: { [<owner>/<scope>]: { tabs: [{ id, hidden? }], sections: [{ id, hidden? }], panels: [{ id, hidden?, open? }] } }, chrome: { statusBar: [{ id, hidden? }], topBar: [{ id, hidden? }] }, sidebars: { [<plugin>]: { trees: [{ id, hidden? }] } }, pages: { [<owner>/<page>]: { layout } } }`.
// The owner is the plugin whose type or page the scope names, or `host:tables` for the host's own tables. The position of an item in its group is its place in the order, `hidden: true` is an item the person took off, `open: true` a panel the person has open, `width` is the width the person
// gave a column in px (padding included, the unit of `DataTableColumn.width`). An item that is in a group is an item the person HAS SEEN: one the owner offers and the group does not name is new to them, and the owner's default says where it goes.
// The shape is the one the composable views' `list` and `detail` documents will carry, so a move to them is a change of storage.
//
// What is read is not believed: the text is whatever an older build, a newer one or a person left, so an item that is not `{ id, hidden?, width? }` is dropped alone, never the entry and never the document, and a document of another version is
// neither read nor written over (it is what a newer build left). What is written keeps every part this code does not own: the entries of other scopes, the members of an entry that this code does not write, and the members of the document
// that later phases add are written back as they were read. The revision is the host's: the backend that writes sets it.

/** The document is at most this many bytes of UTF-8 as JSON, the limit the host's guard holds a commit to (`internal/settings/layout.go`): far more than the choices of any person need, so a document near it is a fault and not a choice. */
export const LAYOUT_LIMIT = 256 * 1024;

const VERSION = 1;
/** An item id is the owner's own word for a column, tab, section or bar item (or the host's word for a key column); a longer text is not one. */
export const MAX_ID = 256;
/** The most items one group keeps a choice for: the declared ones and the ones a person added, with room to spare. */
export const MAX_COLUMNS = 512;
/** The most characters a scope has: a resource type's visual key is at most 1,024 bytes. */
const MAX_SCOPE = 1100;
/** The most characters of a plugin's id the document files an entry under. */
const MAX_OWNER = 128;
/** The most characters a filed name has: an owner, a slash and a scope. */
const MAX_KEY = MAX_OWNER + 1 + MAX_SCOPE;
/** No table is wider than this for one column: a width over it is cut to it. */
const MAX_WIDTH = 8192;

export type StoredItem = {
  readonly id: string;
  readonly hidden?: true | undefined;
  /** A panel that stands open. */
  readonly open?: true | undefined;
};

/** `name`: what a column that another owner declares was called, so that it can still be said once it is not declared. */
export type StoredColumn = StoredItem & {
  readonly width?: number | undefined;
  readonly name?: string | undefined;
};

/** An item as a person arranged it: an id, and whether it is hidden. */
export type ArrangedItem = {
  readonly id: string;
  readonly hidden?: boolean | undefined;
  readonly open?: boolean | undefined;
};

/** The groups of items one entry keeps, by the group's name: `columns` of a list; `tabs` and `sections` of a detail page; `statusBar` and `topBar` of the chrome; `trees` of a sidebar. A group with no item is not there. */
export type StoredEntry = Readonly<Record<string, readonly StoredColumn[] | undefined>>;

export type StoredList = StoredEntry & { readonly columns: readonly StoredColumn[] };

export type StoredDocument = {
  /** The lists that could be read, by `<owner>/<scope>`. */
  readonly lists: ReadonlyMap<string, StoredList>;
  /** The detail pages that could be read, by `<owner>/<scope>`. */
  readonly details: ReadonlyMap<string, StoredEntry>;
  /** The sidebars that could be read, by plugin. */
  readonly sidebars: ReadonlyMap<string, StoredEntry>;
  /** The layout chosen for each page that offers several, by `<owner>/<page>`: an entry of one group, `layout`, of one item, the layout's id. */
  readonly pages: ReadonlyMap<string, StoredEntry>;
  /** The order of the bars' items, when there is any. */
  readonly chrome: StoredEntry | undefined;
  /** A newer build's document: nothing in it is read, and nothing may be written over it. */
  readonly foreign: boolean;
  /** How many items, entries or whole documents were dropped as unreadable; 0 for a document that was read as written. */
  readonly dropped: number;
};

type Section = 'lists' | 'details' | 'sidebars' | 'pages' | 'chrome';

const GROUPS: Readonly<Record<Section, readonly string[]>> = {
  lists: ['columns', 'rowButtons'],
  details: ['tabs', 'sections', 'panels'],
  sidebars: ['trees'],
  pages: ['layout'],
  chrome: ['statusBar', 'topBar'],
};

/** What the store files an entry under: its section and its name (`<owner>/<scope>`); the chrome is one entry. */
const LISTS = 'lists/';
const DETAILS = 'details/';
const SIDEBARS = 'sidebars/';
const PAGES = 'pages/';
export const CHROME_KEY = 'chrome';
export const listKey = (name: string): string => `${LISTS}${name}`;
export const detailKey = (name: string): string => `${DETAILS}${name}`;
export const sidebarKey = (plugin: string): string => `${SIDEBARS}${plugin}`;
export const pageKey = (name: string): string => `${PAGES}${name}`;

/** The section and the name of a key made by `listKey`, `detailKey`, `sidebarKey` or `pageKey`: the section is what stands before the first slash. */
function placeOf(key: string): readonly ['lists' | 'details' | 'sidebars' | 'pages', string] {
  const slash = key.indexOf('/');
  return [key.slice(0, slash) as 'lists', key.slice(slash + 1)];
}

const NO_LISTS: ReadonlyMap<string, StoredList> = new Map();
const NO_DETAILS: ReadonlyMap<string, StoredEntry> = new Map();
const NOTHING: StoredDocument = {
  lists: NO_LISTS,
  details: NO_DETAILS,
  sidebars: NO_DETAILS,
  pages: NO_DETAILS,
  chrome: undefined,
  foreign: false,
  dropped: 0,
};

/** A width the table can use: a positive whole number of px, cut at the widest column a table has. Anything else is no width. */
function widthOf(value: unknown): number | undefined {
  if (typeof value !== 'number' || !Number.isFinite(value)) {
    return undefined;
  }

  const px = Math.round(value);
  return px > 0 ? Math.min(px, MAX_WIDTH) : undefined;
}

/** One group of items as stored, with what is not an item dropped and a repeated id kept once (the first). `dropped` counts what was left out. Only a column has a width. */
function readItems(
  entries: readonly unknown[],
  sized: boolean,
): { readonly items: readonly StoredColumn[]; readonly dropped: number } {
  const seen = new Set<string>();
  const items: StoredColumn[] = [];
  let dropped = 0;
  for (const entry of entries) {
    if (
      !isPlainObject(entry) ||
      typeof entry.id !== 'string' ||
      entry.id === '' ||
      entry.id.length > MAX_ID ||
      seen.has(entry.id) ||
      items.length >= MAX_COLUMNS
    ) {
      dropped += 1;
      continue;
    }

    seen.add(entry.id);
    const width = sized ? widthOf(entry.width) : undefined;
    const name =
      sized && typeof entry.name === 'string' && entry.name.length <= MAX_ID
        ? cleanText(entry.name, MAX_ID)
        : undefined;
    items.push({
      id: entry.id,
      ...(entry.hidden === true ? { hidden: true as const } : {}),
      ...(entry.open === true ? { open: true as const } : {}),
      ...(width === undefined ? {} : { width }),
      ...(name ? { name } : {}),
    });
  }

  return { items, dropped };
}

/** One entry of a section as stored: the groups the section knows, each read by `readItems`; an entry with no item in any group is no entry. */
function readEntry(
  section: Section,
  value: unknown,
): { readonly entry: StoredEntry | undefined; readonly dropped: number } {
  if (!isPlainObject(value)) {
    return { entry: undefined, dropped: 1 };
  }

  const entry: Record<string, readonly StoredColumn[]> = {};
  let dropped = 0;
  for (const group of GROUPS[section]) {
    const held = value[group];
    if (held === undefined) {
      continue;
    }

    if (!Array.isArray(held)) {
      dropped += 1;
      continue;
    }

    const read = readItems(held as readonly unknown[], group === 'columns');
    dropped += read.dropped;
    if (read.items.length > 0) {
      entry[group] = read.items;
    }
  }

  return { entry: Object.keys(entry).length === 0 ? undefined : entry, dropped };
}

/**
 * What a stored value holds. Nothing stored is nothing. A document of another version is `foreign`. Anything else that is not this document (a text, a list, a document with no version) holds nothing, and the first write replaces it:
 * it is not what any build of this code wrote.
 */
export function readDocument(value: unknown): StoredDocument {
  if (value === undefined) {
    return NOTHING;
  }

  if (!isPlainObject(value) || !('version' in value)) {
    return { ...NOTHING, dropped: 1 };
  }

  if (value.version !== VERSION) {
    return { ...NOTHING, foreign: true };
  }

  const lists = new Map<string, StoredList>();
  const details = new Map<string, StoredEntry>();
  const sidebars = new Map<string, StoredEntry>();
  const pages = new Map<string, StoredEntry>();
  const maps = { lists, details, sidebars, pages };
  let dropped = 0;
  for (const section of ['lists', 'details', 'sidebars', 'pages'] as const) {
    const held = value[section];
    if (held === undefined) {
      continue;
    }

    if (!isPlainObject(held)) {
      dropped += 1;
      continue;
    }

    for (const [name, stored] of Object.entries(held)) {
      if (name === '' || name.length > MAX_KEY) {
        dropped += 1;
        continue;
      }

      // A page's choice is stored as the id itself, and held as a group of that one item.
      const read = readEntry(
        section,
        section === 'pages' && isPlainObject(stored) ? { layout: [{ id: stored.layout }] } : stored,
      );
      dropped += read.dropped;
      if (read.entry !== undefined) {
        (maps[section] as Map<string, StoredEntry>).set(name, read.entry);
      }
    }
  }

  let chrome: StoredEntry | undefined;
  if (value.chrome !== undefined) {
    const read = readEntry('chrome', value.chrome);
    dropped += read.dropped;
    chrome = read.entry;
  }

  return { lists, details, sidebars, pages, chrome, foreign: false, dropped };
}

/** The entry of a document under a key made by `listKey`, `detailKey`, `sidebarKey`, `pageKey` or `CHROME_KEY`. */
export function entryOf(document: StoredDocument, key: string): StoredEntry | undefined {
  if (key === CHROME_KEY) {
    return document.chrome;
  }

  const [section, name] = placeOf(key);
  return document[section].get(name);
}

/** The layout the kit's table takes for what is stored: the order is the document's, and `hidden` and `widths` are left out when nothing is hidden or sized. `undefined` for a scope with no list. */
export function layoutOf(list: StoredEntry | undefined): DataTableLayout | undefined {
  const columns = list?.columns;
  const rowButtons = list?.rowButtons?.map(({ id }) => id);
  if (columns === undefined || columns.length === 0) {
    return rowButtons === undefined ? undefined : { rowButtons };
  }

  const order: string[] = [];
  const hidden: string[] = [];
  const widths: Record<string, number> = {};
  let sized = false;
  for (const { id, hidden: off, width } of columns) {
    order.push(id);
    if (off === true) {
      hidden.push(id);
    }

    if (width !== undefined) {
      widths[id] = width;
      sized = true;
    }
  }

  return {
    order,
    ...(hidden.length === 0 ? {} : { hidden }),
    ...(sized ? { widths } : {}),
    ...(rowButtons === undefined ? {} : { rowButtons }),
  };
}

/** The names kept for the columns of a list, by id. */
export function namesOf(
  list: StoredEntry | undefined,
): Readonly<Record<string, string>> | undefined {
  const named = list?.columns?.flatMap(({ id, name }) =>
    name === undefined ? [] : [[id, name] as const],
  );
  return named?.length ? Object.fromEntries(named) : undefined;
}

/** `list` with the names that `names` says, and else those that `before` kept. */
export function namedList(
  list: StoredList | undefined,
  before: StoredEntry | undefined,
  names: ReadonlyMap<string, string> = new Map(),
): StoredList | undefined {
  const kept = namesOf(before);
  return (
    list && {
      ...list,
      columns: list.columns.map((column) => {
        const name =
          names.get(column.id) ??
          (kept && Object.hasOwn(kept, column.id) ? kept[column.id] : undefined);
        return name ? { ...column, name } : column;
      }),
    }
  );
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

  const rowButtons = itemsOf((layout.rowButtons ?? []).map((id) => ({ id })));
  if (columns.size === 0 && rowButtons.length === 0) {
    return undefined;
  }

  return {
    columns: Array.from(columns, ([id, { hidden, width }]): StoredColumn => ({
      id,
      ...(hidden ? { hidden: true as const } : {}),
      ...(width === undefined ? {} : { width }),
    })),
    ...(rowButtons.length === 0 ? {} : { rowButtons }),
  };
}

/** The items a person arranged, as an item list stores them: what is not an id is dropped, a repeated id keeps its first place, and `hidden` is kept for `true` only. */
export function itemsOf(items: readonly ArrangedItem[]): readonly StoredItem[] {
  const seen = new Set<string>();
  const kept: StoredItem[] = [];
  for (const { id, hidden, open } of items) {
    if (typeof id !== 'string' || id === '' || id.length > MAX_ID || seen.has(id)) {
      continue;
    }

    seen.add(id);
    kept.push({
      id,
      ...(hidden === true ? { hidden: true as const } : {}),
      ...(open === true ? { open: true as const } : {}),
    });
  }

  return kept;
}

/** An entry of the groups a person arranged: each group as `itemsOf` stores it, and a group with no item left out. No item in any group is no entry (`undefined`), which takes the scope out of the document. */
export function entryFrom(
  groups: Readonly<Record<string, readonly ArrangedItem[]>>,
): StoredEntry | undefined {
  const entry: Record<string, readonly StoredItem[]> = {};
  for (const [group, items] of Object.entries(groups)) {
    const kept = itemsOf(items);
    if (kept.length > 0) {
      entry[group] = kept;
    }
  }

  return Object.keys(entry).length === 0 ? undefined : entry;
}

/** Whether two item lists say the same: the same items in the same order, hidden alike and of the same width. A missing list says what an empty one says. */
function sameItems(
  a: readonly StoredColumn[] | undefined,
  b: readonly StoredColumn[] | undefined,
): boolean {
  if (a === b) {
    return true;
  }

  const left = a ?? [];
  const right = b ?? [];
  if (left.length !== right.length) {
    return false;
  }

  return left.every((item, index) => {
    const other = right[index];
    return (
      other?.id === item.id &&
      (item.hidden === true) === (other.hidden === true) &&
      (item.open === true) === (other.open === true) &&
      item.width === other.width &&
      item.name === other.name
    );
  });
}

/** Whether two entries say the same in every group; no entry says what an entry with no item says. */
export function sameEntry(a: StoredEntry | undefined, b: StoredEntry | undefined): boolean {
  if (a === b) {
    return true;
  }

  for (const group of new Set([...Object.keys(a ?? {}), ...Object.keys(b ?? {})])) {
    if (!sameItems(a?.[group], b?.[group])) {
      return false;
    }
  }

  return true;
}

/** The entry as its section stores it: what the stored entry holds that this code does not write stays, and each group it does write is the entry's, or is taken out when the entry has none. */
function encodeEntry(held: unknown, entry: StoredEntry, section: Section): Record<string, unknown> {
  const owned = GROUPS[section];
  const next: Record<string, unknown> = isPlainObject(held)
    ? Object.fromEntries(Object.entries(held).filter(([group]) => !owned.includes(group)))
    : {};
  for (const group of owned) {
    const items = entry[group];
    if (items !== undefined && items.length > 0) {
      // A page's choice is stored as the id itself.
      next[group] = section === 'pages' ? items[0]?.id : items;
    }
  }

  return next;
}

/**
 * The document to write: what was stored, with the entries of `changes` set (`null`: taken out), and `version` set. Every other member is written back as it was read, so an entry this code could not read, a member of an entry or of the
 * document that a later build added, is not lost to it. The revision is as it was read: the backend that commits sets the next one.
 */
export function writeDocument(
  stored: unknown,
  changes: ReadonlyMap<string, StoredEntry | null>,
): Record<string, unknown> {
  const base = isPlainObject(stored) && stored.version === VERSION ? stored : {};
  const held = (section: 'lists' | 'details' | 'sidebars' | 'pages'): Map<string, unknown> =>
    new Map(isPlainObject(base[section]) ? Object.entries(base[section]) : []);
  const sections = {
    lists: held('lists'),
    details: held('details'),
    sidebars: held('sidebars'),
    pages: held('pages'),
  };
  const written = new Set<string>(['lists']);
  let chrome: unknown = base.chrome;
  for (const [key, entry] of changes) {
    if (key === CHROME_KEY) {
      written.add('chrome');
      chrome = entry === null ? {} : encodeEntry(chrome, entry, 'chrome');
      continue;
    }

    const [section, name] = placeOf(key);
    written.add(section);
    if (entry === null) {
      sections[section].delete(name);
    } else {
      sections[section].set(name, encodeEntry(sections[section].get(name), entry, section));
    }
  }

  return {
    ...base,
    version: VERSION,
    ...Object.fromEntries(
      Object.entries(sections).flatMap(([section, entries]) =>
        written.has(section) ? [[section, Object.fromEntries(entries)]] : [],
      ),
    ),
    ...(written.has('chrome') ? { chrome } : {}),
  };
}

/** Whether the document is small enough to be written (`LAYOUT_LIMIT`), and every text in it is well-formed. */
export function fitsLimit(document: Record<string, unknown>): boolean {
  return fitsUtf8(JSON.stringify(document), LAYOUT_LIMIT);
}

/** Whether a name is one an entry can be filed under: a plugin's id, a slash and a scope of 1 to `MAX_SCOPE` characters, or the host's owner and its scope. */
export function isScope(name: string): boolean {
  return name !== '' && name.length <= MAX_KEY;
}
