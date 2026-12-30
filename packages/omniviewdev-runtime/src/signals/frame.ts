import type {
  FieldType,
  FrameKind,
  IdentityScope,
  SignalStatus,
  TruncationCause,
  UnitId,
} from '@omniviewdev/kit';
import type { ResourceReference } from '../resource/v2/reference';

/**
 * Reads one frame of the signal window JSON (`pkg/signals/json.go` of the plugin SDK), which the host writes columnar: `{"k":kind,"v":[1,0],"r":rows,"f":[field…],"m":{meta}}`.
 *
 * The parsed column arrays are kept as they are: no object is made for a row, the time of a row of a grid is computed when it is read, and the times of an irregular column are summed once. The bounds of the contract are checked before anything is made of a
 * frame. The values themselves are the host's, which has validated them; a value of another type than its column reads as no value. Text of a plugin (labels, source ids, field names) stays in arrays and `Map`s and is never a key of an object.
 */

/** A key and a value. */
export type SignalLabel = readonly [key: string, value: string];

interface FieldOf<Type extends FieldType, Value> {
  readonly name: string;
  readonly display?: string | undefined;
  readonly type: Type;
  readonly unit?: UnitId | undefined;
  readonly labels: readonly SignalLabel[];
  /** The value of a row, and `null` for a row that has none or is not in the frame. A null is a gap, never 0. */
  readonly value: (row: number) => Value | null;
}

/** A column, by its type: a time is in microseconds, and the value of an enum is its code and of a subject or a source its number. A log line with no time of its own has `null`. */
export type SignalField =
  | FieldOf<'time' | 'number' | 'int' | 'enum' | 'subject' | 'source', number>
  | FieldOf<'string', string>
  | FieldOf<'bool', boolean>;

export interface SignalSubject {
  readonly n: number;
  readonly pluginId: string;
  readonly route: { readonly connection: string };
  readonly reference?: ResourceReference;
  readonly part?: { readonly kind: string; readonly name: string };
  readonly addressKey?: string;
}

export interface SignalSource {
  readonly n: number;
  readonly id: string;
  readonly subject: number;
  readonly labels?: readonly SignalLabel[];
  readonly timesAreSource?: boolean;
}

export interface SignalMeta {
  readonly status: SignalStatus;
  readonly message?: string;
  readonly source?: {
    readonly pluginId?: string;
    readonly connectionId?: string;
    readonly providerId?: string;
    readonly datasourceUid?: string;
    readonly datasourceKind?: string;
    readonly native?: boolean;
  };
  /** The entries of the subject table by their numbers: of a query frame all it uses, of a stream frame those new to its session. */
  readonly subjects: ReadonlyMap<number, SignalSubject>;
  readonly sources: ReadonlyMap<number, SignalSource>;
  readonly window?: { readonly from: number; readonly to: number; readonly step?: number };
  readonly observedAt?: number;
  readonly identityScope?: IdentityScope;
  readonly seq?: number;
  readonly truncated: { readonly truncated: boolean; readonly causes: readonly TruncationCause[] };
}

export interface SignalFrame {
  readonly kind: FrameKind;
  readonly version: readonly [major: number, minor: number];
  readonly rows: number;
  /** All the fields of the kind in its order, or none in a frame with no row that says something of itself alone. */
  readonly fields: readonly SignalField[];
  /** The field that holds the values of a series or numeric frame, which is named by its signal. */
  readonly valueField: SignalField | undefined;
  readonly meta: SignalMeta;
  readonly field: (name: string) => SignalField | undefined;
}

/** A frame that cannot be read. It says nothing of what it was given. */
export class SignalFrameError extends Error {
  override readonly name = 'SignalFrameError';
  constructor() {
    super('signals: a frame that the window cannot read');
  }
}

// The bounds of the contract (`pkg/signals/limits.go`): the rows of each kind, and the sizes of the lists a frame says of itself.
const maxRows: Readonly<Record<FrameKind, number>> = {
  series: 10_000,
  numeric: 256,
  logs: 10_000,
  events: 10_000,
};
const maxFields = 16;
const maxLabels = 16;
const maxTableEntries = 4096;

