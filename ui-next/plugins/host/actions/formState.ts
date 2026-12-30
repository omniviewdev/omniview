import type { SchemaFormLive, SchemaFormObject } from '@omniviewdev/kit';
import type { Schema, SchemaProperty, Value } from '@omniviewdev/runtime/ui/v2';
import { pointerOf } from '../../../shell/core/actions/pointer';

/**
 * The answer of the read that fills an action's form (`Descriptor.formState`, `resourcev2.FormState` in the SDK): what stands now in each field the plugin knows.
 * A field or a member it leaves out is not known. The plugin wrote it: it is held to the SDK's limits and to the property's type, and refused whole otherwise.
 */
export type FieldState = {
  readonly current?: string | boolean | undefined;
  readonly minimum?: string | undefined;
  readonly maximum?: string | undefined;
  readonly unit?: string | undefined;
  readonly setBy?: string | undefined;
  /** Why the host shows no value of a chosen object (the host's own form state alone, `Descriptor.accepts`). */
  readonly stands?: keyof typeof STANDS | undefined;
};
export type FormState = Readonly<Record<string, FieldState>>;

/**
 * A line about what the action would hit, beside the fields. The read declares its lines (`outputSchema.properties.facts`: the `required` members, in order, each with a `title`), so that the form has them
 * before the answer and nothing moves when it comes; the answer says each under the same key, under `facts` beside `fields` (a host that does not know the member ignores it).
 */
export type DeclaredFact = { readonly key: string; readonly label: string };
export type Fact = {
  readonly value: string;
  readonly detail?: string | undefined;
  readonly tone?: 'error' | 'warning' | undefined;
};

/** What the host says of a field whose value in the chosen objects it has none to show of. */
const STANDS = { unset: 'Now not set', differs: 'Differs', unknown: 'Not known' } as const;
/** What a field that shows what stands is called while it is empty: nothing is sent for it. */
const LEFT = 'Stays as is';

const MOST_FACTS = 8;
const MOST_VALUE = 64;
const MOST_DETAIL = 253;

const MOST_FIELDS = 256;
const MOST_CURRENT = 4096;
const MOST_UNIT = 32;
const MOST_SET_BY = 253;
/** A unit and a setBy are one printable line, as the SDK takes them: no space but the plain one, none at either end, no angle bracket. */
const LINE = /^(?! )[\p{L}\p{M}\p{N}\p{P}\p{S} ]+(?<! )$/u;
const bytes = (text: string): number => new TextEncoder().encode(text).length;
/** The most characters of a current value that the form's line says. */
const SAID_CURRENT = 80;
/** Characters that draw nothing, turn text around or break a line: a line of plain words holds none. */
const UNPLAIN = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u;

const mapOf = (value: Value | undefined): Readonly<Record<string, Value>> | undefined =>
  value?.kind === 'map' ? value.value : undefined;

/** A number as its text; a whole number where `whole`. */
function numberOf(value: Value, whole: boolean): string | undefined {
  if (value.kind === 'int64' || value.kind === 'uint64') {
    return value.value;
  }

  return !whole && value.kind === 'double' && Number.isFinite(value.value)
    ? String(value.value)
    : undefined;
}

function currentOf(value: Value, type: SchemaProperty['type']): string | boolean | undefined {
  switch (type) {
    case 'boolean':
      return value.kind === 'bool' ? value.value : undefined;
    case 'string':
      return value.kind === 'string' && bytes(value.value) <= MOST_CURRENT
        ? value.value
        : undefined;
    case 'integer':
      return numberOf(value, true);
    case 'number':
      return numberOf(value, false);
    case 'object':
    case 'array':
      return undefined;
  }
}

const lineOf = (value: Value, most: number): string | undefined =>
  value.kind === 'string' &&
  LINE.test(value.value) &&
  !/[<>]/.test(value.value) &&
  bytes(value.value) <= most
    ? value.value
    : undefined;

/** Whole numbers are compared whole: two past a double's reach are still told apart. */
const above = (minimum: string, maximum: string, whole: boolean): boolean =>
  whole ? BigInt(minimum) > BigInt(maximum) : Number(minimum) > Number(maximum);

/** One field's entry, or nothing for one that the property cannot show. */
function fieldOf(
  entry: Value,
  type: SchemaProperty['type'],
  host: boolean,
): FieldState | undefined {
  const members = mapOf(entry);
  if (members === undefined) {
    return undefined;
  }

  const numeric = type === 'integer' || type === 'number';
  const read: { -readonly [Key in keyof FieldState]: FieldState[Key] } = {};
  for (const [member, value] of Object.entries(members)) {
    let taken: string | boolean | undefined;
    switch (member) {
      case 'current':
        taken = read.current = currentOf(value, type);
        break;
      case 'minimum':
      case 'maximum':
        taken = read[member] = numeric ? numberOf(value, type === 'integer') : undefined;
        break;
      case 'unit':
        taken = read.unit = lineOf(value, MOST_UNIT);
        break;
      case 'setBy':
        taken = read.setBy = lineOf(value, MOST_SET_BY);
        break;
      case 'stands':
        if (!host) {
          continue;
        }

        taken = read.stands =
          value.kind === 'string' && Object.hasOwn(STANDS, value.value)
            ? (value.value as keyof typeof STANDS)
            : undefined;
        break;
      // A member of a later SDK says nothing here.
      default:
        continue;
    }

    if (taken === undefined) {
      return undefined;
    }
  }

  return read.minimum !== undefined &&
    read.maximum !== undefined &&
    above(read.minimum, read.maximum, type === 'integer')
    ? undefined
    : read;
}

