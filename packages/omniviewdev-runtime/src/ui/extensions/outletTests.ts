// The rules of a manifest that the window's entry does not need: the tests of what an outlet is at (the type of its resource, `type`; a label of it, `label`; what its connection serves, `serves`), and what a column names.
// The host's Go holds a manifest to the same (`backend/pkg/plugin/extplace/conditions.go`, `cells.go`), and refuses at the same place. They are read with the first manifest and not with the window (`loadOutletTests`).

import { BOUNDS, MEMBERS } from './manifest.gen.js';
import { CELLS, IN_CONNECTION, NAMING_POINTS, PANELS } from './outlets.gen.js';
import {
  HOST_OWNER,
  PLACEMENTS_BY_KIND,
  PUBLISHED_PROTOCOLS,
  publishedProtocol,
  type Placement,
  type PlacementKind,
} from './placements.js';
import { covers, matches, overlaps, valid, type Selector } from './typeselect.js';
import { isExtensionOwnerId } from './wire.js';

export { matches as typeMatches } from './typeselect.js';

/** What the catalog of a connection says of what it serves: the types that are there, and the selectors of those that could not be read (`Catalog.Unread`). */
export type Served = {
  readonly provider: string;
  readonly types: readonly string[];
  readonly unread: readonly string[];
};

/** A list of unread selectors longer than this says nothing by itself: every type that is not listed is not known. */
const UNREAD_LIMIT = 64;

/** An outlet as the tests read it: whose it is, the connection it is read in, and its context, which for a point of the host says what the tab is at (`placements/chromeFacts.ts`). */
export type Outlet = {
  readonly owner: string;
  readonly connection?: string | undefined;
  readonly context: unknown;
};
/** An answer the window was given: what a connection serves, or whether a resource has a label (`null`: the host does not know). */
export type Answered = Served | boolean | null;
/** One answer, and by placement the tests of it that held last there: kept for as long as the answer is followed. */
export type Connected = {
  readonly catalog: Answered;
  readonly held: WeakMap<object, WeakSet<object>>;
};

type Facts = {
  readonly plugin?: string;
  readonly connection?: string;
  readonly resourceType?: string;
  readonly resourceKey?: string;
};

/** Only a point of the host says these, and its context is the host's own: an outlet of a plugin's point has none. */
const factsOf = ({ owner, context }: Outlet): Facts =>
  owner === HOST_OWNER ? (context as Facts) : {};

/** The connection an outlet is read in, and the plugin whose it is, as one key; nothing where it has none. */
function connectionOf(at: Outlet): string | undefined {
  const facts = factsOf(at);
  const plugin = at.owner === HOST_OWNER ? facts.plugin : at.owner;
  const connection = at.connection ?? facts.connection;
  return plugin && connection ? JSON.stringify([plugin, connection]) : undefined;
}

/** A label test of the resource an outlet is at, as one key: the plugin, the connection, the resource, the label and the value asked. */
function labelOf(test: Asked, at: Outlet): string | undefined {
  const { resourceKey } = factsOf(at);
  const connection = connectionOf(at);
  return resourceKey && connection
    ? JSON.stringify([
        ...(JSON.parse(connection) as string[]),
        resourceKey,
        test.label,
        test.equals ?? null,
      ])
    : undefined;
}

/** What a condition needs an answer of at an outlet: the catalog of its connection (a key of two), and each label of its resource (a key of five). */
export function neededBy(when: readonly Asked[] | undefined, at: Outlet): string[] {
  return (when ?? []).flatMap((test) => keyOf(test, at) ?? []);
}

/** The key of the answer a test needs; a `type` test needs none. */
const keyOf = (test: Asked, at: Outlet): string | undefined =>
  test.serves ? connectionOf(at) : test.label !== undefined ? labelOf(test, at) : undefined;

/** What a `type`, `label` or `serves` test says at an outlet now: yes, no, or nothing where it is not known. `served` is what the window was answered, by the keys of `neededBy`. */
export function answers(
  test: Asked,
  at: Outlet,
  served: ReadonlyMap<string, Connected>,
): boolean | undefined {
  const given = served.get(keyOf(test, at) ?? '')?.catalog;
  return test.label !== undefined
    ? typeof given === 'boolean'
      ? given
      : undefined
    : answerOf(
        test,
        factsOf(at).resourceType,
        typeof given === 'object' ? (given ?? undefined) : undefined,
      );
}