const fieldTypes: Readonly<Record<FieldType, 'number' | 'string' | 'boolean'>> = {
  time: 'number',
  number: 'number',
  int: 'number',
  string: 'string',
  bool: 'boolean',
  enum: 'number',
  subject: 'number',
  source: 'number',
};

/** The fields of each kind in their order (`pkg/signals/schema.go`); the name of a value field is its signal's, so any. */
type Column = readonly [name: string | undefined, type: FieldType];
const schemas: Readonly<Record<FrameKind, readonly Column[]>> = {
  series: [
    ['time', 'time'],
    [undefined, 'number'],
  ],
  numeric: [
    ['subject', 'subject'],
    [undefined, 'number'],
    ['status', 'enum'],
    ['observedAt', 'time'],
  ],
  logs: [
    ['time', 'time'],
    ['body', 'string'],
    ['severity', 'enum'],
    ['source', 'source'],
    ['origin', 'enum'],
    ['replay', 'bool'],
  ],
  events: [
    ['time', 'time'],
    ['last', 'time'],
    ['severity', 'enum'],
    ['reason', 'string'],
    ['message', 'string'],
    ['subject', 'subject'],
    ['count', 'int'],
    ['id', 'string'],
    ['origin', 'string'],
  ],
};

const refuse = (): never => {
  throw new SignalFrameError();
};

const object = (value: unknown): Readonly<Record<string, unknown>> => {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    return refuse();
  }

  return value as Readonly<Record<string, unknown>>;
};

/** A list of at most `most` entries, or nothing for a member that is left out. */
const list = (value: unknown, most: number): readonly unknown[] => {
  if (value === undefined) {
    return [];
  }

  return Array.isArray(value) && value.length <= most ? value : refuse();
};

const text = (value: unknown): string => (typeof value === 'string' ? value : refuse());
const optionalText = (value: unknown): string | undefined =>
  value === undefined ? undefined : text(value);
const integer = (value: unknown): number =>
  Number.isSafeInteger(value) ? (value as number) : refuse();

const labelsOf = (value: unknown): readonly SignalLabel[] => {
  const labels = list(value, maxLabels);
  for (const label of labels) {
    if (
      !Array.isArray(label) ||
      label.length !== 2 ||
      typeof label[0] !== 'string' ||
      typeof label[1] !== 'string'
    ) {
      refuse();
    }
  }

  return labels as readonly SignalLabel[];
};

/** The times of a column that is not on a grid: each entry is the step from the row that had a time before it, the first from 0, or null. */
function summed(deltas: readonly unknown[]): Float64Array {
  const times = new Float64Array(deltas.length);
  let at = 0;
  for (let row = 0; row < deltas.length; row += 1) {
    const step = deltas[row];
    if (step === null) {
      times[row] = Number.NaN;
    } else {
      at += integer(step);
      times[row] = at;
    }
  }

  return times;
}

function fieldOf(value: unknown, rows: number): SignalField {
  const field = object(value);
  const name = text(field.n);
  const type = text(field.t) as FieldType;
  const holds = Object.hasOwn(fieldTypes, type) ? fieldTypes[type] : refuse();
  const column = (of: unknown): readonly unknown[] =>
    Array.isArray(of) && of.length === rows ? of : refuse();
  const within = (row: number) => Number.isInteger(row) && row >= 0 && row < rows;

  // A column has one representation: a grid or steps for times, and values for every other type.
  const forms =
    (field.g === undefined ? 0 : 1) +
    (field.d === undefined ? 0 : 1) +
    (field.v === undefined ? 0 : 1);
  if (forms !== 1 || (field.v === undefined) !== (type === 'time')) {
    refuse();
  }

  let read: (row: number) => number | string | boolean | null;
  if (field.g !== undefined) {
    const grid = list(field.g, 2);
    const from = integer(grid[0]);
    const step = integer(grid[1]);
    if (step <= 0) {
      refuse();
    }

    read = (row) => {
      if (!within(row)) {
        return null;
      }

      // Past 2^53 the product is rounded before a start below zero brings it back into range.
      const offset = row * step;
      return Number.isSafeInteger(offset)
        ? from + offset
        : Number(BigInt(from) + BigInt(row) * BigInt(step));
    };
  } else if (type === 'time') {
    const times = summed(column(field.d));
    read = (row) => {
      const at = within(row) ? times[row] : undefined;
      return at === undefined || Number.isNaN(at) ? null : at;
    };
  } else {
    const values = column(field.v);
    read = (row) => {
      const held = within(row) ? values[row] : null;
      return typeof held === holds ? (held as number | string | boolean) : null;
    };
  }

  // `read` gives values of the type's own kind only, which the union states and the compiler cannot see through `type`.
  return {
    name,
    type,
    display: optionalText(field.h),
    unit: optionalText(field.u) as UnitId | undefined,
    labels: labelsOf(field.l),
    value: read,
  } as SignalField;
}

