import { fail, type Data, type DataObject } from './data';

// The author's short form of an offer, lowered to what the manifest says: one `when` object to a list of tests, a list of types to `linked`, a type to a column's `value`. A form the manifest cannot say is refused with a sentence that names the offer and the key
// its author wrote, and nothing is dropped or split: the manifest's decoder sees only what is lowered, so every object that is read here is closed here. The descriptor itself keeps what its author wrote, which the compiler proves literal by literal.

const MOST_TESTS = 4;
const TYPE_SET = 'types({ provider, type }), or a list of them';
const NAMED_TYPE = 'one type: its text for your own, or types({ owner, provider, type })';
const LINKED =
  "a list of types, or { types, relationships, includeWeak }: your own as 'pools', another plugin's as types({ owner, provider, type })";

/** Says what is wrong with `key` of one offer. */
type Refuse = (key: string, sentence: string) => never;

const refusing =
  (offer: string): Refuse =>
  (key, sentence) =>
    fail(`offer "${offer}": ${key}: ${sentence}`);

const isList = (value: unknown): value is Data[] => Array.isArray(value);

/** An object with no other member than `keys`: a member that nothing reads would be lost without a word. Where it is no object, `form` says what is written there. */
function record(
  refuse: Refuse,
  value: unknown,
  key: string,
  form: string,
  keys?: readonly string[],
): DataObject {
  if (typeof value !== 'object' || value === null || Array.isArray(value)) {
    return refuse(key, form);
  }

  const unknown = keys && Object.keys(value).find((member) => !keys.includes(member));
  return unknown === undefined ? (value as DataObject) : refuse(`${key}.${unknown}`, 'unknown key');
}

/** A selector as the manifest writes it: the owner is for `linked`, which names the plugin that lends. */
function selector(refuse: Refuse, ref: unknown, key: string): Data {
  const { owner: _owner, ...rest } = record(refuse, ref, key, TYPE_SET, [
    'owner',
    'provider',
    'type',
  ]);
  return rest;
}

function selectors(refuse: Refuse, set: unknown, key: string): Data {
  if (!isList(set)) {
    return selector(refuse, set, key);
  }

  return set.length === 0
    ? refuse(key, 'an empty list holds nowhere; leave the key out')
    : set.map((one) => selector(refuse, one, key));
}

/** A type of `linked`: text is one of the plugin's own, a type value with an owner is one that the owner lends. */
function named(
  refuse: Refuse,
  value: unknown,
  key: string,
): { readonly of?: string; readonly type: string } {
  if (typeof value === 'string') {
    return { type: value };
  }

  const { owner, type } = record(refuse, value, key, NAMED_TYPE);
  if (typeof type !== 'string') {
    return refuse(key, NAMED_TYPE);
  }

  record(refuse, value, key, NAMED_TYPE, ['owner', 'provider', 'type']);
  return typeof owner === 'string'
    ? { of: owner, type }
    : refuse(
        key,
        `"${type}" is a type of another plugin: name it with types({ owner, provider, type })`,
      );
}

function labelTest(refuse: Refuse, [label, value]: [string, Data]): DataObject {
  if (typeof value === 'string') {
    return { label, equals: value };
  }

  const key = `when.labels.${label}`;
  const form = "write 'true' for the value, or { exists: true } for any value";
  return record(refuse, value, key, form, ['exists']).exists === true
    ? { label }
    : refuse(key, form);
}

function factTest(
  refuse: Refuse,
  requests: readonly Data[],
  [field, value]: [string, Data],
): DataObject {
  const key = `when.facts.${field}`;
  if (!requests.includes(field)) {
    return refuse(key, `requests does not list "${field}"`);
  }

  if (typeof value !== 'object') {
    return { field, equals: value };
  }

  const list =
    "a fact is tested for one value; what a list fact includes is written { includes: '…' }";
  const { includes } = record(refuse, value, key, list, ['includes']);
  return includes === undefined ? refuse(key, list) : { field, includes };
}

