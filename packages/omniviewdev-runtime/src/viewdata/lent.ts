import type { Binding, HandleBinding, LentBinding, ObjectBinding, ResourcesBinding } from './binding';
import { lentLoaded, type LentPage, type LentReader, type LentRow } from './lentReader';
import type { HostRecord } from '../resource/v2/host';
import { failedState, ownState, type DataState } from './state';

// A contributor's read of the plugin whose page it is on. The host says who reads and which page it is on (`LentReaderContext`, around a contributed view), and no entry that a plugin imports exports this module: what the plugin's code writes names a plugin, a type and a handle, and never a connection
// or an address.

/** What a lent binding comes to: the binding of the owner's data that the host is asked for, or why nothing is asked. */
export type LentSelection =
  | { readonly binding: Binding; readonly contributor: string; readonly connection: string; readonly refused?: undefined }
  | { readonly refused: DataState; readonly binding?: undefined; readonly contributor?: undefined; readonly connection?: undefined };

const members: Readonly<Record<LentBinding['source'], Readonly<Record<string, true>>>> = {
  object: { of: true, source: true, handle: true },
  resources: { of: true, source: true, type: true, scope: true, updates: true },
};

const notLentState: DataState = Object.freeze(ownState('denied', undefined, Object.freeze({ code: 'GRANT_DENIED', class: 'denied', message: 'This is not shared with this plugin.', reason: 'not_lent' })));

const refusal = (message: string): LentSelection => ({ refused: Object.freeze(failedState('UNSUPPORTED', undefined, message)) });

/** What the data of a binding (`dataOf`) that names `of` comes to for this reader. A member that a lent binding does not have is refused, and not left out: a connection that is named is never read as the page's. */
export function lentSelection(asked: object, reader: LentReader): LentSelection {
  const written = asked as Partial<Record<string, unknown>>;
  const { of, source } = written;
  if (typeof of !== 'string' || of === '' || (source !== 'object' && source !== 'resources')) {
    return refusal('A lent binding names the plugin whose page this is (of), and reads an object or resources.');
  }

  const other = Object.keys(written).find((name) => !Object.hasOwn(members[source], name));
  if (other !== undefined) {
    return refusal(`A lent ${source} binding has no member ${JSON.stringify(other)}.`);
  }

  const page = reader.page === undefined ? undefined : JSON.parse(reader.page) as LentPage;
  if (page === undefined) {
    return refusal('This view is on no connection, so there is nothing of another plugin to read.');
  }

  // Said without a word about the other plugin: whether it exists or shares anything is not told.
  if (of !== page.plugin) {
    return { refused: notLentState };
  }

  const read = (binding: Binding): LentSelection => ({ binding, contributor: reader.contributor, connection: page.connection });
  if (source === 'resources') {
    const { type, scope, updates } = written as Extract<LentBinding, { source: 'resources' }>;
    return read({ source, plugin: of, connection: page.connection, type, ...(scope === undefined ? {} : { scope }), ...(updates === undefined ? {} : { updates }) } satisfies ResourcesBinding);
  }

  // A handle that is written and names nothing is the author's mistake: it is not read as the page's own resource.
  if (Object.hasOwn(written, 'handle')) {
    const { handle } = written;
    return typeof handle === 'string' && handle !== '' ? read({ source, plugin: of, handle } satisfies HandleBinding) : refusal('The handle of a lent object is the text that a row of linked carries.');
  }

  return page.reference === undefined
    ? refusal('No resource is shown here: name one by the handle of a row, or read resources.')
    : read({ source, plugin: of, subject: { route: { connection: page.connection }, reference: page.reference } } satisfies ObjectBinding);
}

/** The handles of the last answer of each list a reader was lent. */
const sent = new WeakMap<Map<string, LentRow>, Map<string, ReadonlySet<string>>>();

/** The list of `lending` now holds `handles`; a row that none of the reader's lists holds any more is let go, and opens nothing. */
function holds(rows: Map<string, LentRow>, lending: LentSelection, handles: ReadonlySet<string>): void {
  const source = lending.binding as { readonly plugin: string; readonly type?: unknown; readonly scope?: unknown };
  const list = JSON.stringify([source.plugin, lending.connection, source.type, source.scope]);
  let lists = sent.get(rows);
  if (lists === undefined) {
    sent.set(rows, lists = new Map());
  }

  const before = lists.get(list);
  lists.set(list, handles);
  for (const handle of before ?? []) {
    if (![...lists.values()].some(held => held.has(handle))) {
      rows.delete(handle);
    }
  }
}

// One copy of each row and of each list, so that what is read stays the same object while the host says the same.
const targeted = new WeakMap<object, unknown>();

function rowTargeted(record: HostRecord, plugin: string, connection: string, rows: Map<string, LentRow>): HostRecord {
  const handle = `lent:${record.addressKey}`;
  rows.set(handle, { plugin, connection, reference: record.record.reference });
  let copy = targeted.get(record) as HostRecord | undefined;
  if (copy === undefined) {
    targeted.set(record, copy = { ...record, target: { linked: handle } });
  }

  return copy;
}

/** The data of a lent read with each row's `target`, which a link of the view takes (`<ResourceRef target={row.target}>`). The data itself where nothing keeps the rows of this reader. `over`: the read gives no data and is not on its way to any. */
export function lentTargets<Data>(data: Data, lending: LentSelection, { rows }: LentReader, over = false): Data {
  if (rows === undefined || lending.binding === undefined) {
    return data;
  }

  const listed = (lending.binding as { readonly source?: unknown }).source === 'resources';
  if (data === undefined) {
    if (over && listed) {
      holds(rows, lending, new Set());
    }

    return data;
  }

  const { plugin } = lending.binding as { readonly plugin: string };
  const { connection } = lending;
  if (!Array.isArray(data)) {
    return rowTargeted(data as HostRecord, plugin, connection, rows) as Data;
  }

  const records = data as readonly HostRecord[];
  holds(rows, lending, new Set(records.map(record => `lent:${record.addressKey}`)));
  const copies = records.map(record => rowTargeted(record, plugin, connection, rows));
  let list = targeted.get(records) as readonly HostRecord[] | undefined;
  if (list === undefined) {
    targeted.set(records, list = copies);
  }

  return list as Data;
}

lentLoaded.select = lentSelection;
lentLoaded.targets = lentTargets;
