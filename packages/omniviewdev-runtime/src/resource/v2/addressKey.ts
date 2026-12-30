import type { ResourceAddress, ScopeEntry } from './domain';

// The key of a resource's address: one string that names the same address in every window, store and plugin. It is the bytes `resourcev2.AddressKey` writes in Go (the plugin SDK, `pkg/resource/v2/address_key.go`), so a key made here is the key
// `HostRecord.addressKey` and a hub `Resource.addressKey` carry for the same address, and the two can be compared as text.
//
// The key is a JSON array, `["omniview.address.v1", provider, authority, type, [[dimension, value], …], id]`, with the scope ordered by dimension (by the bytes of its UTF-8, as Go orders strings) and written as Go's `encoding/json` writes strings
// with HTML escaping off: the quote, the backslash and every control character escaped, U+2028 and U+2029 escaped (`JSON.stringify` leaves them as they are), `<`, `>` and `&` as they are. Strings stay opaque: nothing is split, normalised, case-folded
// or cleaned, so equal keys are equal identities.
//
// An address Go refuses has no key: an empty provider, authority, type or id, an empty dimension, a dimension that is named twice, and text that has no UTF-8 form (a lone surrogate). Go also refuses an address of more than 32 MiB of text or more than
// 1,048,576 scope entries; those two ceilings are not checked here, since an address that came over the wire is part of a message that Go limits to 32 MiB. The SDK's golden file holds every case with its exact bytes. The runtime keeps a copy
// (`testdata/address_key.json`), and a Go test of the host checks that the copy is the file of the SDK version the host is built with, so a pin that changes the file fails until the copy moves.

/** The first element of every key: the tag of its encoding (`resourcev2.AddressKeyVersion`). */
const VERSION = 'omniview.address.v1';