/** A frame holds every field of its kind, in order. One with no field and no row says something of itself alone. */
function fieldsOf(value: unknown, kind: FrameKind, rows: number): readonly SignalField[] {
  const fields = list(value, maxFields).map((field) => fieldOf(field, rows));
  const schema = schemas[kind];
  if (
    (fields.length > 0 || rows > 0) &&
    (fields.length !== schema.length ||
      !schema.every(
        ([name, type], at) =>
          fields[at]?.type === type && (name === undefined || fields[at].name === name),
      ))
  ) {
    refuse();
  }

  return fields;
}

/** A log line that has no time of its own is written as 0: it has none, not the first instant of 1970. */
function untimed(field: SignalField): SignalField {
  if (field.type !== 'time') {
    return field;
  }

  const read = field.value;
  return { ...field, value: (row) => read(row) || null };
}

/** A table of the meta by the numbers of its entries. */
function table<Entry extends { readonly n: number }>(value: unknown): ReadonlyMap<number, Entry> {
  const entries = new Map<number, Entry>();
  for (const given of list(value, maxTableEntries)) {
    const entry = object(given);
    if ('labels' in entry) {
      labelsOf(entry.labels);
    }

    entries.set(integer(entry.n), entry as unknown as Entry);
  }

  return entries;
}

function metaOf(value: unknown): SignalMeta {
  const meta = object(value);
  const truncated = meta.truncated === undefined ? undefined : object(meta.truncated);
  // The other members are the host's and are given as it wrote them.
  const said = meta as unknown as Omit<SignalMeta, 'subjects' | 'sources' | 'truncated'>;
  return {
    ...said,
    status: text(meta.status) as SignalStatus,
    subjects: table<SignalSubject>(meta.subjects),
    sources: table<SignalSource>(meta.sources),
    truncated:
      truncated === undefined
        ? { truncated: false, causes: [] }
        : {
            truncated: truncated.truncated === true,
            causes: list(truncated.causes, maxFields).map(text) as TruncationCause[],
          },
  };
}

/** Reads a frame of the window JSON, as `JSON.parse` gives it. Throws `SignalFrameError` for one that is not of this version or is over the bounds of the contract. */
export function decodeFrame(wire: unknown): SignalFrame {
  const frame = object(wire);
  const kind = text(frame.k) as FrameKind;
  const most = Object.hasOwn(maxRows, kind) ? maxRows[kind] : refuse();
  const version = list(frame.v, 2);
  // A later minor version only widens what a reader accepts; another major version is another contract.
  const major = integer(version[0]) === 1 ? 1 : refuse();
  const minor = integer(version[1]);
  if (minor < 0) {
    refuse();
  }
  const rows = integer(frame.r);
  if (rows < 0 || rows > most) {
    refuse();
  }

  const read = fieldsOf(frame.f, kind, rows);
  const fields =
    kind === 'logs' ? read.map((field) => (field.name === 'time' ? untimed(field) : field)) : read;
  return {
    kind,
    version: [major, minor],
    rows,
    fields,
    // The second field of the kinds that have a value.
    valueField: kind === 'series' || kind === 'numeric' ? fields[1] : undefined,
    meta: metaOf(frame.m),
    field: (name) => fields.find((field) => field.name === name),
  };
}
