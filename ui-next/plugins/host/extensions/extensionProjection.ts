import { MAX_LIST_ITEM, MAX_LIST_ITEMS } from '@omniviewdev/runtime/internal/extensions-v2';
import type { ExtensionEdge } from './extensionContract';
import type { ExtensionFields } from '../../../shell/plugins-page/extensionTypes';
import { weigh } from '../panel/portSize';

type Scalar = string | number;
/** A fact is a string, a finite number, or a frozen list of strings. Nothing is coerced into one of them. */
type Fact = Scalar | readonly string[];
export type ExtensionInput = Readonly<Record<string, Fact>>;
type Comparison = NonNullable<ExtensionEdge['when']>[number];
export type ProjectionRule = {
  readonly fields: ExtensionFields;
  readonly optional: readonly string[];
  readonly effective: readonly string[];
  readonly when: ExtensionEdge['when'];
  /** The set of facts that the offer names: it is at resources of that plugin alone, and one of its fields whose value is of another kind is absent. */
  readonly facts?:
    | {
        readonly owner: string;
        readonly fields: ExtensionFields;
        readonly types: ReadonlyArray<{ readonly provider: string; readonly type: string }>;
      }
    | undefined;
};

const NO_NAMES: readonly string[] = Object.freeze([]);

/** The facts of its set that a rule asks of one resource of `plugin`: none of another plugin's, nor of a type that the set is not of. `address` is nothing where the resource's key says no type. */
export function asksOf(
  { effective, facts }: ProjectionRule,
  plugin: string,
  address: { readonly provider: string; readonly type: string } | undefined,
  matches: (selector: string, type: string) => boolean,
): readonly string[] {
  return facts?.owner === plugin &&
    (!address ||
      facts.types.some(
        (one) => one.provider === address.provider && matches(one.type, address.type),
      ))
    ? effective.filter((name) => Object.hasOwn(facts.fields, name))
    : NO_NAMES;
}

const MISSING = Symbol('missing');
const INVALID = Symbol('invalid');

/** A list fact is an own array of at most MAX_LIST_ITEMS strings of at most MAX_LIST_ITEM units, copied into a frozen array. Every read is of an own enumerable data property and the lease is checked after each, as for a scalar. */
function copyList(value: unknown, current: () => boolean): readonly string[] | typeof INVALID {
  if (!Array.isArray(value)) {
    return INVALID;
  }

  const length: unknown = Object.getOwnPropertyDescriptor(value, 'length')?.value;
  if (
    !current() ||
    typeof length !== 'number' ||
    !Number.isInteger(length) ||
    length > MAX_LIST_ITEMS
  ) {
    return INVALID;
  }

  const items: string[] = [];
  for (let i = 0; i < length; i++) {
    const item = Object.getOwnPropertyDescriptor(value, String(i));
    if (!current() || !item?.enumerable || !Object.hasOwn(item, 'value')) {
      return INVALID;
    }

    const text: unknown = item.value;
    if (typeof text !== 'string' || text.length > MAX_LIST_ITEM) {
      return INVALID;
    }

    items.push(text);
  }

  return Object.freeze(items);
}

/** A descriptor trap can synchronously revoke this binding or switch the subject. Never invoke a getter or inspect a thrown value. */
function own(
  context: unknown,
  field: string,
  tag: ExtensionFields[string],
  current: () => boolean,
): Fact | typeof MISSING | typeof INVALID {
  if (!current()) {
    return INVALID;
  }

  const descriptor = Object.getOwnPropertyDescriptor(context, field);
  if (!current()) {
    return INVALID;
  }

  if (!descriptor) {
    return MISSING;
  }

  if (!descriptor.enumerable || !Object.hasOwn(descriptor, 'value')) {
    return INVALID;
  }

  const value: unknown = descriptor.value;
  if (tag === 'list') {
    return copyList(value, current);
  }

  if (tag === 'string') {
    return typeof value === 'string' && value.length <= 4096 ? value : INVALID;
  }

  return typeof value === 'number' && Number.isFinite(value) ? value : INVALID;
}

/** Whether a test that is of no field holds: of a link of the binding's contributor, or of the resource or the connection the outlet is at. What is not known does not. */
type Holds = (test: Exclude<Comparison, { readonly field: string }>) => boolean;
type FieldTest = Extract<Comparison, { readonly field: string }>;
const onField = (test: Comparison): test is FieldTest => test.field !== undefined;

