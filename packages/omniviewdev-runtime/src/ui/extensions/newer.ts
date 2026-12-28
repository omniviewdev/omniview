// A manifest from a later Omniview. A host never refuses an installed plugin for what it does not know: an unknown member, word or test inside one point, offer or binding leaves out that one, by its place, and the
// rest loads. An unknown member of the manifest itself is left out too. A document that is broken, over a bound or with characters that can disguise a text is refused whole, as any other. The window reads this way
// only what the strict decoder refuses, so it comes in its own chunk; the packager never does, and an author's typo fails the build. The window decides: the host's Go (`backend/pkg/plugin/extplace/newer.go`) cuts by the
// rules it checks itself, which are fewer, so it may keep more than the window and never less; `newer.cases.json` holds the two to one answer on what both check.

import { parseManifestJson } from './json.js';
import { MEMBERS } from './manifest.gen.js';
import * as rules from './outletTests.js';
import { MANIFEST_SHAPE, type Shape } from './shape.gen.js';
import {
  checkManifest,
  decodeExtensionManifest,
  isExtensionIdSegment,
  linkedBounds,
  type ExtensionManifest,
  type ExtensionOffer,
  type ReadExtensionManifest,
  type Unit,
} from './wire.js';

type Obj = Record<string, unknown>;

const isObject = (value: unknown): value is Obj =>
  typeof value === 'object' && value !== null && !Array.isArray(value);
const join = (before: string, after: string): string =>
  after === '' || after.startsWith('[') ? `${before}${after}` : `${before}.${after}`;
/** A member's name is the plugin's own text: a place shows one that is a plain id, and else the member's position. */
const nameAt = (name: string, position: number): string =>
  isExtensionIdSegment(name) ? name : `#${position}`;

/** The path of the first thing the shape does not hold, empty for the value itself; nothing where the value has the shape. A key of a map is no part of a path. */
function misfit(value: unknown, shape: Shape): string | undefined {
  switch (shape.kind) {
    case 'object': {
      if (!isObject(value)) return '';
      for (const [position, [key, held]] of Object.entries(value).entries()) {
        const inner = Object.hasOwn(shape.members, key) ? misfit(held, shape.members[key]!) : '';
        if (inner !== undefined) return join(nameAt(key, position), inner);
      }
      return undefined;
    }
    case 'map':
      return isObject(value) &&
        Object.keys(value).length <= shape.max &&
        Object.entries(value).every(
          ([key, held]) => key.length <= shape.key && misfit(held, shape.of) === undefined,
        )
        ? undefined
        : '';
    case 'list': {
      if (!Array.isArray(value) || value.length > shape.max) return '';
      for (const [i, item] of value.entries()) {
        const inner = misfit(item, shape.of);
        if (inner !== undefined) return join(`[${i}]`, inner);
      }
      return undefined;
    }
    case 'string':
      return typeof value === 'string' && value.length <= shape.max ? undefined : '';
    case 'scalar':
      return typeof value === 'number' || (typeof value === 'string' && value.length <= shape.max)
        ? undefined
        : '';
    case 'number':
      return typeof value === 'number' && (shape.equals === undefined || value === shape.equals)
        ? undefined
        : '';
    case 'boolean':
      return typeof value === 'boolean' ? undefined : '';
    case 'any':
      return undefined;
  }
  return shape satisfies never;
}

/** Whether what `parseManifestJson` read has the shape of the schema: the members, their types and their bounds, and no rule. The host's decoder takes the same decision (`backend/pkg/plugin/extmanifest`). */
export function isManifestShape(value: unknown): boolean {
  return misfit(value, MANIFEST_SHAPE) === undefined;
}

// The shape of one point, offer, binding or set of facts.
function shapeOf(member: 'points' | 'offers' | 'bindings' | 'facts'): Shape {
  const manifest = MANIFEST_SHAPE as Extract<Shape, { kind: 'object' }>;
  return (manifest.members[member] as Extract<Shape, { kind: 'list' }>).of;
}

/** A character that can make a text read in another order than it is stored, or not show at all, in the name of a member anywhere. */
function disguisedName(value: unknown): boolean {
  return (
    typeof value === 'object' &&
    value !== null &&
    Object.entries(value).some(
      ([name, held]) => rules.UNPRINTABLE.test(name) || disguisedName(held),
    )
  );
}

/** Such a character in a text of a test of an outlet, which is read as it is stored. Only the texts this version knows are read: what else a later test holds goes with it. */
function disguisedTest(bindings: unknown): boolean {
  if (!Array.isArray(bindings)) return false;
  const objects = (list: unknown): readonly Obj[] =>
    Array.isArray(list) ? list.filter(isObject) : [];
  return bindings
    .filter(isObject)
    .flatMap((binding) => objects(binding.when))
    .flatMap((test) => [
      test.label,
      ...(test.label === undefined ? [] : [test.equals]),
      ...[...objects(test.type), ...objects(test.serves)].flatMap((one) => [
        one.provider,
        one.type,
      ]),
    ])
    .some((text) => typeof text === 'string' && rules.UNPRINTABLE.test(text));
}

