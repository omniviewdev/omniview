import { addressKey, orderedScope } from './addressKey';
import type { AccessRoute, ResourceAddress, ResourceReference, ScopeEntry } from './reference';

// One way to name "the thing" a person points at. The resource and connection arms project the SDK's `resourcev2.Subject` (`pkg/resource/v2/domain.go`): a resource, reached through one route, and optionally one part of it, or the connection the route selects and
// no resource. Two subjects are the same when `subjectKey` says so, which is graph G9's `addressKey` of the resource plus what narrows it; a label is display text and never finds anything.
//
// This file is not exported from a public entry: host code imports it by its source path. A plugin contract will publish it with `ctx.page.describe`.
//
// The limits here are Go's, so that the runtime refuses what Go refuses and nothing else. The record a window holds is bounded much tighter (`PAGE_CONTEXT_LIMITS`, which the store and the deriver apply where a subject enters them); this file does not narrow the wire rule.

/** The SDK's `resourcev2.Part`: one part of a resource that has no address of its own. Each text is not empty, valid UTF-8 and at most 256 bytes (`MaxPartTextBytes`). */
export type PartV1 = { readonly kind: string; readonly name: string };

/** The resource and connection arms project Go `resourcev2.Subject`; `label` is display text, at most 120 UTF-16 units (`boundedLabel`). The type arm names a kind of resource, `type:<provider>/<type>`, and has no Go form. */
export type SubjectV1 =
  | {
      readonly kind: 'resource';
      readonly route: AccessRoute;
      readonly reference: ResourceReference;
      readonly part?: PartV1;
      readonly label?: string;
    }
  | { readonly kind: 'connection'; readonly route: AccessRoute; readonly label?: string }
  | {
      readonly kind: 'type';
      readonly route: AccessRoute;
      readonly plugin: string;
      readonly provider: string;
      readonly type: string;
      readonly label?: string;
    };

/** The most bytes of a part's kind or name: the Go `resourcev2.MaxPartTextBytes`. */
const MAX_PART_TEXT_BYTES = 256;

/** The most bytes of the text of an address (provider, authority, type, the scope's dimensions and values, and ID), in UTF-8: the Go `resourcev2.MaxMessageBytes`. */
const MAX_ADDRESS_BYTES = 32 * 1024 * 1024;

/** The most entries of an address's scope: Go's `maxDomainFields`. */
const MAX_SCOPE_ENTRIES = 1_048_576;

/** The most UTF-16 units of a label. */
const MAX_LABEL_UNITS = 120;

