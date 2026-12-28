export type NativeStage = 'action-batch' | 'resource-delete' | 'command';

type JsonObject = Readonly<Record<string, unknown>>;

/** Where an object is, by the dimensions that the contract of its type names. */
export type Scope = ReadonlyArray<{ readonly dimension: string; readonly value: string }>;

type Address = {
  readonly provider: string;
  readonly authority: string;
  readonly type: string;
  readonly scope: Scope;
  readonly id: string;
};

type Reference = { readonly address: Address; readonly incarnation?: string };

/** A number the graph counted: exact unless `atLeast`, then a bound stopped the count and there are `n` or more. */
export type DependentNumber = { readonly n: number; readonly atLeast?: boolean };

/** What the graph counted of what depends on the target of a destructive action, by resource type. The type names are a plugin's: draw them as data. It counts and never names a resource. */
export type DependentCounts = {
  /** Absent when the graph gave no count, which is not a count of none. */
  readonly total?: DependentNumber;
  readonly byType?: ReadonlyArray<DependentNumber & { readonly type: string }>;
  /** How many types `byType` leaves out. */
  readonly omittedTypes?: number;
  /** The graph did not read everything that could depend on the target. */
  readonly partial?: boolean;
  /** The one reason there is no count. */
  readonly reason?: 'notCounted';
};

/** One resource that a key links to the target, seen from the target. Every string but the direction is a plugin's: draw it as data. A hidden one has no direction, name or connection. */
export type LinkedResource = {
  readonly direction?: 'from' | 'to' | 'same';
  readonly relationship: string;
  readonly plugin: string;
  readonly type: string;
  readonly connection?: string;
  readonly name?: string;
  readonly hidden?: boolean;
};

/** The resources that keys link to the target of a destructive action. A question of a target that was read whole and has no link has none. */
export type LinkedEvidence = {
  readonly items?: readonly LinkedResource[];
  /** How many linked resources `items` leaves out. */
  readonly omitted?: number;
  /** Not every linked resource was read. */
  readonly partial?: boolean;
  /** The one reason nothing was read. */
  readonly reason?: 'notChecked';
};

type DeleteEvidence = {
  readonly linkedEvidence?: LinkedEvidence;
  readonly propagation?: string;
  readonly finalizers?: readonly string[];
  readonly dependents?: readonly Reference[];
  readonly warnings?: readonly string[];
  readonly dependentCounts?: DependentCounts;
};

type BatchTarget = {
  readonly reference: Reference;
  readonly evidence?: DeleteEvidence;
  /** Only the target of a destructive batch action has one: a delete carries its counts in its evidence. */
  readonly dependentCounts?: DependentCounts;
  /** As `dependentCounts`. */
  readonly linkedEvidence?: LinkedEvidence;
};

const MAX_DEPENDENT_TYPES = 16;
// The bounds of the host (`backend/pkg/access`). The host counts bytes, and a text is never longer here than it was there.
const MAX_LINKED = 8;
const LINKED_BOUNDS = {
  relationship: 64,
  plugin: 128,
  type: 128,
  connection: 128,
  name: 256,
} as const;

export type NativeDetails =
  | { readonly kind: 'batch'; readonly targets: readonly BatchTarget[]; readonly inputJSON: string }
  | {
      readonly kind: 'command';
      readonly point: string;
      readonly label: string;
      readonly verb: string;
      readonly targetLabel?: string;
      readonly inputJSON: string;
    };

type TargetBinding = {
  readonly Provider: string;
  readonly Connection: string;
  readonly ResourceType: string;
  readonly Object: string;
  readonly Action: string;
  readonly Scope: Readonly<Record<string, string>> | null;
};

