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

export function emptyParameters(descriptor: ActionDescriptor): Value {
  return descriptor.paramsSchema === undefined ? { kind: 'null' } : { kind: 'map', value: {} };
}

type StringSchema = Extract<SchemaProperty, { type: 'string' }>;
type NumberSchema = Extract<SchemaProperty, { type: 'integer' | 'number' }>;
type ArraySchema = Extract<SchemaProperty, { type: 'array' }>;

type ObjectField = {
  readonly name: string;
  readonly schema: SchemaProperty | undefined;
  readonly required: boolean;
  readonly value: ParameterDraft | undefined;
};

type Row = { readonly id: number; readonly value: ParameterDraft };
type Extra = { readonly id: number; readonly name: string | undefined; readonly value: ChoiceDraft };
type ChoiceDraft = { readonly kind: 'choice'; readonly value: TypedDraft | undefined };

export type ObjectDraft = {
  readonly kind: 'object';
  readonly open: boolean;
  readonly fields: readonly ObjectField[];
  readonly extras: readonly Extra[];
  readonly nextID: number;
};

export type TypedDraft = ObjectDraft
  | { readonly kind: 'array'; readonly schema: ArraySchema; readonly rows: readonly Row[]; readonly nextID: number }
  | { readonly kind: 'string'; readonly schema: StringSchema; readonly text: string | undefined }
  | { readonly kind: 'numeric'; readonly schema: NumberSchema; readonly text: string }
  | { readonly kind: 'boolean'; readonly value: boolean | undefined }
  | { readonly kind: 'null' };

export type ParameterDraft = TypedDraft | ChoiceDraft;

export function objectDraft(schema: Schema, expectedSourceRevision?: string): ObjectDraft {
  const required = new Set(schema.required);
  const open = schema.additionalProperties !== false;
  const fields: ObjectField[] = [];
  for (const [name, property] of Object.entries(schema.properties ?? {})) {
    const needed = required.delete(name);
    const value = !needed ? undefined :
      expectedSourceRevision !== undefined && name === EXPECTED_SOURCE_REVISION && property.type === 'string'
        ? { kind: 'string' as const, schema: property, text: expectedSourceRevision }
        : parameterDraft(property);
    fields.push({ name, schema: property, required: needed, value });
  }

  for (const name of required) {
    // An open schema can require a key without constraining its value. In a closed schema this is unsatisfiable.
    fields.push({ name, schema: undefined, required: true, value: open ? parameterDraft(undefined) : undefined });
  }

  return { kind: 'object', open, fields, extras: [], nextID: 0 };
}

export function parameterDraft(schema: SchemaProperty): TypedDraft;
export function parameterDraft(schema: undefined): ChoiceDraft;
export function parameterDraft(schema: SchemaProperty | undefined): ParameterDraft;
export function parameterDraft(schema: SchemaProperty | undefined): ParameterDraft {
  if (schema === undefined) {
    return { kind: 'choice', value: undefined };
  }

  switch (schema.type) {
    case 'object': return objectDraft(schema);
    case 'array': return { kind: 'array', schema, rows: [], nextID: 0 };
    case 'string': return { kind: 'string', schema, text: schema.enum === undefined ? '' : undefined };
    case 'integer':
    case 'number': return { kind: 'numeric', schema, text: '' };
    case 'boolean': return { kind: 'boolean', value: undefined };
  }
}

export type ParameterPath = ReadonlyArray<string | number>;

type Issue =
  | { readonly code: 'required' | 'closed' | 'choice' | 'enum' | 'integer' | 'number' | 'finite' | 'integer-range' | 'duplicate-key' | 'invalid-key' | 'unicode' | 'depth' }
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