function entries(refuse: Refuse, value: unknown, key: string): Array<[string, Data]> {
  const found = Object.entries(record(refuse, value, key, 'an object, one entry for each test'));
  return found.length === 0 ? refuse(key, 'it names nothing; leave the key out') : found;
}

/** The tests in the order the manifest writes them: `type` first, then `serves`, `linked`, `labels`, `facts`, each in the order written. */
export function lowerWhen(
  offer: string,
  written: unknown,
  requests: readonly Data[],
): DataObject[] {
  const refuse = refusing(offer);
  const when = record(
    refuse,
    written,
    'when',
    'one object, { type, serves, linked, labels, facts }',
    ['type', 'serves', 'linked', 'labels', 'facts'],
  );
  const out: DataObject[] = [];
  if (when.type !== undefined) {
    out.push({ type: selectors(refuse, when.type, 'when.type') });
  }

  if (when.serves !== undefined) {
    out.push({ serves: selectors(refuse, when.serves, 'when.serves') });
  }

  if (when.linked !== undefined) {
    const { of, type } = named(refuse, when.linked, 'when.linked');
    out.push(of === undefined ? { linked: type } : { linked: type, of });
  }

  if (when.labels !== undefined) {
    out.push(
      ...entries(refuse, when.labels, 'when.labels').map((entry) => labelTest(refuse, entry)),
    );
  }

  if (when.facts !== undefined) {
    out.push(
      ...entries(refuse, when.facts, 'when.facts').map((entry) =>
        factTest(refuse, requests, entry),
      ),
    );
  }

  if (out.length === 0) {
    return refuse('when', 'it names no test; leave it out');
  }

  return out.length > MOST_TESTS
    ? refuse(
        'when',
        `at most ${String(MOST_TESTS)} tests, and this one makes ${String(out.length)}`,
      )
    : out;
}

/** The key of `when` that a lowered test was written as. */
export function writtenAs(test: {
  readonly type?: unknown;
  readonly serves?: unknown;
  readonly linked?: unknown;
  readonly label?: unknown;
  readonly field?: unknown;
}): string {
  if (typeof test.label === 'string') {
    return `when.labels.${test.label}`;
  }

  if (typeof test.field === 'string') {
    return `when.facts.${test.field}`;
  }

  return test.type !== undefined
    ? 'when.type'
    : test.serves !== undefined
      ? 'when.serves'
      : 'when.linked';
}

export function lowerLinked(offer: string, linked: unknown): DataObject {
  const refuse = refusing(offer);
  const written: DataObject = isList(linked)
    ? { types: linked }
    : record(refuse, linked, 'linked', LINKED);
  // Without its list this is another form, `{ of, kinds }` above all, and the answer is the form to write, not its first unknown key.
  if (!isList(written.types)) {
    return refuse('linked', LINKED);
  }

  record(refuse, written, 'linked', LINKED, ['types', 'relationships', 'includeWeak']);
  const { types: _types, ...rest } = written;
  const types = written.types;

  if (types.length === 0) {
    return refuse('linked', 'it names no type; leave it out');
  }

  const found = types.map((type, i) => named(refuse, type, `linked[${String(i)}]`));
  const owners = new Set(found.map((one) => one.of));
  if (owners.size > 1) {
    return refuse('linked', 'the types of one list are all your own, or all lent by one plugin');
  }

  const [of] = owners;
  return { ...(of === undefined ? {} : { of }), kinds: found.map((one) => one.type), ...rest };
}

export function lowerValue(offer: string, written: unknown): Data {
  const refuse = refusing(offer);
  const value = record(refuse, written, 'value', "{ label: 'key' } or { linked: type }", [
    'label',
    'linked',
  ]);
  if (value.linked === undefined) {
    return value;
  }

  const { of, type } = named(refuse, value.linked, 'value.linked');
  return { ...value, linked: of === undefined ? { kind: type } : { of, kind: type } };
}
