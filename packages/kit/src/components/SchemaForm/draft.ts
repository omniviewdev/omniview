// The schema form's draft: the one step that reads the caller's draft, the changes the form makes to it, what applies and what stops a submit. No React and no DOM.
// The caller's draft and errors are untrusted, as the model is (see `./model`): each is read once, as own data, within the budgets, into data of the form's own.
import { lineText, pointerOf } from '../ObjectTree/model';
import {
  Refusal,
  SCHEMA_FORM_BUDGETS,
  isObject,
  type FieldNode,
  type FormClause,
  type FormModel,
  type FormPath,
  type SchemaFormBudgets,
  type SecretPaths,
  type Source,
} from './model';

/** The draft as the form holds it: JSON data. A value the form hands out is frozen. */
export type SchemaFormValue =
  | null
  | boolean
  | number
  | string
  | readonly SchemaFormValue[]
  | SchemaFormObject;

/** The draft's top, and every object in it. */
export type SchemaFormObject = { readonly [member: string]: SchemaFormValue };

/** The most characters of one error sentence the form keeps. */
export const ERROR_AT = 512;
/** The most characters of a pointer in a sentence of refusal. */
const POINTER_AT = 64;

/** What the form made itself: its drafts are frozen and complete, so a draft handed back to the form is not read again. */
const made = new WeakSet();

const emptyDraft: SchemaFormObject = Object.freeze({});
made.add(emptyDraft);

export type DraftResult = { readonly draft: SchemaFormObject } | { readonly refusal: string };

type Plain = Record<string, unknown> | unknown[];

/** A group of the caller's being copied: where it is, and the copy it fills. */
type Step = {
  readonly source: Source;
  readonly target: Plain;
  readonly array: boolean;
  readonly depth: number;
  readonly parent: Step | undefined;
  readonly segment: string | number | undefined;
};

/** The JSON Pointer of a place, as a line; the top is `(the top)`. */
function placeOf(step: Step | undefined, last?: string | number): string {
  const path: Array<string | number> = last === undefined ? [] : [last];
  for (let at = step; at !== undefined; at = at.parent) {
    if (at.segment !== undefined) {
      path.push(at.segment);
    }
  }

  const pointer = pointerOf(path.reverse());
  return pointer === '' ? '(the top)' : lineText(pointer, POINTER_AT);
}

/** An object any realm made with an object literal, `JSON.parse` or `Object.create(null)`: no class instance, no Map, no Date. */
function isPlain(source: Source): boolean {
  const prototype = Reflect.getPrototypeOf(source);
  return prototype === null || Reflect.getPrototypeOf(prototype) === null;
}

const define = (target: Plain, key: string, value: unknown): void => {
  // `defineProperty`, so that a member named `__proto__` is a member and not the prototype.
  Object.defineProperty(target, key, {
    value,
    enumerable: true,
    writable: true,
    configurable: true,
  });
};

/**
 * Reads the caller's draft into a value of the form's own: a frozen copy, level by level (no recursion), within the budgets. It holds JSON data only: an object,
 * a list, text, a finite number, true, false or null. Anything else (a getter, a symbol name, a gap in a list, `undefined`, a class instance, a cycle) is refused
 * with a sentence that says where; a draft over a budget is refused whole, never cut. Members the model does not describe are kept: the form edits only what it
 * draws. A draft the form made itself is handed back as it is. An absent draft is the empty object.
 */
