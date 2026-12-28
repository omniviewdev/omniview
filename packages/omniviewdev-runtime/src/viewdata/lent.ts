import type {
  Binding,
  HandleBinding,
  LentBinding,
  ObjectBinding,
  ProblemsBinding,
  ResourcesBinding,
} from './binding';
import { lentLoaded, type LentPage, type LentReader, type LentRow } from './lentReader';
import type { HostRecord } from '../resource/v2/host';
import { failedState, ownState, type DataState } from './state';

// A contributor's read of the plugin whose page it is on. The host says who reads and which page it is on (`LentReaderContext`, around a contributed view), and no entry that a plugin imports exports this module: what the plugin's code writes names a plugin, a type and a handle, and never a connection
// or an address.

/** What a lent binding comes to: the binding of the owner's data that the host is asked for, or why nothing is asked. */
export type LentSelection =
  | {
      readonly binding: Exclude<Binding, ProblemsBinding>;
      readonly contributor: string;
      readonly connection: string;
      readonly refused?: undefined;
    }
  | {
      readonly refused: DataState;
      readonly binding?: undefined;
      readonly contributor?: undefined;
      readonly connection?: undefined;
    };

const members: Readonly<Record<LentBinding['source'], Readonly<Record<string, true>>>> = {
  object: { of: true, source: true, handle: true },
  resources: { of: true, source: true, type: true, scope: true, updates: true },
};

const notLentState: DataState = Object.freeze(
  ownState(
    'denied',
    undefined,
    Object.freeze({
      code: 'GRANT_DENIED',
      class: 'denied',
      message: 'This is not shared with this plugin.',
      reason: 'not_lent',
    }),
  ),
);

const refusal = (message: string): LentSelection => ({
  refused: Object.freeze(failedState('UNSUPPORTED', undefined, message)),
});

/** What the data of a binding (`dataOf`) that names `of` comes to for this reader. A member that a lent binding does not have is refused, and not left out: a connection that is named is never read as the page's. */
export function lentSelection(asked: object, reader: LentReader): LentSelection {
  const written = asked as Partial<Record<string, unknown>>;
  const { of, source } = written;
  if (typeof of !== 'string' || of === '' || (source !== 'object' && source !== 'resources')) {
    return refusal(
      'A lent binding names the plugin whose page this is (of), and reads an object or resources.',
    );
  }

  const other = Object.keys(written).find((name) => !Object.hasOwn(members[source], name));
  if (other !== undefined) {
    return refusal(`A lent ${source} binding has no member ${JSON.stringify(other)}.`);
  }

  const page = reader.page === undefined ? undefined : (JSON.parse(reader.page) as LentPage);
  if (page === undefined) {
    return refusal('This view is on no connection, so there is nothing of another plugin to read.');
  }

  // Said without a word about the other plugin: whether it exists or shares anything is not told.
  if (of !== page.plugin) {
    return { refused: notLentState };
  }

  const read = (binding: Exclude<Binding, ProblemsBinding>): LentSelection => ({
    binding,
    contributor: reader.contributor,
    connection: page.connection,
  });
  if (source === 'resources') {
    const { type, scope, updates } = written as Extract<LentBinding, { source: 'resources' }>;
    return read({
      source,
      plugin: of,
      connection: page.connection,
      type,
      ...(scope === undefined ? {} : { scope }),
      ...(updates === undefined ? {} : { updates }),
    } satisfies ResourcesBinding);
  }

  // A handle that is written and names nothing is the author's mistake: it is not read as the page's own resource.
  if (Object.hasOwn(written, 'handle')) {
    const { handle } = written;
    if (typeof handle !== 'string' || handle === '') {
      return refusal('The handle of a lent object is the text that a row of linked carries.');
    }

    // The handle of a row that the view was lent in a list is the window's own: no handle of the host's, and the window knows where the row is. What it may read of it the host judges as for the page's resource.
    const row = reader.rows?.get(handle);
    return row !== undefined && row.plugin === of && row.connection === page.connection
      ? read({
          source,
          plugin: of,
          subject: { route: { connection: page.connection }, reference: row.reference },
        } satisfies ObjectBinding)
      : read({ source, plugin: of, handle } satisfies HandleBinding);
  }

  return page.reference === undefined
    ? refusal('No resource is shown here: name one by the handle of a row, or read resources.')
    : read({
        source,
        plugin: of,
        subject: { route: { connection: page.connection }, reference: page.reference },
      } satisfies ObjectBinding);
}

