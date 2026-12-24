import type { SchemaFormObject, SchemaFormValue } from '@omniviewdev/kit';
import type { ActionDescriptor, Schema, SchemaProperty, Value } from '@omniviewdev/runtime/ui/v2';

export const EXPECTED_SOURCE_REVISION = 'expectedSourceRevision';

/** Only an explicitly required top-level string on an instance action is bound by the host. */
export function requiresSourceRevision({ scope, paramsSchema }: ActionDescriptor): boolean {
  const properties = paramsSchema?.properties;
  return scope === 'instance' && paramsSchema?.required?.includes(EXPECTED_SOURCE_REVISION) === true &&
    properties !== undefined && Object.hasOwn(properties, EXPECTED_SOURCE_REVISION) &&
    properties[EXPECTED_SOURCE_REVISION]?.type === 'string';
}

export function needsParameters(descriptor: ActionDescriptor): boolean {
  const schema = descriptor.paramsSchema;
  return schema !== undefined && (schema.additionalProperties !== false ||
    (schema.required?.length ?? 0) > 0 || Object.keys(schema.properties ?? {}).length > 0);
}

/** The descriptor as its form draws it: without the parameters that the host fills. */
export function withoutFilled(descriptor: ActionDescriptor, fill: Readonly<Record<string, string>>): ActionDescriptor {
  const schema = descriptor.paramsSchema!;
  const given = (name: string) => !Object.hasOwn(fill, name);
  return { ...descriptor, paramsSchema: {
    ...schema, properties: Object.fromEntries(Object.entries(schema.properties ?? {}).filter(([name]) => given(name))), required: schema.required?.filter(given) ?? [],
  } };
}

export function emptyParameters(descriptor: ActionDescriptor): Value {
  return descriptor.paramsSchema === undefined ? { kind: 'null' } : { kind: 'map', value: {} };
}

type StringSchema = Extract<SchemaProperty, { type: 'string' }>;
type NumberSchema = Extract<SchemaProperty, { type: 'integer' | 'number' }>;

/** Where a value is in the input: a member name for each object it goes through, an index for each list. */
export type ParameterPath = ReadonlyArray<string | number>;

/** The JSON Pointer of a path: the place the form draws an error for it. */
export function pointerOf(path: ParameterPath): string {
  return path.map((segment) => `/${String(segment).replaceAll('~', '~0').replaceAll('/', '~1')}`).join('');
}

type Issue =
  | { readonly code: 'required' | 'closed' | 'type' | 'enum' | 'integer' | 'number' | 'finite' | 'inexact' | 'integer-range' | 'unicode' | 'depth' }
  | { readonly code: 'min-length' | 'minimum' | 'maximum'; readonly limit: string };

export type ParameterIssue = Issue & { readonly path: ParameterPath };

type Reader = (path: ParameterPath, issue: Issue) => void;

const INTEGER = /^-?(0|[1-9][0-9]*)$/;
const DECIMAL = /^-?(0|[1-9][0-9]*)(?:\.([0-9]+))?(?:[eE]([+-]?[0-9]+))?$/;
const SURROGATE = /\p{Surrogate}/u;
const MIN_INT64 = -(1n << 63n);
const MAX_INT64 = (1n << 63n) - 1n;
const MAX_UINT64 = (1n << 64n) - 1n;
// SDK resource/v2 validates semantic Value depth, with the root at zero.
export const MAX_PARAMETER_DEPTH = 64;

type Rational = readonly [numerator: bigint, denominator: bigint];

// Admitted schema bounds are exact decimal lexemes, not IEEE doubles.
function exactDecimal(text: string): Rational {
  const [mantissa, exponent] = text.toLowerCase().split('e');
  const point = mantissa.indexOf('.');
  const digits = point === -1 ? mantissa : mantissa.replace('.', '');
  const scale = Number(exponent ?? 0) - (point === -1 ? 0 : mantissa.length - point - 1);
  const numerator = BigInt(digits);
  return scale >= 0 ? [numerator * 10n ** BigInt(scale), 1n] : [numerator, 10n ** BigInt(-scale)];
}

function exactDouble(value: number): Rational {
  if (Number.isInteger(value)) {
    return [BigInt(value), 1n];
  }

  // Match SDK big.Rat.SetFloat64: compare the actual transmitted binary value, not its printed decimal.
  const view = new DataView(new ArrayBuffer(8));
  view.setFloat64(0, value);
  const bits = view.getBigUint64(0);
  const exponent = Number((bits >> 52n) & 0x7ffn);
  const significand = (bits & ((1n << 52n) - 1n)) | (exponent === 0 ? 0n : 1n << 52n);
  const signed = value < 0 ? -significand : significand;
  return [signed, 1n << BigInt(1075 - Math.max(1, exponent))];
}

function compare([num, den]: Rational, bound: string): bigint {
  const [otherNum, otherDen] = exactDecimal(bound);
  return num * otherDen - otherNum * den;
}

