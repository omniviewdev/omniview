import {
  DATA_COLORS,
  UNITS,
  isChipTone,
  isIconName,
  isStatusRole,
  type Cell,
  type CellKind,
  type LinkTarget,
  type TimeStyle,
} from '@omniviewdev/kit';
import { isRecord } from '../../values';

// The cells a plugin hands over as data (the sections of a detail page now; documents and offers later), checked where they cross into the host. The kit draws the closed set of cells (`CellView`, the types in
// `@omniviewdev/kit`); this module says which values are one of them. It reads what a plugin sent and nothing else: no copy, no clock, no log, no throw for a value that is wrong. The golden corpus beside it
// (`cell-corpus/valid` and `cell-corpus/invalid`, one JSON file each) is the contract the Go projection of cells is written against: nothing else keeps the two in step.

/** The id of the vocabulary. A document or an offer names it once, so a cell carries no tag of its own; a change that breaks a cell is a new id. */
export const CELL_VOCABULARY = 'omniview.cell/v1';

/**
 * The bounds of a cell, in UTF-16 units for a text and in members for a list. A value over one is refused whole, never cut: what a person reads is what the plugin sent. A text of 128 units is a name, a status word or a
 * label; a tip may say more.
 */
export const CELL_LIMITS = Object.freeze({
  /** A text, a label, a reason, a tag, the words of a part. */
  word: 128,
  /** The text of a `text` cell and of a `ref` cell: a value that is read, not a word (an image reference, a path, an object's name, an annotation). It is drawn whole and cut by its box, its whole in the tip. */
  text: 512,
  tip: 512,
  /** The tags of one cell. */
  tags: 64,
  /** The steps of one ratio's tones. */
  thresholds: 8,
  /** The samples of one sparkline. */
  sparkline: 256,
  /** The parts of one stack bar. */
  stackbar: 12,
  /** A resource destination's scope: how many dimensions it names. */
  scope: 8,
  /** A destination: the id of its page, how many parameters it has, and the longest name and value of a parameter. */
  page: 64,
  params: 8,
  paramName: 64,
  paramValue: 256,
});

/**
 * Why a value is not a cell. The code says what kind of fault it is and never carries what the plugin sent, so it is safe to log.
 *
 * - `kind`: not an object, or its `kind` is missing or is not one of the vocabulary's.
 * - `field`: a member is missing, of the wrong type, not a finite number, empty, outside its closed set, or not a member of its kind (a cell has no colour, no function, no node).
 * - `cap`: a text or a list over its limit (`CELL_LIMITS`), or a number outside the range of its field.
 * - `unit`: a unit that is not in the registry of the signal vocabulary.
 * - `role`: a state's role that is not one of the kit's seven.
 */
export type CellRefusal = 'kind' | 'field' | 'cap' | 'unit' | 'role';

type Members = Readonly<Record<string, unknown>>;
/** The fault of one member, or undefined when it is sound. */
type Check = (member: unknown) => CellRefusal | undefined;
type Shape = {
  readonly required: readonly string[];
  readonly fields: Readonly<Record<string, Check>>;
  /** A rule that holds across members, for the one a single member cannot say. */
  readonly across?: ((cell: Members) => CellRefusal | undefined) | undefined;
};

/** Epoch milliseconds a `Date` can hold: an instant beyond it has no clock to read. */
const MAX_INSTANT = 8.64e15;
const MAX_AMOUNT = Number.MAX_SAFE_INTEGER;
const UNIT_IDS: ReadonlySet<string> = new Set(UNITS.map(({ id }) => id));
const HUES: ReadonlySet<string> = new Set(DATA_COLORS);

// Each closed set is written as a record of every name it holds, so a name added to its type and left out here does not compile.
const TIME_STYLES: Readonly<Record<TimeStyle, true>> = { time: true, datetime: true, date: true };
const SEVERITIES: Readonly<Record<Extract<Cell, { kind: 'finding' }>['worst'], true>> = {
  error: true,
  warning: true,
  info: true,
};
const NOT_TOLD: Readonly<Record<NonNullable<Extract<Cell, { kind: 'none' }>['state']>, true>> = {
  unknown: true,
  refused: true,
  forbidden: true,
};
const MARK_STATES: Readonly<Record<Extract<Cell, { kind: 'mark' }>['state'], true>> = {
  all: true,
  some: true,
  none: true,
};

/** A table with no prototype: a member called `constructor` or `toString` is not a field. */
const table = <T>(entries: Record<string, T>): Readonly<Record<string, T>> =>
  Object.freeze(Object.assign(Object.create(null) as Record<string, T>, entries));

/** A non-empty text of at most `limit` units. An empty text is a missing value, and a missing value is the `none` cell. */
const words =
  (limit: number): Check =>
  (member) =>
    typeof member !== 'string' || member === ''
      ? 'field'
      : member.length > limit
        ? 'cap'
        : undefined;