/** The member of a point, offer or binding that a refusal of the decoder is about, as a path; empty where it is about the whole of it. */
function memberOf(message: string): string {
  const at = /^Extension manifest (.*?): expected /.exec(message)?.[1] ?? '';
  const condition = /^condition (\d+) of /.exec(at);
  if (condition) return `when[${Number(condition[1]) - 1}]`;
  const indexed = /^(?:points|offers|bindings|facts)\[\d+\]\.?(.*)$/.exec(at);
  if (indexed) return indexed[1]!;
  const [, member, confirmation] = /^(?:(\w+) of )?(the confirmation of )?/.exec(at)!;
  if (confirmation) return member ? `action.confirm.${member}` : 'action.confirm';
  return member === 'conditions' ? 'when' : member === 'binding' ? '' : (member ?? '');
}

type Linked = NonNullable<Extract<ExtensionOffer, { readonly kind: 'view' }>['linked']>;
type Binding = ExtensionManifest['bindings'][number];

/**
 * The offers, and then the conditions, that would read more links than the host reads for a page, in the order they are written, each with the bound it goes over. A part counts whole or not at all, and the conditions of an
 * offer that is over count for nothing. What a bound is stays the decoder's (`linkedBounds`): each selection is asked of it as the selection of an offer.
 */
function overLinked({
  offers,
  bindings,
}: ExtensionManifest): ReadonlyMap<ExtensionOffer | Binding, string> {
  const over = new Map<ExtensionOffer | Binding, string>();
  // What each part asks, as the offer the bounds are asked of: a selection of a view, or a column, which counts for its type alone.
  const taken = new Map<string, unknown>();
  const take = (
    part: ExtensionOffer | Binding,
    reads: readonly Linked[],
    column?: string,
  ): void => {
    const more = new Map(taken);
    // The same types in another order are the selection already taken, as the bounds count it.
    for (const read of reads)
      more.set(
        JSON.stringify([
          [...read.kinds].sort(),
          read.relationships && [...read.relationships].sort(),
          read.includeWeak === true,
          read.of,
        ]),
        { kind: 'view', linked: read },
      );
    if (column !== undefined)
      more.set(JSON.stringify(column), { kind: 'cell', value: { linked: { kind: column } } });
    if (more.size === taken.size) return;
    try {
      linkedBounds({ offers: [...more.values()], bindings: [] } as unknown as ExtensionManifest);
      for (const [key, read] of more) taken.set(key, read);
    } catch (error) {
      over.set(part, (error as Error).message.replace('Extension manifest ', ''));
    }
  };

  const links = new Map(
    offers.map((offer) => [
      offer.id,
      offer.kind === 'view' || offer.kind === 'section' ? offer.linked : undefined,
    ]),
  );
  const left = new Set<string>();
  for (const offer of offers) {
    const linked = links.get(offer.id);
    if (offer.kind === 'cell' && offer.value.linked) take(offer, [], offer.value.linked.kind);
    else if (linked) take(offer, [linked]);
    else continue;
    if (over.has(offer)) left.add(offer.id);
  }
  for (const binding of bindings) {
    if (left.has(binding.offer)) continue;
    const includeWeak = links.get(binding.offer)?.includeWeak;
    take(
      binding,
      (binding.when ?? []).flatMap((test) =>
        test.linked === undefined
          ? []
          : [
              {
                kinds: [test.linked],
                includeWeak,
                ...(test.of === undefined ? {} : { of: test.of }),
              },
            ],
      ),
    );
  }

  return over;
}

/** How many places a person is shown. */
const SHOWN = 10;