/**
 * Why the `type`, `label` and `serves` tests of a condition keep an offer off an outlet: `unserved`, its connection does not serve what is asked; `away`, another of them says no; else the connection that has yet to say what it
 * serves, as its key of `neededBy`, with a `!` in front where no answer is on its way (the read failed, or the catalog came without saying whether the type is there); else `unknown`, where a label of the resource is not known.
 * Nothing where none says anything against the offer.
 */
export function unshown(
  when: readonly Asked[] | undefined,
  at: Outlet,
  served: ReadonlyMap<string, Connected>,
): string | undefined {
  let waiting: string | undefined;
  let unknown: 'unknown' | undefined;
  for (const test of when ?? []) {
    if ((test.type ?? test.serves ?? test.label) === undefined) continue;
    const answer = answers(test, at, served);
    if (answer === false) return test.serves ? 'unserved' : 'away';
    // A `type` test has no key, and a `label` test none where the outlet is at no resource: neither is ever answered there.
    const key = answer === undefined ? keyOf(test, at) : undefined;
    if (key === undefined) continue;
    if (test.serves) {
      // A connection that was answered, also by a read that failed, is not on its way any more.
      waiting ??= served.get(key)?.catalog === undefined ? key : `!${key}`;
    } else {
      unknown = 'unknown';
    }
  }
  return waiting ?? unknown;
}

/**
 * Whether a `type`, `label` or `serves` test holds at an outlet. It has three answers: yes, no and not known. What is not known does not hold, but for a test that held last for the same placement: what is drawn stays until there is
 * an answer, and nothing new is drawn.
 */
export function holds(
  test: Asked,
  at: Outlet,
  served: ReadonlyMap<string, Connected>,
  placement: object,
): boolean {
  const connected = served.get(keyOf(test, at) ?? '');
  const answer = answers(test, at, served);
  if (connected && answer !== undefined) {
    const kept = connected.held.get(placement) ?? new WeakSet();
    kept[answer ? 'add' : 'delete'](test);
    connected.held.set(placement, kept);
  }
  return answer ?? !!connected?.held.get(placement)?.has(test);
}

type Asked = {
  readonly type?: readonly Selector[];
  readonly serves?: readonly Selector[];
  readonly label?: string;
  readonly equals?: string | number;
};

/** Yes, no, or nothing where it is not known. A type that is listed is there, also where an unread selector matches it. */
export function answerOf(
  test: Asked,
  resourceType: string | undefined,
  served: Served | undefined,
): boolean | undefined {
  if (test.type) {
    if (resourceType === undefined) return undefined;
    return test.type.some(
      ({ provider, type }) =>
        resourceType.startsWith(`type:${provider}/`) &&
        matches(type, resourceType.slice(`type:${provider}/`.length)),
    );
  }
  if (!test.serves || !served) return undefined;
  const asked = test.serves.filter((selector) => selector.provider === served.provider);
  if (asked.some(({ type }) => served.types.some((listed) => matches(type, listed)))) return true;
  const unread = served.unread.length > UNREAD_LIMIT ? ['*'] : served.unread;
  return asked.some(({ type }) => unread.some((selector) => overlaps(type, selector)))
    ? undefined
    : false;
}

/** A test as it is written, whose members the shape of a comparison knows. */
type Test = Readonly<Record<string, unknown>>;

/** A text of a condition that a person or a log may read: no control and no format character, which can make it read in another order than it is stored. */
export const UNPRINTABLE = /[\p{Cc}\p{Cf}\p{Zl}\p{Zp}]/u;
const word = (value: unknown, longest: number): value is string =>
  typeof value === 'string' &&
  value.length <= longest &&
  value.trim() !== '' &&
  !UNPRINTABLE.test(value);

const only = (value: object, members: readonly string[]): string | undefined =>
  Object.keys(value).every((key) => members.includes(key))
    ? undefined
    : `only these members: ${members.join(', ')}`;