/** `equals` is an exact scalar, `includes` is a member of a list: each is the test of the one type of field it is declared for, and a test of the other kind never matches. */
function passes(test: FieldTest, value: Fact | typeof MISSING | typeof INVALID): value is Fact {
  return 'includes' in test
    ? Array.isArray(value) && value.includes(test.includes)
    : value === test.equals;
}

function comparisons(
  rule: ProjectionRule,
  context: unknown,
  current: () => boolean,
  tested?: Record<string, Fact>,
  holds?: Holds,
): boolean {
  if (rule.facts && own(context, 'plugin', 'string', current) !== rule.facts.owner) {
    return false;
  }

  if (rule.when) {
    // Establish the whole effective set before the first descriptor: even testing one fact can disclose a value through membership.
    if (!rule.when.every((test) => !onField(test) || rule.effective.includes(test.field))) {
      return false;
    }

    for (const test of rule.when) {
      if (!onField(test)) {
        if (holds?.(test) !== true) {
          return false;
        }

        continue;
      }

      const tag = rule.fields[test.field];
      if ('includes' in test !== (tag === 'list')) {
        return false;
      }

      const value = own(context, test.field, tag, current);
      if (!passes(test, value)) {
        return false;
      }

      if (tested) {
        tested[test.field] = value;
      }
    }
  }

  return current();
}

/** Listing touches only facts actually needed by this predicate. An unconditional choice is metadata. */
export function matchesExtension(
  rule: ProjectionRule,
  context: unknown,
  current: () => boolean,
  holds?: Holds,
): boolean {
  if (!rule.when) {
    return current();
  }

  try {
    return (
      typeof context === 'object' &&
      context !== null &&
      !Array.isArray(context) &&
      comparisons(rule, context, current, undefined, holds)
    );
  } catch {
    return false;
  }
}

/** Project from one binding only. Never enumerate, spread, stringify, measure or freeze the owner's context. */
export function projectExtension(
  rule: ProjectionRule,
  context: unknown,
  current: () => boolean,
  afterMatch?: () => boolean,
  holds?: Holds,
): ExtensionInput | undefined {
  try {
    if (!current() || typeof context !== 'object' || context === null || Array.isArray(context)) {
      return undefined;
    }

    const input: Record<string, Fact> = Object.create(null);
    // The menu's independent destination can disappear or reenter the owner lease. Screen it before reading other facts.
    if (
      !comparisons(rule, context, current, input, holds) ||
      (afterMatch && (!afterMatch() || !current()))
    ) {
      return undefined;
    }

    let remaining = 16 * 1024 - 2; // Compact JSON braces.
    let count = 0;
    for (const field of rule.effective) {
      const value = Object.hasOwn(input, field)
        ? input[field]
        : own(context, field, rule.fields[field], current);
      if (value === MISSING) {
        // An inherited value is not an absent optional field. `has` does not read it, but a proxy can reenter here too.
        if (!rule.optional.includes(field) || Reflect.has(context, field) || !current()) {
          return undefined;
        }

        continue;
      }

      if (value === INVALID) {
        // A wrong value of a fact of a set is no fact.
        if (rule.facts && Object.hasOwn(rule.facts.fields, field) && current()) {
          continue;
        }

        return undefined;
      }

      remaining -= field.length + 3 + (count === 0 ? 0 : 1); // ASCII segment, two quotes, colon and separator.
      // JSON.stringify(-0) is "0". Weigh only this validated scalar, never denied properties or the original object.
      const bytes = weigh(value === 0 ? 0 : value, remaining, 4096);
      if (typeof bytes !== 'number') {
        return undefined;
      }

      remaining -= bytes;
      input[field] = value;
      count++;
    }

    return current() ? Object.freeze(input) : undefined;
  } catch {
    return undefined;
  }
}

function sameFact(left: Fact, right: Fact): boolean {
  if (typeof left === 'object' || typeof right === 'object') {
    return (
      typeof left === 'object' &&
      typeof right === 'object' &&
      left.length === right.length &&
      left.every((item, i) => item === right[i])
    );
  }

  return Object.is(left, right);
}

/** Lists compare element by element: a fresh copy of an equal list is the same fact. */
export function sameInput(left: ExtensionInput, right: ExtensionInput): boolean {
  const keys = Object.keys(left);
  return (
    keys.length === Object.keys(right).length &&
    keys.every((key) => sameFact(left[key], right[key]))
  );
}