/** Reads a manifest as far as this version understands it. It throws what the strict decoder throws where the whole manifest is refused. */
export function readExtensionManifest(installedId: string, json: string): ReadExtensionManifest {
  const unread: string[] = [];
  const reasons: string[] = [];
  const left = (why?: boolean): string => {
    const shown = unread
      .slice(0, SHOWN)
      .map((place, i) => (why ? `${place} (${reasons[i]!})` : place))
      .join(', ');
    return `Left out: ${shown}${unread.length > SHOWN ? ` and ${unread.length - SHOWN} more` : ''}`;
  };
  let refusal: unknown;
  try {
    return {
      manifest: decodeExtensionManifest(installedId, json, rules),
      unread,
      left,
      points: new Set(),
      rules,
    };
  } catch (error) {
    refusal = error;
  }

  const value = parseManifestJson(json);
  if (!isObject(value) || disguisedName(value) || disguisedTest(value.bindings)) throw refusal;
  const tell = (place: string, reason: string): void => {
    unread.push(place);
    reasons.push(reason);
  };
  for (const [position, member] of Object.keys(value).entries()) {
    if (MEMBERS.manifest.includes(member as never)) continue;
    delete value[member];
    tell(nameAt(member, position), 'a member that this version does not know');
  }
  type Member = 'points' | 'offers' | 'bindings' | 'facts';
  // A manifest need not publish facts: where it has none, it gains no member.
  const members: readonly Member[] =
    value.facts === undefined
      ? ['points', 'offers', 'bindings']
      : ['points', 'offers', 'bindings', 'facts'];
  const lists = {
    points: value.points,
    offers: value.offers,
    bindings: value.bindings,
    facts: value.facts,
  } as Record<Member, readonly unknown[]>;
  const listed = (member: Member): readonly unknown[] =>
    Array.isArray(lists[member]) ? lists[member] : [];
  const offerOf = (binding: unknown): unknown => (isObject(binding) ? binding.offer : undefined);
  // One id twice refuses the manifest, whether this version reads both or not.
  const written = (member: 'points' | 'offers'): ReadonlySet<unknown> => {
    const ids = new Set<unknown>();
    for (const item of listed(member)) {
      const id = isObject(item) ? item.id : undefined;
      if (isExtensionIdSegment(id) && ids.has(id)) throw refusal;
      ids.add(id);
    }
    return ids;
  };
  written('points');
  // Nor may the command of an item be exported under the id of an offer, again whether this version reads both or not.
  const offerIds = written('offers');
  for (const item of listed('offers')) {
    if (
      isObject(item) &&
      item.kind === 'item' &&
      isObject(item.action) &&
      item.action.kind === 'command' &&
      offerIds.has(`${String(item.id)}Command`)
    )
      throw refusal;
  }
  // Each binding's position among those of its offer as they are written: a place keeps its name whatever was left out before it.
  const positions = new Map<unknown, number>();
  const count = new Map<unknown, number>();
  for (const binding of listed('bindings')) {
    const position = count.get(offerOf(binding)) ?? 0;
    count.set(offerOf(binding), position + 1);
    positions.set(binding, position);
  }
  const placeOf = (member: Member, item: unknown): string => {
    const id = isObject(item) ? item[member === 'bindings' ? 'offer' : 'id'] : undefined;
    if (!isExtensionIdSegment(id)) return `${member}[${lists[member].indexOf(item)}]`;
    return member === 'bindings'
      ? `offers.${id}.targets[${positions.get(item)!}]`
      : `${member}.${id}`;
  };
  const lost = new Set<unknown>();
  /** The points, offers and bindings left out, as they are in the value. */
  const out = new Set<unknown>();
  /** The offers that a binding left out tells of. */
  const told = new Set<string>();
  const leave = (member: Member, item: unknown, path: string, reason: string): void => {
    out.add(item);
    const place = placeOf(member, item);
    if (member === 'offers') {
      lost.add(isObject(item) ? item.id : undefined);
      // An offer whose every binding was left out is told of by them.
      if (path === '' && told.has(place)) return;
    } else if (member === 'bindings') {
      told.add(`offers.${String(offerOf(item))}`);
    }
    tell(join(place, path), reason);
  };
  // A binding of an offer that is left out goes with it.
  const trim = (): void => {
    for (const member of members) {
      value[member] = (value[member] as readonly unknown[]).filter(
        (item) => !out.has(item) && !(member === 'bindings' && lost.has(offerOf(item))),
      );
    }
  };
  // Keeps of each list what the decoder's own checks take.
  const read = (): void => {
    const current = {
      points: value.points,
      offers: value.offers,
      bindings: value.bindings,
      facts: value.facts,
    } as Record<Member, readonly unknown[]>;
    const unit: Unit = (member, at, check) => {
      const item = current[member][at];
      // A binding of an offer that is left out goes with it.
      if (member === 'bindings' && lost.has(offerOf(item))) return false;
      let path = misfit(item, shapeOf(member));
      let reason = 'a member, a type or a length that this version does not read';
      if (path === undefined) {
        try {
          check();
          return true;
        } catch (error) {
          const { message } = error as Error;
          path = memberOf(message);
          reason = message.replace('Extension manifest ', '');
        }
      }
      leave(member, item, path, reason);
      return false;
    };
    checkManifest(value, installedId, rules, unit);
    trim();
  };

  read();
  // Then what is left reads together no more links than the host reads for a page, and what needs a part that is over goes with it.
  const manifest = value as unknown as ExtensionManifest;
  const over = overLinked(manifest);
  if (over.size) {
    for (const [part, bound] of over) {
      if ('offer' in part) leave('bindings', part, 'when', bound);
      else leave('offers', part, part.kind === 'cell' ? 'value' : 'linked', bound);
    }
    trim();
    read();
  }

  const kept = new Set(manifest.points.map((point) => point.id));
  const points = new Set<string>();
  for (const point of listed('points')) {
    if (isObject(point) && isExtensionIdSegment(point.id) && !kept.has(point.id))
      points.add(`${installedId}/${point.id}`);
  }
  return { manifest: value as unknown as ExtensionManifest, unread, left, points, rules };
}