export function admitDraft(
  value: unknown,
  budgets: SchemaFormBudgets = SCHEMA_FORM_BUDGETS,
): DraftResult {
  if (value === undefined) {
    return { draft: emptyDraft };
  }

  if (isObject(value) && made.has(value)) {
    return { draft: value as unknown as SchemaFormObject };
  }

  let nodes = 0;
  let text = 0;
  const queue: Step[] = [];
  const containers: Plain[] = [];

  const spend = (characters: number): void => {
    text += characters;
    if (text > budgets.valueText) {
      throw new Refusal(
        `The draft holds more than ${String(budgets.valueText)} characters of text.`,
      );
    }
  };

  /** A member's value of an object: own, enumerable, and data. `length` of a list is the one member that is not enumerable. */
  const member = (step: Step, key: string, length = false): unknown => {
    let descriptor: PropertyDescriptor | undefined;
    try {
      descriptor = Reflect.getOwnPropertyDescriptor(step.source, key);
    } catch {
      throw new Refusal(`The draft could not be read at ${placeOf(step, key)}.`);
    }

    if (descriptor === undefined || (!length && descriptor.enumerable !== true)) {
      throw new Refusal(`The draft has ${placeOf(step, key)} as a member that is not plain data.`);
    }

    if (!Object.hasOwn(descriptor, 'value')) {
      throw new Refusal(
        `The draft has ${placeOf(step, key)} as a getter, which the form does not run.`,
      );
    }

    return descriptor.value as unknown;
  };

  /** One value: a scalar is its own copy; a group makes an empty copy, which is queued to be filled. */
  const open = (
    raw: unknown,
    parent: Step | undefined,
    segment: string | number | undefined,
    depth: number,
  ): unknown => {
    nodes += 1;
    if (nodes > budgets.nodes) {
      throw new Refusal(`The draft holds more than ${String(budgets.nodes)} values.`);
    }

    switch (typeof raw) {
      case 'string':
        spend(raw.length);
        return raw;
      case 'boolean':
        return raw;
      case 'number':
        if (!Number.isFinite(raw)) {
          throw new Refusal(
            `The draft holds a number that is not finite at ${placeOf(parent, segment)}.`,
          );
        }

        return raw;
      case 'object':
        break;
      case 'bigint':
      case 'function':
      case 'symbol':
      case 'undefined':
        throw new Refusal(
          `The draft holds a value JSON cannot hold at ${placeOf(parent, segment)}.`,
        );
    }

    if (raw === null) {
      return null;
    }

    const source = raw as Source;
    if (depth >= budgets.valueDepth) {
      throw new Refusal(`The draft is more than ${String(budgets.valueDepth)} levels deep.`);
    }

    for (let above = parent; above !== undefined; above = above.parent) {
      if (above.source === source) {
        throw new Refusal(`The draft holds itself at ${placeOf(parent, segment)}.`);
      }
    }

    let array: boolean;
    let plain: boolean;
    try {
      array = Array.isArray(source);
      plain = array || isPlain(source);
    } catch {
      throw new Refusal(`The draft could not be read at ${placeOf(parent, segment)}.`);
    }

    if (!plain) {
      throw new Refusal(
        `The draft holds an object that is not plain data at ${placeOf(parent, segment)}.`,
      );
    }

    const target: Plain = array ? [] : {};
    containers.push(target);
    queue.push({ source, target, array, depth, parent, segment });
    return target;
  };

  const fillList = (step: Step, keys: ReadonlyArray<string | symbol>): void => {
    const length = member(step, 'length', true);
    // A list's own keys are its elements in order, then `length`: any other member, a symbol or a gap breaks that.
    if (typeof length !== 'number' || keys.length !== length + 1 || keys[length] !== 'length') {
      throw new Refusal(
        `The draft has a list with a gap or an extra member at ${placeOf(step.parent, step.segment)}.`,
      );
    }

    for (let index = 0; index < length; index += 1) {
      const key = String(index);
      if (keys[index] !== key) {
        throw new Refusal(
          `The draft has a list with a gap or an extra member at ${placeOf(step.parent, step.segment)}.`,
        );
      }

      (step.target as unknown[]).push(open(member(step, key), step, index, step.depth + 1));
    }
  };

  const fill = (step: Step): void => {
    let keys: Array<string | symbol>;
    try {
      keys = Reflect.ownKeys(step.source);
    } catch {
      throw new Refusal(`The draft could not be read at ${placeOf(step.parent, step.segment)}.`);
    }

    if (step.array) {
      fillList(step, keys);
      return;
    }

    for (const key of keys) {
      if (typeof key !== 'string') {
        throw new Refusal(
          `The draft has a symbol as a name at ${placeOf(step.parent, step.segment)}.`,
        );
      }

      spend(key.length);
      define(step.target, key, open(member(step, key), step, key, step.depth + 1));
    }
  };

  try {
    const top = open(value, undefined, undefined, 0);
    if (top === null || typeof top !== 'object' || Array.isArray(top)) {
      throw new Refusal('The draft must be an object.');
    }

    // Level by level: the queue grows as groups are read.
    for (const step of queue) {
      fill(step);
    }

    for (const container of containers) {
      Object.freeze(container);
    }

    made.add(top);
    return { draft: top as SchemaFormObject };
  } catch (error) {
    if (error instanceof Refusal) {
      return { refusal: error.message };
    }

    throw error;
  }
}