// Locate the last nonzero decimal digit. Compare its place to the exponent before IEEE rounding.
function integralDecimal(match: RegExpExecArray): boolean {
  const whole = match[1];
  const fraction = match[2] ?? '';
  const exponent = Number(match[3] ?? 0);
  if (exponent >= fraction.length) {
    return true;
  }

  for (let index = fraction.length - 1; index >= 0; index--) {
    if (fraction[index] !== '0') {
      return exponent >= index + 1;
    }
  }

  for (let index = whole.length - 1; index >= 0; index--) {
    if (whole[index] !== '0') {
      return exponent >= index + 1 - whole.length;
    }
  }

  return true;
}

function readNumber(draft: Extract<TypedDraft, { kind: 'numeric' }>, path: ParameterPath, issue: Reader): Value | undefined {
  const { type, minimum, maximum } = draft.schema;
  const text = draft.text.trim();
  const integer = INTEGER.test(text);
  if (text === '') {
    issue(path, { code: 'required' });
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
    const decimal = DECIMAL.exec(text);
    if (decimal === null) {
      issue(path, { code: type === 'integer' ? 'integer' : 'number' });
      return;
    }

    if (type === 'integer' && !integralDecimal(decimal)) {
      issue(path, { code: 'integer' });
      return;
    }

    numeric = Number(text);
    if (!Number.isFinite(numeric)) {
      issue(path, { code: 'finite' });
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

function readObject(draft: ObjectDraft, path: ParameterPath, issue: Reader): Value {
  const entries: Array<[string, Value]> = [];
  const names = draft.extras.length === 0 ? undefined : new Set<string>();
  for (const field of draft.fields) {
    names?.add(field.name);
    if (field.value === undefined) {
      if (field.required) {
        issue([...path, field.name], { code: 'closed' });
      }

      continue;
    }

    const value = readDraft(field.value, [...path, field.name], issue);
    if (value !== undefined) {
      entries.push([field.name, value]);
    }
  }

  for (const { id, name, value: child } of draft.extras) {
    const keyPath = [...path, id, 'name'];
    if (name === undefined || SURROGATE.test(name)) {
      issue(keyPath, { code: 'invalid-key' });
      continue;
    }

    if (names?.has(name)) {
      issue(keyPath, { code: 'duplicate-key' });
      continue;
    }

    names?.add(name);
    const value = readDraft(child, [...path, id], issue);
    if (value !== undefined) {
      entries.push([name, value]);
    }
  }

  // fromEntries treats names such as __proto__ as own data properties.
  return { kind: 'map', value: Object.fromEntries(entries) };
}

function readDraft(draft: ParameterDraft, path: ParameterPath, issue: Reader): Value | undefined {
  if (path.length > MAX_PARAMETER_DEPTH) {
    issue(path, { code: 'depth' });
    return;
  }

  switch (draft.kind) {
    case 'choice':
      if (draft.value === undefined) {
        issue(path, { code: 'choice' });
        return;
      }

      return readDraft(draft.value, path, issue);
    case 'object': return readObject(draft, path, issue);
    case 'array': {
      const value: Value[] = [];
      for (const row of draft.rows) {
        const item = readDraft(row.value, [...path, row.id], issue);
        if (item !== undefined) {
          value.push(item);
        }
      }

      return { kind: 'list', value };
    }

    case 'boolean':
      if (draft.value === undefined) {
        issue(path, { code: 'choice' });
        return;
      }

      return { kind: 'bool', value: draft.value };
    case 'null': return { kind: 'null' };
    case 'numeric': return readNumber(draft, path, issue);
    case 'string': {
      const { text, schema } = draft;
      if (text === undefined || (schema.enum !== undefined && !schema.enum.includes(text))) {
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
  }
}

export function readParameters(draft: ObjectDraft): { readonly input: Value } | { readonly issues: readonly ParameterIssue[] } {
  const issues: ParameterIssue[] = [];
  const input = readObject(draft, [], (path, problem) => {
    issues.push({ path, ...problem });
  });
  return issues.length === 0 ? { input } : { issues };
}
