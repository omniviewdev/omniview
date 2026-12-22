import type { FormFieldType, FormScalar, SchemaFormField, SchemaFormItem, SchemaFormObject, SchemaFormValue } from '@omniviewdev/kit';
import type { FieldPath, Value } from '@omniviewdev/runtime/ui/v2';
import { own } from './cells';
import { at, member, pointerOf, readingOf, same, shownPath, type Edit } from './editDraft';

// What the editor reads of the schema the host renders (`#/definitions/n<N>`, with `allOf` where a reference has words of its own): the field model of the form, and whether an edit changes what the schema or the type says the server owns. A
// plugin wrote the schema, so every walk is bounded, and only own members are read. A mark of read-only or write-only counts wherever it stands, in any branch of a union too; a branch decides no shape of the form.

/** The most fields a form is made of. A schema that draws more is edited as YAML. */
const FIELDS = 4000;
const DEPTH = 30;
/** The most nodes read to know one place. A place with more is read in part, and no form is made of its schema. */
const STEPS = 256;
/** The deepest place of a value whose marks are looked for. */
const VALUE_DEPTH = 64;
const DEFINITION = '#/definitions/';
const ITEM = 'Item';
const FORM_TYPES: Readonly<Record<string, true>> = { string: true, integer: true, number: true, boolean: true, object: true, array: true, null: true };
const NAME_MAX = 256;
const FORMAT_MAX = 64;
const CHOICES = 256;
/** What stands in the text to edit for a write-only value the record holds, numbered so that each stands for one value wherever its line goes. */
const MARKER = '<kept write-only value';
const PLACEHOLDER = /^<kept write-only value \d+>$/;

/** A node of the schema, and whether it is one of the ways of a union. */
type Node = { readonly node: unknown; readonly branch: boolean };

/** What the schema says of one place, through its references and its unions. */
type Place = {
  readonly types: readonly FormFieldType[];
  readonly properties: ReadonlyMap<string, Node[]>;
  readonly required: ReadonlySet<string>;
  readonly additional: readonly Node[];
  readonly items: readonly Node[];
  readonly choices: readonly unknown[] | undefined;
  readonly format: string | undefined;
  readonly title: string | undefined;
  readonly description: string | undefined;
  readonly readOnly: boolean;
  readonly writeOnly: boolean;
  /** The definitions read, to see a type that holds itself. */
  readonly definitions: ReadonlySet<string>;
  /** Not every node of the place was read. */
  readonly partial: boolean;
};

const isObject = (value: unknown): value is Readonly<Record<string, unknown>> => typeof value === 'object' && value !== null && !Array.isArray(value);
const listOf = (value: unknown): readonly unknown[] => (Array.isArray(value) ? value : []);
const textOf = (value: unknown): string | undefined => (typeof value === 'string' && value !== '' ? value : undefined);
/** Whether some declaration of a member is outside every union: only then has the form a shape for it. */
const shaped = (nodes: readonly Node[]): boolean => nodes.some(({ branch }) => !branch);