/** The value at a path of the draft, or `undefined`. Reads own members only. */
export function readAt(
  draft: SchemaFormValue | undefined,
  path: FormPath,
): SchemaFormValue | undefined {
  let at: SchemaFormValue | undefined = draft;
  for (const segment of path) {
    if (at === null || typeof at !== 'object') {
      return undefined;
    }

    if (Array.isArray(at)) {
      const list = at as readonly SchemaFormValue[];
      at = typeof segment === 'number' && segment < list.length ? list[segment] : undefined;
    } else {
      const members = at as SchemaFormObject;
      at =
        typeof segment === 'string' && Object.hasOwn(members, segment)
          ? members[segment]
          : undefined;
    }
  }

  return at;
}

/** Marks a removal in `change`. */
export const REMOVE = Symbol('remove');

function frozen<T extends WeakKey>(value: T): T {
  Object.freeze(value);
  made.add(value);
  return value;
}

/** A copy of an object, without or with one member changed. */
function copyOf(
  members: SchemaFormObject,
  key: string,
  value: SchemaFormValue | typeof REMOVE,
): SchemaFormObject {
  const copy: Record<string, SchemaFormValue> = {};
  for (const name of Object.keys(members)) {
    if (name === key) {
      if (value !== REMOVE) {
        define(copy, name, value);
      }
    } else {
      define(copy, name, members[name]);
    }
  }

  if (value !== REMOVE && !Object.hasOwn(members, key)) {
    define(copy, key, value);
  }

  return frozen(copy);
}

/**
 * The draft with the value at `path` set to `value`, or removed (`REMOVE`). Only what lies on the path is copied: a part of the draft the change does not touch is
 * the same object, so a part that did not change can be told by identity. A change that changes nothing returns the draft itself. Removing the last member of an
 * object takes the object with it, so a field that is cleared leaves no empty object behind; the top is always kept. The path is never empty.
 */
export function change(
  draft: SchemaFormObject,
  path: FormPath,
  value: SchemaFormValue | typeof REMOVE,
): SchemaFormObject {
  const chain: Array<SchemaFormValue | undefined> = [draft];
  for (const segment of path) {
    chain.push(readAt(chain.at(-1), [segment]));
  }

  const current = chain.at(-1);
  // `Object.is`, so that -0 is told from 0.
  if (value === REMOVE ? current === undefined : Object.is(current, value)) {
    return draft;
  }

  let child: SchemaFormValue | typeof REMOVE = value;
  for (let at = path.length - 1; at >= 0; at -= 1) {
    const container = chain[at];
    const segment = path[at] ?? '';
    if (Array.isArray(container)) {
      const list = container as readonly SchemaFormValue[];
      const element = child;
      let next: SchemaFormValue[];
      if (element === REMOVE) {
        next = list.filter((_, index) => index !== segment);
      } else {
        // A change at the index past the end adds an element.
        next =
          segment === list.length
            ? [...list, element]
            : list.map((held, index) => (index === segment ? element : held));
      }

      child = frozen(next);
    } else if (container === undefined || container === null || typeof container !== 'object') {
      if (child === REMOVE) {
        return draft;
      }

      child = copyOf({}, String(segment), child);
    } else {
      const members = container as SchemaFormObject;
      const next = copyOf(members, String(segment), child);
      // An object left empty goes with its last member when it is itself a member of an object; an element of a list goes only when it is removed.
      child =
        child === REMOVE &&
        at > 0 &&
        !Array.isArray(chain[at - 1]) &&
        Object.keys(next).length === 0
          ? REMOVE
          : next;
    }
  }

  return child as SchemaFormObject;
}

function holds(clause: FormClause, draft: SchemaFormObject): boolean {
  const found = readAt(draft, clause.path);
  if (clause.present !== undefined) {
    return (found !== undefined) === clause.present;
  }

  return found !== undefined && clause.equals.some((candidate) => candidate === found);
}