/** The read's result against the action's parameters; nothing for a result that is not form state. A field the schema does not declare is left out. `host`: the host read it from the chosen objects. */
export function parseFormState(result: Value, schema: Schema, host = false): FormState | undefined {
  const fields = mapOf(mapOf(result)?.fields);
  if (fields === undefined || Object.keys(fields).length > MOST_FIELDS) {
    return undefined;
  }

  const properties = schema.properties ?? {};
  const state: Array<[string, FieldState]> = [];
  for (const [name, entry] of Object.entries(fields)) {
    const property = Object.hasOwn(properties, name) ? properties[name] : undefined;
    if (property === undefined) {
      continue;
    }

    const field = fieldOf(entry, property.type, host);
    if (field === undefined) {
      return undefined;
    }

    state.push([name, field]);
  }

  return Object.fromEntries(state);
}

/** The lines a form-state read declares; none for one that declares none. */
export function declaredFacts(output: Schema | undefined): readonly DeclaredFact[] {
  const facts = output?.properties?.facts;
  if (facts?.type !== 'object') {
    return [];
  }

  const rows: DeclaredFact[] = [];
  for (const key of (facts.required ?? []).slice(0, MOST_FACTS)) {
    const label =
      facts.properties !== undefined && Object.hasOwn(facts.properties, key)
        ? facts.properties[key]?.title
        : undefined;
    if (label !== undefined) {
      rows.push({ key, label });
    }
  }

  return rows;
}

/** What the answer says of the declared lines. A line it leaves out, or says in more than a line of plain words, is not known. */
export function parseFormFacts(
  result: Value,
  declared: readonly DeclaredFact[],
): Readonly<Record<string, Fact>> {
  const facts = mapOf(mapOf(result)?.facts);
  const read: Array<[string, Fact]> = [];
  for (const { key } of declared) {
    const members =
      facts !== undefined && Object.hasOwn(facts, key) ? mapOf(facts[key]) : undefined;
    const value = members?.value === undefined ? undefined : lineOf(members.value, MOST_VALUE);
    if (members === undefined || value === undefined) {
      continue;
    }

    const detail = members.detail === undefined ? undefined : lineOf(members.detail, MOST_DETAIL);
    const tone =
      members.tone?.kind === 'string' &&
      (members.tone.value === 'error' || members.tone.value === 'warning')
        ? members.tone.value
        : undefined;
    read.push([key, { value, detail, tone }]);
  }

  return Object.fromEntries(read);
}

/** A bound or a start as the form's steppers take it, where a JavaScript number holds it exactly. */
const safe = (text: string | undefined): number | undefined => {
  const value = text === undefined ? Number.NaN : Number(text);
  return Number.isSafeInteger(value) ? value : undefined;
};

function statusOf(
  { current, minimum, maximum, unit, setBy, stands }: FieldState,
  old: boolean,
): string | undefined {
  const parts: string[] = stands === undefined ? [] : [STANDS[stands]];
  if (current !== undefined) {
    let said =
      typeof current === 'boolean'
        ? current
          ? 'on'
          : 'off'
        : current.replace(new RegExp(UNPLAIN, 'gu'), ' ');
    said = said.length > SAID_CURRENT ? `${said.slice(0, SAID_CURRENT)}…` : said;
    const value = `${said === '' ? 'empty' : said}${unit === undefined ? '' : ` ${unit}`}`;
    parts.push(old ? `${value} when read` : `Now ${value}`);
  }

  if (minimum !== undefined || maximum !== undefined) {
    const range =
      minimum === undefined
        ? `at most ${String(maximum)}`
        : maximum === undefined
          ? `at least ${minimum}`
          : `${minimum} to ${maximum}`;
    parts.push(current === undefined && unit !== undefined ? `${range} ${unit}` : range);
  }

  if (setBy !== undefined) {
    parts.push(`Set by ${setBy}`);
  }

  return parts.length === 0 ? undefined : parts.join(' · ');
}

