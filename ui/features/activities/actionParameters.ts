import {
  jsonTextToValue,
  jsonToValue,
  valueToJSONText,
  type Schema,
  type SchemaProperty,
  type Value,
} from '@omniviewdev/runtime';

export type ParameterFieldDraft = {
  enabled: boolean;
  text: string;
  checked: boolean;
};

export type ActionParameterDraft = {
  fields: Record<string, ParameterFieldDraft>;
  additional: string;
  raw: string;
};

/** Drafts preserve integer lexemes and explicit presence; schema defaults are not applied. */
export function createActionParameterDraft(
  schema: Schema | undefined,
  input: Value,
): ActionParameterDraft {
  const draft: ActionParameterDraft = { fields: Object.create(null), additional: '{}', raw: valueToJSONText(input) };
  if (!schema) {
    return draft;
  }

  if (input.kind !== 'map' && input.kind !== 'null') {
    throw new Error(
      'This action requires object parameters. Review its resource view before continuing.',
    );
  }

  const values = input.kind === 'map' ? input.value : {};
  const additional: Record<string, Value> = Object.create(null);
  for (const [name, value] of Object.entries(values)) {
    if (!Object.hasOwn(schema.properties ?? {}, name)) {
      additional[name] = value;
    }
  }

  draft.additional = valueToJSONText({ kind: 'map', value: additional });
  for (const [name, property] of Object.entries(schema.properties ?? {})) {
    const value = Object.hasOwn(values, name) ? values[name] : undefined;
    draft.fields[name] = {
      enabled: schema.required?.includes(name) === true || value !== undefined,
      text:
        value?.kind === 'string'
          ? value.value
          : value
            ? valueToJSONText(value)
            : property.type === 'object'
              ? '{}'
              : property.type === 'array'
                ? '[]'
                : '',
      checked: value?.kind === 'bool' && value.value,
    };
  }

  return draft;
}

const doubleBits = new DataView(new ArrayBuffer(8));

function numericBound(
  value: Extract<Value, { kind: 'int64' | 'uint64' | 'double' }>,
  bound: string,
  minimum: boolean,
): boolean {
  const [mantissa, exponent = '0'] = bound.split(/[eE]/);
  const point = mantissa.indexOf('.');
  const places = point === -1 ? 0 : mantissa.length - point - 1;
  const coefficient = BigInt(mantissa.replace('.', ''));
  const scale = Number(exponent) - places;

  let numerator: bigint;
  let shift = 0n;
  if (value.kind === 'double' && !Number.isInteger(value.value)) {
    // Compare the tagged double's exact binary value, not its shortest decimal spelling.
    doubleBits.setFloat64(0, value.value);
    const bits = doubleBits.getBigUint64(0);
    const biased = Number((bits >> 52n) & 0x7ffn);
    const fraction = bits & ((1n << 52n) - 1n);
    numerator = (biased === 0 ? fraction : fraction | (1n << 52n)) * (value.value < 0 ? -1n : 1n);
    shift = BigInt(1075 - Math.max(1, biased));
  } else {
    numerator = BigInt(value.value);
  }

  const left = scale < 0 ? numerator * 10n ** BigInt(-scale) : numerator;
  const right = (scale > 0 ? coefficient * 10n ** BigInt(scale) : coefficient) << shift;
  return minimum ? left >= right : left <= right;
}

function validateObject(schema: Schema, value: Value, path: string): void {
  if (value.kind !== 'map') {
    throw new Error(`${path} must be an object.`);
  }

  for (const name of schema.required ?? []) {
    if (!Object.hasOwn(value.value, name)) {
      throw new Error(`${path}.${name} is required.`);
    }
  }

  for (const [name, item] of Object.entries(value.value)) {
    if (schema.properties && Object.hasOwn(schema.properties, name)) {
      validateProperty(schema.properties[name], item, `${path}.${name}`);
    } else if (schema.additionalProperties === false) {
      throw new Error(`${path}.${name} is not allowed.`);
    }
  }
}

function validateProperty(property: SchemaProperty, value: Value, path: string): void {
  switch (property.type) {
    case 'string':
      if (value.kind !== 'string') {
        throw new Error(`${path} must be text.`);
      }

      if (property.enum && !property.enum.includes(value.value)) {
        throw new Error(`${path} must match one of the available choices.`);
      }

      if (property.minLength !== undefined) {
        const minimum = Number(property.minLength);
        let length = 0;
        for (const _ of value.value) {
          if (++length >= minimum) {
            break;
          }
        }

        if (length < minimum) {
          throw new Error(`${path} must contain at least ${property.minLength} characters.`);
        }
      }

      return;
    case 'boolean':
      if (value.kind !== 'bool') {
        throw new Error(`${path} must be a boolean.`);
      }

      return;
    case 'object':
      validateObject(property, value, path);
      return;
    case 'array':
      if (value.kind !== 'list') {
        throw new Error(`${path} must be an array.`);
      }

      if (property.items) {
        for (let index = 0; index < value.value.length; index++) {
          validateProperty(property.items, value.value[index], `${path}[${index}]`);
        }
      }

      return;
    case 'integer':
    case 'number':
      if (value.kind !== 'int64' && value.kind !== 'uint64' && value.kind !== 'double') {
        throw new Error(`${path} must be a number.`);
      }

      if (
        property.type === 'integer' &&
        value.kind === 'double' &&
        !Number.isInteger(value.value)
      ) {
        throw new Error(`${path} must be an integer.`);
      }

      if (property.minimum !== undefined && !numericBound(value, property.minimum, true)) {
        throw new Error(`${path} must be at least ${property.minimum}.`);
      }

      if (property.maximum !== undefined && !numericBound(value, property.maximum, false)) {
        throw new Error(`${path} must not exceed ${property.maximum}.`);
      }
  }
}

function fieldValue(property: SchemaProperty, field: ParameterFieldDraft): Value {
  if (property.type === 'string') {
    return jsonToValue(field.text);
  }

  if (property.type === 'boolean') {
    return jsonToValue(field.checked);
  }

  return jsonTextToValue(field.text);
}

/** Validate the retained schema subset without losing unconstrained, visible input. */
export function actionParameterValue(
  schema: Schema | undefined,
  draft: ActionParameterDraft,
): Value {
  if (!schema) {
    return jsonTextToValue(draft.raw);
  }

  const additional = jsonTextToValue(draft.additional);
  if (additional.kind !== 'map') {
    throw new Error('Additional parameters must be a JSON object.');
  }

  const values: Record<string, Value> = Object.assign(Object.create(null), additional.value);
  for (const [name, property] of Object.entries(schema.properties ?? {})) {
    if (Object.hasOwn(values, name)) {
      throw new Error(`${name} must be edited in its own field, not in additional parameters.`);
    }

    const field = draft.fields[name];
    if (field?.enabled) {
      try {
        values[name] = fieldValue(property, field);
      } catch (error) {
        throw new Error(`${name}: ${error instanceof Error ? error.message : 'Invalid value.'}`);
      }
    }
  }

  const value: Value = { kind: 'map', value: values };
  validateObject(schema, value, 'Parameters');
  return value;
}