/** A finite number from `low` to `high`. */
const finite =
  (low: number, high: number): Check =>
  (member) =>
    typeof member !== 'number' || !Number.isFinite(member)
      ? 'field'
      : member < low || member > high
        ? 'cap'
        : undefined;

/** A whole number from `low` to `high`. */
const whole =
  (low: number, high: number): Check =>
  (member) =>
    typeof member !== 'number' || !Number.isInteger(member)
      ? 'field'
      : member < low || member > high
        ? 'cap'
        : undefined;

const oneOf =
  (names: Readonly<Record<string, true>>): Check =>
  (member) =>
    typeof member === 'string' && Object.hasOwn(names, member) ? undefined : 'field';

const WORD = words(CELL_LIMITS.word);
const TEXT = words(CELL_LIMITS.text);
const TIP = words(CELL_LIMITS.tip);
const AMOUNT = finite(-MAX_AMOUNT, MAX_AMOUNT);
const INSTANT = finite(-MAX_INSTANT, MAX_INSTANT);
const SHARE = finite(0, 1);
const BOOLEAN: Check = (member) => (typeof member === 'boolean' ? undefined : 'field');
const KIND: Check = () => undefined;
const ROLE: Check = (member) =>
  typeof member !== 'string' ? 'field' : isStatusRole(member) ? undefined : 'role';
const UNIT: Check = (member) =>
  typeof member !== 'string' ? 'field' : UNIT_IDS.has(member) ? undefined : 'unit';
const TONE: Check = (member) =>
  typeof member === 'string' && isChipTone(member) ? undefined : 'field';
const PART_TONE: Check = (member) =>
  typeof member === 'string' && (isChipTone(member) || HUES.has(member)) ? undefined : 'field';
const GLYPH: Check = (member) =>
  typeof member === 'string' && isIconName(member) ? undefined : 'field';
/** A sample of a series: a number, or `null` for a gap. */
const SAMPLE: Check = (member) => (member === null ? undefined : AMOUNT(member));

/** The first fault of the members of a cell, or of an item of one: a member that is not the shape's, one of the wrong sort, or one that is missing. */
function shapeRefusal(shape: Shape, cell: Members): CellRefusal | undefined {
  for (const name in cell) {
    const check = shape.fields[name];
    if (check === undefined) {
      return 'field';
    }

    const member = cell[name];
    // A member left undefined is a member left out.
    if (member === undefined) {
      continue;
    }

    const refusal = check(member);
    if (refusal !== undefined) {
      return refusal;
    }
  }

  for (const name of shape.required) {
    if (cell[name] === undefined) {
      return 'field';
    }
  }

  return shape.across?.(cell);
}

/** The shape of a cell: its `kind` and the members of its kind. */
const shape = (
  required: readonly string[],
  fields: Record<string, Check>,
  across?: Shape['across'],
): Shape => ({ required, fields: table({ kind: KIND, ...fields }), across });

/** The shape of an item a cell holds (a tag, a part, a destination): members only, no `kind`. */
const itemShape = (required: readonly string[], fields: Record<string, Check>): Shape => ({
  required,
  fields: table(fields),
});

const objectOf =
  (of: Shape): Check =>
  (member) =>
    isRecord(member) ? shapeRefusal(of, member) : 'field';

const listOf =
  (limit: number, item: Check): Check =>
  (member) => {
    if (!Array.isArray(member)) {
      return 'field';
    }

    if (member.length > limit) {
      return 'cap';
    }

    for (let index = 0; index < member.length; index += 1) {
      const refusal = item(member[index]);
      if (refusal !== undefined) {
        return refusal;
      }
    }

    return undefined;
  };

const PARAM_VALUE = words(CELL_LIMITS.paramValue);

/** The parameters of a destination: at most eight, each a name of at most 64 units and a value of at most 256, which is room for the name of a thing. */
const PARAMS: Check = (member) => {
  if (!isRecord(member)) {
    return 'field';
  }

  let count = 0;
  for (const name in member) {
    count += 1;
    if (name === '') {
      return 'field';
    }

    if (count > CELL_LIMITS.params || name.length > CELL_LIMITS.paramName) {
      return 'cap';
    }

    const refusal = PARAM_VALUE(member[name]);
    if (refusal !== undefined) {
      return refusal;
    }
  }

  return undefined;
};

const PAGE_TARGET = objectOf(
  itemShape(['page'], { page: words(CELL_LIMITS.page), params: PARAMS }),
);

/** A resource of any plugin, as the kit's `LinkedResource` names it: its address (what tells it apart in its connection, no authority), the incarnation it was when the link was made and one part of it. */
const ADDRESS = objectOf(
  itemShape(['provider', 'type', 'scope', 'id'], {
    provider: WORD,
    type: WORD,
    scope: listOf(
      CELL_LIMITS.scope,
      objectOf(itemShape(['dimension', 'value'], { dimension: WORD, value: PARAM_VALUE })),
    ),
    id: PARAM_VALUE,
  }),
);
const RESOURCE = objectOf(
  itemShape(['plugin', 'connection', 'reference'], {
    plugin: WORD,
    connection: WORD,
    reference: objectOf(itemShape(['address'], { address: ADDRESS, incarnation: WORD })),
    part: objectOf(itemShape(['kind', 'name'], { kind: WORD, name: WORD })),
  }),
);
const RESOURCE_TARGET = objectOf(itemShape(['resource'], { resource: RESOURCE }));