/** What a `type` or `serves` test names: 1–16 selectors of one provider, each once. */
function selectors(value: unknown): string | undefined {
  if (!Array.isArray(value) || value.length === 0 || value.length > BOUNDS.comparison.type)
    return `an array of 1–${String(BOUNDS.comparison.type)} entries`;
  const types = new Set<string>();
  const provider = (value[0] as Test | null)?.provider;
  for (const selector of value as readonly unknown[]) {
    if (typeof selector !== 'object' || selector === null || Array.isArray(selector))
      return 'an object';
    const unknown = only(selector, MEMBERS.selector);
    if (unknown) return unknown;
    const { type } = selector as Test;
    if (
      (selector as Test).provider !== provider ||
      !word(provider, BOUNDS.selector.provider) ||
      provider.includes('*') ||
      !word(type, BOUNDS.selector.type) ||
      !valid(type) ||
      types.has(type)
    ) {
      return 'distinct selectors of one provider, each exact, a prefix and /*, or *';
    }
    // The `resourceType` fact and the key of a visual write the provider in front of the type: an author who copies it names no type.
    if (type.startsWith(`type:${provider}/`))
      return `a type without "type:${provider}/", which is the key of a visual`;
    types.add(type);
  }
  return undefined;
}

/** A `type`, `label` or `serves` test as a person reads it. */
export function wordsOf(test: {
  readonly label?: string;
  readonly equals?: string | number;
  readonly type?: readonly Selector[];
  readonly serves?: readonly Selector[];
}): string {
  if (test.label !== undefined)
    return test.equals === undefined
      ? `has label ${test.label}`
      : `label ${test.label} equals ${test.equals || '""'}`;
  return `${test.type ? 'type is' : 'serves'} ${(test.type ?? test.serves)!.map((selector) => `${selector.provider} ${selector.type}`).join(' or ')}`;
}

/**
 * What a point cannot give a test, and nothing where it can: a test that can never hold is a mistake of the author. `type` and `label` are of the resource an outlet is at, which only a point of the host that the
 * catalogue says names one can tell: it is asked of the point bound, also where nobody knows its placement. `serves` is of the connection an outlet is read in, which its placement says.
 */
export function untestable(test: object, target: string, placement: Placement): string | undefined {
  if (('type' in test || 'label' in test) && !NAMING_POINTS.has(target))
    return 'a point of the host that names a resource';
  return 'serves' in test && !IN_CONNECTION.has(placement)
    ? `a point with a connection, not a ${placement}`
    : undefined;
}

/** Why a `type`, `label` or `serves` test is refused, and nothing where it is taken. `seen` are the tests of its condition so far. `target` is the point bound and `bound` its placement where it is known, and else any that a point may have for an offer of this `kind` is meant. */
export function refusalOf(
  test: Test,
  seen: Set<string>,
  target: string,
  bound: Placement | undefined,
  kind: PlacementKind,
): string | undefined {
  const member = test.type !== undefined ? 'type' : test.serves !== undefined ? 'serves' : 'label';
  let why = only(test, member === 'label' ? ['label', 'equals'] : [member]);
  if (why) return why;
  if (member === 'label') {
    const { equals } = test;
    if (
      !word(test.label, BOUNDS.comparison.label) ||
      !(
        equals === undefined ||
        (typeof equals === 'string' &&
          equals.length <= BOUNDS.comparison.equals &&
          !UNPRINTABLE.test(equals))
      )
    ) {
      return 'a label key, and its value for equals';
    }
  } else {
    why = selectors(test[member]);
    if (why) return why;
  }
  // Not the name of a fact, which a field test is told apart by.
  const once = member === 'label' ? `label:${String(test.label)}` : `:${member}`;
  if (seen.has(once)) return 'each test once';
  seen.add(once);
  const without = (bound ? [bound] : PLACEMENTS_BY_KIND[kind]).map((placement) =>
    untestable(test, target, placement),
  );
  return without.every(Boolean) ? without[0] : undefined;
}

type Refusal = readonly [at: string, expected: string];

/** The rules of the offers of each cell the host declares, by protocol: the catalogue's. */
type CellRules = {
  readonly label: number;
  readonly sources: readonly string[];
  readonly widths: readonly string[];
};

const SOURCES = ['label', 'linked'] as const;