function isObject(value: unknown): value is JsonObject {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function text(value: unknown): value is string {
  return typeof value === 'string' && value !== '';
}

function optionalText(value: unknown): value is string | undefined {
  return value === undefined || text(value);
}

function onlyFields(value: JsonObject, fields: readonly string[]): boolean {
  return Object.keys(value).every((key) => fields.includes(key));
}

// JSON.parse validates the grammar but discards repeated properties and rounds
// numbers. Scan the valid text to detect duplicates at every object and retain
// the raw input token for display when the root object supplies one.
function scanJSON(raw: string): { readonly input: string | undefined } | undefined {
  const containers: Array<Set<string> | null> = [];
  let expectingKey = false;
  let atInput = false;
  let start = 0;
  let input: string | undefined;
  for (let index = 0; index < raw.length; index++) {
    const character = raw[index];
    if (character === '"') {
      const quote = index++;
      while (raw[index] !== '"') {
        index += raw[index] === '\\' ? 2 : 1;
      }

      if (expectingKey) {
        const key: string = JSON.parse(raw.slice(quote, index + 1));
        // Valid grammar ensures a key is in an object, never in an array.
        const keys = containers[containers.length - 1]!;
        if (keys.has(key)) {
          return undefined;
        }

        keys.add(key);
        atInput = containers.length === 1 ? key === 'input' : atInput;
        expectingKey = false;
      }
    } else if (character === '{' || character === '[') {
      expectingKey = character === '{';
      containers.push(expectingKey ? new Set<string>() : null);
    } else if (character === ':' && containers.length === 1 && atInput) {
      start = index + 1;
    } else if (character === ',' || character === '}' || character === ']') {
      if (containers.length === 1 && atInput) {
        input = raw.slice(start, index).trim();
        atInput = false;
      }

      if (character === ',') {
        expectingKey = containers[containers.length - 1] !== null;
      } else {
        containers.pop();
        expectingKey = false;
      }
    }
  }

  return { input };
}

function readNumber(value: unknown): DependentNumber | undefined {
  if (
    !isObject(value) ||
    !onlyFields(value, ['n', 'atLeast']) ||
    typeof value.n !== 'number' ||
    !Number.isSafeInteger(value.n) ||
    value.n < 0 ||
    (value.atLeast !== undefined && typeof value.atLeast !== 'boolean')
  ) {
    return undefined;
  }

  return { n: value.n, atLeast: value.atLeast };
}

/**
 * The counts of what depends on a target, read from a copy of what the host sent. A count has one of two shapes, a total or the reason there is none, and a member that is there and wrong is
 * not a count the page can show: every other answer is `undefined`.
 */
export function readDependentCounts(value: unknown): DependentCounts | undefined {
  if (
    !isObject(value) ||
    !onlyFields(value, ['total', 'byType', 'omittedTypes', 'partial', 'reason'])
  ) {
    return undefined;
  }

  const { total, byType, omittedTypes, partial, reason } = value;
  if (
    (total === undefined) === (reason === undefined) ||
    (reason !== undefined && reason !== 'notCounted') ||
    (omittedTypes !== undefined &&
      (typeof omittedTypes !== 'number' ||
        !Number.isSafeInteger(omittedTypes) ||
        omittedTypes < 1)) ||
    (partial !== undefined && typeof partial !== 'boolean')
  ) {
    return undefined;
  }

  if (total === undefined) {
    return byType === undefined && omittedTypes === undefined && partial === undefined
      ? { reason }
      : undefined;
  }

  const counted = readNumber(total);
  if (
    counted === undefined ||
    (byType !== undefined &&
      (!Array.isArray(byType) || byType.length === 0 || byType.length > MAX_DEPENDENT_TYPES))
  ) {
    return undefined;
  }

  const types: Array<DependentNumber & { readonly type: string }> = [];
  const seen = new Set<string>();
  let sum = 0;
  for (const row of (byType ?? []) as unknown[]) {
    const number =
      isObject(row) && onlyFields(row, ['type', 'n', 'atLeast'])
        ? readNumber({ n: row.n, atLeast: row.atLeast })
        : undefined;
    // A type is listed once, has a count, and is not bounded under a total that is exact.
    if (
      number === undefined ||
      !isObject(row) ||
      !text(row.type) ||
      number.n === 0 ||
      seen.has(row.type) ||
      (number.atLeast === true && counted.atLeast !== true)
    ) {
      return undefined;
    }

    seen.add(row.type);
    sum += number.n;
    types.push({ type: row.type, ...number });
  }

  // An exact total is the whole of what the types add up to and of what the list leaves out, at least one for each type left out. An exact zero has no type under it.
  if (counted.atLeast !== true && (sum > counted.n || counted.n - sum < (omittedTypes ?? 0))) {
    return undefined;
  }

  return {
    total: counted,
    byType: byType === undefined ? undefined : types,
    omittedTypes,
    partial,
  };
}

function readLinkedResource(value: unknown): LinkedResource | undefined {
  if (
    !isObject(value) ||
    !onlyFields(value, [
      'direction',
      'relationship',
      'plugin',
      'type',
      'connection',
      'name',
      'hidden',
    ])
  ) {
    return undefined;
  }

  const { direction, relationship, plugin, type, connection, name, hidden } = value;
  const within = (given: unknown, limit: number): given is string =>
    text(given) && given.length <= limit;
  if (
    (direction !== undefined &&
      direction !== 'from' &&
      direction !== 'to' &&
      direction !== 'same') ||
    !within(relationship, LINKED_BOUNDS.relationship) ||
    !within(plugin, LINKED_BOUNDS.plugin) ||
    !within(type, LINKED_BOUNDS.type) ||
    (connection !== undefined && !within(connection, LINKED_BOUNDS.connection)) ||
    (name !== undefined && !within(name, LINKED_BOUNDS.name)) ||
    (hidden !== undefined && typeof hidden !== 'boolean') ||
    // A resource has a direction and a name, or it is hidden and says neither, nor its connection.
    (hidden === true
      ? direction !== undefined || name !== undefined || connection !== undefined
      : direction === undefined || name === undefined)
  ) {
    return undefined;
  }

  return { direction, relationship, plugin, type, connection, name, hidden };
}

/**
 * The linked resources of a target, read from a copy of what the host sent: a reason and nothing else, or a list, a number left out or the mark of a part read, at least one of them. Every other answer is `undefined`.
 */
export function readLinkedEvidence(value: unknown): LinkedEvidence | undefined {
  if (!isObject(value) || !onlyFields(value, ['items', 'omitted', 'partial', 'reason'])) {
    return undefined;
  }

  const { items, omitted, partial, reason } = value;
  if (reason !== undefined) {
    return reason === 'notChecked' &&
      items === undefined &&
      omitted === undefined &&
      partial === undefined
      ? { reason }
      : undefined;
  }

  if (
    (omitted !== undefined &&
      (typeof omitted !== 'number' || !Number.isSafeInteger(omitted) || omitted < 1)) ||
    (partial !== undefined && typeof partial !== 'boolean') ||
    (items !== undefined &&
      (!Array.isArray(items) || items.length === 0 || items.length > MAX_LINKED)) ||
    (items === undefined && omitted === undefined && partial !== true)
  ) {
    return undefined;
  }

  const listed: LinkedResource[] = [];
  for (const item of (items ?? []) as unknown[]) {
    const read = readLinkedResource(item);
    if (read === undefined) {
      return undefined;
    }

    listed.push(read);
  }

  return { items: listed, omitted, partial };
}

function isScopeEntry(value: unknown): value is Scope[number] {
  return (
    isObject(value) &&
    onlyFields(value, ['dimension', 'value']) &&
    text(value.dimension) &&
    typeof value.value === 'string'
  );
}

export function isScope(value: unknown): value is Scope {
  if (!Array.isArray(value)) {
    return false;
  }

  const dimensions = new Set<string>();
  for (const entry of value) {
    if (!isScopeEntry(entry) || dimensions.has(entry.dimension)) {
      return false;
    }

    dimensions.add(entry.dimension);
  }

  return true;
}

function isAddress(value: unknown): value is Address {
  return (
    isObject(value) &&
    onlyFields(value, ['provider', 'authority', 'type', 'scope', 'id']) &&
    text(value.provider) &&
    text(value.authority) &&
    text(value.type) &&
    text(value.id) &&
    isScope(value.scope)
  );
}

function isReference(value: unknown): value is Reference {
  return (
    isObject(value) &&
    onlyFields(value, ['address', 'incarnation']) &&
    isAddress(value.address) &&
    optionalText(value.incarnation)
  );
}

function isEvidence(value: unknown): value is DeleteEvidence {
  return (
    isObject(value) &&
    onlyFields(value, [
      'propagation',
      'finalizers',
      'dependents',
      'warnings',
      'dependentCounts',
      'linkedEvidence',
    ]) &&
    optionalText(value.propagation) &&
    (value.linkedEvidence === undefined ||
      readLinkedEvidence(value.linkedEvidence) !== undefined) &&
    (value.dependentCounts === undefined ||
      readDependentCounts(value.dependentCounts) !== undefined) &&
    (value.finalizers === undefined ||
      (Array.isArray(value.finalizers) && value.finalizers.every(text))) &&
    (value.dependents === undefined ||
      (Array.isArray(value.dependents) && value.dependents.every(isReference))) &&
    (value.warnings === undefined || (Array.isArray(value.warnings) && value.warnings.every(text)))
  );
}

function isBatchTarget(
  value: unknown,
  deleting: boolean,
  destructive: boolean,
): value is BatchTarget {
  if (!isObject(value) || !isReference(value.reference)) {
    return false;
  }

  // Neither lane binds a version of the object. The native delete lane requires its incarnation.
  if (deleting) {
    return (
      onlyFields(value, ['reference', 'evidence']) &&
      text(value.reference.incarnation) &&
      (value.evidence === undefined || isEvidence(value.evidence))
    );
  }

  // The host counts what depends on a target only for a destructive action. A batch that is not one has no member to show it in.
  return (
    onlyFields(value, ['reference', 'dependentCounts', 'linkedEvidence']) &&
    (value.dependentCounts === undefined ||
      (destructive && readDependentCounts(value.dependentCounts) !== undefined)) &&
    (value.linkedEvidence === undefined ||
      (destructive && readLinkedEvidence(value.linkedEvidence) !== undefined))
  );
}

function isActionInput(value: unknown): value is JsonObject & { readonly kind: string } {
  if (!isObject(value) || !onlyFields(value, ['kind', 'value'])) {
    return false;
  }

  // SDK Value supplies the semantic validation. Check its outer tag before
  // presenting the untouched JSON, including all nested values, for approval.
  switch (value.kind) {
    case 'null':
      return !Object.hasOwn(value, 'value');
    case 'bool':
      return typeof value.value === 'boolean';
    case 'string':
    case 'int64':
    case 'uint64':
    case 'timestamp':
      return typeof value.value === 'string';
    case 'double':
      return typeof value.value === 'number' && Number.isFinite(value.value);
    case 'list':
      return Array.isArray(value.value);
    case 'map':
      return isObject(value.value);
    default:
      return false;
  }
}

/** The values of one dimension that a target is in: those named, which can be none, or every one. */
export type ScopePart = { readonly dimension: string; readonly values: readonly string[] | 'all' };

function readScopeText(raw: string): unknown {
  try {
    // Go marshals a nil routing slice as null; the SDK address marshaler
    // canonicalizes that same dimensionless scope to [] and sorts dimensions.
    const value: unknown = JSON.parse(raw) ?? [];
    return scanJSON(raw) ? value : undefined;
  } catch {
    return undefined;
  }
}

/** The scope that a type target selects, as the SDK encodes a QueryScope: `any` has no values, and `oneOf` has its list, where an empty one selects nothing. */
function readQueryScope(value: unknown): readonly ScopePart[] | undefined {
  if (!Array.isArray(value)) {
    return undefined;
  }

  const parts = new Map<string, ScopePart>();
  for (const entry of value as unknown[]) {
    if (
      !isObject(entry) ||
      !onlyFields(entry, ['dimension', 'match', 'values']) ||
      !text(entry.dimension) ||
      parts.has(entry.dimension)
    ) {
      return undefined;
    }

    const { dimension, match, values } = entry;
    if (match === 'any' && values === undefined) {
      parts.set(dimension, { dimension, values: 'all' });
    } else if (
      match === 'oneOf' &&
      Array.isArray(values) &&
      values.every((item): item is string => typeof item === 'string')
    ) {
      parts.set(dimension, { dimension, values });
    } else {
      return undefined;
    }
  }

  return [...parts.values()];
}

/** The scope that the host bound to a target: where an object is, or what an action on a type selects. A target that says none has no part, and one whose scope cannot be read is `undefined`. */
export function scopeOfTarget(scope: TargetBinding['Scope']): readonly ScopePart[] | undefined {
  const resource = scope?.['resource-scope'];
  if (resource !== undefined) {
    const value = readScopeText(resource);
    return isScope(value)
      ? value.map((entry) => ({ dimension: entry.dimension, values: [entry.value] }))
      : undefined;
  }

  const query = scope?.['query-scope'];
  return query === undefined ? [] : readQueryScope(readScopeText(query));
}

function matchesDeleteScope(scope: TargetBinding['Scope'], address: Address): boolean {
  if (
    scope === null ||
    !onlyFields(scope, ['authority', 'resource-scope']) ||
    scope.authority !== address.authority
  ) {
    return false;
  }

  const mirrored =
    scope['resource-scope'] === undefined ? undefined : readScopeText(scope['resource-scope']);
  if (!isScope(mirrored) || mirrored.length !== address.scope.length) {
    return false;
  }

  const values = new Map<string, string>();
  for (const { dimension, value } of address.scope) {
    values.set(dimension, value);
  }

  return mirrored.every(({ dimension, value }) => values.get(dimension) === value);
}

function readBatch(
  stage: NativeStage,
  body: JsonObject,
  inputJSON: string,
  target: TargetBinding,
  incarnation: string,
  destructive: boolean,
): NativeDetails | undefined {
  const { route, input, targets } = body;
  const deleting = stage === 'resource-delete';
  if (
    !onlyFields(body, ['route', 'input', 'targets']) ||
    !isObject(route) ||
    !onlyFields(route, ['connection']) ||
    !text(route.connection) ||
    route.connection !== target.Connection ||
    !isActionInput(input) ||
    (deleting && (target.Action !== 'omniview/resource.delete.v1' || input.kind !== 'null')) ||
    !Array.isArray(targets) ||
    targets.length === 0 ||
    targets.length > 50 ||
    !targets.every((candidate): candidate is BatchTarget =>
      isBatchTarget(candidate, deleting, destructive),
    )
  ) {
    return undefined;
  }

  const firstReference = targets[0].reference;
  const first = firstReference.address;
  if (deleting && targets.length === 1) {
    if (
      target.Object !== first.id ||
      incarnation !== firstReference.incarnation ||
      !matchesDeleteScope(target.Scope, first)
    ) {
      return undefined;
    }
  } else if (target.Object !== '' || target.Scope !== null || incarnation !== '') {
    return undefined;
  }

  const identities = new Set<string>();
  for (const {
    reference: { address },
  } of targets) {
    if (
      address.type !== target.ResourceType ||
      address.provider !== first.provider ||
      address.authority !== first.authority
    ) {
      return undefined;
    }

    // Scope order does not distinguish otherwise identical addresses.
    const scope = address.scope.map(({ dimension, value }) => JSON.stringify([dimension, value]));
    const identity = JSON.stringify([address.id, scope.sort()]);
    if (identities.has(identity)) {
      return undefined;
    }

    identities.add(identity);
  }

  return { kind: 'batch', targets, inputJSON };
}

/** The resource a command of a resource's menu names: whose it is and its address key, and nothing else. */
const isCommandResource = (value: unknown): boolean =>
  isObject(value) && onlyFields(value, ['plugin', 'key']) && text(value.plugin) && text(value.key);

function readCommand(
  body: JsonObject,
  inputJSON: string,
  target: TargetBinding,
  verb: unknown,
): NativeDetails | undefined {
  const { point, offer, label, target: context, input } = body;
  if (
    !onlyFields(body, ['point', 'offer', 'label', 'target', 'input']) ||
    !text(point) ||
    offer !== target.Action ||
    !text(label) ||
    !text(verb) ||
    !isObject(context) ||
    !isObject(input) ||
    !onlyFields(context, ['subject', 'scopeKey', 'connection', 'label', 'resource']) ||
    !text(context.subject) ||
    !text(context.scopeKey) ||
    !(context.resource === undefined || isCommandResource(context.resource)) ||
    !optionalText(context.connection) ||
    (context.connection ?? '') !== target.Connection ||
    !optionalText(context.label) ||
    target.Object !== '' ||
    target.Scope !== null
  ) {
    return undefined;
  }

  // Subject and scopeKey bind the operation. They are opaque, not display labels.
  return { kind: 'command', point, label, verb, targetLabel: context.label, inputJSON };
}

export function readNativeDetails(
  stage: NativeStage,
  {
    argumentsJSON: raw,
    incarnation,
    label,
    target,
    effect,
  }: {
    readonly argumentsJSON: string;
    readonly incarnation: string;
    readonly label?: unknown;
    readonly target: TargetBinding;
    readonly effect: string;
  },
): NativeDetails | undefined {
  let body: unknown;
  try {
    body = JSON.parse(raw);
  } catch {
    return undefined;
  }

  if (!isObject(body)) {
    return undefined;
  }

  const inputJSON = scanJSON(raw)?.input;
  if (!inputJSON) {
    return undefined;
  }

  return stage === 'command'
    ? readCommand(body, inputJSON, target, label)
    : readBatch(stage, body, inputJSON, target, incarnation, effect === 'destructive');
}
