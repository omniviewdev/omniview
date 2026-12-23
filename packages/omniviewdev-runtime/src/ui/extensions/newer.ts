// A manifest from a later Omniview. A host never refuses an installed plugin for what it does not know: an unknown member, word or test inside one point, offer or binding leaves out that one, by its place, and the
// rest loads. An unknown member of the manifest itself is left out too. A document that is broken, over a bound or with characters that can disguise a text is refused whole, as any other. The window reads this way
// only what the strict decoder refuses, so it comes in its own chunk; the packager never does, and an author's typo fails the build. The host's Go cuts the same way (`backend/pkg/plugin/extplace/newer.go`),
// and `newer.cases.json` holds the two to one answer.

import { parseManifestJson } from './json.js';
import { MEMBERS } from './manifest.gen.js';
import * as rules from './outletTests.js';
import { MANIFEST_SHAPE, type Shape } from './shape.gen.js';
import { checkManifest, commandExportOf, decodeExtensionManifest, isExtensionIdSegment, linkedBounds, type ReadExtensionManifest, type Unit } from './wire.js';

type Obj = Record<string, unknown>;

const isObject = (value: unknown): value is Obj => typeof value === 'object' && value !== null && !Array.isArray(value);
const join = (before: string, after: string): string => (after === '' || after.startsWith('[') ? `${before}${after}` : `${before}.${after}`);

/** The path of the first thing the shape does not hold, empty for the value itself; nothing where the value has the shape. A key of a map is no part of a path. */
function misfit(value: unknown, shape: Shape): string | undefined {
  switch (shape.kind) {
    case 'object': {
      if (!isObject(value)) return '';
      for (const [key, held] of Object.entries(value)) {
        const inner = Object.hasOwn(shape.members, key) ? misfit(held, shape.members[key]!) : '';
        if (inner !== undefined) return join(key, inner);
      }
      return undefined;
    }
    case 'map':
      return isObject(value) && Object.keys(value).length <= shape.max && Object.entries(value).every(([key, held]) => key.length <= shape.key && misfit(held, shape.of) === undefined) ? undefined : '';
    case 'list': {
      if (!Array.isArray(value) || value.length > shape.max) return '';
      for (const [i, item] of value.entries()) {
        const inner = misfit(item, shape.of);
        if (inner !== undefined) return join(`[${i}]`, inner);
      }
      return undefined;
    }
    case 'string': return typeof value === 'string' && value.length <= shape.max ? undefined : '';
    case 'scalar': return typeof value === 'number' || (typeof value === 'string' && value.length <= shape.max) ? undefined : '';
    case 'number': return typeof value === 'number' && (shape.equals === undefined || value === shape.equals) ? undefined : '';
    case 'boolean': return typeof value === 'boolean' ? undefined : '';
    case 'any': return undefined;
  }
  return shape satisfies never;
}

/** Whether what `parseManifestJson` read has the shape of the schema: the members, their types and their bounds, and no rule. The host's decoder takes the same decision (`backend/pkg/plugin/extmanifest`). */
export function isManifestShape(value: unknown): boolean {
  return misfit(value, MANIFEST_SHAPE) === undefined;
}

// The shape of one point, offer or binding.
function shapeOf(member: 'points' | 'offers' | 'bindings'): Shape {
  const manifest = MANIFEST_SHAPE as Extract<Shape, { kind: 'object' }>;
  return (manifest.members[member] as Extract<Shape, { kind: 'list' }>).of;
}

/** A name of a member, or with `texts` a text, with a character that can make it read in another order than it is stored, or not show at all. */
function disguised(value: unknown, texts: boolean): boolean {
  if (typeof value === 'string') return texts && rules.UNPRINTABLE.test(value);
  if (typeof value !== 'object' || value === null) return false;
  return Object.entries(value).some(([key, held]) => rules.UNPRINTABLE.test(key) || disguised(held, texts));
}

/** The tests of what an outlet is at, whose texts no character may disguise: they are read as they are stored. */
function outletTestsOf(bindings: unknown): readonly unknown[] {
  const tests = Array.isArray(bindings) ? bindings.flatMap((binding: unknown) => (isObject(binding) && Array.isArray(binding.when) ? binding.when as unknown[] : [])) : [];
  return tests.filter(test => isObject(test) && ('type' in test || 'label' in test || 'serves' in test));
}