/** Why where the value of a cell comes from is refused: one source, of those its point takes. */
function sourceRefusal(
  value: unknown,
  source: string,
  sources: readonly string[],
): string | undefined {
  if (typeof value !== 'object' || value === null || Array.isArray(value))
    return 'where the value comes from: a label, or linked';
  const written = value as Test;
  const named = SOURCES.filter((name) => written[name] !== undefined);
  const from = named[0];
  if (!from || named.length !== 1 || only(written, SOURCES) !== undefined)
    return 'one source: a label, or linked';
  if (!sources.includes(from)) return `a source this point takes: ${sources.join(', ')}`;
  if (from === 'label')
    return word(written.label, BOUNDS.valueSource.label) && !/\s/u.test(written.label)
      ? undefined
      : 'a label key, with no space';

  // A type, and no pattern: what a row is linked to is named by one type.
  const linked = written.linked as Test | null;
  if (
    typeof linked !== 'object' ||
    linked === null ||
    only(linked, MEMBERS.valueLink) !== undefined ||
    !word(linked.kind, BOUNDS.valueLink.kind) ||
    linked.kind.includes('*') ||
    linked.kind.startsWith('omniview/')
  ) {
    return 'a type of a plugin, as kind, and the plugin whose it is, as of';
  }

  return linked.of === undefined || (isExtensionOwnerId(linked.of) && linked.of !== source)
    ? undefined
    : 'of to be the ID of another plugin, or to be omitted';
}

/** Why a column is refused, and nothing where it is taken: its header, where its value comes from, and its width, as the catalogue lets its point. An offer of another kind has none of the members of a column. */
export function cellRefusal(offer: Test, source: string): Refusal | undefined {
  const named = `of offer "${String(offer.id)}"`;
  const cell: CellRules | undefined =
    offer.kind === 'cell' ? CELLS[offer.protocol as keyof typeof CELLS] : undefined;
  if (!cell) {
    const member = ['value', 'width', 'align'].find((key) => offer[key] !== undefined);
    return member === undefined ? undefined : [`${member} ${named}`, 'this member to be omitted'];
  }

  const { label: most, sources, widths } = cell;
  if (String(offer.label).length > most)
    return [`label ${named}`, `a header of at most ${String(most)} UTF-16 units`];
  if (!word(offer.label, most))
    return [`label ${named}`, 'a header with no control or format character'];
  const why = sourceRefusal(offer.value, source, sources);
  if (why) return [`value ${named}`, why];
  if (offer.width !== undefined && !widths.includes(offer.width as string))
    return [`width ${named}`, `one of ${widths.join(', ')}`];
  return offer.align === undefined || offer.align === 'end'
    ? undefined
    : [`align ${named}`, 'end, or to be omitted'];
}

/**
 * Why the condition of a column is refused: it names the types of the lists it is in, and each of its other tests is one that a row or the connection answers (`label`, `serves`); what a row is linked to would be a read of the
 * graph for each row before the list knew its columns. A column of the types of another plugin that lends them (`linked.of`) is on the lists of that plugin.
 */
export function cellBindingRefusal(
  offer: Test,
  when: readonly { readonly type?: readonly Selector[]; readonly linked?: unknown }[] | undefined,
): Refusal | undefined {
  const linked = when?.findIndex((test) => test.linked !== undefined) ?? -1;
  if (linked >= 0)
    return [
      `condition ${String(linked + 1)} of offer "${String(offer.id)}"`,
      'a test of the type, of a label or of what is served',
    ];
  const named = `conditions of offer "${String(offer.id)}"`;
  const types = when?.find((test) => test.type !== undefined)?.type;
  if (!types) return [named, 'a test of the type, which names the lists it is in'];
  const of = (offer.value as { readonly linked?: { readonly of?: string } }).linked?.of;
  return of === undefined || types.every(({ provider }) => provider === of)
    ? undefined
    : [named, `a test of the types of ${of}, the plugin whose types linked.of lends`];
}

/** What an offer of a panel may be, by protocol: the catalogue's. */
type PanelRules = { readonly label: number; readonly sizes: readonly string[] };

/** Why a panel is refused, and nothing where it is taken: the word of its heading and the height of its body, as the catalogue lets its point. An offer of another point has none of the members of a panel. */
export function panelRefusal(offer: Test): Refusal | undefined {
  const named = `of offer "${String(offer.id)}"`;
  const panel: PanelRules | undefined = PANELS[offer.protocol as keyof typeof PANELS];
  if (!panel) {
    const member = ['size', 'opens'].find((key) => offer[key] !== undefined);
    return member === undefined ? undefined : [`${member} ${named}`, 'this member to be omitted'];
  }

  const { label: most, sizes } = panel;
  if (String(offer.label).length > most)
    return [`label ${named}`, `a heading of at most ${String(most)} UTF-16 units`];
  if (!word(offer.label, most))
    return [`label ${named}`, 'a heading with no control or format character'];
  return sizes.includes(offer.size as string)
    ? undefined
    : [`size ${named}`, `a size: ${sizes.join(', ')}`];
}