type Held = { readonly records: readonly HostRecord[]; readonly handles: ReadonlySet<string> };

/** The last answer of each list a reader was lent, and the handles of its rows. */
const sent = new WeakMap<Map<string, LentRow>, Map<string, Held>>();

const handleOf = (record: HostRecord): string => `lent:${record.addressKey}`;

/**
 * The list of `lending` now holds the rows of `records`; a row that none of the reader's lists holds any more is let go, and opens nothing. Nothing is done for an answer that the list holds already, which every drawing asks of again: unless its rows
 * were cleared, as a view that starts anew does.
 */
function holds(
  rows: Map<string, LentRow>,
  lending: LentSelection,
  records: readonly HostRecord[],
): boolean {
  const source = lending.binding as {
    readonly plugin: string;
    readonly type?: unknown;
    readonly scope?: unknown;
  };
  const list = JSON.stringify([source.plugin, lending.connection, source.type, source.scope]);
  let lists = sent.get(rows);
  if (lists === undefined) {
    sent.set(rows, (lists = new Map()));
  }

  const before = lists.get(list);
  if (before?.records === records && (records.length === 0 || rows.has(handleOf(records[0])))) {
    return false;
  }

  lists.set(list, { records, handles: new Set(records.map(handleOf)) });
  for (const handle of before?.handles ?? []) {
    if (![...lists.values()].some((held) => held.handles.has(handle))) {
      rows.delete(handle);
    }
  }

  return true;
}

// One copy of each row and of each list, so that what is read stays the same object while the host says the same.
const targeted = new WeakMap<object, unknown>();

function rowTargeted(
  record: HostRecord,
  plugin: string,
  connection: string,
  rows: Map<string, LentRow>,
): HostRecord {
  const handle = handleOf(record);
  rows.set(handle, { plugin, connection, reference: record.record.reference });
  let copy = targeted.get(record) as HostRecord | undefined;
  if (copy === undefined) {
    targeted.set(record, (copy = { ...record, target: { linked: handle } }));
  }

  return copy;
}

const NO_RECORDS: readonly HostRecord[] = [];

/** The data of a lent read with each row's `target`, which a link of the view takes (`<ResourceRef target={row.target}>`). The data itself where nothing keeps the rows of this reader. `over`: the read gives no data and is not on its way to any. */
export function lentTargets<Data>(
  data: Data,
  lending: LentSelection,
  { rows }: LentReader,
  over = false,
): Data {
  if (rows === undefined || lending.binding === undefined) {
    return data;
  }

  const listed = (lending.binding as { readonly source?: unknown }).source === 'resources';
  if (data === undefined) {
    if (over && listed) {
      holds(rows, lending, NO_RECORDS);
    }

    return data;
  }

  const { plugin } = lending.binding as { readonly plugin: string };
  const { connection } = lending;
  if (!Array.isArray(data)) {
    return rowTargeted(data as HostRecord, plugin, connection, rows) as Data;
  }

  const records = data as readonly HostRecord[];
  const changed = holds(rows, lending, records);
  let list = targeted.get(records) as readonly HostRecord[] | undefined;
  if (changed || list === undefined) {
    const copies = records.map((record) => rowTargeted(record, plugin, connection, rows));
    if (list === undefined) {
      targeted.set(records, (list = copies));
    }
  }

  return list as Data;
}

lentLoaded.select = lentSelection;
lentLoaded.targets = lentTargets;
