/**
 * Reads one frame of the signal window JSON (`pkg/signals/json.go` of the plugin SDK), which the host writes columnar: `{"k":kind,"v":[1,0],"r":rows,"f":[field…],"m":{meta}}`.
 *
 * The parsed column arrays are kept as they are: no object is made for a row, the time of a row of a grid is computed when it is read, and the times of an irregular column are summed once. The bounds of the contract are checked before anything is made of a
 * frame. The values themselves are the host's, which has validated them; a value of another type than its column reads as no value. Text of a plugin (labels, source ids, field names) stays in arrays and `Map`s and is never a key of an object.
 */

export type SignalKind = 'series' | 'numeric' | 'logs' | 'events';
export type SignalFieldType = 'time' | 'number' | 'int' | 'string' | 'bool' | 'enum' | 'subject' | 'source';

/** A key and a value. */
export type SignalLabel = readonly [key: string, value: string];

export interface SignalField {
  readonly name: string;
  readonly display?: string | undefined;
  readonly type: SignalFieldType;
  readonly unit?: string | undefined;
  readonly labels: readonly SignalLabel[];
  /** The value of a row: a time in microseconds, a number (also the code of an enum and the number of a subject or a source), a string or a boolean, and `null` for a row that has none or is not in the frame. A null is a gap, never 0. */
  readonly value: (row: number) => number | string | boolean | null;
}

export interface SignalSubject {
  readonly n: number;
  readonly pluginId: string;
  readonly route: { readonly connection: string };
  readonly reference?: {
    readonly address: { readonly provider: string; readonly authority: string; readonly type: string; readonly scope: ReadonlyArray<{ readonly dimension: string; readonly value: string }>; readonly id: string };
    readonly incarnation?: string;
  };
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
  readonly status: string;
  readonly message?: string;
  readonly source?: { readonly pluginId?: string; readonly connectionId?: string; readonly providerId?: string; readonly datasourceUid?: string; readonly datasourceKind?: string; readonly native?: boolean };
  /** The entries of the subject table by their numbers: of a query frame all it uses, of a stream frame those new to its session. */
  readonly subjects: ReadonlyMap<number, SignalSubject>;
  readonly sources: ReadonlyMap<number, SignalSource>;
  readonly window?: { readonly from: number; readonly to: number; readonly step?: number };
  readonly observedAt?: number;
  readonly identityScope?: string;
  readonly seq?: number;
  readonly truncated: { readonly truncated: boolean; readonly causes: readonly string[] };
}

export interface SignalFrame {
  readonly kind: SignalKind;
  readonly version: readonly [major: number, minor: number];
  readonly rows: number;
  readonly fields: readonly SignalField[];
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
const maxRows: Readonly<Record<SignalKind, number>> = { series: 10_000, numeric: 256, logs: 10_000, events: 10_000 };
const maxFields = 16;
const maxLabels = 16;
const maxTableEntries = 4096;

const fieldTypes: Readonly<Record<SignalFieldType, 'number' | 'string' | 'boolean'>> = {
  time: 'number', number: 'number', int: 'number', string: 'string', bool: 'boolean', enum: 'number', subject: 'number', source: 'number',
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
const optionalText = (value: unknown): string | undefined => (value === undefined ? undefined : text(value));
const integer = (value: unknown): number => (Number.isSafeInteger(value) ? (value as number) : refuse());

const labelsOf = (value: unknown): readonly SignalLabel[] => {
  const labels = list(value, maxLabels);
  for (const label of labels) {
    if (!Array.isArray(label) || label.length !== 2 || typeof label[0] !== 'string' || typeof label[1] !== 'string') {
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
  const type = text(field.t) as SignalFieldType;
  const holds = Object.hasOwn(fieldTypes, type) ? fieldTypes[type] : refuse();
  const column = (of: unknown): readonly unknown[] => (Array.isArray(of) && of.length === rows ? of : refuse());
  const within = (row: number) => Number.isInteger(row) && row >= 0 && row < rows;

  let read: SignalField['value'];
  if (type === 'time' && field.g !== undefined) {
    const grid = list(field.g, 2);
    const from = integer(grid[0]);
    const step = integer(grid[1]);
    if (step <= 0) {
      refuse();
    }

    read = (row) => (within(row) ? from + row * step : null);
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

  return { name, type, display: optionalText(field.h), unit: optionalText(field.u), labels: labelsOf(field.l), value: read };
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
    status: text(meta.status),
    subjects: table<SignalSubject>(meta.subjects),
    sources: table<SignalSource>(meta.sources),
    truncated: truncated === undefined ? { truncated: false, causes: [] } : { truncated: truncated.truncated === true, causes: list(truncated.causes, maxFields).map(text) },
  };
}

/** Reads a frame of the window JSON, as `JSON.parse` gives it. Throws `SignalFrameError` for one that is not of this version or is over the bounds of the contract. */
export function decodeFrame(wire: unknown): SignalFrame {
  const frame = object(wire);
  const kind = text(frame.k) as SignalKind;
  const most = Object.hasOwn(maxRows, kind) ? maxRows[kind] : refuse();
  const version = list(frame.v, 2);
  // A later minor version only widens what a reader accepts; another major version is another contract.
  const major = integer(version[0]) === 1 ? 1 : refuse();
  const minor = integer(version[1]);
  const rows = integer(frame.r);
  if (rows < 0 || rows > most) {
    refuse();
  }

  const fields = list(frame.f, maxFields).map((field) => fieldOf(field, rows));
  return {
    kind,
    version: [major, minor],
    rows,
    fields,
    meta: metaOf(frame.m),
    field: (name) => fields.find((field) => field.name === name),
  };
}