/** Whether a field is drawn now: it is unconditional, or one of its conditions holds in the draft. */
export function applies(node: FieldNode, draft: SchemaFormObject): boolean {
  return (
    node.conditions === undefined ||
    node.conditions.some((condition) => condition.every((clause) => holds(clause, draft)))
  );
}

/**
 * What the conditional fields say of the draft, as one character each (`1` applies, `0` does not). It stays equal while no field changes shape, so a part of the
 * form that did not change shape is not drawn again.
 */
export function shapeOf(model: FormModel, draft: SchemaFormObject): string {
  return model.conditional.map((node) => (applies(node, draft) ? '1' : '0')).join('');
}

/** The ids of the conditional fields that do not apply, from a `shapeOf` key. */
export function hiddenOf(model: FormModel, key: string): ReadonlySet<number> {
  return new Set(model.conditional.filter((_, at) => key[at] === '0').map((node) => node.id));
}

const NUMBER = /^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/;
const DECIMAL = /^([+-]?)(\d*)\.?(\d*)(?:[eE]([+-]?\d+))?$/;

/** The text of a number as the form writes it. */
export function numberText(value: number): string {
  return Object.is(value, -0) ? '-0' : String(value);
}

/** The value a decimal text says, as its sign, its digits without the zeros at either end, and its exponent: two texts of one value have one key. */
function decimalKey(text: string): string {
  const [, sign = '', whole = '', fraction = '', exponent = '0'] = DECIMAL.exec(text) ?? [];
  let digits = `${whole}${fraction}`.replace(/^0+/, '');
  const minus = sign === '-' ? '-' : '';
  if (digits === '') {
    return `${minus}0`;
  }

  let power = Number(exponent) - fraction.length;
  while (digits.endsWith('0')) {
    digits = digits.slice(0, -1);
    power += 1;
  }

  return `${minus}${digits}e${String(power)}`;
}

/**
 * Whether a number is the one its text says: the same shortest decimal, and no whole number past the safe range, whose shortest decimal can name another
 * number (`1000000000000000100` is held as `1000000000000000128`).
 */
const keptExactly = (text: string, value: number): boolean =>
  (!Number.isInteger(value) || Number.isSafeInteger(value)) &&
  decimalKey(text) === decimalKey(numberText(value));

export type Parsed = { readonly value: number } | { readonly message: string };

/**
 * The number a text says, for a field of whole numbers or of any. A text that is not one is a sentence for the field, and so is one a JavaScript number cannot
 * keep exactly (`9007199254740993`, `0.30000000000000001`): the number written back must say what was typed, so the form never rounds a value silently.
 */
export function parseNumber(text: string, integer: boolean): Parsed {
  const trimmed = text.trim();
  if (!NUMBER.test(trimmed)) {
    return { message: integer ? 'Enter a whole number.' : 'Enter a number.' };
  }

  const value = Number(trimmed);
  if (!Number.isFinite(value)) {
    return { message: 'Too large to edit here.' };
  }

  if (!keptExactly(trimmed, value)) {
    return { message: 'This number cannot be kept exactly.' };
  }

  return integer && !Number.isInteger(value) ? { message: 'Enter a whole number.' } : { value };
}

/** Whether the value the draft holds is of the shape the form can edit. A field that is not set always is. */
export function fitsNode(node: FieldNode, value: SchemaFormValue | undefined): boolean {
  if (value === undefined || (value === null && node.nullable)) {
    return true;
  }

  switch (node.kind) {
    case 'string':
      return typeof value === 'string';
    case 'number':
      return typeof value === 'number';
    case 'object':
      return value !== null && typeof value === 'object' && !Array.isArray(value);
    case 'array':
      return Array.isArray(value);
    case 'choice':
      return node.choices?.some((choice) => choice.value === value) === true;
    case 'json':
    case undefined:
      return true;
  }
}

/** The names of an object's own members that no field of it names (drawn or not), in the object's order. */
export function extraKeys(
  named: readonly string[],
  value: SchemaFormValue | undefined,
): readonly string[] {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) {
    return [];
  }

  const fields = new Set(named);
  return Object.keys(value).filter((key) => !fields.has(key));
}

