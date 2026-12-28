import { isStatusRole, type Cell, type StatusRole } from '@omniviewdev/kit';
import type {
  ColumnHint,
  FieldPath,
  HostRecord,
  TypePresentation,
} from '@omniviewdev/runtime/ui/v2';
import { CELL_LIMITS } from '../../../../packages/omniviewdev-runtime/src/ui/contract/cell';
import { clipText } from '../../../page/sectionClip';

// What the host's schema pages draw of a record. What a record holds is plugin data. A path is walked over own data members alone (no getter is run, no member of a prototype is found), a value that is no scalar of the kind asked for is nothing, which
// the page draws as a dash, a long text is cut by the host's rules, and every text is drawn as text.

/** A member that is the value's own data: `undefined` for a member of a prototype, for an accessor, which is not run, and for a value that holds none. */
export const own = (value: unknown, name: string): unknown =>
  typeof value === 'object' && value !== null
    ? Object.getOwnPropertyDescriptor(value, name)?.value
    : undefined;

/** The value at a path of an exact body. A row of a list is read with `exactAt`, which builds that value alone. */
export function valueAt(body: unknown, path: FieldPath): unknown {
  let at = body;
  for (const name of path) {
    if (own(at, 'kind') !== 'map') {
      return undefined;
    }

    at = own(own(at, 'value'), name);
  }

  return at;
}

/** A scalar of the record as text; nothing for a list, a map, a null, an absent member and an empty text. */
export function scalarText(value: unknown): string | undefined {
  const scalar = own(value, 'value');
  switch (own(value, 'kind')) {
    case 'string':
    case 'int64':
    case 'uint64':
    case 'timestamp':
      return typeof scalar === 'string' && scalar !== '' ? scalar : undefined;
    case 'bool':
      return typeof scalar === 'boolean' ? String(scalar) : undefined;
    case 'double':
      return typeof scalar === 'number' && Number.isFinite(scalar) ? String(scalar) : undefined;
    default:
      return undefined;
  }
}

/** A date and a time of day, as RFC 3339 writes them. `Date.parse` alone reads far more, such as a bare number, as an instant. */
const INSTANT = /^\d{4}-\d{2}-\d{2}T/;

export function cellAt(
  value: unknown,
  cell: ColumnHint['cell'],
  roles?: TypePresentation['statusRoles'],
): Cell | undefined {
  const text = scalarText(value);
  if (text === undefined) {
    return undefined;
  }

  const kind = own(value, 'kind');
  switch (cell) {
    case 'text':
      return { kind: 'text', text: clipText(text, CELL_LIMITS.text) };
    case 'number': {
      if (kind !== 'int64' && kind !== 'uint64' && kind !== 'double') {
        return undefined;
      }

      // An integer a number cannot hold exactly is said by its digits.
      const amount = Number(text);
      return kind === 'double' || Number.isSafeInteger(amount)
        ? { kind: 'number', value: amount }
        : { kind: 'text', text, mono: true };
    }

    case 'bool':
      return kind === 'bool' ? { kind: 'bool', value: text === 'true' } : undefined;
    case 'age':
    case 'time': {
      const at =
        (kind === 'timestamp' || kind === 'string') && INSTANT.test(text)
          ? Date.parse(text)
          : Number.NaN;
      return Number.isFinite(at) ? { kind: cell, at } : undefined;
    }

    case 'status': {
      const role = own(roles, text);
      return {
        kind: 'status',
        label: clipText(text, CELL_LIMITS.word),
        role: typeof role === 'string' && isStatusRole(role) ? role : 'info',
      };
    }
  }
}

/** Whether the type says where the status of a record is. */
export const hasStatus = (presentation: TypePresentation | undefined): boolean =>
  presentation?.statusField !== undefined ||
  (presentation?.conditionsField !== undefined && (presentation.statusConditions?.length ?? 0) > 0);

/** Reads a value of a record by its path. */
export type ReadAt = (path: FieldPath) => unknown;

/**
 * The word the record's conditions give: the first listed type that the record has decides, by the word for its status, `True` or `False` in any case of letters. With no such word there is none, and no later type is tried.
 */
