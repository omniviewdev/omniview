import type { FormFieldType, FormScalar, SchemaFormField, SchemaFormItem, SchemaFormObject, SchemaFormValue } from '@omniviewdev/kit';
import type { FieldPath, Value } from '@omniviewdev/runtime/ui/v2';
import { own } from './cells';
import { at, member, pointerOf, same } from './editDraft';

// What the editor reads of the schema the host renders (`#/definitions/n<N>`, with `allOf` where a reference has words of its own): the field model of the form, and whether an edit changes what the schema or the type says the server owns. A
// plugin wrote the schema, so every walk is bounded, and only own members are read.

/** The most fields a form is made of. A schema that draws more is edited as YAML. */
const FIELDS = 4000;
const DEPTH = 30;
/** The most nodes read to know one place. */
const STEPS = 64;
const DEFINITION = '#/definitions/';
const ITEM = 'Item';
const FORM_TYPES: Readonly<Record<string, true>> = { string: true, integer: true, number: true, boolean: true, object: true, array: true, null: true };
const NAME_MAX = 256;
const FORMAT_MAX = 64;
const CHOICES = 256;

/** What the schema says of one place, through its references. */
type Place = {
  readonly types: readonly FormFieldType[];
  readonly properties: ReadonlyMap<string, unknown[]>;
  readonly required: ReadonlySet<string>;
  readonly additional: readonly unknown[];
  readonly items: readonly unknown[];
  readonly choices: readonly unknown[] | undefined;
  readonly format: string | undefined;
  readonly title: string | undefined;
  readonly description: string | undefined;
  readonly readOnly: boolean;
  readonly writeOnly: boolean;
  /** The definitions read, to see a type that holds itself. */
  readonly definitions: ReadonlySet<string>;
};

const isObject = (value: unknown): value is Readonly<Record<string, unknown>> => typeof value === 'object' && value !== null && !Array.isArray(value);
const listOf = (value: unknown): readonly unknown[] => (Array.isArray(value) ? value : []);
const textOf = (value: unknown): string | undefined => (typeof value === 'string' && value !== '' ? value : undefined);

function placeOf(definitions: unknown, nodes: readonly unknown[]): Place {
  const types = new Set<FormFieldType>();
  const properties = new Map<string, unknown[]>();
  const required = new Set<string>();
  const additional: unknown[] = [];
  const items: unknown[] = [];
  const seen = new Set<string>();
  let choices: readonly unknown[] | undefined;
  let format: string | undefined;
  let title: string | undefined;
  let description: string | undefined;
  let readOnly = false;
  let writeOnly = false;
  const queue = [...nodes];
  for (let step = 0; step < queue.length && step < STEPS; step += 1) {
    const node = queue[step];
    const reference = own(node, '$ref');
    if (typeof reference === 'string' && reference.startsWith(DEFINITION)) {
      const name = reference.slice(DEFINITION.length);
      if (!seen.has(name)) {
        seen.add(name);
        queue.push(own(definitions, name));
      }
    }

    const type = own(node, 'type');
    for (const word of typeof type === 'string' ? [type] : listOf(type)) {
      if (typeof word === 'string' && Object.hasOwn(FORM_TYPES, word)) {
        types.add(word as FormFieldType);
      }
    }

    const members = own(node, 'properties');
    if (isObject(members)) {
      for (const [name, child] of Object.entries(members)) {
        const held = properties.get(name);
        if (held === undefined) {
          properties.set(name, [child]);
        } else {
          held.push(child);
        }
      }
    }

    for (const name of listOf(own(node, 'required'))) {
      if (typeof name === 'string') {
        required.add(name);
      }
    }

    const open = own(node, 'additionalProperties');
    if (isObject(open)) {
      additional.push(open);
    }

    const element = own(node, 'items');
    if (isObject(element)) {
      items.push(element);
    }

    const values = own(node, 'enum');
    choices ??= Array.isArray(values) ? values : undefined;
    format ??= textOf(own(node, 'format'));
    title ??= textOf(own(node, 'title'));
    description ??= textOf(own(node, 'description'));
    readOnly ||= own(node, 'readOnly') === true;
    writeOnly ||= own(node, 'writeOnly') === true;
    queue.push(...listOf(own(node, 'allOf')));
  }

  return { types: [...types], properties, required, additional, items, choices, format, title, description, readOnly, writeOnly, definitions: seen };
}

function fitsTypes(value: unknown, types: readonly FormFieldType[]): value is FormScalar {
  const type = value === null ? 'null' : typeof value;
  if (type !== 'null' && type !== 'string' && type !== 'boolean' && !(type === 'number' && Number.isSafeInteger(value))) {
    return false;
  }

  return types.length === 0 || types.some((word) => word === type || (type === 'number' && (word === 'integer' || word === 'number')));
}

const holdsMore = (place: Place): boolean => place.properties.size > 0 || place.additional.length > 0 || place.items.length > 0;

/** Whether the form can edit a member by name as one value: text, a number, a choice or, with no type, any JSON value. */
function oneValue(place: Place): boolean {
  if (place.readOnly || place.writeOnly || holdsMore(place)) {
    return false;
  }

  const kinds = place.types.filter((type) => type !== 'null');
  return kinds.length === 0 || kinds.every((type) => type === 'integer' || type === 'number') || (kinds.length === 1 && (kinds[0] === 'string' || kinds[0] === 'boolean'));
}

export type TypeForm = { readonly fields: readonly SchemaFormField[] };

class TooLarge extends Error {}

