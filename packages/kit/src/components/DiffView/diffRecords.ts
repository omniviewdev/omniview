// How two versions of a record are compared. A record is the facts of one kind (a resource's details, its labels): keys and values, where a value is
// what JSON holds. The comparison is the part's to define, because the way a list or an object is compared decides what a person is told changed, and every
// caller that wrote its own would tell it differently.
//
//   Equal.      Two values are equal when they are the same kind and the same: strings, numbers and booleans by `===` (`1` and `"1"` are different, and so are
//               `null` and `false`; two NaN are equal), objects when they have the same keys with equal values (the order of the keys does not matter), lists
//               when they have the same length and equal values in the same places (the order of a list does).
//   A record.   Compared key by key. A key in both with equal values is unchanged; a key in one only is added or removed; a key in both with different
//               values is changed. The rows are ordered changed, added, removed; inside each in the order of the record's keys (the later version's for changed
//               and added, the earlier's for removed). What is unchanged is not a row: it is counted, and named, for the person who asks.
//   An object.  A changed value that is an object on both sides is compared the same way, key by key, and its changes are the row's `nested` rows. A value
//               that is an object on one side and anything else on the other (a list, a string, `null`) is one changed fact: both values are drawn whole.
//   A list.     A changed value that is a list on both sides is compared as a sequence. The items that both lists hold in the same order are unchanged (the
//               longest such run, found after the items that open and close both lists are set aside); every item between them is removed from the earlier
//               list or added in the later. Where a removed item and an added item meet in the same stretch and are both objects or both lists, they are one
//               changed item and are compared in turn, item by item at the same place in the stretch; that is how an item that was edited in place reads as
//               an edit and not as a removal and an addition. Items are named by their place (`Item 3`, counted from 1, by the later list for an item that is
//               still there and by the earlier for one that is gone). A list is a sequence, not a set: the same items in another order are a change.
//   Bounds.     Nesting is followed to `depth` levels (default 5); below it a changed value is one changed fact, drawn whole. Two stretches of lists are
//               matched only when their product is at most 40,000 items; a stretch longer than that is shown as removed and added entirely. A list of rows
//               holds at most `limit` rows (default 50); `omitted` says how many it left out, and `counts` still counts them.
import type {
  DiffCell,
  DiffCounts,
  DiffRecord,
  DiffRow,
  DiffRows,
  DiffUnchangedItem,
  DiffValue,
} from './types';

export type DiffRecordsOptions = {
  /** Most rows a list of rows holds, here and in every nested value. The rest are counted in `omitted`. Default 50. */
  readonly limit?: number | undefined;
  /** How many levels of objects and lists below a row are compared item by item. Below them a changed value is drawn whole. Default 5. */
  readonly depth?: number | undefined;
  /** Every key and value is in the code face: labels, names, identifiers. */
  readonly code?: boolean | undefined;
};

/** What comparing two records gives: the rows and the unchanged facts, and how many of each kind of change there are, the rows left out included. */
export type DiffRecordsResult = DiffRows & { readonly counts: DiffCounts };

const DEFAULT_LIMIT = 50;
const DEFAULT_DEPTH = 5;
/** Two stretches of a list are matched when the cells of their table, one for each pair of items, are at most this many. */
const MATCH_CELLS = 40_000;

const isList = (value: DiffValue): value is readonly DiffValue[] => Array.isArray(value);
const isObject = (value: DiffValue): value is DiffRecord =>
  typeof value === 'object' && value !== null && !Array.isArray(value);

/** Whether two values are the same: by kind and then by content, as the module's comment says. */
export function sameValue(a: DiffValue, b: DiffValue): boolean {
  if (a === b) {
    return true;
  }

  if (typeof a === 'number' && typeof b === 'number') {
    return Number.isNaN(a) && Number.isNaN(b);
  }

  if (isList(a)) {
    if (!isList(b) || a.length !== b.length) {
      return false;
    }

    for (let index = 0; index < a.length; index += 1) {
      const x = a[index];
      const y = b[index];
      if (x === undefined || y === undefined || !sameValue(x, y)) {
        return false;
      }
    }

    return true;
  }

  if (isObject(a)) {
    if (!isObject(b)) {
      return false;
    }

    const keys = Object.keys(a);
    if (keys.length !== Object.keys(b).length) {
      return false;
    }

    for (const key of keys) {
      const x = a[key];
      const y = b[key];
      if (!Object.hasOwn(b, key) || x === undefined || y === undefined || !sameValue(x, y)) {
        return false;
      }
    }

    return true;
  }

  return false;
}

const cell = (value: DiffValue): DiffCell => ({ kind: 'value', value });

type Context = { readonly limit: number; readonly code: boolean };

/** The key of a row of the nested rows of `path`. */
const joined = (path: string, key: string) => (path === '' ? key : `${path}/${key}`);

const withCode = (context: Context) => (context.code ? { code: true as const } : {});