/** The members by name an object holds, each with the field that draws its value. */
function extrasOf(
  named: readonly string[],
  extra: FieldNode | undefined,
  value: SchemaFormValue | undefined,
): ReadonlyArray<readonly [string, FieldNode]> {
  return extra === undefined ? [] : extraKeys(named, value).map((key) => [key, extra] as const);
}

const NUMBER_TOKEN = /-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?/y;

/** Whether every number in a JSON text is one a JavaScript number keeps exactly: a linear scan that skips strings. */
function exactNumbers(text: string): boolean {
  let inString = false;
  for (let at = 0; at < text.length; at += 1) {
    const code = text.charCodeAt(at);
    if (inString) {
      if (code === 0x5c) {
        at += 1;
      } else if (code === 0x22) {
        inString = false;
      }

      continue;
    }

    if (code === 0x22) {
      inString = true;
    } else if (code === 0x2d || (code >= 0x30 && code <= 0x39)) {
      NUMBER_TOKEN.lastIndex = at;
      const token = NUMBER_TOKEN.exec(text)?.[0];
      if (token !== undefined) {
        if (!keptExactly(token, Number(token))) {
          return false;
        }

        at += token.length - 1;
      }
    }
  }

  return true;
}

export type ParsedJson = { readonly value: SchemaFormValue } | { readonly message: string };

/**
 * The value a JSON text says, as the form's own frozen data within the draft budgets, or a sentence for the field: a text longer than the text budget (refused
 * before it is read), a number a JavaScript number cannot keep exactly (`9007199254740993`, `1000000000000000100`), which is refused, never rounded, or text
 * that is not JSON.
 */
export function parseJson(
  text: string,
  budgets: SchemaFormBudgets = SCHEMA_FORM_BUDGETS,
): ParsedJson {
  if (text.length > budgets.valueText) {
    return {
      message: `This value is too long to edit here: more than ${String(budgets.valueText)} characters.`,
    };
  }

  if (!exactNumbers(text)) {
    return { message: 'A number in it cannot be kept exactly.' };
  }

  let parsed: unknown;
  try {
    parsed = JSON.parse(text) as unknown;
  } catch {
    return { message: 'Enter a JSON value.' };
  }

  // `JSON.parse` makes plain data; admission freezes it and holds it to the budgets.
  const admitted = admitDraft({ value: parsed }, budgets);
  return 'refusal' in admitted
    ? { message: admitted.refusal }
    : { value: admitted.draft.value ?? null };
}

/** A value as the JSON text its field shows. */
export function jsonText(value: SchemaFormValue): string {
  return JSON.stringify(value);
}

/** An object with its members by name replaced by `entries`, in their order, after the members its fields name. Frozen. */
export function withExtras(
  value: SchemaFormValue | undefined,
  named: readonly string[],
  entries: ReadonlyArray<readonly [string, SchemaFormValue]>,
): SchemaFormObject {
  const copy: Record<string, SchemaFormValue> = {};
  if (value !== null && typeof value === 'object' && !Array.isArray(value)) {
    const members = value as SchemaFormObject;
    for (const name of named) {
      if (Object.hasOwn(members, name)) {
        define(copy, name, members[name]);
      }
    }
  }

  for (const [key, held] of entries) {
    define(copy, key, held);
  }

  return frozen(copy);
}

/**
 * The pointers of the fields the form draws now: every field that applies, and the elements of each list it holds. An error whose pointer is not among them is
 * drawn above the form instead, so that none is lost.
 */
export function placedOf(
  model: FormModel,
  draft: SchemaFormObject,
  hidden: ReadonlySet<number>,
): ReadonlySet<string> {
  const placed = new Set<string>();
  const stack: Array<{ readonly node: FieldNode; readonly path: FormPath }> = [
    ...model.nodes.map((node) => ({ node, path: [node.name ?? ''] })),
    ...extrasOf(model.named, model.extra, draft).map(([key, node]) => ({ node, path: [key] })),
  ];
  for (let frame = stack.pop(); frame !== undefined; frame = stack.pop()) {
    const { node, path } = frame;
    if (hidden.has(node.id)) {
      continue;
    }

    placed.add(pointerOf(path));
    if (node.control === 'group') {
      stack.push(...node.kids.map((kid) => ({ node: kid, path: [...path, kid.name ?? ''] })));
      stack.push(
        ...extrasOf(node.named, node.extra, readAt(draft, path)).map(([key, extra]) => ({
          node: extra,
          path: [...path, key],
        })),
      );
    } else if (node.control === 'list' && node.item !== undefined) {
      const { item } = node;
      const value = readAt(draft, path);
      if (Array.isArray(value)) {
        stack.push(
          ...(value as readonly SchemaFormValue[]).map((_, index) => ({
            node: item,
            path: [...path, index],
          })),
        );
      }
    }
  }

  return placed;
}

