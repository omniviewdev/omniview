import { fail, type Data, type DataObject } from './data';

// The author's short form of an offer, lowered to what the manifest says: one `when` object to a list of tests, a list of types to `linked`, a type to a column's `value`. A form the manifest cannot say is refused with a sentence, and nothing is dropped or
// split. The descriptor itself keeps what its author wrote, which the compiler proves literal by literal.

const MOST_TESTS = 4;

const isList = (value: unknown): value is readonly unknown[] => Array.isArray(value);

/** A selector as the manifest writes it: the owner is for `linked`, which names the plugin that lends. */
function selector(ref: unknown): Data {
  const { owner: _owner, ...rest } = ref as DataObject;
  return rest;
}

function selectors(set: unknown, key: string): Data {
  if (!isList(set)) {
    return selector(set);
  }

  return set.length === 0 ? fail(`when.${key}: an empty list holds nowhere; leave the key out`) : set.map(selector);
}

/** A type of `linked`: text is one of the plugin's own, a type value with an owner is one that the owner lends. */
function named(type: unknown): { readonly of?: string; readonly type: string } {
  if (typeof type === 'string') {
    return { type };
  }

  const { owner, type: name } = type as DataObject;
  return typeof owner === 'string' ? { of: owner, type: name as string } : fail(`"${name as string}" is a type of another plugin: name it with types({ owner, provider, type })`);
}

function labelTest([label, value]: [string, unknown]): DataObject {
  if (typeof value === 'string') {
    return { label, equals: value };
  }

  return (value as DataObject | null)?.exists === true ? { label } : fail(`when.labels.${label}: write 'true' for the value, or { exists: true } for any value`);
}

function factTest([field, value]: [string, unknown]): DataObject {
  return typeof value === 'object' && value !== null ? { field, includes: (value as DataObject).includes } : { field, equals: value as Data };
}

function entries(map: unknown, key: string): Array<[string, unknown]> {
  const found = Object.entries(map as DataObject);
  return found.length === 0 ? fail(`when.${key}: it names nothing; leave the key out`) : found;
}

/** The tests in the order the manifest writes them: `type` first, then `serves`, `linked`, `labels`, `facts`, each in the order written. */
export function lowerWhen(when: Readonly<Record<string, unknown>>): DataObject[] {
  const out: DataObject[] = [];
  if (when.type !== undefined) {
    out.push({ type: selectors(when.type, 'type') });
  }

  if (when.serves !== undefined) {
    out.push({ serves: selectors(when.serves, 'serves') });
  }

  if (when.linked !== undefined) {
    const { of, type } = named(when.linked);
    out.push(of === undefined ? { linked: type } : { linked: type, of });
  }

  if (when.labels !== undefined) {
    out.push(...entries(when.labels, 'labels').map(labelTest));
  }

  if (when.facts !== undefined) {
    out.push(...entries(when.facts, 'facts').map(factTest));
  }

  if (out.length === 0) {
    return fail('when: it names no test; leave it out');
  }

  return out.length > MOST_TESTS ? fail(`when: at most ${String(MOST_TESTS)} tests, and this one makes ${String(out.length)}`) : out;
}

export function lowerLinked(linked: unknown): DataObject {
  const { types, ...rest } = (isList(linked) ? { types: linked } : linked) as DataObject;
  const found = (types as readonly unknown[]).map(named);
  if (found.length === 0) {
    return fail('linked: it names no type; leave it out');
  }

  const owners = new Set(found.map(one => one.of));
  if (owners.size > 1) {
    return fail('linked: the types of one list are all your own, or all lent by one plugin');
  }

  const [of] = owners;
  return { ...(of === undefined ? {} : { of }), kinds: found.map(one => one.type), ...rest };
}

export function lowerValue(value: unknown): Data {
  const { linked } = value as DataObject;
  if (linked === undefined) {
    return value as Data;
  }

  const { of, type } = named(linked);
  return { ...(value as DataObject), linked: of === undefined ? { kind: type } : { of, kind: type } };
}
