import { SCHEMA_FORM_BUDGETS, type SchemaFormField, type SchemaFormItem } from '@omniviewdev/kit';
import type { Schema, SchemaProperty } from '@omniviewdev/runtime/ui/v2';
import { EXPECTED_SOURCE_REVISION } from './parameters';

const NUMBER_HELP = 'Use a decimal point or exponent for a floating-point value.';

// The text a list of values calls each of its elements: "Item 1", "Remove Item 1".
const ITEM = 'Item';

function itemOf(property: SchemaProperty, depth: number): SchemaFormItem {
  const { description } = property;
  switch (property.type) {
    case 'string':
      return { types: ['string'], description, enum: property.enum };
    // A number is a text field. The draft of the form holds JavaScript numbers and refuses what they cannot keep exactly, and an action number is read exactly
    // (signed and unsigned 64-bit, bounds as decimal text): `readParameters` reads the text, so the form never rounds what the person typed.
    case 'integer':
      return { types: ['string'], description };
    case 'number':
      return { types: ['string'], description: description ?? NUMBER_HELP };
    case 'boolean':
      return { types: ['boolean'], description };
    case 'object': {
      if (depth >= SCHEMA_FORM_BUDGETS.depth) {
        return { types: ['object'], description };
      }

      const children = fieldsOf(property, depth + 1, false);
      // An open object that names no member is one nobody described: the form says so, and does not offer to edit it.
      return { types: ['object'], description, children: children.length > 0 || property.additionalProperties === false ? children : undefined };
    }

    case 'array':
      return {
        types: ['array'],
        description,
        items: property.items === undefined || depth >= SCHEMA_FORM_BUDGETS.depth ? undefined : { ...itemOf(property.items, depth + 1), label: ITEM },
      };
  }
}

function fieldsOf(schema: Schema, depth: number, bindsRevision: boolean): SchemaFormField[] {
  const required = new Set(schema.required);
  const fields: SchemaFormField[] = [];
  for (const [name, property] of Object.entries(schema.properties ?? {})) {
    const needed = required.delete(name);
    // An object or a list that is required is always sent (empty when nobody touched it), and what it owes is asked of its members: the form must not hold the
    // submit back for it, so it is not marked required for the form. `readParameters` reads the schema's own `required`.
    const container = property.type === 'object' || property.type === 'array';
    const bound = bindsRevision && needed && depth === 0 && name === EXPECTED_SOURCE_REVISION && property.type === 'string';
    fields.push({ ...itemOf(property, depth), name, required: needed && !container ? true : undefined, readOnly: bound ? true : undefined });
  }

  // A name the schema requires and does not describe has no type: the form shows it as one it cannot edit.
  for (const name of required) {
    fields.push({ name, required: true });
  }

  return fields;
}

/**
 * The kit's field model for an action's parameter schema, in the schema's order. A plugin wrote the schema: it passes to the form unread beyond its own keys, and
 * the form's admission applies its budgets and draws every text as escapes. `bindsRevision` is an instance action that requires `expectedSourceRevision`: the host
 * sends the revision of the resource on display, so the field is read-only (not drawn) at the top level only. D4 has no secret, default, condition or format
 * keyword, so none is mapped; a member it does not describe (an object or list with no declared members or elements) is left out and the form says it cannot edit it.
 */
export function schemaFields(schema: Schema, bindsRevision: boolean): readonly SchemaFormField[] {
  return fieldsOf(schema, 0, bindsRevision);
}