/** The line of a field whose number stands outside the bounds: that it does, and who keeps them, after what stands where that is no mark of its own (`marked`). What will follow is not known here, and not said. */
function outsideOf(
  { current, minimum, maximum, unit, setBy }: FieldState,
  old: boolean,
  marked: boolean,
): string | undefined {
  if (minimum === undefined && maximum === undefined) {
    return undefined;
  }

  // Where one bound is known, a number is outside it on one side only.
  const range =
    minimum === undefined
      ? `Above ${String(maximum)}`
      : maximum === undefined
        ? `Below ${minimum}`
        : `Outside ${minimum} to ${maximum}`;
  const outside = setBy === undefined ? range : `${range}, set by ${setBy}`;
  const stands = marked ? undefined : statusOf({ current, unit }, old);
  return stands === undefined ? outside : `${stands} · ${outside}`;
}

/** What the form says of each field, by JSON Pointer. `old`: the object changed before the answer arrived, so nothing of it is called current. */
export function liveOf(state: FormState, old: boolean): Readonly<Record<string, SchemaFormLive>> {
  return Object.fromEntries(
    Object.entries(state).map(([name, field]) => {
      // The number that stands, where it is current: the form's slider marks it.
      const start =
        !old && typeof field.current === 'string' && safe(field.current) !== undefined
          ? field.current
          : undefined;
      return [
        pointerOf([name]),
        {
          status: statusOf(field, old),
          outside: outsideOf(field, old, start !== undefined),
          note: field.setBy === undefined ? undefined : `Set by ${field.setBy}`,
          minimum: safe(field.minimum),
          maximum: safe(field.maximum),
          start,
        },
      ];
    }),
  );
}

/** The parameters that show what stands in the chosen objects. Each may be left alone: the SDK refuses a required one that names a path. */
const leftable = (schema: Schema): readonly string[] =>
  Object.entries(schema.properties ?? {})
    .filter(([, property]) => property.path !== undefined)
    .map(([name]) => name);

/** What an empty field is called, by JSON Pointer, beside what the form says of each field. */
export function liveLeft(
  schema: Schema,
  live: Readonly<Record<string, SchemaFormLive>> | undefined,
): Readonly<Record<string, SchemaFormLive>> | undefined {
  const names = leftable(schema);
  if (names.length === 0) {
    return live;
  }

  return {
    ...live,
    ...Object.fromEntries(
      names.map((name) => [pointerOf([name]), { ...live?.[pointerOf([name])], unset: LEFT }]),
    ),
  };
}

/**
 * The draft without the fields the person left alone: one that shows what stands is sent only once they changed it (`touched`, also back to what stood) and it is
 * not empty, so that no run writes back a value nobody chose, which may no longer stand by then.
 */
export function chosenOnly(
  draft: SchemaFormObject,
  schema: Schema,
  touched: ReadonlySet<string>,
): SchemaFormObject {
  const left = new Set(leftable(schema).filter((name) => draft[name] === '' || !touched.has(name)));
  return left.size === 0
    ? draft
    : Object.fromEntries(Object.entries(draft).filter(([name]) => !left.has(name)));
}

/** The fields that `next` changes to something other than what the host put there (`fill`): the person did. */
export function touchedBy(
  draft: SchemaFormObject,
  next: SchemaFormObject,
  fill: Readonly<Record<string, string | boolean>> | undefined,
): readonly string[] {
  return [...new Set([...Object.keys(draft), ...Object.keys(next)])].filter((name) => {
    const value = next[name];
    const stood = fill?.[pointerOf([name])];
    return (
      value !== draft[name] &&
      !(typeof value !== 'object' && value !== undefined && String(value) === String(stood))
    );
  });
}

/** Whether a field may start with `current`: not with one its own property would refuse, which would hold the form back for what nobody typed. */
function fits(current: string | boolean, property: SchemaProperty): boolean {
  switch (property.type) {
    case 'string':
      return (
        typeof current === 'string' &&
        (property.enum === undefined || property.enum.includes(current)) &&
        [...current].length >= Number(property.minLength ?? 0)
      );
    case 'integer':
    case 'number':
      return (
        (property.minimum === undefined ||
          !above(property.minimum, current as string, property.type === 'integer')) &&
        (property.maximum === undefined ||
          !above(current as string, property.maximum, property.type === 'integer'))
      );
    case 'boolean':
    case 'object':
    case 'array':
      return true;
  }
}

/**
 * The values that stand in the fields: a required field starts with what stands, and so does one that shows what stands in the chosen objects, which is not
 * sent while it is left alone (`chosenOnly`). Any other optional field stays empty, so that nothing is sent that nobody chose.
 */
export function fillOf(
  state: FormState,
  schema: Schema,
): Readonly<Record<string, string | boolean>> {
  const fill: Array<[string, string | boolean]> = [];
  for (const name of [...(schema.required ?? []), ...leftable(schema)]) {
    const current = Object.hasOwn(state, name) ? state[name]?.current : undefined;
    const property = schema.properties?.[name];
    if (current === undefined || property === undefined || !fits(current, property)) {
      continue;
    }

    fill.push([pointerOf([name]), current]);
  }

  return Object.fromEntries(fill);
}
