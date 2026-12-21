import { addressKey } from './addressKey';
import type { AccessRoute, ResourceAddress, ResourceReference, ScopeEntry } from './reference';

// One way to name "the thing" a person points at. The resource and connection arms project the SDK's `resourcev2.Subject` (`pkg/resource/v2/domain.go`): a resource, reached through one route, and optionally one part of it, or the connection the route selects and
// no resource. Two subjects are the same when `subjectKey` says so, which is graph G9's `addressKey` of the resource plus what narrows it; a label is display text and never finds anything.
//
// This file is not exported from a public entry: host code imports it by its source path. A plugin contract will publish it with `ctx.page.describe`.

/** The SDK's `resourcev2.Part`: one part of a resource that has no address of its own. Each text is not empty, valid UTF-8 and at most 256 bytes (`MaxPartTextBytes`). */
export type PartV1 = { readonly kind: string; readonly name: string };

/** The resource and connection arms project Go `resourcev2.Subject`; `label` is display text, at most 120 UTF-16 units (`boundedLabel`). The type arm names a kind of resource, `type:<provider>/<type>`, and has no Go form. */
export type SubjectV1 =
  | { readonly kind: 'resource'; readonly route: AccessRoute; readonly reference: ResourceReference; readonly part?: PartV1; readonly label?: string }
  | { readonly kind: 'connection'; readonly route: AccessRoute; readonly label?: string }
  | { readonly kind: 'type'; readonly route: AccessRoute; readonly plugin: string; readonly provider: string; readonly type: string; readonly label?: string };

/** The most bytes of a part's kind or name: the Go `resourcev2.MaxPartTextBytes`. */
const MAX_PART_TEXT_BYTES = 256;

/** The most UTF-16 units of a label. */
const MAX_LABEL_UNITS = 120;

