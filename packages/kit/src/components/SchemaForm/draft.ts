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
  type Source,
} from './model';

/** The draft as the form holds it: JSON data. A value the form hands out is frozen. */
export type SchemaFormValue = null | boolean | number | string | readonly SchemaFormValue[] | SchemaFormObject;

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
  Object.defineProperty(target, key, { value, enumerable: true, writable: true, configurable: true });
};

/**
 * Reads the caller's draft into a value of the form's own: a frozen copy, level by level (no recursion), within the budgets. It holds JSON data only: an object,
 * a list, text, a finite number, true, false or null. Anything else (a getter, a symbol name, a gap in a list, `undefined`, a class instance, a cycle) is refused
 * with a sentence that says where; a draft over a budget is refused whole, never cut. Members the model does not describe are kept: the form edits only what it
 * draws. A draft the form made itself is handed back as it is. An absent draft is the empty object.
 */
export function admitDraft(value: unknown, budgets: SchemaFormBudgets = SCHEMA_FORM_BUDGETS): DraftResult {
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
      throw new Refusal(`The draft holds more than ${String(budgets.valueText)} characters of text.`);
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
      throw new Refusal(`The draft has ${placeOf(step, key)} as a getter, which the form does not run.`);
    }

    return descriptor.value as unknown;
  };

  /** One value: a scalar is its own copy; a group makes an empty copy, which is queued to be filled. */
  const open = (raw: unknown, parent: Step | undefined, segment: string | number | undefined, depth: number): unknown => {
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
          throw new Refusal(`The draft holds a number that is not finite at ${placeOf(parent, segment)}.`);
        }

        return raw;
      case 'object':
        break;
      case 'bigint':
      case 'function':
      case 'symbol':
      case 'undefined':
        throw new Refusal(`The draft holds a value JSON cannot hold at ${placeOf(parent, segment)}.`);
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
      throw new Refusal(`The draft holds an object that is not plain data at ${placeOf(parent, segment)}.`);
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
      throw new Refusal(`The draft has a list with a gap or an extra member at ${placeOf(step.parent, step.segment)}.`);
    }

    for (let index = 0; index < length; index += 1) {
      const key = String(index);
      if (keys[index] !== key) {
        throw new Refusal(`The draft has a list with a gap or an extra member at ${placeOf(step.parent, step.segment)}.`);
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
        throw new Refusal(`The draft has a symbol as a name at ${placeOf(step.parent, step.segment)}.`);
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
export function readAt(draft: SchemaFormValue | undefined, path: FormPath): SchemaFormValue | undefined {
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
      at = typeof segment === 'string' && Object.hasOwn(members, segment) ? members[segment] : undefined;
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
function copyOf(members: SchemaFormObject, key: string, value: SchemaFormValue | typeof REMOVE): SchemaFormObject {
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
export function change(draft: SchemaFormObject, path: FormPath, value: SchemaFormValue | typeof REMOVE): SchemaFormObject {
  const chain: Array<SchemaFormValue | undefined> = [draft];
  for (const segment of path) {
    chain.push(readAt(chain.at(-1), [segment]));
  }

  const current = chain.at(-1);
  if (value === REMOVE ? current === undefined : current === value) {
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
        next = segment === list.length ? [...list, element] : list.map((held, index) => (index === segment ? element : held));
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
      child = child === REMOVE && at > 0 && Object.keys(next).length === 0 ? REMOVE : next;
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
  return node.conditions === undefined || node.conditions.some((condition) => condition.every((clause) => holds(clause, draft)));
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

/** The text of a number as the form writes it. */
export function numberText(value: number): string {
  return Object.is(value, -0) ? '-0' : String(value);
}

export type Parsed = { readonly value: number } | { readonly message: string };

/** The number a text says, for a field of whole numbers or of any. A text that is not one is a sentence for the field. */
export function parseNumber(text: string, integer: boolean): Parsed {
  const trimmed = text.trim();
  if (!NUMBER.test(trimmed)) {
    return { message: integer ? 'Enter a whole number.' : 'Enter a number.' };
  }

  const value = Number(trimmed);
  if (!Number.isFinite(value) || (integer && Number.isInteger(value) && !Number.isSafeInteger(value))) {
    return { message: 'Too large to edit here.' };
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
    case undefined:
      return true;
  }
}

/**
 * The pointers of the fields the form draws now: every field that applies, and the elements of each list it holds. An error whose pointer is not among them is
 * drawn above the form instead, so that none is lost.
 */
export function placedOf(model: FormModel, draft: SchemaFormObject, hidden: ReadonlySet<number>): ReadonlySet<string> {
  const placed = new Set<string>();
  const stack: Array<{ readonly node: FieldNode; readonly path: FormPath }> = model.nodes.map((node) => ({ node, path: [node.name ?? ''] }));
  for (let frame = stack.pop(); frame !== undefined; frame = stack.pop()) {
    const { node, path } = frame;
    if (hidden.has(node.id)) {
      continue;
    }

    placed.add(pointerOf(path));
    if (node.control === 'group') {
      stack.push(...node.kids.map((kid) => ({ node: kid, path: [...path, kid.name ?? ''] })));
    } else if (node.control === 'list' && node.item !== undefined) {
      const { item } = node;
      const value = readAt(draft, path);
      if (Array.isArray(value)) {
        stack.push(...(value as readonly SchemaFormValue[]).map((_, index) => ({ node: item, path: [...path, index] })));
      }
    }
  }

  return placed;
}

/** The text of a number field that is not a number yet: what is on screen, and the sentence for it. The draft keeps the value it had. */
export type Pending = { readonly text: string; readonly message: string };

/**
 * What stops a submit, by JSON Pointer: the text of a number that is not one, and (once a submit was tried) each field that is drawn, applies and has no value
 * though it is required. A required field of an object that is not there is not asked for: an object that was never started owes nothing. A list is walked by
 * its elements.
 */
export function problemsOf(model: FormModel, draft: SchemaFormObject, hidden: ReadonlySet<number>, pending: ReadonlyMap<string, Pending>, tried: boolean): ReadonlyMap<string, string> {
  const found = new Map<string, string>();
  for (const [pointer, entry] of pending) {
    found.set(pointer, entry.message);
  }

  if (!tried) {
    return found;
  }

  type Frame = { readonly node: FieldNode; readonly path: FormPath; readonly owed: boolean };
  const stack: Frame[] = model.nodes.map((node) => ({ node, path: [node.name ?? ''], owed: true }));
  for (let frame = stack.pop(); frame !== undefined; frame = stack.pop()) {
    const { node, path } = frame;
    if (hidden.has(node.id)) {
      continue;
    }

    const value = readAt(draft, path);
    const pointer = pointerOf(path);
    if (frame.owed && node.required && value === undefined && node.control !== 'unsupported' && !found.has(pointer)) {
      found.set(pointer, 'Required.');
    }

    if (node.control === 'group') {
      for (const kid of node.kids) {
        stack.push({ node: kid, path: [...path, kid.name ?? ''], owed: value !== undefined && fitsNode(node, value) });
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

/** The caller's errors, as the form holds them. */
export type ErrorList = {
  /** The sentences by JSON Pointer, each as one line. */
  readonly byPointer: ReadonlyMap<string, string>;
  /** The errors not kept: past the budget, or not text. */
  readonly omitted: number;
};

export const NO_ERRORS: ErrorList = Object.freeze({ byPointer: new Map<string, string>(), omitted: 0 });

/** Reads the caller's errors (a JSON Pointer to a sentence) once, as own data, at most `budgets.errors` of them; each sentence is one line with its escapes. */
export function admitErrors(errors: unknown, budgets: SchemaFormBudgets = SCHEMA_FORM_BUDGETS): ErrorList {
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
      descriptor = typeof key === 'string' ? Reflect.getOwnPropertyDescriptor(errors, key) : undefined;
    } catch {
      descriptor = undefined;
    }

    const sentence = descriptor?.enumerable === true && Object.hasOwn(descriptor, 'value') ? (descriptor.value as unknown) : undefined;
    if (typeof key !== 'string' || typeof sentence !== 'string' || byPointer.size >= budgets.errors) {
      omitted += 1;
    } else {
      byPointer.set(key, lineText(sentence, ERROR_AT));
    }
  }

  return { byPointer, omitted };
}
