import { SCHEMA_FORM_BUDGETS, type SchemaFormField, type SchemaFormItem } from '@omniviewdev/kit';
import type { Schema, SchemaProperty } from '@omniviewdev/runtime/ui/v2';
import { EXPECTED_SOURCE_REVISION } from './parameters';
import { wordedKeys } from '../../../consent/words';

const NUMBER_HELP = 'Use a decimal point or exponent for a floating-point value.';

// The text a list of values calls each of its elements: "Item 1", "Remove Item 1".
const ITEM = 'Item';

/** A value the schema gives no type: the form takes any JSON value. */
const ANY: SchemaFormItem = {};

/** The free-form members of an open object (`additionalProperties` is not false): a member by name, of any JSON value. */
function additionalOf(schema: Schema): SchemaFormItem | undefined {
  return schema.additionalProperties === false ? undefined : ANY;
}

/** A bound as the form's steppers and slider take it, where a number holds it exactly; a bound that would be rounded is left to the run's own check of the exact text. */
const boundOf = (text: string | undefined): number | undefined => {
  const bound = text === undefined ? Number.NaN : Number(text);
  return Number.isSafeInteger(bound) ? bound : undefined;
};

/** A stated default as the form says it: a text as it reads, a number as its own text, so that nothing rounds it. */
export function defaultOf(text: string | undefined): string | boolean | undefined {
  if (text === 'true' || text === 'false') {
    return text === 'true';
  }

  return text?.startsWith('"') === true ? (JSON.parse(text) as string) || text : text;
}

function itemOf(property: SchemaProperty, depth: number): SchemaFormItem {
  const { description } = property;
  const stated = defaultOf(property.default);
  switch (property.type) {
    // A text without choices may hold line breaks (a shell argument, a script), and what is typed or pasted is what is sent. A parameter's own field is one line in which Enter is
    // the form's; the text of a list's item, an argument, is several.
    case 'string':
      return property.enum === undefined
        ? {
            types: ['string'],
            description,
            default: stated,
            format: depth === 0 ? 'line' : 'multiline',
          }
        : { types: ['string'], description, default: stated, enum: property.enum };
    // A number is a text in the draft. The form's own numbers are JavaScript's and refuse what they cannot keep exactly, and an action number is read exactly
    // (signed and unsigned 64-bit, bounds as decimal text): `readParameters` reads the text, so the form never rounds what the person typed. A whole number has steppers.
    case 'integer':
      return {
        types: ['string'],
        description,
        default: stated,
        format: 'integer',
        minimum: boundOf(property.minimum),
        maximum: boundOf(property.maximum),
      };
    case 'number':
      return { types: ['string'], description: description ?? NUMBER_HELP, default: stated };
    case 'boolean':
      return { types: ['boolean'], description, default: stated };
    case 'object':
      if (depth >= SCHEMA_FORM_BUDGETS.depth) {
        return { types: ['object'], description };
      }

      return {
        types: ['object'],
        description,
        children: fieldsOf(property, depth + 1, false),
        additional: additionalOf(property),
      };
    case 'array':
      return {
        types: ['array'],
        description,
        // An array that names no element type takes any JSON value as an element.
        items:
          depth >= SCHEMA_FORM_BUDGETS.depth
            ? undefined
            : {
                ...(property.items === undefined ? ANY : itemOf(property.items, depth + 1)),
                label: ITEM,
              },
      };
  }
}

function fieldsOf(schema: Schema, depth: number, bindsRevision: boolean): SchemaFormField[] {
  const required = new Set(schema.required);
  const fields: SchemaFormField[] = [];
  // A schema says no order of its own that reaches a window (its properties are a map), so the form makes one of what it knows: what must be filled in, then the switches together, then the rest.
  const rank = ([name, property]: readonly [string, SchemaProperty]) =>
    required.has(name) ? 0 : property.type === 'boolean' ? 1 : 2;
  const properties = Object.entries(schema.properties ?? {})
    .map((entry) => [rank(entry), entry] as const)
    .sort(([a], [b]) => a - b);
  for (const [, [name, property]] of properties) {
    const needed = required.delete(name);
    // An object or a list that is required is always sent (empty when nobody touched it), and what it owes is asked of its members: the form must not hold the
    // submit back for it, so it is not marked required for the form. `readParameters` reads the schema's own `required`.
    const container = property.type === 'object' || property.type === 'array';
    const bound =
      bindsRevision &&
      needed &&
      depth === 0 &&
      name === EXPECTED_SOURCE_REVISION &&
      property.type === 'string';
    fields.push({
      ...itemOf(property, depth),
      label: property.title,
      name,
      required: needed && !container ? true : undefined,
      readOnly: bound ? true : undefined,
    });
  }

  // A name the schema requires and does not describe has no type: the form takes any JSON value for it.
  for (const name of required) {
    fields.push({ name, required: true });
  }

  // The labels are of the keys together: two that would read alike are said as they are written.
  const labels = wordedKeys(fields.map((field) => field.name));
  return fields.map((field, at) => ({ ...field, label: field.label ?? labels[at] }));
}

/**
 * The kit's field model for an action's parameter schema: required fields, then yes-or-no ones, then the rest, each in the schema's order. A plugin wrote the schema: it passes to the form unread beyond its own keys, and
 * the form's admission applies its budgets and draws every text as escapes. `bindsRevision` is an instance action that requires `expectedSourceRevision`: the host
 * sends the revision of the resource on display, so the field is read-only (not drawn) at the top level only. A text without choices is several lines. An open
 * object takes members by name, and a value or an element the schema gives no type takes any JSON value. D4 has no secret, default, condition or format keyword,
 * so none is mapped.
 */
export function schemaFields(schema: Schema, bindsRevision: boolean): readonly SchemaFormField[] {
  return fieldsOf(schema, 0, bindsRevision);
}

/** The free-form members of the top of an action's input: an open schema takes members by name, of any JSON value. */
export function schemaAdditional(schema: Schema): SchemaFormItem | undefined {
  return additionalOf(schema);
}