const LONE_SURROGATE = /[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/;

/** The bytes of text that is valid, as UTF-8. */
function utf8Length(text: string): number {
  let bytes = 0;
  for (let at = 0; at < text.length; at += 1) {
    const unit = text.charCodeAt(at);
    if (unit < 0x80) {
      bytes += 1;
    } else if (unit < 0x800) {
      bytes += 2;
    } else if (unit >= 0xd800 && unit <= 0xdbff) {
      // The lead of a pair: four bytes for both units.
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
  return isToken(text) && text.length <= MAX_PART_TEXT_BYTES && utf8Length(text) <= MAX_PART_TEXT_BYTES;
}

/**
 * The key of a subject: the same text for the same subject whatever its label, and `undefined` for a subject the SDK's `ValidateSubject` refuses (a connection that is empty, an address Go refuses, an incarnation that is empty, a part that is empty or over the bound).
 * A resource is `[kind, connection, addressKey, incarnation, part kind, part name]`, a connection `[kind, connection]`, a type `[kind, connection, plugin, provider, type]`. The address is written by the runtime's `addressKey`: there is no second address format.
 */
export function subjectKey(subject: SubjectV1): string | undefined {
  const { connection } = subject.route;
  if (!isToken(connection)) {
    return undefined;
  }

  if (subject.kind === 'connection') {
    return JSON.stringify([subject.kind, connection]);
  }

  if (subject.kind === 'type') {
    const { plugin, provider, type } = subject;
    return isToken(plugin) && isToken(provider) && isToken(type) ? JSON.stringify([subject.kind, connection, plugin, provider, type]) : undefined;
  }

  const { reference, part } = subject;
  const address = addressKey(reference.address);
  const { incarnation } = reference;
  if (address === undefined || (incarnation !== undefined && !isToken(incarnation)) || (part !== undefined && (!isPartText(part.kind) || !isPartText(part.name)))) {
    return undefined;
  }

  return JSON.stringify([subject.kind, connection, address, incarnation ?? '', part?.kind ?? '', part?.name ?? '']);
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

function objectOf(value: unknown): Record<string, unknown> | undefined {
  return typeof value === 'object' && value !== null && !Array.isArray(value) ? (value as Record<string, unknown>) : undefined;
}

function scopeOfJSON(value: unknown): ScopeEntry[] | undefined {
  if (!Array.isArray(value)) {
    return undefined;
  }

  const scope: ScopeEntry[] = [];
  for (const item of value) {
    const entry = objectOf(item);
    if (entry === undefined || typeof entry.dimension !== 'string' || typeof entry.value !== 'string') {
      return undefined;
    }

    scope.push({ dimension: entry.dimension, value: entry.value });
  }

  return scope;
}

function addressOfJSON(value: unknown): ResourceAddress | undefined {
  const address = objectOf(value);
  if (address === undefined) {
    return undefined;
  }

  const { provider, authority, type, id } = address;
  const scope = scopeOfJSON(address.scope);
  if (typeof provider !== 'string' || typeof authority !== 'string' || typeof type !== 'string' || typeof id !== 'string' || scope === undefined) {
    return undefined;
  }

  return { provider, authority, type, scope, id };
}

/**
 * The subject of the JSON of `resourcev2.Subject`: what the graph hub sends for a resource, a signals subject and a finding's subject. A null member is an absent one, as the hub leaves it out; a member that is not the subject's (`pluginID`, `addressKey`) is not
 * read. A reference makes a resource subject and none a connection subject. The result holds none of the object it was given. It is `undefined` for what is not that JSON, and for what `ValidateSubject` refuses: an empty incarnation, a part with no reference, a part
 * text that is empty, not valid text or over 256 bytes, an empty connection, an address Go refuses. This is the one decoder of a hub subject.
 */
export function subjectFromJSON(value: unknown): SubjectV1 | undefined {
  const json = objectOf(value);
  const route = objectOf(json?.route);
  if (json === undefined || route === undefined || typeof route.connection !== 'string') {
    return undefined;
  }

  const connection = { connection: route.connection };
  const { reference, part } = json;
  if (reference === undefined || reference === null) {
    const subject: SubjectV1 = { kind: 'connection', route: connection };
    return part === undefined || part === null ? checked(subject) : undefined;
  }

  const held = objectOf(reference);
  const address = addressOfJSON(held?.address);
  const incarnation = held?.incarnation;
  if (held === undefined || address === undefined || (incarnation !== undefined && incarnation !== null && typeof incarnation !== 'string')) {
    return undefined;
  }

  let narrowed: PartV1 | undefined;
  if (part !== undefined && part !== null) {
    const named = objectOf(part);
    if (named === undefined || typeof named.kind !== 'string' || typeof named.name !== 'string') {
      return undefined;
    }

    narrowed = { kind: named.kind, name: named.name };
  }

  return checked({
    kind: 'resource',
    route: connection,
    reference: { address, ...(typeof incarnation === 'string' ? { incarnation } : {}) },
    ...(narrowed ? { part: narrowed } : {}),
  });
}

function checked(subject: SubjectV1): SubjectV1 | undefined {
  return subjectKey(subject) === undefined ? undefined : subject;
}

/** The JSON of Go `resourcev2.Subject` for a subject, its members in Go's order. The label is not part of it. */
export function subjectToJSON(subject: Extract<SubjectV1, { kind: 'resource' | 'connection' }>): unknown {
  if (subject.kind === 'connection') {
    return { route: { connection: subject.route.connection } };
  }

  const { address, incarnation } = subject.reference;
  return {
    route: { connection: subject.route.connection },
    reference: {
      address: { provider: address.provider, authority: address.authority, type: address.type, scope: address.scope.map(({ dimension, value }) => ({ dimension, value })), id: address.id },
      ...(incarnation === undefined ? {} : { incarnation }),
    },
    ...(subject.part ? { part: { kind: subject.part.kind, name: subject.part.name } } : {}),
  };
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