const LONE_SURROGATE = /[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/;

/** The bytes of text as UTF-8. A lone surrogate has no UTF-8 form and counts three, as its replacement does. */
function utf8Length(text: string): number {
  let bytes = 0;
  for (let at = 0; at < text.length; at += 1) {
    const unit = text.charCodeAt(at);
    if (unit < 0x80) {
      bytes += 1;
    } else if (unit < 0x800) {
      bytes += 2;
    } else if (
      unit >= 0xd800 &&
      unit <= 0xdbff &&
      text.charCodeAt(at + 1) >= 0xdc00 &&
      text.charCodeAt(at + 1) <= 0xdfff
    ) {
      // A pair: four bytes for both units.
      bytes += 4;
      at += 1;
    } else {
      bytes += 3;
    }
  }

  return bytes;
}

/** The SDK's rule for a token (a connection, an incarnation): not empty and valid UTF-8. */
function isToken(text: unknown): text is string {
  return typeof text === 'string' && text.length > 0 && !LONE_SURROGATE.test(text);
}

/** The SDK's rule of `ValidateSubject` for one text of a part: not empty, valid UTF-8, at most 256 bytes. Text of more units than the bound cannot fit in it, so it is not measured. */
function isPartText(text: unknown): text is string {
  return (
    isToken(text) && text.length <= MAX_PART_TEXT_BYTES && utf8Length(text) <= MAX_PART_TEXT_BYTES
  );
}

/** `used` bytes and those of `text`, or more than the ceiling when it is over. A text of more units than the bytes left has more bytes than that, so it is not measured. */
function charged(used: number, text: string): number {
  return text.length > MAX_ADDRESS_BYTES - used ? MAX_ADDRESS_BYTES + 1 : used + utf8Length(text);
}

/** Whether an address is within Go's two ceilings. Checked before its scope is sorted or its key written. */
function isWithinLimits(address: ResourceAddress): boolean {
  const { scope } = address;
  if (scope.length > MAX_SCOPE_ENTRIES) {
    return false;
  }

  let used = charged(
    charged(charged(charged(0, address.provider), address.authority), address.type),
    address.id,
  );
  for (let at = 0; at < scope.length && used <= MAX_ADDRESS_BYTES; at += 1) {
    used = charged(charged(used, scope[at].dimension), scope[at].value);
  }

  return used <= MAX_ADDRESS_BYTES;
}

/** Whether a subject of any arm holds a member that belongs to another arm, which a projection would otherwise drop and so widen what the subject names. A member that is undefined is absent, as a spread of an optional member leaves it. */
function holdsAny(subject: object, keys: readonly string[]): boolean {
  // A structurally typed input (a spread, a parse, a plugin's object) can hold what the type forbids: the type says what is written, this looks at what is there.
  const members = subject as Readonly<Record<string, unknown>>;
  return keys.some((key) => members[key] !== undefined);
}

const TYPE_MEMBERS = ['plugin', 'provider', 'type'] as const;

/**
 * The key of a subject: the same text for the same subject whatever its label, and `undefined` for a subject the SDK's `ValidateSubject` refuses (a connection that is empty, an address Go refuses, an incarnation that is empty, a part that is empty or over the bound), a
 * subject that holds a member of another arm (a connection with a reference, a resource with a type's members) or an arm that is not one. A resource is `[kind, connection, addressKey, incarnation, part kind, part name]`, a connection `[kind, connection]`, a type
 * `[kind, connection, plugin, provider, type]`. The address is written by the runtime's `addressKey`: there is no second address format.
 */
export function subjectKey(subject: SubjectV1): string | undefined {
  const { connection } = subject.route;
  if (!isToken(connection)) {
    return undefined;
  }

  switch (subject.kind) {
    case 'connection':
      return holdsAny(subject, ['reference', 'part', ...TYPE_MEMBERS])
        ? undefined
        : JSON.stringify([subject.kind, connection]);
    case 'type': {
      const { plugin, provider, type } = subject;
      return holdsAny(subject, ['reference', 'part']) ||
        !isToken(plugin) ||
        !isToken(provider) ||
        !isToken(type)
        ? undefined
        : JSON.stringify([subject.kind, connection, plugin, provider, type]);
    }
    case 'resource': {
      const { reference, part } = subject;
      if (
        typeof reference !== 'object' ||
        reference === null ||
        holdsAny(subject, TYPE_MEMBERS) ||
        !isWithinLimits(reference.address)
      ) {
        return undefined;
      }

      const address = addressKey(reference.address);
      const { incarnation } = reference;
      if (
        address === undefined ||
        (incarnation !== undefined && !isToken(incarnation)) ||
        (part !== undefined && (!isPartText(part.kind) || !isPartText(part.name)))
      ) {
        return undefined;
      }

      return JSON.stringify([
        subject.kind,
        connection,
        address,
        incarnation ?? '',
        part?.kind ?? '',
        part?.name ?? '',
      ]);
    }
    default:
      return undefined;
  }
}

/** Whether two subjects name the same thing: the same object, or the same `subjectKey`. Two absent subjects are the same; a subject with no key is the same as itself and as nothing else. */
export function sameSubject(a: SubjectV1 | undefined, b: SubjectV1 | undefined): boolean {
  if (a === b) {
    return true;
  }

  if (a === undefined || b === undefined) {
    return false;
  }

  const key = subjectKey(a);
  return key !== undefined && key === subjectKey(b);
}

const absent = (value: unknown): boolean => value === undefined || value === null;

/**
 * The own data members `keys` of an object, in that order, read once: `undefined` for what is not an object, or has an accessor for one of them, or has one of them only by inheritance. A member it does not have is `undefined` in the answer. No getter runs and
 * nothing is read twice, so a value that changes when it is read cannot show two faces.
 */
export function dataOf(value: unknown, keys: readonly string[]): unknown[] | undefined {
  try {
    if (typeof value !== 'object' || value === null || Array.isArray(value)) {
      return undefined;
    }

    const members: unknown[] = [];
    for (const key of keys) {
      const descriptor = Object.getOwnPropertyDescriptor(value, key);
      if (descriptor === undefined) {
        if (key in value) {
          return undefined;
        }

        members.push(undefined);
      } else if ('value' in descriptor) {
        members.push(descriptor.value);
      } else {
        return undefined;
      }
    }

    return members;
  } catch {
    // An object whose own traps throw (a Proxy), or one that was revoked, is not data.
    return undefined;
  }
}

/**
 * The length of an array, read as the own data it is, once: `undefined` for what is not an array, an array whose `length` is an accessor, and a length that is not a whole number of an array's range (a Proxy can say -1 or 1.5, and must not read as an
 * empty array). Never throws.
 */
export function lengthOf(list: unknown): number | undefined {
  try {
    if (!Array.isArray(list)) {
      return undefined;
    }

    const descriptor = Object.getOwnPropertyDescriptor(list, 'length');
    const length: unknown =
      descriptor !== undefined && 'value' in descriptor ? descriptor.value : undefined;
    return typeof length === 'number' &&
      Number.isSafeInteger(length) &&
      length >= 0 &&
      length <= 0xffff_ffff
      ? length
      : undefined;
  } catch {
    return undefined;
  }
}

/**
 * The address of its JSON, within Go's ceilings and within `maxUnits` UTF-16 units of text (the caller's own budget), or `undefined`. The scope's length is read once, as data, and a scope that cannot fit the budget is refused before an entry is read (each entry
 * holds at least a unit); entries are then copied as they are admitted and the budget is charged for each, so what is over it is never copied past the entry that goes over. An iterator, a sparse hole or an accessor is not trusted.
 */
function addressOfJSON(
  value: unknown,
  maxUnits = Number.MAX_SAFE_INTEGER,
): ResourceAddress | undefined {
  const members = dataOf(value, ['provider', 'authority', 'type', 'scope', 'id']);
  if (members === undefined) {
    return undefined;
  }

  const [provider, authority, type, scope, id] = members;
  const length = lengthOf(scope);
  if (
    typeof provider !== 'string' ||
    typeof authority !== 'string' ||
    typeof type !== 'string' ||
    typeof id !== 'string' ||
    length === undefined ||
    length > MAX_SCOPE_ENTRIES
  ) {
    return undefined;
  }

  let units = provider.length + authority.length + type.length + id.length;
  if (units > maxUnits || length > maxUnits - units) {
    return undefined;
  }

  let used = charged(charged(charged(charged(0, provider), authority), type), id);
  const entries: ScopeEntry[] = [];
  for (let at = 0; at < length && used <= MAX_ADDRESS_BYTES; at += 1) {
    let held: PropertyDescriptor | undefined;
    try {
      held = Object.getOwnPropertyDescriptor(scope, at);
    } catch {
      return undefined;
    }

    const entry =
      held !== undefined && 'value' in held
        ? dataOf(held.value, ['dimension', 'value'])
        : undefined;
    if (entry === undefined || typeof entry[0] !== 'string' || typeof entry[1] !== 'string') {
      return undefined;
    }

    units += entry[0].length + entry[1].length;
    if (units > maxUnits) {
      return undefined;
    }

    used = charged(charged(used, entry[0]), entry[1]);
    entries.push({ dimension: entry[0], value: entry[1] });
  }

  return used > MAX_ADDRESS_BYTES ? undefined : { provider, authority, type, scope: entries, id };
}

function decode(value: unknown): SubjectV1 | undefined {
  const members = dataOf(value, [
    'route',
    'reference',
    'part',
    'kind',
    'plugin',
    'provider',
    'type',
  ]);
  if (members === undefined) {
    return undefined;
  }

  const [routeValue, reference, part, tag, ...typeMembers] = members;
  const route = dataOf(routeValue, ['connection']);
  if (route === undefined || typeof route[0] !== 'string' || !typeMembers.every(absent)) {
    return undefined;
  }

  // The tag, when there is one, must say what the members say: a type subject has a route and no reference, as a connection does, and is not one.
  const hasReference = !absent(reference);
  if (!absent(tag) && tag !== (hasReference ? 'resource' : 'connection')) {
    return undefined;
  }

  const connection = { connection: route[0] };
  if (!hasReference) {
    return absent(part) ? checked({ kind: 'connection', route: connection }) : undefined;
  }

  const held = dataOf(reference, ['address', 'incarnation']);
  const address = addressOfJSON(held?.[0]);
  const incarnation = held?.[1];
  if (address === undefined || (!absent(incarnation) && typeof incarnation !== 'string')) {
    return undefined;
  }

  let narrowed: PartV1 | undefined;
  if (!absent(part)) {
    const named = dataOf(part, ['kind', 'name']);
    if (named === undefined || typeof named[0] !== 'string' || typeof named[1] !== 'string') {
      return undefined;
    }

    narrowed = { kind: named[0], name: named[1] };
  }

  return checked({
    kind: 'resource',
    route: connection,
    reference: { address, ...(typeof incarnation === 'string' ? { incarnation } : {}) },
    ...(narrowed ? { part: narrowed } : {}),
  });
}

/**
 * The subject of the JSON of `resourcev2.Subject`: what the graph hub sends for a resource, a signals subject and a finding's subject. A null member is an absent one, as the hub leaves it out; the hub's own members (`pluginID`, `addressKey`) are not read. A reference
 * makes a resource subject and none a connection subject; a tag (`kind`) that says otherwise, and the members of a type subject, are refused, so that a type is never read as the connection it names a route of. The result holds none of the object it was given.
 *
 * It reads own data members only, once each, and never runs a getter or an iterator: an inherited member, an accessor, a sparse or hooked array and a scope past Go's ceilings (1,048,576 entries, 32 MiB of address text) are refused before anything is copied past the
 * ceiling, and the function does not throw. It is `undefined` for what is not that JSON, and for what `ValidateSubject` refuses: an empty incarnation, a part with no reference, a part text that is empty, not valid text or over 256 bytes, an empty connection, an
 * address Go refuses. This is the one decoder of a hub subject.
 */
export function subjectFromJSON(value: unknown): SubjectV1 | undefined {
  try {
    return decode(value);
  } catch {
    // An object whose own traps throw (a Proxy) is not data.
    return undefined;
  }
}

function checked(subject: SubjectV1): SubjectV1 | undefined {
  return subjectKey(subject) === undefined ? undefined : subject;
}

/** What Go's `encoding/json` writes besides the quote, the backslash and the control characters, and `JSON.stringify` does not: `<`, `>`, `&`, U+2028 and U+2029 as `\u` escapes. */
const GO_ESCAPED = /[<>&\u2028\u2029]/g;

/**
 * The JSON text Go writes for a subject, byte for byte (`json.Marshal` of `resourcev2.Subject`): its members in Go's order, its scope in the order of the bytes of its dimensions, `<`, `>`, `&`, U+2028 and U+2029 escaped, and no label. It is `undefined` for a subject
 * that has no key: one Go refuses, one that holds a member of another arm, and a type, which has no Go form. The scope given is not changed.
 */
export function subjectToJSON(
  subject: Extract<SubjectV1, { kind: 'resource' | 'connection' }>,
): string | undefined {
  if (
    (subject.kind !== 'resource' && subject.kind !== 'connection') ||
    subjectKey(subject) === undefined
  ) {
    return undefined;
  }

  const route = { connection: subject.route.connection };
  let written: string;
  if (subject.kind === 'connection') {
    written = JSON.stringify({ route });
  } else {
    const { address, incarnation } = subject.reference;
    const scope = (orderedScope(address.scope) ?? address.scope).map(({ dimension, value }) => ({
      dimension,
      value,
    }));
    written = JSON.stringify({
      route,
      reference: {
        address: {
          provider: address.provider,
          authority: address.authority,
          type: address.type,
          scope,
          id: address.id,
        },
        ...(incarnation === undefined ? {} : { incarnation }),
      },
      ...(subject.part ? { part: { kind: subject.part.kind, name: subject.part.name } } : {}),
    });
  }

  return written.replace(
    GO_ESCAPED,
    (char) => `\\u${char.charCodeAt(0).toString(16).padStart(4, '0')}`,
  );
}

/** A label as the record holds it: `undefined` for text that is not text or is empty, else at most 120 UTF-16 units, cut before the lead of a surrogate pair rather than through it. */
export function boundedLabel(text: unknown): string | undefined {
  if (typeof text !== 'string' || text === '') {
    return undefined;
  }

  if (text.length <= MAX_LABEL_UNITS) {
    return text;
  }

  const last = text.charCodeAt(MAX_LABEL_UNITS - 1);
  return text.slice(0, last >= 0xd800 && last <= 0xdbff ? MAX_LABEL_UNITS - 1 : MAX_LABEL_UNITS);
}

/** The subjects `admitSubject` made. They are frozen copies, so an admitted subject is admitted again as the same object, at no cost. */
const ADMITTED = new WeakSet<object>();

function freezeSubject<T extends SubjectV1>(subject: T): T {
  Object.freeze(subject.route);
  if (subject.kind === 'resource') {
    const { address } = subject.reference;
    address.scope.forEach((entry) => Object.freeze(entry));
    Object.freeze(address.scope);
    Object.freeze(address);
    Object.freeze(subject.reference);
    if (subject.part) {
      Object.freeze(subject.part);
    }
  }

  ADMITTED.add(subject);
  return Object.freeze(subject);
}

/**
 * The UTF-16 units of every text a subject holds, counted up to `limit` and a little past it. A unit is at least one byte of UTF-8, so a subject of more units than a number of bytes cannot fit in that many bytes, and nothing past the limit is
 * added.
 */
function textUnits(subject: SubjectV1, limit: number): number {
  let units = subject.route.connection.length + (subject.label?.length ?? 0);
  if (subject.kind === 'type') {
    return units + subject.plugin.length + subject.provider.length + subject.type.length;
  }

  if (subject.kind === 'resource') {
    const { address, incarnation } = subject.reference;
    units +=
      address.provider.length +
      address.authority.length +
      address.type.length +
      address.id.length +
      (incarnation?.length ?? 0) +
      (subject.part ? subject.part.kind.length + subject.part.name.length : 0);
    for (let at = 0; at < address.scope.length && units <= limit; at += 1) {
      units += (address.scope[at]?.dimension.length ?? 0) + (address.scope[at]?.value.length ?? 0);
    }
  }

  return units;
}

function admit(value: unknown, maxUnits: number): SubjectV1 | undefined {
  const members = dataOf(value, [
    'kind',
    'route',
    'reference',
    'part',
    'plugin',
    'provider',
    'type',
    'label',
  ]);
  if (members === undefined) {
    return undefined;
  }

  const [kind, routeValue, reference, part, plugin, provider, type, label] = members;
  const route = dataOf(routeValue, ['connection']);
  if (route === undefined || !isToken(route[0]) || (!absent(label) && typeof label !== 'string')) {
    return undefined;
  }

  const connection = { connection: route[0] };
  const named = typeof label === 'string' ? boundedLabel(label) : undefined;
  const labelled = named === undefined ? {} : { label: named };
  // A subject is of one arm. A member that belongs to another arm is a subject that says two things, and is refused, not narrowed to one of them.
  if (kind === 'connection') {
    return [reference, part, plugin, provider, type].every(absent)
      ? freezeSubject({ kind, route: connection, ...labelled })
      : undefined;
  }

  if (kind === 'type') {
    if (
      !absent(reference) ||
      !absent(part) ||
      !isToken(plugin) ||
      !isToken(provider) ||
      !isToken(type)
    ) {
      return undefined;
    }

    return freezeSubject({ kind, route: connection, plugin, provider, type, ...labelled });
  }

  if (kind !== 'resource' || ![plugin, provider, type].every(absent)) {
    return undefined;
  }

  const held = dataOf(reference, ['address', 'incarnation']);
  const address = addressOfJSON(held?.[0], maxUnits);
  const incarnation = held?.[1];
  if (address === undefined || (!absent(incarnation) && typeof incarnation !== 'string')) {
    return undefined;
  }

  let narrowed: PartV1 | undefined;
  if (!absent(part)) {
    const text = dataOf(part, ['kind', 'name']);
    if (text === undefined || typeof text[0] !== 'string' || typeof text[1] !== 'string') {
      return undefined;
    }

    narrowed = { kind: text[0], name: text[1] };
  }

  const subject: SubjectV1 = {
    kind,
    route: connection,
    reference: { address, ...(typeof incarnation === 'string' ? { incarnation } : {}) },
    ...(narrowed ? { part: narrowed } : {}),
    ...labelled,
  };
  // The size is checked before the key, which is made of the address's text.
  return textUnits(subject, maxUnits) > maxUnits || subjectKey(subject) === undefined
    ? undefined
    : freezeSubject(subject);
}

/**
 * A subject a page or a plugin wrote in code, as a frozen copy the host can hold: of one arm (`kind` is required and the members of another arm are refused), within Go's ceilings, with a label cut at 120 units. It reads own data members once and
 * never runs a getter or an iterator, so a subject that changes when it is read, or one made of a Proxy, is refused and cannot throw. `undefined` for what is not a subject, has no `subjectKey`, or holds more than `maxUnits` UTF-16 units of text
 * (the caller's bound on what it will hold: it is checked before any text is made of the subject). A subject this function made is returned as it is.
 */
export function admitSubject(
  value: unknown,
  maxUnits = Number.MAX_SAFE_INTEGER,
): SubjectV1 | undefined {
  if (typeof value === 'object' && value !== null && ADMITTED.has(value)) {
    return textUnits(value as SubjectV1, maxUnits) > maxUnits ? undefined : (value as SubjectV1);
  }

  try {
    const subject = admit(value, maxUnits);
    return subject !== undefined && textUnits(subject, maxUnits) > maxUnits ? undefined : subject;
  } catch {
    // An object whose own traps throw (a Proxy) is not data.
    return undefined;
  }
}