function placeOf(definitions: unknown, nodes: readonly Node[]): Place {
  const types = new Set<FormFieldType>();
  const properties = new Map<string, Node[]>();
  const required = new Set<string>();
  const additional: Node[] = [];
  const items: Node[] = [];
  const outside = new Set<string>();
  const within = new Set<string>();
  let choices: readonly unknown[] | undefined;
  let format: string | undefined;
  let title: string | undefined;
  let description: string | undefined;
  let readOnly = false;
  let writeOnly = false;
  const queue = [...nodes];
  for (let step = 0; step < queue.length && step < STEPS; step += 1) {
    const { node, branch } = queue[step];
    const reference = own(node, '$ref');
    if (typeof reference === 'string' && reference.startsWith(DEFINITION)) {
      const name = reference.slice(DEFINITION.length);
      if (!outside.has(name) && !(branch && within.has(name))) {
        (branch ? within : outside).add(name);
        queue.push({ node: own(definitions, name), branch });
      }
    }

    if (!branch) {
      const type = own(node, 'type');
      for (const word of typeof type === 'string' ? [type] : listOf(type)) {
        if (typeof word === 'string' && Object.hasOwn(FORM_TYPES, word)) {
          types.add(word as FormFieldType);
        }
      }

      for (const name of listOf(own(node, 'required'))) {
        if (typeof name === 'string') {
          required.add(name);
        }
      }

      const values = own(node, 'enum');
      choices ??= Array.isArray(values) ? values : undefined;
      format ??= textOf(own(node, 'format'));
      title ??= textOf(own(node, 'title'));
      description ??= textOf(own(node, 'description'));
    }

    const members = own(node, 'properties');
    if (isObject(members)) {
      for (const [name, child] of Object.entries(members)) {
        const declared = properties.get(name);
        if (declared === undefined) {
          properties.set(name, [{ node: child, branch }]);
        } else {
          declared.push({ node: child, branch });
        }
      }
    }

    const open = own(node, 'additionalProperties');
    if (isObject(open)) {
      additional.push({ node: open, branch });
    }

    const element = own(node, 'items');
    if (isObject(element)) {
      items.push({ node: element, branch });
    }

    readOnly ||= own(node, 'readOnly') === true;
    writeOnly ||= own(node, 'writeOnly') === true;
    for (const part of listOf(own(node, 'allOf'))) {
      queue.push({ node: part, branch });
    }

    for (const way of [...listOf(own(node, 'anyOf')), ...listOf(own(node, 'oneOf'))]) {
      queue.push({ node: way, branch: true });
    }
  }

  return {
    types: [...types], properties, required, additional, items, choices, format, title, description, readOnly, writeOnly,
    definitions: new Set([...outside, ...within]), partial: queue.length > STEPS,
  };
}

function fitsTypes(value: unknown, types: readonly FormFieldType[]): value is FormScalar {
  const type = value === null ? 'null' : typeof value;
  if (type !== 'null' && type !== 'string' && type !== 'boolean' && !(type === 'number' && Number.isSafeInteger(value))) {
    return false;
  }

  return types.length === 0 || types.some((word) => word === type || (type === 'number' && (word === 'integer' || word === 'number')));
}

const holdsMore = (place: Place): boolean => [...place.properties.values()].some(shaped) || shaped(place.additional) || shaped(place.items);

/** Whether the form can edit a member by name as one value: text, a number, a choice or, with no type, any JSON value. */
function oneValue(place: Place): boolean {
  if (place.readOnly || place.writeOnly || holdsMore(place)) {
    return false;
  }

  const kinds = place.types.filter((type) => type !== 'null');
  return kinds.length === 0 || kinds.every((type) => type === 'integer' || type === 'number') || (kinds.length === 1 && (kinds[0] === 'string' || kinds[0] === 'boolean'));
}

export type TypeForm = { readonly fields: readonly SchemaFormField[] };
/** The form of a type, `'incomplete'` for a schema that could not be read whole, or nothing for one that makes no form. */
export type FormModelRead = TypeForm | 'incomplete' | undefined;

class NoForm extends Error {
  constructor(readonly partial: boolean) {
    super('No form.');
  }
}

/** Where a field stands: its names from the top (none inside a list), what the record holds there, and whether it is under a write-only one. */
type Where = { readonly path: readonly string[] | undefined; readonly stored: Value | undefined; readonly secret: boolean };