/** The member of a point, offer or binding that a refusal of the decoder is about, as a path; empty where it is about the whole of it. */
function memberOf(message: string): string {
  const at = /^Extension manifest (.*?): expected /.exec(message)?.[1] ?? '';
  const condition = /^condition (\d+) of /.exec(at);
  if (condition) return `when[${Number(condition[1]) - 1}]`;
  const indexed = /^(?:points|offers|bindings)\[\d+\]\.?(.*)$/.exec(at);
  if (indexed) return indexed[1]!;
  const [, member, confirmation] = /^(?:(\w+) of )?(the confirmation of )?/.exec(at)!;
  if (confirmation) return member ? `action.confirm.${member}` : 'action.confirm';
  return member === 'conditions' ? 'when' : member === 'binding' ? '' : member ?? '';
}

/** Reads a manifest as far as this version understands it. It throws what the strict decoder throws where the whole manifest is refused. */
export function readExtensionManifest(installedId: string, json: string): ReadExtensionManifest {
  let refusal: unknown;
  try {
    return { manifest: decodeExtensionManifest(installedId, json, rules), unread: [], points: new Set(), exports: new Set(), rules };
  } catch (error) {
    refusal = error;
  }

  const value = parseManifestJson(json);
  if (!isObject(value) || disguised(value, false) || disguised(outletTestsOf(value.bindings), true)) throw refusal;
  const unread = Object.keys(value).filter(member => !MEMBERS.manifest.includes(member as never));
  for (const member of unread) delete value[member];
  const written = { points: value.points, offers: value.offers, bindings: value.bindings } as Record<'points' | 'offers' | 'bindings', readonly unknown[]>;
  const lost = new Set<unknown>();
  const offerOf = (binding: unknown): unknown => (isObject(binding) ? binding.offer : undefined);
  const placeOf = (member: 'points' | 'offers' | 'bindings', at: number): string => {
    const item = written[member][at];
    const id = isObject(item) ? item[member === 'bindings' ? 'offer' : 'id'] : undefined;
    if (!isExtensionIdSegment(id)) return `${member}[${at}]`;
    return member === 'bindings' ? `offers.${id}.targets[${written.bindings.slice(0, at).filter(one => offerOf(one) === id).length}]` : `${member}.${id}`;
  };
  const unit: Unit = (member, at, check) => {
    const item = written[member][at];
    // A binding of an offer that is left out goes with it.
    if (member === 'bindings' && lost.has(offerOf(item))) return false;
    let path = misfit(item, shapeOf(member));
    if (path === undefined) {
      try {
        check();
        return true;
      } catch (error) {
        path = memberOf((error as Error).message);
      }
    }
    const place = placeOf(member, at);
    if (member === 'offers') {
      lost.add(isObject(item) ? item.id : undefined);
      // An offer whose every binding was left out is told of by them.
      if (path === '' && unread.some(one => one.startsWith(`${place}.targets[`))) return false;
    }
    unread.push(join(place, path));
    return false;
  };
  checkManifest(value, installedId, rules, unit);
  linkedBounds(value);
  // What the strict decoder refused is one of the parts left out; were there none, the refusal stands.
  if (!unread.length) throw refusal;

  const kept = { points: new Set(value.points.map(point => point.id)), offers: new Set(value.offers.map(offer => offer.id)) };
  const points = new Set<string>();
  for (const point of written.points) {
    if (isObject(point) && isExtensionIdSegment(point.id) && !kept.points.has(point.id)) points.add(`${installedId}/${point.id}`);
  }
  const exports = new Set<string>();
  for (const offer of written.offers) {
    if (isObject(offer) && isExtensionIdSegment(offer.id) && !kept.offers.has(offer.id)) {
      exports.add(offer.id);
      exports.add(`${offer.id}Command`);
    }
  }
  for (const offer of value.offers) {
    exports.delete(offer.id);
    exports.delete(commandExportOf(offer) ?? offer.id);
  }
  return { manifest: value, unread, points, exports, rules };
}