export function conditionWord(
  read: ReadAt,
  presentation: TypePresentation | undefined,
): string | undefined {
  const listed = presentation?.statusConditions;
  const hint = presentation?.conditionsField;
  if (listed === undefined || hint === undefined) {
    return undefined;
  }

  const conditions = read(hint.path);
  const items = own(conditions, 'kind') === 'list' ? own(conditions, 'value') : undefined;
  if (!Array.isArray(items)) {
    return undefined;
  }

  let first = listed.length;
  let status: string | undefined;
  for (const item of items as readonly unknown[]) {
    const type = scalarText(valueAt(item, [hint.type]));
    const at = listed.findIndex((entry) => entry.type === type);
    if (at !== -1 && at < first) {
      first = at;
      status =
        hint.status === undefined
          ? undefined
          : scalarText(valueAt(item, [hint.status]))?.toLowerCase();
      if (at === 0) {
        break;
      }
    }
  }

  const word =
    status === 'true' ? listed[first]?.true : status === 'false' ? listed[first]?.false : undefined;
  return word === '' ? undefined : word;
}

/**
 * The role one condition is drawn with: the one the type declares for its word, `True` or `False` in any case of letters; a declared type that says neither needs a look. A type that is not declared is `info`, whatever the status: which way is
 * good is never guessed from a name.
 */
export function conditionRole(
  presentation: TypePresentation,
  type: string,
  status: string | undefined,
): StatusRole {
  const entry = presentation.statusConditions?.find((listed) => listed.type === type);
  if (entry === undefined) {
    return 'info';
  }

  const said = status?.toLowerCase();
  if (said !== 'true' && said !== 'false') {
    return 'attention';
  }

  const word = said === 'true' ? entry.true : entry.false;
  const role = word === undefined ? undefined : own(presentation.statusRoles, word);
  return typeof role === 'string' && isStatusRole(role) ? role : 'info';
}

/** How long an object may take to go before the word for it is a warning: the host's, for every type alike. */
export const STUCK_LEAVING_MS = 5 * 60_000;

/** An RFC 3339 time: with its zone, which a time of leaving has to say. */
const ZONED = /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?(?:Z|[+-]\d{2}:\d{2})$/i;
/** Go's empty time, which a server writes for a time that is not set. */
const NO_TIME = Date.parse('0001-01-01T00:00:00Z');

/** When the record says its object was asked to go: the time at the type's leaving field. */
export function leavingSince(
  read: ReadAt,
  presentation: TypePresentation | undefined,
): number | undefined {
  const path = presentation?.leavingField;
  const said = path === undefined ? undefined : scalarText(read(path));
  const at = said === undefined || !ZONED.test(said) ? Number.NaN : Date.parse(said);
  return Number.isFinite(at) && at !== NO_TIME ? at : undefined;
}

export const leavingWords = (since: number): string =>
  `Deleting since ${new Date(since).toLocaleString()}`;

/** The status of an object that is leaving. It has no tip: what draws it adds one, so that a search or a sort makes none. */
export const leavingCell = (long: boolean): Extract<Cell, { kind: 'status' }> => ({
  kind: 'status',
  label: 'Deleting',
  role: long ? 'attention' : 'info',
});

/**
 * The status of a record: Deleting while its object is leaving, and else the word of a condition, or of the status field. An object that is leaving still reports how it stood, which says nothing of one that is going.
 */
export function statusCell(
  read: ReadAt,
  presentation: TypePresentation | undefined,
  now: number = Date.now(),
): Cell | undefined {
  const since = leavingSince(read, presentation);
  if (since !== undefined) {
    return leavingCell(now - since >= STUCK_LEAVING_MS);
  }

  const roles = presentation?.statusRoles;
  const word = conditionWord(read, presentation);
  if (word !== undefined) {
    return cellAt({ kind: 'string', value: word }, 'status', roles);
  }

  return presentation?.statusField === undefined
    ? undefined
    : cellAt(read(presentation.statusField), 'status', roles);
}

/** Whether the source read the whole of a record; a cut that a reader's projection made is beside the point. */
export const readWhole = ({ record }: HostRecord): boolean =>
  (record.coverage.projectedFrom ?? record.coverage.kind) === 'complete';
