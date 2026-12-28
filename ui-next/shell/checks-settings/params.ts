import type { SchemaFormObject, SchemaFormValue } from '@omniviewdev/kit';
import type { Schema, SchemaProperty, Value } from '@omniviewdev/runtime/ui/v2';
import { readParameters } from '../../plugins/host/actions/parameters';
import { pointerOf } from '../../plugins/host/actions/pointer';

// The parameters of a check between the host and the form of an action's input, which these are typed like: the form holds a number as the text that was typed.

/** A bound as the reader of an input takes one, its decimal text: the host answers it as a JSON number. */
function bounded(property: SchemaProperty): SchemaProperty {
  switch (property.type) {
    case 'integer':
    case 'number':
      return {
        ...property,
        minimum: property.minimum === undefined ? undefined : String(property.minimum),
        maximum: property.maximum === undefined ? undefined : String(property.maximum),
      };
    case 'object':
      return property.properties === undefined
        ? property
        : { ...property, properties: propertiesOf(property.properties) };
    case 'array':
      return property.items === undefined
        ? property
        : { ...property, items: bounded(property.items) };
    case 'string':
    case 'boolean':
      return property;
  }
}

const propertiesOf = (
  properties: Readonly<Record<string, SchemaProperty>>,
): Record<string, SchemaProperty> =>
  Object.fromEntries(Object.entries(properties).map(([name, one]) => [name, bounded(one)]));

/** The schema of a check's parameters as the form and its reader take one. */
export function paramsSchema(answered: Schema): Schema {
  return { ...answered, properties: propertiesOf(answered.properties ?? {}) };
}

/** What a value must be where its type or its bounds say more than the field does. */
function limitsOf(property: SchemaProperty | undefined): string | undefined {
  if (property?.type === 'integer' || property?.type === 'number') {
    const kind = property.type === 'integer' ? 'A whole number' : 'A number';
    const { minimum, maximum } = property;
    if (minimum !== undefined) {
      return maximum === undefined
        ? `${kind}, at least ${minimum}.`
        : `${kind} from ${minimum} to ${maximum}.`;
    }

    return maximum === undefined ? undefined : `${kind}, at most ${maximum}.`;
  }

  return property?.type === 'string' && property.minLength !== undefined
    ? `Text of at least ${property.minLength} characters.`
    : undefined;
}

/** The schema as the form says it: each value with its limits and the default the check declares. */
export function describedParams(
  schema: Schema,
  defaults: Readonly<Record<string, unknown>>,
): Schema {
  return {
    ...schema,
    properties: Object.fromEntries(
      Object.entries(schema.properties ?? {}).map(([name, property]) => {
        const fallback = Object.hasOwn(defaults, name) ? defaults[name] : undefined;
        const said = [
          property.description,
          limitsOf(property),
          fallback === undefined
            ? undefined
            : `Default: ${typeof fallback === 'string' ? fallback : JSON.stringify(fallback)}.`,
        ]
          .filter(Boolean)
          .join(' ');
        return [name, said === '' ? property : { ...property, description: said }];
      }),
    ),
  };
}

function draftOf(property: SchemaProperty | undefined, value: unknown): SchemaFormValue {
  if (typeof value === 'number' && (property?.type === 'integer' || property?.type === 'number')) {
    return String(value);
  }

  if (Array.isArray(value)) {
    const items = property?.type === 'array' ? property.items : undefined;
    return value.map((one) => draftOf(items, one));
  }

  if (typeof value === 'object' && value !== null) {
    const properties = property?.type === 'object' ? property.properties : undefined;
    return Object.fromEntries(
      Object.entries(value).map(([name, one]) => [name, draftOf(properties?.[name], one)]),
    );
  }

  return value as SchemaFormValue;
}

export function draftParams(
  schema: Schema,
  params: Readonly<Record<string, unknown>>,
): SchemaFormObject {
  return Object.fromEntries(
    Object.entries(params).map(([name, value]) => [
      name,
      draftOf(schema.properties?.[name], value),
    ]),
  );
}

/** The plain JSON value of what the form read, or nothing where a whole number is too large to be one. */
function plain(value: Value): { readonly json: unknown } | undefined {
  if (value.kind === 'null') {
    return { json: null };
  }

  if (value.kind === 'int64' || value.kind === 'uint64') {
    const number = Number(value.value);
    return Number.isSafeInteger(number) ? { json: number } : undefined;
  }

  if (value.kind !== 'list' && value.kind !== 'map') {
    return { json: value.value };
  }

  const members = Object.entries(value.value).map(([name, one]) => [name, plain(one)] as const);
  if (members.some(([, one]) => one === undefined)) {
    return undefined;
  }

  return {
    json:
      value.kind === 'list'
        ? members.map(([, one]) => one?.json)
        : Object.fromEntries(members.map(([name, one]) => [name, one?.json])),
  };
}

/** One text for one JSON value, whatever the order of its members. */
const canonical = (value: unknown): string =>
  JSON.stringify(value, (_, one: unknown) =>
    typeof one === 'object' && one !== null && !Array.isArray(one)
      ? Object.fromEntries(Object.entries(one).sort(([a], [b]) => (a < b ? -1 : 1)))
      : one,
  );

export type ChosenParams =
  | { readonly params: Readonly<Record<string, unknown>> }
  | { readonly errors: Readonly<Record<string, string>> };

/** The values of the form that are not the check's own defaults, which is what a person sets; or what stands in the way, by JSON Pointer. */
export function chosenParams(
  schema: Schema,
  draft: SchemaFormObject,
  defaults: Readonly<Record<string, unknown>>,
): ChosenParams {
  const read = readParameters(schema, draft);
  if ('issues' in read) {
    return {
      errors: Object.fromEntries(
        read.issues.map((issue) => {
          const limits = limitsOf(schema.properties?.[String(issue.path[0])]);
          return [
            pointerOf(issue.path),
            limits === undefined || issue.path.length > 1
              ? 'This value was not accepted.'
              : `This value was not accepted. ${limits}`,
          ];
        }),
      ),
    };
  }

  const all = plain(read.input);
  if (all === undefined) {
    return { errors: { [pointerOf([])]: 'A whole number is too large.' } };
  }

  return {
    params: Object.fromEntries(
      Object.entries(all.json as Record<string, unknown>).filter(
        ([name, value]) => canonical(value) !== canonical(defaults[name]),
      ),
    ),
  };
}