/**
 * Why the condition of a panel is refused. A panel is never on every page: at a point that names a resource it names the types of the pages it is on, and at a connection's it tests the connection.
 */
export function panelBindingRefusal(
  offer: Test,
  target: string,
  when: readonly { readonly type?: unknown }[] | undefined,
): Refusal | undefined {
  const named = `conditions of offer "${String(offer.id)}"`;
  if (NAMING_POINTS.has(target)) {
    return when?.some((test) => test.type !== undefined)
      ? undefined
      : [named, 'a test of the type, which names the pages it is on'];
  }

  return when?.length ? undefined : [named, 'a test of the connections it is on'];
}

/** The facts of a point at a resource are the host's own reading of it: a set of facts may not take one of their names, nor the name of the labels, which are never given. */
const HOST_FACTS: ReadonlySet<string> = new Set([
  ...Object.keys(PUBLISHED_PROTOCOLS['host/resource-tab@1'].fields),
  'labels',
]);
/** A name that a catalog may declare a fact under. */
const FACT_NAME = /^[a-z][a-zA-Z0-9.]{0,63}$/;
const FACT_PROTOCOL =
  /^([a-zA-Z0-9][a-zA-Z0-9._-]{0,127})\/[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}@[1-9][0-9]{0,8}$/;

/**
 * Why a set of facts is refused, and nothing where it is taken: its protocol, the types it is of, and its fields, which are facts that a catalog declares. `owner` is the plugin that publishes it, where it is the manifest's own: one
 * publishes facts of its own types alone.
 */
export function factSetRefusal(set: unknown, owner?: string): string | undefined {
  if (typeof set !== 'object' || set === null || Array.isArray(set)) return 'an object';
  const unknown = only(set, MEMBERS.factSet);
  if (unknown) return unknown;
  const { protocol, types, fields } = set as Test;
  const published =
    typeof protocol === 'string' && protocol.length <= BOUNDS.factSet.protocol
      ? FACT_PROTOCOL.exec(protocol)?.[1]
      : undefined;
  if (!isExtensionOwnerId(published) || (owner !== undefined && published !== owner))
    return `protocol: owner/name@major${owner === undefined ? '' : ' of this plugin'}`;
  const why = selectors(types);
  if (why) return `types: ${why}`;
  const refused =
    'fields named as catalog facts, none a fact of the point, each a string, a number or a list';
  if (typeof fields !== 'object' || fields === null || Array.isArray(fields)) return refused;
  const named = Object.entries(fields);
  // An offer has the fields it requests, which may be none: it names the set for its types. What is published has one at least.
  // What is published may hold a kind that a later version knows: no offer of this one asks it (`factSetFits`), and a set that gains a field loses its readers nothing.
  return (owner === undefined || named.length > 0) &&
    named.length <= BOUNDS.factSet.fields &&
    named.every(
      ([name, tag]) =>
        FACT_NAME.test(name) &&
        !HOST_FACTS.has(name) &&
        (tag === 'string' ||
          tag === 'number' ||
          tag === 'list' ||
          (owner !== undefined && typeof tag === 'string')),
    )
    ? undefined
    : refused;
}

/** A set of facts as the manifest writes it. */
type FactsOf = {
  readonly types: readonly Selector[];
  readonly fields: Readonly<Record<string, string>>;
};

/** Whether the set that an owner publishes gives what an offer's set asks of it under one id: every field with its kind, and every type. A set may gain both within a major, and its readers stand. */
export function factSetFits(asked: FactsOf, published: FactsOf): boolean {
  return (
    Object.entries(asked.fields).every(
      ([name, kind]) => Object.hasOwn(published.fields, name) && published.fields[name] === kind,
    ) &&
    asked.types.every((one) =>
      published.types.some((held) => held.provider === one.provider && covers(held.type, one.type)),
    )
  );
}

/** Why the set of facts that an offer names is refused. Only a point of the host whose facts say which resource it is at takes one. */
export function offerFactsRefusal(offer: Test): Refusal | undefined {
  const at = `facts of offer "${String(offer.id)}"`;
  const point = publishedProtocol(offer.protocol as string);
  if (!point || !('id' in point.fields))
    return [
      at,
      'this member to be omitted: only an offer at a point of the host that is at a resource names facts',
    ];
  const why = factSetRefusal(offer.facts);
  return why ? [at, why] : undefined;
}