/** The form of a type, from the schema the host renders, with what the type says the server owns read-only. Nothing for a type with more fields than a form holds, or whose schema names none. */
export function formModelOf(document: unknown, readOnlyPaths: readonly FieldPath[]): TypeForm | undefined {
  const definitions = own(document, 'definitions');
  const owned = new Set(readOnlyPaths.map(pointerOf));
  let count = 0;

  const itemOf = (place: Place, depth: number, above: ReadonlySet<string>, path: readonly string[] | undefined): SchemaFormItem => {
    const types = place.types.length === 0 ? undefined : place.types;
    const label = place.title;
    const { description } = place;
    if (place.readOnly || (path !== undefined && owned.has(pointerOf(path)))) {
      return { types, label, description, readOnly: true };
    }

    const writeOnly = place.writeOnly ? true : undefined;
    const format = place.format !== undefined && place.format.length <= FORMAT_MAX ? place.format : undefined;
    const object = (place.properties.size > 0 || place.additional.length > 0) && (types === undefined || place.types.includes('object'));
    const list = !object && place.items.length > 0 && (types === undefined || place.types.includes('array'));
    const again = [...place.definitions].some((name) => above.has(name));
    const below = again || depth >= DEPTH ? undefined : new Set([...above, ...place.definitions]);
    if (object) {
      if (below === undefined) {
        return { types: ['object'], label, description, writeOnly };
      }

      const open = place.additional.length === 0 ? undefined : placeOf(definitions, place.additional);
      return {
        types: ['object'], label, description, writeOnly,
        children: fieldsOf(place, depth + 1, below, path),
        additional: open !== undefined && oneValue(open) ? itemOf(open, depth + 1, below, undefined) : undefined,
      };
    }

    if (list) {
      return {
        types: ['array'], label, description, writeOnly,
        items: below === undefined ? undefined : { ...itemOf(placeOf(definitions, place.items), depth + 1, below, undefined), label: ITEM },
      };
    }

    const choices = place.choices?.slice(0, CHOICES).filter((value): value is FormScalar => fitsTypes(value, place.types));
    return { types, label, description, writeOnly, format, enum: choices === undefined || choices.length === 0 ? undefined : choices };
  };

  const fieldsOf = (place: Place, depth: number, above: ReadonlySet<string>, path: readonly string[] | undefined): SchemaFormField[] => {
    const fields: SchemaFormField[] = [];
    for (const [name, nodes] of place.properties) {
      if (name === '' || name.length > NAME_MAX) {
        continue;
      }

      count += 1;
      if (count > FIELDS) {
        throw new TooLarge();
      }

      const child = placeOf(definitions, nodes);
      // What a required object or list owes is asked of its members: the form does not hold a submit back for the container.
      const required = place.required.has(name) && !holdsMore(child) ? true : undefined;
      fields.push({ ...itemOf(child, depth, above, path === undefined ? undefined : [...path, name]), name, required });
    }

    return fields;
  };

  const root = placeOf(definitions, [document]);
  try {
    const fields = fieldsOf(root, 0, root.definitions, []);
    return fields.length === 0 ? undefined : { fields };
  } catch (error) {
    if (error instanceof TooLarge) {
      return undefined;
    }

    throw error;
  }
}

class Inexact extends Error {}

function formValue(value: Value): SchemaFormValue {
  switch (value.kind) {
    case 'null': return null;
    case 'bool': case 'string': case 'double': case 'timestamp': return value.value;
    case 'int64': case 'uint64': {
      const number = Number(value.value);
      if (!Number.isSafeInteger(number)) {
        throw new Inexact();
      }

      return number;
    }

    case 'list': return value.value.map(formValue);
    case 'map': return Object.fromEntries(Object.entries(value.value).map(([name, item]) => [name, formValue(item)]));
  }
}

/** The body of a record as the value of a form. Nothing where it holds a whole number that a form cannot keep exactly. */
export function formValueOf(body: Value): SchemaFormObject | undefined {
  if (body.kind !== 'map') {
    return undefined;
  }

  try {
    return formValue(body) as SchemaFormObject;
  } catch (error) {
    if (error instanceof Inexact) {
      return undefined;
    }

    throw error;
  }
}

/**
 * The pointer of the first place where `next` changes what the server owns of `latest`: a path the type names (`paths`), or a field the schema marks read-only. The walk follows only what differs. A list element that is gone is the
 * person's to take; a marked field written into one that stays, or into a new one, is not theirs.
 */
export function readOnlyChange(latest: Value, next: Value, paths: readonly FieldPath[], document: unknown): string | undefined {
  const named = paths.find((path) => !same(at(latest, path), at(next, path)));
  if (named !== undefined) {
    return pointerOf(named);
  }

  if (document === undefined) {
    return undefined;
  }

  const definitions = own(document, 'definitions');
  const walk = (nodes: readonly unknown[], before: Value | undefined, after: Value | undefined, path: ReadonlyArray<string | number>): string | undefined => {
    if (nodes.length === 0 || path.length > STEPS || same(before, after)) {
      return undefined;
    }

    const place = placeOf(definitions, nodes);
    if (place.readOnly) {
      return pointerOf(path);
    }

    const names = new Set(after?.kind === 'map' ? Object.keys(after.value) : []);
    if (before?.kind === 'map') {
      // A member the schema does not name is an entry of a map: taking it away is the person's.
      for (const name of Object.keys(before.value)) {
        if (place.properties.has(name)) {
          names.add(name);
        }
      }
    }

    for (const name of names) {
      const found = walk(place.properties.get(name) ?? place.additional, member(before, name), member(after, name), [...path, name]);
      if (found !== undefined) {
        return found;
      }
    }

    if (after?.kind === 'list') {
      for (const [index, item] of after.value.entries()) {
        const found = walk(place.items, before?.kind === 'list' ? before.value[index] : undefined, item, [...path, index]);
        if (found !== undefined) {
          return found;
        }
      }
    }

    return undefined;
  };

  return walk([document], latest, next, []);
}