/**
 * The text of a number field as it was typed, kept while it says more than the number does (`1.`, `1.50`) or is not a number the form can keep (`message`). The
 * draft holds the number the text says, or keeps the value it had while there is a message.
 */
export type Pending = { readonly text: string; readonly message: string | undefined };

/** Whether a required field has no value: none at all, or empty text. */
function missing(node: FieldNode, value: SchemaFormValue | undefined): boolean {
  return (
    value === undefined || (value === '' && (node.control === 'text' || node.control === 'secret'))
  );
}

/**
 * What stops a submit, by JSON Pointer, among the fields that are drawn and apply: the text of a number that is not one the form can keep, and (once a submit was
 * tried) each field that has no value though it is required. A field that is not drawn stops nothing. A required field of an object that is not there is not
 * asked for: an object that was never started owes nothing. A list is walked by its elements.
 */
export function problemsOf(
  model: FormModel,
  draft: SchemaFormObject,
  hidden: ReadonlySet<number>,
  pending: ReadonlyMap<string, Pending>,
  tried: boolean,
): ReadonlyMap<string, string> {
  const found = new Map<string, string>();
  if (!tried && pending.size === 0) {
    return found;
  }

  type Frame = { readonly node: FieldNode; readonly path: FormPath; readonly owed: boolean };
  const stack: Frame[] = [
    ...model.nodes.map((node) => ({ node, path: [node.name ?? ''], owed: true })),
    ...extrasOf(model.named, model.extra, draft).map(([key, node]) => ({
      node,
      path: [key],
      owed: false,
    })),
  ];
  for (let frame = stack.pop(); frame !== undefined; frame = stack.pop()) {
    const { node, path } = frame;
    if (hidden.has(node.id)) {
      continue;
    }

    const value = readAt(draft, path);
    const pointer = pointerOf(path);
    const held = pending.get(pointer)?.message;
    if (held !== undefined) {
      found.set(pointer, held);
    } else if (
      tried &&
      frame.owed &&
      node.required &&
      missing(node, value) &&
      node.control !== 'unsupported'
    ) {
      found.set(pointer, 'Required.');
    }

    if (node.control === 'group') {
      for (const kid of node.kids) {
        stack.push({
          node: kid,
          path: [...path, kid.name ?? ''],
          owed: value !== undefined && fitsNode(node, value),
        });
      }

      for (const [key, extra] of extrasOf(node.named, node.extra, value)) {
        stack.push({ node: extra, path: [...path, key], owed: false });
      }
    } else if (node.control === 'list' && node.item !== undefined && Array.isArray(value)) {
      const { item } = node;
      (value as readonly SchemaFormValue[]).forEach((_, index) => {
        stack.push({ node: item, path: [...path, index], owed: false });
      });
    }
  }

  return found;
}

/**
 * How many fields the form draws for the draft: each field that applies, and for a list each element with what it holds. It stops counting past `most`, so its
 * work is bounded by `most` whatever the draft holds.
 */