/** The value a decimal text says, as its sign, its digits without the zeros at either end, and its exponent: two texts of one value have one key. */
function decimalKey(text: string): string {
  const [mantissa = '', exponent = '0'] = text.toLowerCase().split('e');
  const minus = mantissa.startsWith('-') ? '-' : '';
  const unsigned = mantissa.replace(/^[+-]/, '');
  const point = unsigned.indexOf('.');
  const fraction = point === -1 ? '' : unsigned.slice(point + 1);
  let digits = unsigned.replace('.', '').replace(/^0+/, '');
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

/** The text of a double as the shortest decimal that names it. */
const doubleText = (value: number): string => (Object.is(value, -0) ? '-0' : String(value));

function readNumber({ type, minimum, maximum }: NumberSchema, typed: string, path: ParameterPath, issue: Reader): Value | undefined {
  const text = typed.trim();
  const integer = INTEGER.test(text);
  if (text === '') {
    issue(path, { code: 'required' });
    return;
  }

  // An integer is sent as an exact integer: an exponent or a decimal point would reach a plugin that reads only integers as a double.
  if (type === 'integer' && !integer) {
    issue(path, { code: 'integer' });
    return;
  }

  let numeric: bigint | number;
  let value: Value;
  if (integer && (type === 'integer' || text !== '-0')) {
    if (text.length > 20) {
      issue(path, { code: 'integer-range' });
      return;
    }

    numeric = BigInt(text);
    if (numeric < MIN_INT64 || numeric > MAX_UINT64) {
      issue(path, { code: 'integer-range' });
      return;
    }

    value = { kind: numeric > MAX_INT64 ? 'uint64' : 'int64', value: numeric.toString() };
  } else {
    if (!DECIMAL.test(text)) {
      issue(path, { code: 'number' });
      return;
    }

    numeric = Number(text);
    if (!Number.isFinite(numeric)) {
      issue(path, { code: 'finite' });
      return;
    }

    // A double that does not say what was typed (`9007199254740993.0`, `1e-400`) would be a rounded value: it is refused, never sent. So is a whole double past
    // the safe range, whose shortest decimal can name another number (`1000000000000000100.0` is 1000000000000000128).
    if ((Number.isInteger(numeric) && !Number.isSafeInteger(numeric)) || decimalKey(text) !== decimalKey(doubleText(numeric))) {
      issue(path, { code: 'inexact' });
      return;
    }

    value = { kind: 'double', value: numeric };
  }

  if (minimum !== undefined || maximum !== undefined) {
    const exact = typeof numeric === 'bigint' ? [numeric, 1n] as const : exactDouble(numeric);
    if (minimum !== undefined && compare(exact, minimum) < 0n) {
      issue(path, { code: 'minimum', limit: minimum });
      return;
    }

    if (maximum !== undefined && compare(exact, maximum) > 0n) {
      issue(path, { code: 'maximum', limit: maximum });
      return;
    }
  }

  return value;
}

function readString(schema: StringSchema, text: string, path: ParameterPath, issue: Reader): Value | undefined {
  if (schema.enum !== undefined && !schema.enum.includes(text)) {
    issue(path, { code: 'enum' });
    return;
  }

  if (SURROGATE.test(text)) {
    issue(path, { code: 'unicode' });
    return;
  }

  if (schema.minLength !== undefined) {
    const minimum = Number(schema.minLength);
    if (minimum > 0) {
      let length = 0;
      for (const _ of text) {
        if (++length >= minimum) {
          break;
        }
      }

      if (length < minimum) {
        issue(path, { code: 'min-length', limit: schema.minLength });
        return;
      }
    }
  }

  return { kind: 'string', value: text };
}

const isMembers = (value: SchemaFormValue): value is SchemaFormObject => value !== null && typeof value === 'object' && !Array.isArray(value);

/**
 * A value the schema gives no type, as the form holds it (JSON data whose numbers are exact): a whole number in the 64-bit range is an `int64`, any other number a
 * `double`, an object a map and a list a list of the same.
 */
function readUntyped(value: SchemaFormValue, path: ParameterPath, issue: Reader): Value | undefined {
  if (path.length > MAX_PARAMETER_DEPTH) {
    issue(path, { code: 'depth' });
    return;
  }

  if (value === null) {
    return { kind: 'null' };
  }

  if (typeof value === 'boolean') {
    return { kind: 'bool', value };
  }

  if (typeof value === 'string') {
    if (SURROGATE.test(value)) {
      issue(path, { code: 'unicode' });
      return;
    }

    return { kind: 'string', value };
  }

  if (typeof value === 'number') {
    return Number.isSafeInteger(value) && !Object.is(value, -0) ? { kind: 'int64', value: String(value) } : { kind: 'double', value };
  }

  if (Array.isArray(value)) {
    const list: Value[] = [];
    for (const [index, element] of (value as readonly SchemaFormValue[]).entries()) {
      const read = readUntyped(element, [...path, index], issue);
      if (read !== undefined) {
        list.push(read);
      }
    }

    return { kind: 'list', value: list };
  }

  const entries: Array<[string, Value]> = [];
  for (const [key, member] of Object.entries(value as SchemaFormObject)) {
    const read = readUntyped(member, [...path, key], issue);
    if (read !== undefined) {
      entries.push([key, read]);
    }
  }

  // fromEntries treats names such as __proto__ as own data properties.
  return { kind: 'map', value: Object.fromEntries(entries) };
}

/** A value the form did not give: what a required object or list is when nobody touched it, and what is owed otherwise. */
function readAbsent(property: SchemaProperty, path: ParameterPath, issue: Reader): Value | undefined {
  if (path.length > MAX_PARAMETER_DEPTH) {
    issue(path, { code: 'depth' });
    return;
  }

  switch (property.type) {
    case 'object': return readObject(property, undefined, path, issue, undefined);
    case 'array': return { kind: 'list', value: [] };
    case 'string':
    case 'integer':
    case 'number':
    case 'boolean':
      issue(path, { code: 'required' });
      return;
  }
}

function readValue(property: SchemaProperty, value: SchemaFormValue, path: ParameterPath, issue: Reader): Value | undefined {
  if (path.length > MAX_PARAMETER_DEPTH) {
    issue(path, { code: 'depth' });
    return;
  }

  switch (property.type) {
    case 'object':
      if (!isMembers(value)) {
        issue(path, { code: 'type' });
        return;
      }

      return readObject(property, value, path, issue, undefined);
    case 'array': {
      if (!Array.isArray(value)) {
        issue(path, { code: 'type' });
        return;
      }

      const { items } = property;
      const list: Value[] = [];
      for (const [index, element] of (value as readonly SchemaFormValue[]).entries()) {
        // An array that names no element type takes any value as an element.
        const read = items === undefined ? readUntyped(element, [...path, index], issue) : readValue(items, element, [...path, index], issue);
        if (read !== undefined) {
          list.push(read);
        }
      }

      return { kind: 'list', value: list };
    }

    case 'boolean':
      if (typeof value !== 'boolean') {
        issue(path, { code: 'type' });
        return;
      }

      return { kind: 'bool', value };
    case 'string':
      if (typeof value !== 'string') {
        issue(path, { code: 'type' });
        return;
      }

      return readString(property, value, path, issue);
    case 'integer':
    case 'number':
      // The form holds a number as the text that was typed.
      if (typeof value !== 'string') {
        issue(path, { code: 'type' });
        return;
      }

      return readNumber(property, value, path, issue);
  }
}

/**
 * The members the schema names, in its order: the described ones, then the required ones it does not describe; then, in an open object, the members by name the
 * person entered, each any value.
 */
function readObject(schema: Schema, members: SchemaFormObject | undefined, path: ParameterPath, issue: Reader, revision: string | undefined): Value {
  const properties = schema.properties ?? {};
  const required = new Set(schema.required);
  const open = schema.additionalProperties !== false;
  const names = [...Object.keys(properties), ...[...required].filter((name) => !Object.hasOwn(properties, name))];
  const entries: Array<[string, Value]> = [];
  for (const name of names) {
    const property = Object.hasOwn(properties, name) ? properties[name] : undefined;
    const at = [...path, name];
    // The revision the host binds is the one on display, never what the draft holds under that name.
    const bound = revision !== undefined && path.length === 0 && name === EXPECTED_SOURCE_REVISION;
    const member: SchemaFormValue | undefined = bound ? revision : members !== undefined && Object.hasOwn(members, name) ? members[name] : undefined;
    let value: Value | undefined;
    if (property === undefined) {
      // A required name the schema does not describe: any value in an open object, and one that cannot be given in a closed one.
      if (!open) {
        issue(at, { code: 'closed' });
      } else if (member === undefined) {
        issue(at, { code: 'required' });
      } else {
        value = readUntyped(member, at, issue);
        if (value !== undefined) {
          entries.push([name, value]);
        }
      }

      continue;
    }

    if (member === undefined) {
      if (!required.has(name)) {
        continue;
      }

      value = readAbsent(property, at, issue);
    } else {
      value = readValue(property, member, at, issue);
    }

    if (value !== undefined) {
      entries.push([name, value]);
    }
  }

  if (open && members !== undefined) {
    const known = new Set(names);
    for (const [name, member] of Object.entries(members)) {
      // The bound revision is never taken from the draft, under its name or as a member by name.
      if (known.has(name) || (revision !== undefined && path.length === 0 && name === EXPECTED_SOURCE_REVISION)) {
        continue;
      }

      const value = readUntyped(member, [...path, name], issue);
      if (value !== undefined) {
        entries.push([name, value]);
      }
    }
  }

  // fromEntries treats names such as __proto__ as own data properties.
  return { kind: 'map', value: Object.fromEntries(entries) };
}

/**
 * The input an action takes, read from the draft of the form against the action's schema, or the reasons it cannot be sent. It is the only place that turns what
 * the person typed into what is dispatched, and it reads nothing but its two arguments. `revision` is the source revision the host binds, when the action has one.
 */
export function readParameters(
  schema: Schema, draft: SchemaFormObject, revision?: string,
): { readonly input: Value } | { readonly issues: readonly ParameterIssue[] } {
  const issues: ParameterIssue[] = [];
  const input = readObject(schema, draft, [], (path, problem) => {
    issues.push({ path, ...problem });
  }, revision);
  return issues.length === 0 ? { input } : { issues };
}