/** A destination the plugin resolved: the kit's `LinkTarget`, one of the plugin's own pages or a resource of any plugin. */
const TARGET: Check = (member) =>
  isRecord(member) && Object.hasOwn(member, 'resource')
    ? RESOURCE_TARGET(member)
    : PAGE_TARGET(member);
const THRESHOLD = objectOf(itemShape(['at', 'tone'], { at: SHARE, tone: TONE }));
const TAG = objectOf(
  itemShape(['text'], { text: WORD, value: WORD, tone: TONE, icon: GLYPH, to: TARGET }),
);
const PART = objectOf(
  itemShape(['label', 'value'], { label: WORD, value: finite(0, MAX_AMOUNT), tone: PART_TONE }),
);

/** One shape for each kind of the vocabulary. The record says every kind, so a kind added to the kit's types and left out here does not compile. */
const SHAPES = {
  // `mono` is what plugins built before 0.39 send for `code` and for every number and address: it is admitted, and nothing draws it.
  text: shape(['text'], { text: TEXT, code: BOOLEAN, mono: BOOLEAN, tip: TIP }),
  status: shape(['label', 'role'], { label: WORD, role: ROLE, queued: BOOLEAN, tip: TIP }, (cell) =>
    cell.queued !== undefined && cell.role !== 'progress' ? 'field' : undefined,
  ),
  age: shape(['at'], { at: INSTANT }),
  elapsed: shape(['since'], { since: INSTANT, until: INSTANT }),
  time: shape(['at'], { at: INSTANT, show: oneOf(TIME_STYLES) }),
  ref: shape(['text'], { text: TEXT, to: TARGET, tip: TIP }),
  none: shape([], { state: oneOf(NOT_TOLD), reason: WORD }),
  number: shape(['value'], { value: AMOUNT, unit: UNIT, precision: whole(0, 20) }),
  quantity: shape(['value', 'unit'], { value: AMOUNT, unit: UNIT }),
  ratio: shape(['value', 'label'], {
    value: SHARE,
    label: WORD,
    text: WORD,
    thresholds: listOf(CELL_LIMITS.thresholds, THRESHOLD),
  }),
  tags: shape(['items'], { items: listOf(CELL_LIMITS.tags, TAG) }),
  bool: shape(['value'], { value: BOOLEAN, trueLabel: WORD, falseLabel: WORD }),
  finding: shape(['worst', 'count'], { worst: oneOf(SEVERITIES), count: whole(1, MAX_AMOUNT) }),
  mark: shape(['state'], { state: oneOf(MARK_STATES), tip: TIP }),
  sparkline: shape(['label', 'values'], {
    label: WORD,
    values: listOf(CELL_LIMITS.sparkline, SAMPLE),
    unit: UNIT,
  }),
  stackbar: shape(['label', 'parts'], { label: WORD, parts: listOf(CELL_LIMITS.stackbar, PART) }),
} satisfies Record<CellKind, Shape>;

const BY_KIND: ReadonlyMap<string, Shape> = new Map(Object.entries(SHAPES));

/**
 * The destination a plugin gave, or the code of its first fault: the same check a cell's `to` has, for a boundary that holds a destination of its own (the row of a list section). It returns the plugin's own object, and never echoes what it read.
 */
export function admitLinkTarget(value: unknown): LinkTarget | CellRefusal {
  return TARGET(value) ?? (value as LinkTarget);
}

/**
 * The cell a plugin sent, or the code of the first fault in it (`CellRefusal`; a cell is never a string, so `typeof` tells them apart). A cell is one of the vocabulary's kinds, holds the members its kind has and
 * no others, each of the right sort and within its limit (`CELL_LIMITS`), with a unit from the registry and a role from the kit's seven. It is the check a boundary applies to data from a plugin (a section of a
 * detail page; documents and offers later): a cell drawn by a plugin's own React code is typed and needs none. A refused cell is drawn as the dash by whoever asked, and its code is what they log.
 *
 * It runs once for each cell of each row of a big list, so it makes no object of its own: it reads the members in one pass (the engine boxes a number it reads that is not a small integer, as an instant is), returns the
 * plugin's own object (admit and draw it in the same pass, as nothing here stops a plugin from changing it later), and a value that is wrong stops at its first fault. It never throws for a value it does not understand and
 * never echoes what it read.
 */
export function admitCell(value: unknown): Cell | CellRefusal {
  if (!isRecord(value)) {
    return 'kind';
  }

  const { kind } = value;
  const shaped = typeof kind === 'string' ? BY_KIND.get(kind) : undefined;
  if (shaped === undefined) {
    return 'kind';
  }

  return shapeRefusal(shaped, value) ?? (value as Cell);
}