/** The form of a type, from the schema the host renders, with what the type says the server owns read-only. `body` is the record the form is for. */
export function formModelOf(document: unknown, readOnlyPaths: readonly FieldPath[], body: Value): FormModelRead {
  const definitions = own(document, 'definitions');
  const owned = new Set(readOnlyPaths.map(pointerOf));
  let count = 0;

  const read = (nodes: readonly Node[]): Place => {
    const place = placeOf(definitions, nodes);
    if (place.partial) {
      throw new NoForm(true);
    }

    return place;
  };

  const itemOf = (place: Place, depth: number, above: ReadonlySet<string>, where: Where): SchemaFormItem => {
    const types = place.types.length === 0 ? undefined : place.types;
    const label = place.title;
    const { description } = place;
    if (place.readOnly || (where.path !== undefined && owned.has(pointerOf(where.path)))) {
      return { types, label, description, readOnly: true };
    }

    const writeOnly = place.writeOnly ? true : undefined;
    const secret = where.secret || place.writeOnly;
    const format = place.format !== undefined && place.format.length <= FORMAT_MAX ? place.format : undefined;
    const object = ([...place.properties.values()].some(shaped) || shaped(place.additional)) && (types === undefined || place.types.includes('object'));
    const list = !object && shaped(place.items) && (types === undefined || place.types.includes('array'));
    const again = [...place.definitions].some((name) => above.has(name));
    const below = again || depth >= DEPTH ? undefined : new Set([...above, ...place.definitions]);
    if (object) {
      if (below === undefined) {
        return { types: ['object'], label, description, writeOnly };
      }

      const open = shaped(place.additional) ? read(place.additional) : undefined;
      return {
        types: ['object'], label, description, writeOnly,
        children: fieldsOf(place, depth + 1, below, { ...where, secret }),
        additional: open !== undefined && oneValue(open) ? itemOf(open, depth + 1, below, { path: undefined, stored: undefined, secret }) : undefined,
      };
    }

    if (list) {
      return {
        types: ['array'], label, description, writeOnly,
        items: below === undefined ? undefined : { ...itemOf(read(place.items), depth + 1, below, { path: undefined, stored: undefined, secret }), label: ITEM },
      };
    }

    const choices = place.choices?.slice(0, CHOICES).filter((value): value is FormScalar => fitsTypes(value, place.types));
    return { types, label, description, writeOnly, format, enum: choices === undefined || choices.length === 0 ? undefined : choices };
  };

  const fieldsOf = (place: Place, depth: number, above: ReadonlySet<string>, where: Where): SchemaFormField[] => {
    const fields: SchemaFormField[] = [];
    for (const [name, nodes] of place.properties) {
      if (name === '' || name.length > NAME_MAX || !shaped(nodes)) {
        continue;
      }

      count += 1;
      if (count > FIELDS) {
        throw new NoForm(false);
      }

      const child = read(nodes);
      const at = { path: where.path === undefined ? undefined : [...where.path, name], stored: member(where.stored, name), secret: where.secret };
      // What a required object or list owes is asked of its members. A write-only value that the record does not hold was not read, and the server holds it: it is not asked for again.
      const unread = (where.secret || child.writeOnly) && at.stored === undefined;
      const required = place.required.has(name) && !holdsMore(child) && !unread ? true : undefined;
      fields.push({ ...itemOf(child, depth, above, at), name, required });
    }

    return fields;
  };

  try {
    const root = read([{ node: document, branch: false }]);
    const fields = fieldsOf(root, 0, root.definitions, { path: [], stored: body, secret: false });
    return fields.length === 0 ? undefined : { fields };
  } catch (error) {
    if (error instanceof NoForm) {
      return error.partial ? 'incomplete' : undefined;
    }

    throw error;
  }
}

class Inexact extends Error {}

