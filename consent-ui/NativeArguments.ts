export type NativeStage = 'action-batch' | 'resource-delete' | 'command';

type JsonObject = Readonly<Record<string, unknown>>;

type Address = {
  readonly provider: string;
  readonly authority: string;
  readonly type: string;
  readonly scope: ReadonlyArray<{ readonly dimension: string; readonly value: string }>;
  readonly id: string;
};

type Reference = { readonly address: Address; readonly incarnation?: string };

type DeleteEvidence = {
  readonly propagation?: string;
  readonly finalizers?: readonly string[];
  readonly dependents?: readonly Reference[];
  readonly warnings?: readonly string[];
};

type BatchTarget = {
  readonly reference: Reference;
  readonly expectedRevision?: string;
  readonly evidence?: DeleteEvidence;
};

export type NativeDetails =
  | { readonly kind: 'batch'; readonly targets: readonly BatchTarget[]; readonly inputJSON: string }
  | { readonly kind: 'command'; readonly point: string; readonly label: string; readonly verb: string; readonly targetLabel?: string; readonly inputJSON: string };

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
  return Object.keys(value).every(key => fields.includes(key));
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

function isScopeEntry(value: unknown): value is Address['scope'][number] {
  return isObject(value) && onlyFields(value, ['dimension', 'value'])
    && text(value.dimension) && typeof value.value === 'string';
}

function isIdentityScope(value: unknown): value is Address['scope'] {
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
  return isObject(value) && onlyFields(value, ['provider', 'authority', 'type', 'scope', 'id'])
    && text(value.provider) && text(value.authority) && text(value.type) && text(value.id)
    && isIdentityScope(value.scope);
}

function isReference(value: unknown): value is Reference {
  return isObject(value) && onlyFields(value, ['address', 'incarnation'])
    && isAddress(value.address) && optionalText(value.incarnation);
}

function isEvidence(value: unknown): value is DeleteEvidence {
  return isObject(value) && onlyFields(value, ['propagation', 'finalizers', 'dependents', 'warnings'])
    && optionalText(value.propagation)
    && (value.finalizers === undefined || (Array.isArray(value.finalizers) && value.finalizers.every(text)))
    && (value.dependents === undefined || (Array.isArray(value.dependents) && value.dependents.every(isReference)))
    && (value.warnings === undefined || (Array.isArray(value.warnings) && value.warnings.every(text)));
}

function isBatchTarget(value: unknown, deleting: boolean): value is BatchTarget {
  if (!isObject(value) || !isReference(value.reference)) {
    return false;
  }

  // Bulk actions bind the reference but do not carry mutation revision
  // preconditions. The native delete lane requires both pins.
  return deleting
    ? onlyFields(value, ['reference', 'expectedRevision', 'evidence'])
      && text(value.reference.incarnation) && text(value.expectedRevision)
      && (value.evidence === undefined || isEvidence(value.evidence))
    : onlyFields(value, ['reference']);
}

function isActionInput(value: unknown): value is JsonObject & { readonly kind: string } {
  if (!isObject(value) || !onlyFields(value, ['kind', 'value'])) {
    return false;
  }

  // SDK Value supplies the semantic validation. Check its outer tag before
  // presenting the untouched JSON, including all nested values, for approval.
  switch (value.kind) {
    case 'null': return !Object.hasOwn(value, 'value');
    case 'bool': return typeof value.value === 'boolean';
    case 'string':
    case 'int64':
    case 'uint64':
    case 'timestamp': return typeof value.value === 'string';
    case 'double': return typeof value.value === 'number' && Number.isFinite(value.value);
    case 'list': return Array.isArray(value.value);
    case 'map': return isObject(value.value);
    default: return false;
  }
}

function matchesDeleteScope(scope: TargetBinding['Scope'], address: Address): boolean {
  if (scope === null || !onlyFields(scope, ['authority', 'resource-scope']) || scope.authority !== address.authority) {
    return false;
  }

  const raw = scope['resource-scope'];
  if (typeof raw !== 'string') {
    return false;
  }

  let mirrored: unknown;
  try {
    mirrored = JSON.parse(raw);
  } catch {
    return false;
  }

  // Go marshals a nil routing slice as null; the SDK address marshaler
  // canonicalizes that same dimensionless scope to [] and sorts dimensions.
  if (mirrored === null) {
    return address.scope.length === 0;
  }

  if (!isIdentityScope(mirrored) || mirrored.length !== address.scope.length || !scanJSON(raw)) {
    return false;
  }

  const values = new Map<string, string>();
  for (const { dimension, value } of address.scope) {
    values.set(dimension, value);
  }

  return mirrored.every(({ dimension, value }) => values.get(dimension) === value);
}

function readBatch(stage: NativeStage, body: JsonObject, inputJSON: string, target: TargetBinding, incarnation: string): NativeDetails | undefined {
  const { route, input, targets } = body;
  const deleting = stage === 'resource-delete';
  if (!onlyFields(body, ['route', 'input', 'targets']) || !isObject(route) || !onlyFields(route, ['connection'])
    || !text(route.connection) || route.connection !== target.Connection
    || !isActionInput(input) || (deleting && (target.Action !== 'omniview/resource.delete.v1' || input.kind !== 'null'))
    || !Array.isArray(targets) || targets.length === 0 || targets.length > 50
    || !targets.every((candidate): candidate is BatchTarget => isBatchTarget(candidate, deleting))) {
    return undefined;
  }

  const firstReference = targets[0].reference;
  const first = firstReference.address;
  if (deleting && targets.length === 1) {
    if (target.Object !== first.id || incarnation !== firstReference.incarnation || !matchesDeleteScope(target.Scope, first)) {
      return undefined;
    }
  } else if (target.Object !== '' || target.Scope !== null || incarnation !== '') {
    return undefined;
  }

  const identities = new Set<string>();
  for (const { reference: { address } } of targets) {
    if (address.type !== target.ResourceType || address.provider !== first.provider || address.authority !== first.authority) {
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

function readCommand(body: JsonObject, inputJSON: string, target: TargetBinding, verb: unknown): NativeDetails | undefined {
  const { point, offer, label, target: context, input } = body;
  if (!onlyFields(body, ['point', 'offer', 'label', 'target', 'input']) || !text(point)
    || offer !== target.Action || !text(label) || !text(verb) || !isObject(context) || !isObject(input)
    || !onlyFields(context, ['subject', 'scopeKey', 'connection', 'label'])
    || !text(context.subject) || !text(context.scopeKey)
    || !optionalText(context.connection) || (context.connection ?? '') !== target.Connection
    || !optionalText(context.label) || target.Object !== '' || target.Scope !== null) {
    return undefined;
  }

  // Subject and scopeKey bind the operation. They are opaque, not display labels.
  return { kind: 'command', point, label, verb, targetLabel: context.label, inputJSON };
}

export function readNativeDetails(stage: NativeStage, {
  argumentsJSON: raw, incarnation, label, target,
}: {
  readonly argumentsJSON: string;
  readonly incarnation: string;
  readonly label?: unknown;
  readonly target: TargetBinding;
}): NativeDetails | undefined {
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
    : readBatch(stage, body, inputJSON, target, incarnation);
}