export function controlsOf(
  model: FormModel,
  draft: SchemaFormObject,
  hidden: ReadonlySet<number>,
  most: number,
): number {
  let count = 0;
  const stack: Array<{ readonly node: FieldNode; readonly value: SchemaFormValue | undefined }> =
    model.nodes.map((node) => ({ node, value: readAt(draft, [node.name ?? '']) }));
  /** A member by name draws its name and its value. */
  const extras = (
    named: readonly string[],
    extra: FieldNode | undefined,
    value: SchemaFormValue | undefined,
  ): boolean => {
    for (const [key, node] of extrasOf(named, extra, value)) {
      count += 1;
      if (count > most) {
        return false;
      }

      stack.push({ node, value: readAt(value, [key]) });
    }

    return true;
  };

  if (!extras(model.named, model.extra, draft)) {
    return count;
  }

  for (let frame = stack.pop(); frame !== undefined; frame = stack.pop()) {
    const { node, value } = frame;
    if (hidden.has(node.id)) {
      continue;
    }

    count += 1;
    if (count > most) {
      return count;
    }

    if (node.control === 'group') {
      for (const kid of node.kids) {
        stack.push({ node: kid, value: readAt(value, [kid.name ?? '']) });
      }

      if (!extras(node.named, node.extra, value)) {
        return count;
      }
    } else if (node.control === 'list' && node.item !== undefined && Array.isArray(value)) {
      const elements = value as readonly SchemaFormValue[];
      // Each element draws a field at the least.
      if (count + elements.length > most) {
        return most + 1;
      }

      for (const element of elements) {
        stack.push({ node: node.item, value: element });
      }
    }
  }

  return count;
}

/** One change the person made, by JSON Pointer: a value set, or a member removed. Enough to write a JSON Patch. */
export type SchemaFormChange =
  | {
      readonly op: 'set';
      readonly pointer: string;
      readonly path: FormPath;
      readonly value: SchemaFormValue;
    }
  | { readonly op: 'remove'; readonly pointer: string; readonly path: FormPath };

const isMembers = (value: SchemaFormValue | undefined): value is SchemaFormObject =>
  value !== null && typeof value === 'object' && !Array.isArray(value);

/**
 * What the person changed from `before` to `after`, among the fields that are drawn and apply, in the order of the model: the smallest place that holds each
 * change. A list that had an element added or removed (its pointer in `whole`), or whose length changed, is one change of the whole list, so that no element is
 * compared with another that took its place. A field that is not drawn, and a member no field describes, is never a change: they pass through as they were. A
 * secret is a change only when a replacement was typed or it was cleared.
 */
export function changesOf(
  model: FormModel,
  before: SchemaFormObject,
  after: SchemaFormObject,
  hidden: ReadonlySet<number>,
  whole: ReadonlySet<string>,
): readonly SchemaFormChange[] {
  const changes: SchemaFormChange[] = [];
  type Frame = {
    readonly node: FieldNode;
    readonly path: FormPath;
    readonly before: SchemaFormValue | undefined;
    readonly after: SchemaFormValue | undefined;
  };
  // The members the fields name, then the members by name (a name in either draft; a renamed member is a removal and a new member).
  const frames = (
    nodes: readonly FieldNode[],
    named: readonly string[],
    extra: FieldNode | undefined,
    path: FormPath,
    from: SchemaFormValue | undefined,
    to: SchemaFormValue | undefined,
  ): Frame[] => {
    const keys = new Map<string, FieldNode>([
      ...extrasOf(named, extra, from),
      ...extrasOf(named, extra, to),
    ]);
    return [
      ...nodes.map((node) => ({
        node,
        path: [...path, node.name ?? ''],
        before: readAt(from, [node.name ?? '']),
        after: readAt(to, [node.name ?? '']),
      })),
      ...[...keys].map(([key, node]) => ({
        node,
        path: [...path, key],
        before: readAt(from, [key]),
        after: readAt(to, [key]),
      })),
    ].reverse();
  };

  const stack = frames(model.nodes, model.named, model.extra, [], before, after);
  for (let frame = stack.pop(); frame !== undefined; frame = stack.pop()) {
    const { node, path } = frame;
    if (hidden.has(node.id) || Object.is(frame.before, frame.after)) {
      continue;
    }

    const rebuilt = node.control === 'list' && whole.has(pointerOf(path));
    if (node.control === 'group' && isMembers(frame.before) && isMembers(frame.after)) {
      stack.push(...frames(node.kids, node.named, node.extra, path, frame.before, frame.after));
    } else if (
      !rebuilt &&
      node.control === 'list' &&
      node.item !== undefined &&
      Array.isArray(frame.before) &&
      Array.isArray(frame.after) &&
      frame.before.length === frame.after.length
    ) {
      const { item } = node;
      const from = frame.before as readonly SchemaFormValue[];
      const to = frame.after as readonly SchemaFormValue[];
      for (let index = to.length - 1; index >= 0; index -= 1) {
        stack.push({ node: item, path: [...path, index], before: from[index], after: to[index] });
      }
    } else if (frame.after === undefined) {
      changes.push({ op: 'remove', pointer: pointerOf(path), path });
    } else {
      changes.push({ op: 'set', pointer: pointerOf(path), path, value: frame.after });
    }
  }

  return changes;
}