// What a key may write as an escape, or cannot write at all: the quote, the backslash, the control characters, U+2028 and U+2029, and a surrogate (half of a pair, which is written as it is, or a lone one, which has no UTF-8 form: `quoted` tells them apart).
const NEEDS_WORK = /[\u0000-\u001f"\\\u2028\u2029\ud800-\udfff]/;

/** Whether a unit is half of a surrogate pair. */
const isSurrogate = (unit: number): boolean => unit >= 0xd800 && unit <= 0xdfff;

/** How Go writes the characters that have a short escape: the quote, the backslash, five of the control characters, and the two line separators. The other control characters are `\u00` and two lower-case hex digits. */
const SHORT: Partial<Record<number, string>> = {
  0x22: '\\"',
  0x5c: '\\\\',
  0x08: '\\b',
  0x09: '\\t',
  0x0a: '\\n',
  0x0c: '\\f',
  0x0d: '\\r',
  0x2028: '\\u2028',
  0x2029: '\\u2029',
};

/** Text as a JSON string, as Go writes it, or `undefined` for text with no UTF-8 form. */
function quoted(text: string): string | undefined {
  if (!NEEDS_WORK.test(text)) {
    return `"${text}"`;
  }

  let out = '"';
  let from = 0;
  for (let at = 0; at < text.length; at += 1) {
    const unit = text.charCodeAt(at);
    if (isSurrogate(unit)) {
      // A pair is a lead and a trail, and the end of the text is neither (its code is NaN, which no comparison holds for).
      const next = text.charCodeAt(at + 1);
      if (unit > 0xdbff || !(next >= 0xdc00 && next <= 0xdfff)) {
        return undefined;
      }

      // A pair is one character and is written as it is.
      at += 1;
      continue;
    }

    const escape =
      SHORT[unit] ?? (unit < 0x20 ? `\\u00${unit.toString(16).padStart(2, '0')}` : undefined);
    if (escape !== undefined) {
      out += text.slice(from, at) + escape;
      from = at + 1;
    }
  }

  return `${out}${text.slice(from)}"`;
}

/**
 * Whether `a` is before, equal to or after `b` in the order of their UTF-8 bytes, which is the order of their code points. JavaScript compares UTF-16 units, which differ for a character above U+FFFF (two units that start with a surrogate) against one
 * from U+E000 to U+FFFF: the one above U+FFFF is the greater in bytes and the lesser in units.
 */
function compareText(a: string, b: string): number {
  const shared = Math.min(a.length, b.length);
  for (let at = 0; at < shared; at += 1) {
    const x = a.charCodeAt(at);
    const y = b.charCodeAt(at);
    if (x !== y) {
      const xs = isSurrogate(x);
      return xs !== isSurrogate(y) ? (xs ? 1 : -1) : x - y;
    }
  }

  return a.length - b.length;
}

/** The scope in order of dimension, or `undefined` when a dimension is named twice. The scope given is not changed. */
export function orderedScope(scope: readonly ScopeEntry[]): readonly ScopeEntry[] | undefined {
  // The usual scope is in order already, and one pass proves it: strictly ascending dimensions are in order and never repeat.
  let ascending = true;
  for (let at = 1; at < scope.length && ascending; at += 1) {
    ascending = compareText(scope[at - 1].dimension, scope[at].dimension) < 0;
  }

  if (ascending) {
    return scope;
  }

  const sorted = [...scope].sort((a, b) => compareText(a.dimension, b.dimension));
  for (let at = 1; at < sorted.length; at += 1) {
    if (sorted[at - 1].dimension === sorted[at].dimension) {
      return undefined;
    }
  }

  return sorted;
}

/**
 * The key of an address, the bytes Go writes for it, or `undefined` for an address Go refuses (an empty provider, authority, type or id; an empty dimension, or a dimension that is named twice; text that has no UTF-8 form). The same address has the same
 * key whatever order its scope is written in.
 */
export function addressKey(address: ResourceAddress): string | undefined {
  const { provider, authority, type, scope, id } = address;
  if (provider === '' || authority === '' || type === '' || id === '') {
    return undefined;
  }

  const ordered = orderedScope(scope);
  const first = quoted(provider);
  const second = quoted(authority);
  const third = quoted(type);
  const last = quoted(id);
  if (
    ordered === undefined ||
    first === undefined ||
    second === undefined ||
    third === undefined ||
    last === undefined
  ) {
    return undefined;
  }

  let pairs = '';
  for (let at = 0; at < ordered.length; at += 1) {
    const { dimension, value } = ordered[at];
    const name = dimension === '' ? undefined : quoted(dimension);
    const held = quoted(value);
    if (name === undefined || held === undefined) {
      return undefined;
    }

    pairs += `${at === 0 ? '' : ','}[${name},${held}]`;
  }

  return `["${VERSION}",${first},${second},${third},[${pairs}],${last}]`;
}

// A key is read from the text of a route or a hit, and a window holds no address that long: a longer key, or a part longer than a part can be, is not one.
const KEY_LIMIT = 8 * 1024;
const PART_LIMIT = 512;

const isPart = (value: unknown): value is string =>
  typeof value === 'string' && value.length <= PART_LIMIT;

/** The address a key names, or `undefined` for text that is not a key the host writes: another version, another shape, a part that is too long, or anything but the exact bytes `addressKey` writes for the address it names. */
export function addressOfKey(text: string): ResourceAddress | undefined {
  if (text.length > KEY_LIMIT) {
    return undefined;
  }

  let value: unknown;
  try {
    value = JSON.parse(text);
  } catch {
    return undefined;
  }

  if (!Array.isArray(value) || value.length !== 6 || value[0] !== VERSION) {
    return undefined;
  }

  const [, provider, authority, type, pairs, id]: unknown[] = value;
  if (
    !isPart(provider) ||
    !isPart(authority) ||
    !isPart(type) ||
    !isPart(id) ||
    !Array.isArray(pairs)
  ) {
    return undefined;
  }

  const scope: ScopeEntry[] = [];
  for (const pair of pairs) {
    if (!Array.isArray(pair) || pair.length !== 2 || !isPart(pair[0]) || !isPart(pair[1])) {
      return undefined;
    }

    scope.push({ dimension: pair[0], value: pair[1] });
  }

  // What was read names an address only when it is written back as it came: the scope in order, and every string as Go writes it.
  const address: ResourceAddress = { provider, authority, type, scope, id };
  return addressKey(address) === text ? address : undefined;
}