/** The rows kept and the count of those left out. */
function limited(
  rows: DiffRow[],
  unchanged: DiffUnchangedItem[],
  unchangedCount: number,
  context: Context,
): DiffRows {
  const omitted = Math.max(0, rows.length - context.limit);
  return {
    rows: omitted === 0 ? rows : rows.slice(0, context.limit),
    unchanged: { count: unchangedCount, items: unchanged },
    ...(omitted === 0 ? {} : { omitted }),
  };
}

/** A fact that changed from `previous` to `next`: one row of the nested values when both are objects or both lists and there is depth left, else both values whole. */
function changedRow(
  id: string,
  key: string,
  previous: DiffValue,
  next: DiffValue,
  depth: number,
  context: Context,
): DiffRow {
  if (depth > 0 && isObject(previous) && isObject(next)) {
    return {
      id,
      key,
      status: 'changed',
      nested: diffObjects(previous, next, id, depth - 1, context),
      ...withCode(context),
    };
  }

  if (depth > 0 && isList(previous) && isList(next)) {
    return {
      id,
      key,
      status: 'changed',
      nested: diffLists(previous, next, id, depth - 1, context),
      ...withCode(context),
    };
  }

  return {
    id,
    key,
    status: 'changed',
    before: cell(previous),
    after: cell(next),
    ...withCode(context),
  };
}

/** The rows of each kind found before any are left out: filled by the top level of a comparison, for the counts of a group. */
type Tally = { added: number; removed: number; changed: number };

function diffObjects(
  before: DiffRecord,
  after: DiffRecord,
  path: string,
  depth: number,
  context: Context,
  tally?: Tally,
): DiffRows {
  const changed: DiffRow[] = [];
  const added: DiffRow[] = [];
  const removed: DiffRow[] = [];
  const unchanged: DiffUnchangedItem[] = [];
  let unchangedCount = 0;
  for (const key of Object.keys(after)) {
    const next = after[key];
    if (next === undefined) {
      continue;
    }

    const previous = Object.hasOwn(before, key) ? before[key] : undefined;
    if (previous === undefined) {
      added.push({
        id: joined(path, key),
        key,
        status: 'added',
        after: cell(next),
        ...withCode(context),
      });
    } else if (sameValue(previous, next)) {
      unchangedCount += 1;
      if (unchanged.length < context.limit) {
        unchanged.push({ key, value: cell(next), ...withCode(context) });
      }
    } else {
      changed.push(changedRow(joined(path, key), key, previous, next, depth, context));
    }
  }

  for (const key of Object.keys(before)) {
    const previous = before[key];
    if (previous !== undefined && !Object.hasOwn(after, key)) {
      removed.push({
        id: joined(path, key),
        key,
        status: 'removed',
        before: cell(previous),
        ...withCode(context),
      });
    }
  }

  if (tally !== undefined) {
    tally.added = added.length;
    tally.removed = removed.length;
    tally.changed = changed.length;
  }

  return limited([...changed, ...added, ...removed], unchanged, unchangedCount, context);
}

type Op =
  | { readonly type: 'same'; readonly a: number; readonly b: number }
  | { readonly type: 'remove'; readonly a: number }
  | { readonly type: 'add'; readonly b: number };

/** The items of two lists lined up: those that both hold in order, and those only one holds. */
function align(before: readonly DiffValue[], after: readonly DiffValue[]): Op[] {
  let start = 0;
  while (
    start < before.length &&
    start < after.length &&
    sameValue(before[start] ?? null, after[start] ?? null)
  ) {
    start += 1;
  }

  let endA = before.length;
  let endB = after.length;
  while (
    endA > start &&
    endB > start &&
    sameValue(before[endA - 1] ?? null, after[endB - 1] ?? null)
  ) {
    endA -= 1;
    endB -= 1;
  }

  const ops: Op[] = [];
  for (let index = 0; index < start; index += 1) {
    ops.push({ type: 'same', a: index, b: index });
  }

  const n = endA - start;
  const m = endB - start;
  if (n > 0 && m > 0 && n * m <= MATCH_CELLS) {
    // The table of the longest run: cell (i, j) is its length for the items from i on in the earlier stretch and from j on in the later.
    const width = m + 1;
    const table = new Uint16Array((n + 1) * width);
    for (let i = n - 1; i >= 0; i -= 1) {
      for (let j = m - 1; j >= 0; j -= 1) {
        table[i * width + j] = sameValue(before[start + i] ?? null, after[start + j] ?? null)
          ? (table[(i + 1) * width + j + 1] ?? 0) + 1
          : Math.max(table[(i + 1) * width + j] ?? 0, table[i * width + j + 1] ?? 0);
      }
    }

    let i = 0;
    let j = 0;
    while (i < n && j < m) {
      if (sameValue(before[start + i] ?? null, after[start + j] ?? null)) {
        ops.push({ type: 'same', a: start + i, b: start + j });
        i += 1;
        j += 1;
      } else if ((table[(i + 1) * width + j] ?? 0) >= (table[i * width + j + 1] ?? 0)) {
        ops.push({ type: 'remove', a: start + i });
        i += 1;
      } else {
        ops.push({ type: 'add', b: start + j });
        j += 1;
      }
    }

    for (; i < n; i += 1) {
      ops.push({ type: 'remove', a: start + i });
    }

    for (; j < m; j += 1) {
      ops.push({ type: 'add', b: start + j });
    }
  } else {
    for (let index = 0; index < n; index += 1) {
      ops.push({ type: 'remove', a: start + index });
    }

    for (let index = 0; index < m; index += 1) {
      ops.push({ type: 'add', b: start + index });
    }
  }

  for (let offset = 0; endA + offset < before.length; offset += 1) {
    ops.push({ type: 'same', a: endA + offset, b: endB + offset });
  }

  return ops;
}