function formValue(value: Value): SchemaFormValue {
  switch (value.kind) {
    case 'null': return null;
    case 'bool': case 'string': case 'timestamp': return value.value;
    case 'double': {
      if (Number.isInteger(value.value) && !Number.isSafeInteger(value.value)) {
        throw new Inexact();
      }

      return value.value;
    }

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

/** The places of a schema, each read once for the nodes that name it: every element of a list asks of the same ones. */
function reader(definitions: unknown): (nodes: readonly Node[]) => Place {
  const places = new WeakMap<readonly Node[], Place>();
  return (nodes) => {
    let place = places.get(nodes);
    if (place === undefined) {
      place = placeOf(definitions, nodes);
      places.set(nodes, place);
    }

    return place;
  };
}

const below = (place: Place | undefined, name: string): readonly Node[] => place?.properties.get(name) ?? place?.additional ?? [];

export type Masked = {
  /** The record with a placeholder for each write-only value it holds: what the text to edit is made of. */
  readonly body: Value;
  /** How many values have a placeholder. */
  readonly hidden: number;
  /**
   * The edits of that text with each placeholder the value it stands for, or why one cannot be, with the place. A placeholder means its value only in that value's own place: within a list, which is sent whole, in a write-only place of the same name
   * in whichever element, once. One that stands for nothing, in a write-only place where nothing is stored, is no edit. Text that holds a placeholder in any other way, a name included, is refused: none is ever in an edit that is answered.
   */
  readonly restore: (edits: readonly Edit[]) => readonly Edit[] | string;
};

/** A record with no stored write-only value in it, for the text a person edits. Where the schema is not known, or not read whole, the record as it is. */
export function maskWriteOnly(document: unknown, stored: Value): Masked {
  const asStored: Masked = { body: stored, hidden: 0, restore: (edits) => edits };
  if (document === undefined) {
    return asStored;
  }

  const read = reader(own(document, 'definitions'));
  const root: readonly Node[] = [{ node: document, branch: false }];
  const held = new Map<string, { readonly value: Value; readonly shape: string }>();
  let partial = false;
  // The shape of a place is its names, with no element of a list told from another: a value moves with its element.
  const mask = (nodes: readonly Node[], value: Value, shape: string, depth: number): Value => {
    if (nodes.length === 0 || depth > VALUE_DEPTH) {
      return value;
    }

    const place = read(nodes);
    partial ||= place.partial;
    if (place.writeOnly && depth > 0) {
      const token = `${MARKER} ${String(held.size + 1)}>`;
      held.set(token, { value, shape });
      return { kind: 'string', value: token };
    }

    if (value.kind === 'map') {
      return { kind: 'map', value: Object.fromEntries(Object.entries(value.value).map(([name, item]) => [name, mask(below(place, name), item, `${shape}/${JSON.stringify(name)}`, depth + 1)])) };
    }

    return value.kind === 'list' ? { kind: 'list', value: value.value.map((item) => mask(place.items, item, `${shape}*`, depth + 1)) } : value;
  };

  const body = mask(root, stored, '', 0);
  if (partial) {
    return asStored;
  }

  const restore = (edits: readonly Edit[]): readonly Edit[] | string => {
    const used = new Set<string>();
    // Where the walk stands, and why the first place that cannot be sent cannot.
    const trail: Array<string | number> = [];
    let refusal: string | undefined;
    const refuse = () => {
      refusal ??= `A placeholder of a write-only value stands where it cannot mean that value, at ${shownPath(pointerOf(trail))}. Put it back, or type a value.`;
    };

    const put = (nodes: readonly Node[], value: Value, shape: string): Value => {
      const place = nodes.length === 0 || trail.length > VALUE_DEPTH ? undefined : read(nodes);
      if (value.kind === 'string' && value.value.includes(MARKER)) {
        const secret = held.get(value.value);
        if (place?.writeOnly !== true || secret?.shape !== shape || used.has(value.value)) {
          refuse();
          return value;
        }

        used.add(value.value);
        return secret.value;
      }

      const enter = (name: string | number, next: readonly Node[], item: Value, itemShape: string): Value => {
        trail.push(name);
        if (typeof name === 'string' && name.includes(MARKER)) {
          refuse();
        }

        const restored = put(next, item, itemShape);
        trail.pop();
        return restored;
      };

      if (value.kind === 'map') {
        return { kind: 'map', value: Object.fromEntries(Object.entries(value.value).map(([name, item]) => [name, enter(name, below(place, name), item, `${shape}/${JSON.stringify(name)}`)])) };
      }

      return value.kind === 'list' ? { kind: 'list', value: value.value.map((item, index) => enter(index, place?.items ?? [], item, `${shape}*`)) } : value;
    };

    const restored: Edit[] = [];
    for (const { path, value } of edits) {
      if (value === undefined) {
        restored.push({ path, value });
        continue;
      }

      trail.length = 0;
      let nodes = root;
      let shape = '';
      for (const name of path) {
        nodes = below(nodes.length === 0 ? undefined : read(nodes), name);
        shape = `${shape}/${JSON.stringify(name)}`;
        trail.push(name);
        if (name.includes(MARKER)) {
          refuse();
        }
      }

      // A placeholder that stands for nothing, where nothing is stored, leaves the place as it is.
      const empty = value.kind === 'string' && PLACEHOLDER.test(value.value) && !held.has(value.value) && at(stored, path) === undefined;
      if (!empty || nodes.length === 0 || !read(nodes).writeOnly) {
        restored.push({ path, value: put(nodes, value, shape) });
      }
    }

    return refusal ?? restored;
  };

  return { body, hidden: held.size, restore };
}

/**
 * The pointer of the first place where `next` changes what the server owns of `latest`: a path the type names (`paths`), or a field the schema marks read-only. The walk follows only what differs. The elements of a list are told apart by what
 * the server owns of them, not by where they stand: an element may be taken away, put in or moved, but a value the server owns is neither written, copied nor taken from an element that stays.
 */
export function readOnlyChange(latest: Value, next: Value, paths: readonly FieldPath[], document: unknown): string | undefined {
  const named = paths.find((path) => !same(at(latest, path), at(next, path)));
  if (named !== undefined) {
    return pointerOf(named);
  }

  if (document === undefined) {
    return undefined;
  }

  const read = reader(own(document, 'definitions'));

  /** What the server owns of a value, as text, or nothing; with `rest`, what is left of the value without it. */
  const part = (nodes: readonly Node[], value: Value, rest: boolean, depth: number): string | undefined => {
    if (depth > VALUE_DEPTH) {
      return undefined;
    }

    const place = nodes.length === 0 ? undefined : read(nodes);
    if (place?.readOnly === true) {
      return rest ? undefined : readingOf(value);
    }

    if (value.kind === 'map') {
      const held = Object.keys(value.value).sort().flatMap((name) => {
        const found = part(place?.properties.get(name) ?? place?.additional ?? [], value.value[name], rest, depth + 1);
        return found === undefined ? [] : [`${JSON.stringify(name)}:${found}`];
      });
      return rest || held.length > 0 ? `{${held.join(',')}}` : undefined;
    }

    if (value.kind === 'list') {
      const held = value.value.flatMap((item) => part(place?.items ?? [], item, rest, depth + 1) ?? []);
      if (!rest) {
        held.sort();
      }

      return rest || held.length > 0 ? `[${held.join(',')}]` : undefined;
    }

    return rest ? readingOf(value) : undefined;
  };

  const walk = (nodes: readonly Node[], before: Value | undefined, after: Value | undefined, path: ReadonlyArray<string | number>): string | undefined => {
    if (nodes.length === 0 || path.length > VALUE_DEPTH || same(before, after)) {
      return undefined;
    }

    const place = read(nodes);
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

    return after?.kind === 'list' ? walkList(place.items, before?.kind === 'list' ? before.value : [], after.value, path) : undefined;
  };

  const walkList = (items: readonly Node[], before: readonly Value[], after: readonly Value[], path: ReadonlyArray<string | number>): string | undefined => {
    if (items.length === 0) {
      return undefined;
    }

    // The stored elements that own something and that no element of the edit is yet taken for.
    const unpaired = new Set<Value>();
    const alike = new Map<string, Value[]>();
    for (const item of before) {
      const owned = part(items, item, false, path.length);
      if (owned !== undefined) {
        unpaired.add(item);
        const owning = alike.get(owned);
        if (owning === undefined) {
          alike.set(owned, [item]);
        } else {
          owning.push(item);
        }
      }
    }

    const bare: number[] = [];
    const changed: number[] = [];
    for (const [index, item] of after.entries()) {
      const owned = part(items, item, false, path.length);
      if (owned === undefined) {
        bare.push(index);
        continue;
      }

      const held = alike.get(owned)?.shift();
      if (held === undefined) {
        changed.push(index);
      } else {
        unpaired.delete(held);
      }
    }

    // What an element owns changes too when the person takes something out of it, such as an element of a list in it: it is then the stored one that the walk finds nothing of the server's written in.
    for (const index of changed) {
      const item = after[index];
      const clean = (stored: Value | undefined): boolean => stored !== undefined && unpaired.has(stored) && walk(items, stored, item, [...path, index]) === undefined;
      const held = clean(before[index]) ? before[index] : [...unpaired].find(clean);
      if (held === undefined) {
        return walk(items, before[index], item, [...path, index]) ?? pointerOf([...path, index]);
      }

      unpaired.delete(held);
    }

    // A stored element with a server's value that no element holds now was taken away, unless one that holds none is the same element without it.
    const gone = new Map([...unpaired].map((item) => [part(items, item, true, path.length), item]));
    for (const index of bare) {
      const stripped = gone.get(part(items, after[index], true, path.length));
      if (stripped !== undefined) {
        return walk(items, stripped, after[index], [...path, index]) ?? pointerOf([...path, index]);
      }
    }

    return undefined;
  };

  return walk([{ node: document, branch: false }], latest, next, []);
}