/** The pointer a pointer becomes when element `index` of the list at `list` is removed: the same, one less, or `undefined` for what was in that element. */
export function shiftedPointer(pointer: string, list: string, index: number): string | undefined {
  const prefix = `${list}/`;
  if (!pointer.startsWith(prefix)) {
    return pointer;
  }

  const rest = pointer.slice(prefix.length);
  const slash = rest.indexOf('/');
  const head = slash < 0 ? rest : rest.slice(0, slash);
  if (!/^\d+$/.test(head)) {
    return pointer;
  }

  const at = Number(head);
  if (at === index) {
    return undefined;
  }

  return at < index ? pointer : `${prefix}${String(at - 1)}${slash < 0 ? '' : rest.slice(slash)}`;
}

/** Whether a pointer is at or under a secret: a write-only field, drawn or not, or anything under one. One step for each segment. */
export function secretAt(model: FormModel, pointer: string): boolean {
  let node: SecretPaths | undefined = model.secrets;
  for (const segment of pointer.split('/').slice(1)) {
    node = node.element ?? node.names.get(segment.replaceAll('~1', '/').replaceAll('~0', '~'));
    if (node === undefined) {
      return false;
    }

    if (node.secret) {
      return true;
    }
  }

  return false;
}

/** What an error on a secret says: the caller's sentence may quote the secret, so it is not drawn. */
export const SECRET_ERROR = 'This value was not accepted.';

/** The caller's errors with each sentence about a secret replaced by `SECRET_ERROR`. */
export function redactErrors(model: FormModel, errors: ErrorList): ErrorList {
  let byPointer: Map<string, string> | undefined;
  for (const pointer of errors.byPointer.keys()) {
    if (secretAt(model, pointer)) {
      byPointer ??= new Map(errors.byPointer);
      byPointer.set(pointer, SECRET_ERROR);
    }
  }

  return byPointer === undefined ? errors : { byPointer, omitted: errors.omitted };
}

/** The caller's errors, as the form holds them. */
export type ErrorList = {
  /** The sentences by JSON Pointer, each as one line. */
  readonly byPointer: ReadonlyMap<string, string>;
  /** The errors not kept: past the budget, or not text. */
  readonly omitted: number;
};

export const NO_ERRORS: ErrorList = Object.freeze({
  byPointer: new Map<string, string>(),
  omitted: 0,
});

/** Reads the caller's errors (a JSON Pointer to a sentence) once, as own data, at most `budgets.errors` of them; each sentence is one line with its escapes. */
export function admitErrors(
  errors: unknown,
  budgets: SchemaFormBudgets = SCHEMA_FORM_BUDGETS,
): ErrorList {
  if (errors === undefined) {
    return NO_ERRORS;
  }

  let keys: Array<string | symbol> = [];
  try {
    if (isObject(errors) && !Array.isArray(errors)) {
      keys = Reflect.ownKeys(errors);
    } else {
      return { byPointer: new Map(), omitted: 1 };
    }
  } catch {
    return { byPointer: new Map(), omitted: 1 };
  }

  const byPointer = new Map<string, string>();
  let omitted = 0;
  for (const key of keys) {
    let descriptor: PropertyDescriptor | undefined;
    try {
      descriptor =
        typeof key === 'string' ? Reflect.getOwnPropertyDescriptor(errors, key) : undefined;
    } catch {
      descriptor = undefined;
    }

    const sentence =
      descriptor?.enumerable === true && Object.hasOwn(descriptor, 'value')
        ? (descriptor.value as unknown)
        : undefined;
    if (
      typeof key !== 'string' ||
      typeof sentence !== 'string' ||
      byPointer.size >= budgets.errors
    ) {
      omitted += 1;
    } else {
      byPointer.set(key, lineText(sentence, ERROR_AT));
    }
  }

  return { byPointer, omitted };
}