/** Both lists or both objects: items that meet in a stretch and are of one shape are one changed item. */
const sameShape = (a: DiffValue, b: DiffValue) =>
  (isList(a) && isList(b)) || (isObject(a) && isObject(b));

function diffLists(
  before: readonly DiffValue[],
  after: readonly DiffValue[],
  path: string,
  depth: number,
  context: Context,
): DiffRows {
  const rows: DiffRow[] = [];
  const unchanged: DiffUnchangedItem[] = [];
  let unchangedCount = 0;
  let removedStretch: number[] = [];
  let addedStretch: number[] = [];

  /** The stretch of items that only one list holds ends: items of one shape that meet in it are changed items, the rest are removed and added. */
  const settle = () => {
    const paired = new Map<number, number>();
    const taken = new Set<number>();
    for (let place = 0; place < Math.min(removedStretch.length, addedStretch.length); place += 1) {
      const a = removedStretch[place];
      const b = addedStretch[place];
      const previous = a === undefined ? undefined : before[a];
      const next = b === undefined ? undefined : after[b];
      if (
        a !== undefined &&
        b !== undefined &&
        previous !== undefined &&
        next !== undefined &&
        sameShape(previous, next)
      ) {
        paired.set(a, b);
        taken.add(b);
      }
    }

    for (const a of removedStretch) {
      const b = paired.get(a);
      const previous = before[a];
      const next = b === undefined ? undefined : after[b];
      if (b !== undefined && previous !== undefined && next !== undefined) {
        rows.push(
          changedRow(
            joined(path, String(b)),
            `Item ${String(b + 1)}`,
            previous,
            next,
            depth,
            context,
          ),
        );
      } else if (previous !== undefined) {
        rows.push({
          id: joined(path, `-${String(a)}`),
          key: `Item ${String(a + 1)}`,
          status: 'removed',
          before: cell(previous),
          ...withCode(context),
        });
      }
    }

    for (const b of addedStretch) {
      const next = after[b];
      if (!taken.has(b) && next !== undefined) {
        rows.push({
          id: joined(path, `+${String(b)}`),
          key: `Item ${String(b + 1)}`,
          status: 'added',
          after: cell(next),
          ...withCode(context),
        });
      }
    }

    removedStretch = [];
    addedStretch = [];
  };

  for (const op of align(before, after)) {
    if (op.type === 'same') {
      settle();
      unchangedCount += 1;
      const value = after[op.b];
      if (unchanged.length < context.limit && value !== undefined) {
        unchanged.push({
          key: `Item ${String(op.b + 1)}`,
          value: cell(value),
          ...withCode(context),
        });
      }
    } else if (op.type === 'remove') {
      removedStretch.push(op.a);
    } else {
      addedStretch.push(op.b);
    }
  }

  settle();
  return limited(rows, unchanged, unchangedCount, context);
}

/**
 * Compares two versions of a record, key by key, and gives the rows for a `DiffView` group: what was added, removed and changed (ordered changed, added,
 * removed), what is unchanged, how many were left out, and the counts of each. A record that is absent is an empty one, so a version that does not exist
 * (`undefined`) has every fact of the other added or removed. The comparison of nested values, lists included, is defined in the comment at the head of this
 * module; a value that is not recorded is not a value to compare: build its row with `kind: 'unknown'` and put it among the rows yourself.
 */
export function diffRecords(
  before: DiffRecord | undefined,
  after: DiffRecord | undefined,
  options: DiffRecordsOptions = {},
): DiffRecordsResult {
  const context: Context = {
    limit: Math.max(0, Math.floor(options.limit ?? DEFAULT_LIMIT)),
    code: options.code === true,
  };
  const counts: Tally = { added: 0, removed: 0, changed: 0 };
  const result = diffObjects(
    before ?? {},
    after ?? {},
    '',
    Math.max(0, Math.floor(options.depth ?? DEFAULT_DEPTH)),
    context,
    counts,
  );
  return { ...result, counts };
}
