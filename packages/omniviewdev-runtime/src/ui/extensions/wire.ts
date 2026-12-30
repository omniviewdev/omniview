import { MAX_LIST_ITEM, parseManifestJson, unsafeKey } from './json.js';
import { BOUNDS, GRAMMAR, MEMBERS } from './manifest.gen.js';
import {
  HOST_POINTS,
  hostPointOf,
  isPlacementOf,
  isReservedOwner,
  OFFER_ORDER,
  OWNER_KINDS,
  PLACEMENTS,
  PLACEMENTS_BY_KIND,
  placementTakes,
  PUBLISHED_PROTOCOLS,
  publishedProtocol,
  type Placement,
  type PlacementKind,
  type PlacementOf,
  type PublishedProtocol,
} from './placements.js';
import { PANELS } from './outlets.gen.js';
import type { Answered, Connected, Outlet, Served } from './outletTests.js';
import type { Selector } from './typeselect.js';
import type { ColumnValueV1, ColumnWidthV1, MenuActionItemV1 } from './v2.js';

export type { Selector } from './typeselect.js';

// Native read/launch brokers consume the shared owner's opaque handle. No issuer is available here.
export { extensionRootProof, subscribeExtensionRoot } from '../../resource/v2/extensionRoot.js';
export type { ExtensionRootProof } from '../../resource/v2/extensionRoot.js';

// The host copies a list fact out of an owner's context only within the bounds a condition is decoded with.
export { MAX_LIST_ITEM, MAX_LIST_ITEMS } from './json.js';

// The placement catalogue the decoder checks a point against is the one the host's authority reads its caps from, and the one it declares its own points and publishes its protocols from.
export { SETTINGS_EDITOR_V2_POINT_ID, SETTINGS_PAGE_V1_POINT_ID } from './settingsViews.js';
export {
  MAX_PARAM,
  MAX_PARAMS,
  readViewParams,
  VIEW_ADDRESS_BYTES,
  type ViewParams,
} from './viewParams.js';
export {
  HOST_GENERATION,
  HOST_OWNER,
  HOST_POINTS,
  hostPointOf,
  isPlacementOf,
  isReservedOwner,
  OFFER_ORDER,
  PLACEMENTS,
  PLACEMENTS_BY_KIND,
  placementTakes,
  PUBLISHED_PROTOCOLS,
  publishedProtocol,
} from './placements.js';
export type {
  ActionKind,
  HostPoint,
  Placement,
  PlacementKind,
  PlacementOf,
  PublishedProtocol,
} from './placements.js';

type Fields = Readonly<Record<string, 'string' | 'number' | 'list'>>;
type Section = {
  readonly kind: 'section';
  readonly fields: Fields;
  readonly optional?: readonly string[];
  readonly schema: { readonly label: 'string'; readonly value: 'string' };
};
type Menu = {
  readonly kind: 'menu';
  readonly fields: Fields;
  readonly optional?: readonly string[];
};
type View = {
  readonly kind: 'view';
  readonly fields: Fields;
  readonly optional?: readonly string[];
};
/** What a view or a section offer reads through the links of the page's resource: resources of its own, or, with `of`, of the types that the plugin of the page's connection lends it. */
type Linked = {
  readonly of?: string;
  readonly kinds: readonly string[];
  readonly relationships?: readonly string[];
  readonly includeWeak?: true;
};
/** What the host publishes carries none of the members that define a protocol. An item is the host's alone; its points of a resource publish a section, a menu and a view too. */
type Published = { readonly fields?: never; readonly optional?: never; readonly schema?: never };
type Item = { readonly kind: 'item' } & Published;
/** A column of a list: the host's alone too. */
type Cell = { readonly kind: 'cell' } & Published;
type Named = { readonly id: string; readonly label: string; readonly protocol: string };
type Definition = Named &
  (
    | Section
    | Menu
    | View
    | Item
    | Cell
    | (Published & { readonly kind: 'section' | 'menu' | 'view' })
  );
type Locator = { readonly package: string; readonly version: string; readonly export: string };
type Point = Named & { readonly contract: Locator } & (
    | (Section & { readonly placement: PlacementOf<'section'> })
    | (Menu & { readonly placement: PlacementOf<'menu'> })
    | (View & { readonly placement: PlacementOf<'view'> })
  );
/** What the host asks a person before it runs a command: words the manifest declares, drawn by the host before any code of the contributor runs. */
type Confirm = {
  readonly title: string;
  readonly body: string;
  readonly verb: string;
  readonly destructive?: true;
};
type Action =
  | { readonly kind: 'info' }
  | { readonly kind: 'openView'; readonly point: string; readonly offer: string }
  | { readonly kind: 'command'; readonly confirm?: Confirm }
  | { readonly kind: 'openLinked' }
  | MenuActionItemV1;
/** A set of facts of types: its protocol, the types it is of, and the fields, each a fact that the catalog declares for them. */
type FactSet = {
  readonly protocol: string;
  readonly types: readonly Selector[];
  readonly fields: Fields;
};
type Offer = Named & { readonly requests: readonly string[] } & (
    | (Section & { readonly linked?: Linked; readonly order?: never })
    | (Menu & { readonly action: Action; readonly order?: never })
    | (View & { readonly linked?: Linked; readonly order?: never })
    | (Item & { readonly action?: Action; readonly order?: number })
    | (Cell & {
        readonly value: ColumnValueV1;
        readonly width?: ColumnWidthV1;
        readonly align?: 'end';
        readonly order?: number;
      })
    // `size` and `opens` are a panel's alone, a view at one of the host's points for them.
    // `facts` is of an offer at a point of the host that is at a resource.
    | (Published & {
        readonly kind: 'section' | 'view';
        readonly linked?: Linked;
        readonly order?: number;
        readonly size?: 'small' | 'medium' | 'large';
        readonly opens?: string;
        readonly facts?: FactSet;
      })
    | (Published & {
        readonly kind: 'menu';
        readonly action: Action;
        readonly order?: number;
        readonly facts?: FactSet;
      })
  );
/** A point the host declares: the catalogue is its contract, so it has no locator. */
type HostPoint = Named &
  Published & {
    readonly kind: PlacementKind;
    readonly placement: (typeof HOST_POINTS)[keyof typeof HOST_POINTS]['placement'];
    readonly contract?: undefined;
  };
/** One test of a condition: of a fact (`field`), of a link (`linked`), or of what the outlet is at: the type of its resource, a label of it, or the types its connection serves. */
type Comparison =
  | {
      readonly field: string;
      readonly equals: string | number;
      readonly linked?: never;
      readonly type?: never;
      readonly label?: never;
      readonly serves?: never;
    }
  | {
      readonly field: string;
      readonly includes: string;
      readonly linked?: never;
      readonly type?: never;
      readonly label?: never;
      readonly serves?: never;
    }
  | {
      readonly linked: string;
      readonly of?: string;
      readonly field?: never;
      readonly type?: never;
      readonly label?: never;
      readonly serves?: never;
    }
  | {
      readonly type: readonly Selector[];
      readonly field?: never;
      readonly linked?: never;
      readonly label?: never;
      readonly serves?: never;
    }
  | {
      readonly label: string;
      readonly equals?: string;
      readonly field?: never;
      readonly linked?: never;
      readonly type?: never;
      readonly serves?: never;
    }
  | {
      readonly serves: readonly Selector[];
      readonly field?: never;
      readonly linked?: never;
      readonly type?: never;
      readonly label?: never;
    };
type Binding = {
  readonly offer: string;
  readonly target: string;
  readonly when?: readonly Comparison[];
};
type Manifest = {
  readonly schemaVersion: 2;
  readonly id: string;
  readonly points: readonly Point[];
  readonly offers: readonly Offer[];
  readonly bindings: readonly Binding[];
  /** The sets of facts of its types that the plugin publishes. */
  readonly facts?: readonly FactSet[];
};

// The packager and host import the same decoded data contract from this internal subpath.
export type {
  FactSet as ExtensionFactSet,
  Manifest as ExtensionManifest,
  Point as ExtensionPoint,
  HostPoint as ExtensionHostPoint,
  Offer as ExtensionOffer,
  Binding as ExtensionEdge,
  Confirm as ExtensionConfirm,
};

/** Only these offers have executable exports. The packager and host use the same module classification. */
export function extensionOfferRole(offer: Offer): 'features' | 'views' | undefined {
  switch (offer.kind) {
    case 'section':
    case 'item':
      return 'features';
    case 'view':
      return 'views';
    // The host reads what a column names: no code of the plugin is loaded for one.
    case 'cell':
      return undefined;
    case 'menu': {
      const { action } = offer;
      switch (action.kind) {
        case 'info':
        case 'command':
          return 'features';
        case 'openView':
        case 'openLinked':
        case 'action':
          return undefined;
      }
      return action satisfies never;
    }
  }
  return offer satisfies never;
}

/**
 * The export that holds an offer's command, when it has one. A menu offer's one export is its command, so it is under the offer's id. An item's own export is its `watch`, so the command of an item is a second export, `<id>Command`.
 * The packager, the host and the decoder name it through this and nowhere else.
 */
export function commandExportOf(offer: Offer): string | undefined {
  if (offer.kind === 'item')
    return offer.action?.kind === 'command' ? `${offer.id}Command` : undefined;
  return offer.kind === 'menu' && offer.action.kind === 'command' ? offer.id : undefined;
}

/** Every export of a role module that belongs to an offer: its id, and for an item that carries a command the name of the command's too (`commandExportOf`). */
export function offerExports(offer: Offer): readonly string[] {
  const command = commandExportOf(offer);
  return command === undefined || command === offer.id ? [offer.id] : [offer.id, command];
}

type Obj = Record<string, unknown>;

function fail(at: string, expected: string): never {
  throw new Error(`Extension manifest ${at}: expected ${expected}`);
}

function record(value: unknown, at: string, members?: readonly string[]): asserts value is Obj {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) fail(at, 'an object');
  if (members) {
    for (const key in value)
      if (!members.includes(key)) fail(at, `only these members: ${members.join(', ')}`);
  }
}

function list(value: unknown, at: string, min: number, max: number): asserts value is unknown[] {
  if (!Array.isArray(value) || value.length < min || value.length > max)
    fail(at, `an array of ${min}–${max} entries`);
}

function omitted(value: Obj, at: string, members: readonly string[]): void {
  for (const key of members)
    if (value[key] !== undefined) fail(`${at}.${key}`, 'this member to be omitted');
}

function isSegment(value: unknown): value is string {
  return (
    typeof value === 'string' &&
    /^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$/.test(value) &&
    !unsafeKey(value)
  );
}

export { isSegment as isExtensionIdSegment };

function segment(value: unknown, at: string): asserts value is string {
  if (!isSegment(value)) fail(at, 'a safe ASCII ID segment (1–128 characters)');
}

/** Installed plugin IDs in extension locators may not name a host-owned namespace. */
export function isExtensionOwnerId(value: unknown): value is string {
  return isSegment(value) && !isReservedOwner(value);
}

function ownerOf(name: string): string {
  return name.slice(0, name.indexOf('/'));
}

function scopedId(value: unknown, at: string, versioned: boolean): asserts value is string {
  const expected = versioned
    ? 'owner/name@major with a positive 1–9 digit major'
    : 'a non-reserved owner/local-point ID';
  if (
    typeof value !== 'string' ||
    value.length > (versioned ? BOUNDS.offer.protocol : BOUNDS.binding.target)
  )
    fail(at, expected);
  const slash = value.indexOf('/');
  const end = versioned ? value.indexOf('@', slash + 1) : value.length;
  if (
    slash < 1 ||
    end <= slash ||
    !isSegment(value.slice(0, slash)) ||
    !isSegment(value.slice(slash + 1, end))
  )
    fail(at, expected);
  if (versioned) {
    if (!/^[1-9][0-9]{0,8}$/.test(value.slice(end + 1))) fail(at, expected);
  } else if (isReservedOwner(ownerOf(value))) fail(at, expected);
}

/** The targets an offer of a published protocol binds to, by protocol: the one point of the host that publishes it. */
const HOST_TARGETS: Readonly<Record<string, string | undefined>> = Object.fromEntries(
  Object.values(HOST_POINTS).map((point) => [point.protocol.id, `${point.owner}/${point.id}`]),
);
// The facts of a protocol the host publishes, by id.
const PUBLISHED: Readonly<Record<string, PublishedProtocol>> = PUBLISHED_PROTOCOLS;

/** The facts of a decoded point or offer: its own, or those of the protocol the host publishes, which `definition` proved it names, with those of the set an offer there names. */
function factsOf(v: Definition & { readonly facts?: FactSet }): Fields {
  const published = v.fields ?? PUBLISHED[v.protocol]!.fields;
  return v.facts ? { ...published, ...v.facts.fields } : published;
}

function ownerKind(kind: unknown): kind is (typeof OWNER_KINDS)[number] {
  return OWNER_KINDS.some((owned) => owned === kind);
}

const STRICT_BINDING_KEYWORDS = new Set(
  (
    'arguments await break case catch class const continue debugger default delete do else enum eval export extends false finally for ' +
    'function if implements import in instanceof interface let new null package private protected public return static super switch ' +
    'this throw true try typeof var void while with yield'
  ).split(' '),
);

function registryName(name: unknown): boolean {
  if (
    typeof name !== 'string' ||
    name.length > BOUNDS.contract.package ||
    name === 'node_modules' ||
    name === 'favicon.ico'
  )
    return false;
  if (!name.startsWith('@')) return /^[a-z0-9][a-z0-9._-]*$/.test(name);
  const match = /^@([a-z0-9._-]+)\/([a-z0-9._-]+)$/.exec(name);
  return (
    match !== null && match[1] !== '.' && match[1] !== '..' && match[2] !== '.' && match[2] !== '..'
  );
}

function exactVersion(version: unknown): boolean {
  if (typeof version !== 'string' || version.length > BOUNDS.contract.version) return false;
  const match =
    /^(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)\.(?:0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$/.exec(
      version,
    );
  // Numeric prerelease identifiers cannot have leading zeroes. Build metadata has no such restriction.
  return match !== null && !match[1]?.split('.').some((part) => /^0[0-9]+$/.test(part));
}

function locator(value: unknown, at: string): asserts value is Locator {
  record(value, at, MEMBERS.contract);
  if (!registryName(value.package))
    fail(
      `${at}.package`,
      `a lowercase npm registry package name (at most ${BOUNDS.contract.package} characters)`,
    );
  if (!exactVersion(value.version))
    fail(
      `${at}.version`,
      `an exact SemVer 2.0.0 version (at most ${BOUNDS.contract.version} ASCII characters)`,
    );
  const name = value.export;
  if (
    typeof name !== 'string' ||
    !/^[a-zA-Z_$][a-zA-Z0-9_$]{0,127}$/.test(name) ||
    STRICT_BINDING_KEYWORDS.has(name) ||
    unsafeKey(name)
  ) {
    fail(
      `${at}.export`,
      'a safe, non-default ASCII JS binding identifier (at most 128 characters)',
    );
  }
}

const FACT_TAGS = ['string', 'number', 'list'] as const;

/** A point's facts may be lists of strings. A section's `schema` cannot be a list. */
function fieldMap<Tag extends string>(
  value: unknown,
  at: string,
  min: number,
  tags: readonly Tag[],
): asserts value is Readonly<Record<string, Tag>> {
  record(value, at);
  let count = 0;
  for (const key in value) {
    const tag = value[key];
    if (!isSegment(key) || typeof tag !== 'string' || !(tags as readonly string[]).includes(tag)) {
      fail(
        at,
        `safe field names with ${tags.slice(0, -1).join(', ')} or ${tags[tags.length - 1]} type tags`,
      );
    }
    count++;
  }
  if (count < min || count > GRAMMAR.maxMembers) fail(at, `${min}–${GRAMMAR.maxMembers} fields`);
}

function keyList(
  value: unknown,
  at: string,
  fields: Fields,
  min: number,
): asserts value is string[] {
  list(value, at, min, GRAMMAR.maxMembers);
  if (!value.length) return;
  const seen = new Set<string>();
  for (const key of value) {
    if (!isSegment(key) || !Object.prototype.hasOwnProperty.call(fields, key) || seen.has(key))
      fail(at, 'distinct keys declared in fields');
    seen.add(key);
  }
}

function definition(v: Obj, at: string, pointOwner?: string): asserts v is Obj & Definition {
  segment(v.id, `${at}.id`);
  const longest = (pointOwner === undefined ? BOUNDS.offer : BOUNDS.point).label;
  if (typeof v.label !== 'string' || v.label.length > longest || v.label.trim() === '')
    fail(`${at}.label`, `a nonblank label of at most ${longest} UTF-16 units`);
  scopedId(v.protocol, `${at}.protocol`, true);
  // The catalogue is the definition of what the host publishes: an offer names it and carries none, and a plugin declares no point with it.
  const named = `${pointOwner === undefined ? 'offer' : 'point'} "${v.id}"`;
  const published = pointOwner === undefined ? publishedProtocol(v.protocol) : undefined;
  if (published !== undefined) {
    if (v.kind !== published.kind)
      fail(`kind of ${named}`, `${published.kind}, the kind of ${published.id}`);
    for (const key of ['fields', 'schema', 'optional']) {
      if (v[key] !== undefined)
        fail(
          `${key} of ${named}`,
          `this member to be omitted: the host publishes the definition of ${published.id}`,
        );
    }

    return;
  }

  const owner = ownerOf(v.protocol);
  if (isReservedOwner(owner) || (pointOwner !== undefined && pointOwner !== owner)) {
    fail(
      `protocol of ${named}`,
      pointOwner === undefined
        ? 'a protocol the host publishes, or a private protocol of a plugin'
        : 'a private protocol of the point owner',
    );
  }

  if (!ownerKind(v.kind)) fail(`${at}.kind`, `one of ${OWNER_KINDS.join(', ')}`);
  fieldMap(v.fields, `${at}.fields`, 0, FACT_TAGS);
  if (v.optional !== undefined) keyList(v.optional, `${at}.optional`, v.fields, 1);
  if (v.kind === 'section') {
    record(v.schema, `${at}.schema`, MEMBERS.schema);
    if (v.schema.label !== 'string' || v.schema.value !== 'string')
      fail(`${at}.schema`, 'exactly {label:"string", value:"string"}');
  } else {
    omitted(v, at, ['schema']);
  }
}

function point(value: unknown, at: string, owner: string): asserts value is Point {
  record(value, at, MEMBERS.point);
  definition(value, at, owner);
  locator(value.contract, `${at}.contract`);
  // What a point of this kind can be placed at is the catalogue's to say.
  if (!isPlacementOf(value.kind, value.placement) || 'hostPoint' in PLACEMENTS[value.placement]) {
    fail(
      `${at}.placement`,
      `${PLACEMENTS_BY_KIND[value.kind].filter((placement) => !('hostPoint' in PLACEMENTS[placement])).join(' or ')} for a ${value.kind}`,
    );
  }
}

/** A command's confirmation is the host's question, in the manifest's words: a message names the offer and the member an author wrote. */
function confirmation(value: unknown, offerId: string): asserts value is Confirm {
  const of = `the confirmation of offer "${offerId}"`;
  record(value, of, MEMBERS.confirm);
  for (const key of ['title', 'body', 'verb'] as const) {
    const text = value[key];
    if (typeof text !== 'string' || text.trim() === '' || text.length > BOUNDS.confirm[key]) {
      fail(`${key} of ${of}`, `a nonblank string of at most ${BOUNDS.confirm[key]} UTF-16 units`);
    }
  }

  if (value.destructive !== undefined && value.destructive !== true)
    fail(`destructive of ${of}`, 'true, or to be omitted');
}

/** What an offer does when it is chosen: the kind of action and what that kind carries. Which kinds a placement takes is the catalogue's, and is checked where the offer is bound. */
function action(value: unknown, at: string, offerId: string): asserts value is Action {
  record(value, at);
  switch (value.kind) {
    case 'info':
    case 'openLinked':
      record(value, at, ['kind']);
      break;
    case 'openView':
      record(value, at, ['kind', 'offer', 'point']);
      // A point of a plugin, or the host's own that the offer's view is bound to.
      if (typeof value.point !== 'string' || hostPointOf(value.point) === undefined)
        scopedId(value.point, `${at}.point`, false);
      segment(value.offer, `${at}.offer`);
      break;
    case 'command':
      record(value, at, ['kind', 'confirm']);
      if (value.confirm !== undefined) confirmation(value.confirm, offerId);
      break;
    case 'action':
      record(value, at, ['kind', 'id']);
      // The resource SDK accepts nonempty UTF-8 action tokens. The JSON reader already checks Unicode.
      if (typeof value.id !== 'string' || value.id.length === 0)
        fail(`${at}.id`, 'a nonempty SDK action ID');
      break;
    default:
      fail(`${at}.kind`, 'info, openView, openLinked, command or action');
  }
}

/** The member of an offer at a point the host declares, which a private offer has not: a whole `order` within the catalogue's range. */
function order(value: Obj, offerId: string): void {
  const hint = value.order;
  if (
    hint !== undefined &&
    (typeof hint !== 'number' ||
      !Number.isInteger(hint) ||
      hint < OFFER_ORDER.min ||
      hint > OFFER_ORDER.max)
  ) {
    fail(
      `order of offer "${offerId}"`,
      `a whole number from ${OFFER_ORDER.min} to ${OFFER_ORDER.max}`,
    );
  }
}

/** What an offer reads through links: the types it names, the relationships it keeps them to, and whether it asks for the links of weak keys. */
/** `said` is how a refusal of a type of the host's names the offer, where the host has the same rule in words of its own. */
function linked(
  value: unknown,
  at: string,
  source: string,
  said = `${at}.kinds`,
): asserts value is Linked {
  record(value, at, MEMBERS.linked);
  if (value.of !== undefined) anotherPlugin(value.of, `${at}.of`, source, 'to be omitted');
  names(value.kinds, `${at}.kinds`, BOUNDS.linked.kinds, BOUNDS.linked.kindsItem);
  if (value.relationships !== undefined)
    names(
      value.relationships,
      `${at}.relationships`,
      BOUNDS.linked.relationships,
      BOUNDS.linked.relationshipsItem,
    );
  if (value.includeWeak !== undefined && value.includeWeak !== true)
    fail(`${at}.includeWeak`, 'true, or to be omitted');
  if ((value.kinds as string[]).some(isHostType)) fail(said, 'a type of the plugin');
}

/** `of` names the plugin whose types are lent: another one, since a plugin's own types are named with no `of`, and never the host. */
function anotherPlugin(value: unknown, at: string, source: string, otherwise: string): void {
  if (!isExtensionOwnerId(value) || value === source)
    fail(at, `the ID of another plugin, or ${otherwise}`);
}

// The host's own types are named under its own name, and no plugin reads links of them.
const isHostType = (kind: string): boolean => kind.startsWith('omniview/');

function names(value: unknown, at: string, most: number, longest: number): void {
  list(value, at, 1, most);
  const seen = new Set<unknown>();
  for (const name of value) {
    if (typeof name !== 'string' || name.trim() === '' || name.length > longest || seen.has(name)) {
      fail(at, `distinct nonblank names of at most ${longest} UTF-16 units`);
    }
    seen.add(name);
  }
}

/** A point of the host whose offers are panels: their rules are with those of the outlet tests. */
const isPanel = (protocol: string): boolean =>
  protocol.startsWith('host/') && protocol.includes('-panel@');

function offer(
  value: unknown,
  at: string,
  source: string,
  outlet: OutletTests | undefined,
): asserts value is Offer {
  record(value, at, MEMBERS.offer);
  definition(value, at);
  const published = publishedProtocol(value.protocol) !== undefined;
  // What a set of facts may be comes with the rules of a panel and a column. It is held before its fields are read.
  if (value.facts !== undefined) {
    if (!outlet) fail(`offer "${value.id}"`, 'its rules');
    const why = outlet.offerFactsRefusal(value);
    if (why) fail(...why);
  }
  // An offer of a protocol the host publishes asks only for facts of the point it is published for.
  keyList(
    value.requests,
    published ? `requests of offer "${value.id}"` : `${at}.requests`,
    factsOf(value),
    0,
  );
  if (value.linked !== undefined) {
    if (value.kind !== 'view' && value.kind !== 'section')
      fail(
        `linked of offer "${value.id}"`,
        'this member to be omitted: only a view or a section offer reads links',
      );
    linked(
      value.linked,
      `${at}.linked`,
      source,
      published ? `linked.kinds of offer "${value.id}"` : undefined,
    );
  }
  if (published) order(value, value.id);
  else if (value.order !== undefined)
    fail(
      `order of offer "${value.id}"`,
      'this member to be omitted: only an offer at a point the host declares has an order',
    );
  if (value.kind === 'menu') {
    if (published && value.action === undefined)
      fail(`action of offer "${value.id}"`, 'what the item does');
    action(value.action, `${at}.action`, value.id);
    if (value.action.kind !== 'info' && value.action.kind !== 'command') return; // No executable export.
  } else if (value.kind === 'item') {
    if (value.action !== undefined) action(value.action, `${at}.action`, value.id);
  } else if (published && value.action !== undefined)
    fail(`action of offer "${value.id}"`, 'this member to be omitted');
  else omitted(value, at, ['action']);
  // What only a column has is checked with its rules, which come with the manifest that writes any of it.
  if (
    value.kind === 'cell' ||
    value.value !== undefined ||
    value.width !== undefined ||
    value.align !== undefined
  ) {
    if (!outlet) fail(`offer "${value.id}"`, 'its rules');
    const why = outlet.cellRefusal(value, source);
    if (why) fail(...why);
  }
  // As for a column: what only a panel has comes with its rules.
  if (value.size !== undefined || value.opens !== undefined || isPanel(value.protocol)) {
    if (!outlet) fail(`offer "${value.id}"`, 'its rules');
    const why = outlet.panelRefusal(value);
    if (why) fail(...why);
  }
  if (value.id === 'default') fail(`${at}.id`, 'a non-default executable export name');
}

function sameFields(a: Fields, b: Fields): boolean {
  if (a === b) return true;
  const keys = Object.keys(a);
  return keys.length === Object.keys(b).length && keys.every((key) => a[key] === b[key]);
}

type Signature = {
  kind: Definition['kind'];
  fields: Fields;
  optional: ReadonlySet<string> | undefined;
};

// Schema on a section is fixed. A protocol ID must have one definition per major.
function remember(v: Definition, at: string, protocols: Map<string, Signature>): void {
  const fields = v.fields;
  if (fields === undefined) return; // Published definitions cannot be supplied by a plugin.
  const { optional } = v;
  const previous = protocols.get(v.protocol);
  if (!previous) {
    protocols.set(v.protocol, { kind: v.kind, fields, optional: optional && new Set(optional) });
  } else if (
    previous.kind !== v.kind ||
    !sameFields(previous.fields, fields) ||
    previous.optional?.size !== optional?.length ||
    optional?.some((key) => !previous.optional?.has(key))
  ) {
    fail(`${at}.protocol`, 'one complete definition per versioned protocol ID');
  }
}

/** The rules of the tests of what an outlet is at, which come in their own chunk: a window reads them with the first manifest and not with its entry. */
export type OutletTests = {
  readonly cellRefusal: (
    offer: Readonly<Record<string, unknown>>,
    source: string,
  ) => readonly [at: string, expected: string] | undefined;
  readonly cellBindingRefusal: (
    offer: Readonly<Record<string, unknown>>,
    when: readonly Comparison[] | undefined,
  ) => readonly [at: string, expected: string] | undefined;
  readonly panelRefusal: (
    offer: Readonly<Record<string, unknown>>,
  ) => readonly [at: string, expected: string] | undefined;
  readonly panelBindingRefusal: (
    offer: Readonly<Record<string, unknown>>,
    target: string,
    when: readonly Comparison[] | undefined,
  ) => readonly [at: string, expected: string] | undefined;
  readonly typeMatches: (selector: string, type: string) => boolean;
  readonly factSetRefusal: (set: unknown, owner?: string) => string | undefined;
  readonly factSetFits: (asked: FactSet, published: FactSet) => boolean;
  readonly offerFactsRefusal: (
    offer: Readonly<Record<string, unknown>>,
  ) => readonly [at: string, expected: string] | undefined;
  readonly refusalOf: (
    test: Readonly<Record<string, unknown>>,
    seen: Set<string>,
    target: string,
    bound: Placement | undefined,
    kind: PlacementKind,
  ) => string | undefined;
  readonly untestable: (test: object, target: string, placement: Placement) => string | undefined;
  readonly wordsOf: (test: Comparison) => string;
  readonly answers: (
    test: Comparison,
    at: Outlet,
    served: ReadonlyMap<string, Connected>,
  ) => boolean | undefined;
  readonly holds: (
    test: Comparison,
    at: Outlet,
    served: ReadonlyMap<string, Connected>,
    placement: object,
  ) => boolean;
  readonly unshown: (
    when: readonly Comparison[] | undefined,
    at: Outlet,
    served: ReadonlyMap<string, Connected>,
  ) => string | undefined;
  readonly neededBy: (when: readonly Comparison[] | undefined, at: Outlet) => string[];
};
export type { Answered, Connected, Outlet, Served };
export const loadOutletTests = (): Promise<OutletTests> => import('./outletTests.js');
/** The reader of a manifest that the strict decoder refuses, for the window: with the rules of the outlet tests, in a chunk of its own. */
export const loadNewer = (): Promise<NewerReader> => import('./newer.js');
export type NewerReader = {
  readonly readExtensionManifest: (installedId: string, json: string) => ReadExtensionManifest;
};
/** A manifest as far as this version understands it. */
export type ReadExtensionManifest = {
  readonly manifest: Manifest;
  /** The places of what was left out, such as `offers.cost.targets[0].when[1].matches`: plain names and positions, never a value. */
  readonly unread: readonly string[];
  /** What a person reads of them: the first places and how many more, and with `why` what was wrong at each, for the author of a plugin. */
  readonly left: (why?: boolean) => string;
  /** The points of this plugin that were left out, as a binding of another plugin names them. */
  readonly points: ReadonlySet<string>;
  /** The rules of the tests of an outlet, which the manifest was read with. */
  readonly rules: OutletTests;
};

/** Checks one point, offer or binding of a manifest, and says whether it holds. The strict decoder holds every one or refuses the manifest; the reader of a later manifest (`newer.ts`) leaves out what does not. */
export type Unit = (
  member: 'points' | 'offers' | 'bindings' | 'facts',
  at: number,
  check: () => void,
) => boolean;
const every: Unit = (_member, _at, check) => {
  check();
  return true;
};

/**
 * `when` is 1–4 AND-ed tests: of a requested field, with the operator its field's type has (`equals` for a string or number, `includes` for a list), of a link to a type of the contributor's own (`linked`), of the type of the
 * resource the outlet is at (`type`) or a label of it (`label`), or of what its connection serves (`serves`). Any kind of offer, at a point that has what is tested: `target` is the point bound, and `bound` its placement where this
 * manifest or the host says it. A message names the offer and the field an author wrote.
 */
function comparisons(
  value: unknown,
  from: Offer,
  target: string,
  bound: Placement | undefined,
  outlet: OutletTests | undefined,
  source: string,
): void {
  list(value, `conditions of offer "${from.id}"`, 1, BOUNDS.binding.when);
  const fields = factsOf(from);
  const seen = new Set<string>();
  for (const [i, comparison] of value.entries()) {
    const test = `condition ${i + 1} of offer "${from.id}"`;
    record(comparison, test, MEMBERS.comparison);
    if (comparison.of !== undefined && comparison.linked === undefined)
      fail(test, '`of` beside `linked` alone');
    if ((comparison.type ?? comparison.serves ?? comparison.label) !== undefined) {
      if (!outlet) fail(test, 'its rules');
      const why = outlet.refusalOf(comparison, seen, target, bound, from.kind);
      if (why) fail(test, why);
      continue;
    }
    if (comparison.linked !== undefined) {
      record(comparison, test, ['linked', 'of']);
      const { linked: kind, of } = comparison;
      if (of !== undefined) anotherPlugin(of, test, source, '`of` to be omitted');
      // A type of one plugin and a type of the same name of another are two tests.
      const once = JSON.stringify(['linked', of ?? null, kind]);
      if (
        typeof kind !== 'string' ||
        kind.trim() === '' ||
        kind.length > BOUNDS.comparison.linked ||
        seen.has(once)
      ) {
        fail(test, `a distinct type, at most ${BOUNDS.comparison.linked} UTF-16 units`);
      }
      if (isHostType(kind)) fail(test, 'a type of the plugin');
      seen.add(once);
      continue;
    }
    const key = comparison.field;
    if (!isSegment(key) || !from.requests.includes(key) || seen.has(key))
      fail(test, 'a distinct field that the offer requests');
    const named = `condition on "${key}" of offer "${from.id}"`;
    const { equals, includes } = comparison;
    if (fields[key] === 'list') {
      if (equals !== undefined) fail(named, 'includes, not equals, for a list field');
      if (typeof includes !== 'string' || includes.length > MAX_LIST_ITEM) {
        fail(
          named,
          `includes to be a string of at most ${MAX_LIST_ITEM} UTF-16 units, the member to find in the list`,
        );
      }
    } else {
      if (includes !== undefined) fail(named, 'equals, not includes, for a string or number field');
      if (
        fields[key] === 'string'
          ? typeof equals !== 'string' || equals.length > BOUNDS.comparison.equals
          : typeof equals !== 'number'
      ) {
        fail(
          named,
          `equals to be the declared scalar type, with strings at most ${BOUNDS.comparison.equals} UTF-16 units`,
        );
      }
    }
    seen.add(key);
  }
}

type From = { offer: Offer; at: string; targets: Set<string> };

/** The point a binding names: one of a plugin's, or one of the points the host declares (`host/status-bar`). A reserved owner has no other point. */
function bindingTarget(value: unknown, at: string, offerId: string): asserts value is string {
  if (typeof value === 'string' && hostPointOf(value) !== undefined) return;
  if (
    typeof value === 'string' &&
    isReservedOwner(value.slice(0, Math.max(value.indexOf('/'), 0)))
  ) {
    fail(
      `target of the binding of offer "${offerId}"`,
      `a point of a plugin, or one of the host's points (${Object.values(HOST_TARGETS).join(', ')})`,
    );
  }

  scopedId(value, at, false);
}

function binding(
  value: unknown,
  at: string,
  source: string,
  points: Map<string, Point>,
  offers: Map<string, From>,
  outlet: OutletTests | undefined,
): void {
  record(value, at, MEMBERS.binding);
  segment(value.offer, `${at}.offer`);
  const from = offers.get(value.offer);
  if (!from) fail(`${at}.offer`, 'a declared local offer');
  const offer = from.offer;
  bindingTarget(value.target, `${at}.target`, offer.id);
  const target = value.target;
  if (from.targets.has(target))
    fail(`binding of offer "${offer.id}" to ${target}`, 'a unique (target, offer) pair');
  const owner = ownerOf(target);
  const to = points.get(target);
  if (owner === source && !to) fail(`${at}.target`, 'a declared point for a same-source binding');
  // What the host publishes binds to the one point of the host it is published for, and what a plugin defines to a point of that plugin.
  const home = HOST_TARGETS[offer.protocol];
  if (home === undefined ? owner !== ownerOf(offer.protocol) : target !== home) {
    fail(
      `target of the binding of offer "${offer.id}"`,
      home === undefined
        ? `a point of ${ownerOf(offer.protocol)}, the owner of its protocol`
        : `${home}, the point of ${offer.protocol}`,
    );
  }
  // remember() already proved equal definitions when protocol IDs match inside this source.
  if (to && to.protocol !== offer.protocol)
    fail(`${at}.target`, 'the exact point protocol for this offer');
  const placed = hostPointOf(target);
  const placement = to?.placement ?? placed?.placement;
  if (value.when !== undefined) comparisons(value.when, offer, target, placement, outlet, source);
  if (offer.kind === 'cell') {
    const why = outlet!.cellBindingRefusal(offer, value.when as Binding['when']);
    if (why) fail(...why);
  }
  if (isPanel(offer.protocol)) {
    const why = outlet!.panelBindingRefusal(offer, target, value.when as Binding['when']);
    if (why) fail(...why);
  }
  // The linked conditions say which types the item opens: without one it would open nothing.
  if (
    offer.kind === 'menu' &&
    offer.action.kind === 'openLinked' &&
    !(value.when as Binding['when'])?.some((test) => test.linked)
  ) {
    fail(`${at}.when`, 'a linked condition');
  }
  if (
    (offer.kind === 'view' || offer.kind === 'section') &&
    offer.linked &&
    placement &&
    !PLACEMENTS[placement].linked
  ) {
    fail(
      `target of the binding of offer "${offer.id}"`,
      `a point whose placement reads links, which a ${placement} does not`,
    );
  }
  if (
    placed !== undefined &&
    (offer.kind === 'item' || offer.kind === 'menu') &&
    offer.action !== undefined &&
    !placementTakes(placed.placement, offer.action.kind)
  ) {
    fail(
      `action of offer "${offer.id}"`,
      `a kind that ${placed.placement} takes (${PLACEMENTS[placed.placement].actions.join(', ')})`,
    );
  }
  // A menu of a plugin's point opens a view at a point of that plugin. A menu of the host's is no plugin's: like an item of a bar, it may open its own view in the sidebar of any.
  if (
    offer.kind === 'menu' &&
    offer.action.kind === 'openView' &&
    placed === undefined &&
    ownerOf(offer.action.point) !== owner
  ) {
    fail(`${at}.target`, 'the same owner as the openView destination');
  }
  // Only the menu of a resource has a page to open a tab of one on: an item of a bar that named such a tab would do nothing.
  const action = offer.kind === 'menu' || offer.kind === 'item' ? offer.action : undefined;
  const opened = action?.kind === 'openView' ? hostPointOf(action.point) : undefined;
  if (opened && PANELS[opened.protocol.id as keyof typeof PANELS]) {
    fail(`action of offer "${offer.id}"`, 'a point whose view is opened, which a panel is not');
  }
  if (opened && !(offer.kind === 'menu' && placed)) {
    fail(
      `target of the binding of offer "${offer.id}"`,
      'host/resource-item, the menu of the resource whose tab it opens',
    );
  }
  from.targets.add(target);
}

export function checkManifest(
  value: unknown,
  installedId: string,
  outlet: OutletTests | undefined,
  unit: Unit = every,
): asserts value is Manifest {
  record(value, 'root', MEMBERS.manifest);
  if (value.schemaVersion !== 2) fail('schemaVersion', '2');
  if (!isExtensionOwnerId(installedId) || value.id !== installedId)
    fail('id', 'the non-reserved installed source ID');
  list(value.points, 'points', 0, BOUNDS.manifest.points);
  list(value.offers, 'offers', 0, BOUNDS.manifest.offers);
  list(value.bindings, 'bindings', 0, BOUNDS.manifest.bindings);

  // What concerns one point, offer, binding or set of facts is checked in its `unit`. What two of them break together (one id twice) refuses the manifest.
  if (value.facts !== undefined) {
    list(value.facts, 'facts', 0, BOUNDS.manifest.facts);
    const published = new Set<string>();
    for (const [i, set] of (value.facts as readonly unknown[]).entries()) {
      const at = `facts[${i}]`;
      const kept = unit('facts', i, () => {
        if (!outlet) fail(at, 'its rules');
        const why = outlet.factSetRefusal(set, installedId);
        if (why) fail(at, why);
      });
      if (!kept) continue;
      const { protocol } = set as FactSet;
      if (published.has(protocol)) fail(at, 'a unique protocol');
      published.add(protocol);
    }
  }
  const protocols = new Map<string, Signature>();
  const points = new Map<string, Point>();
  const locators = new Set<string>();
  for (const [i, p] of (value.points as readonly unknown[]).entries()) {
    const at = `points[${i}]`;
    const kept = unit('points', i, () => {
      point(p, at, installedId);
      remember(p, at, protocols);
    });
    if (!kept) continue;
    const { id, contract } = p as Point;
    const target = `${installedId}/${id}`;
    if (points.has(target)) fail(`${at}.id`, 'a unique local point ID');
    points.set(target, p as Point);
    const locator = `${contract.package}@${contract.version}#${contract.export}`;
    if (locators.has(locator)) fail(`${at}.contract`, 'one point per named package export');
    locators.add(locator);
  }
  const offers = new Map<string, From & { readonly index: number }>();
  for (const [i, o] of (value.offers as readonly unknown[]).entries()) {
    const at = `offers[${i}]`;
    const kept = unit('offers', i, () => {
      offer(o, at, installedId, outlet);
      remember(o, at, protocols);
    });
    if (!kept) continue;
    const { id } = o as Offer;
    if (offers.has(id)) fail(`${at}.id`, 'a unique local offer ID');
    offers.set(id, { offer: o as Offer, at, index: i, targets: new Set() });
  }
  // The names that offers export are one set: the command of an item has a name of its own, and no other offer may have it.
  for (const { offer } of offers.values()) {
    for (const name of offerExports(offer)) {
      if (name !== offer.id && offers.has(name))
        fail(
          `id of offer "${name}"`,
          `an id that is not the export of the command of offer "${offer.id}"`,
        );
    }
  }
  for (const [i, b] of (value.bindings as readonly unknown[]).entries())
    unit('bindings', i, () => binding(b, `bindings[${i}]`, installedId, points, offers, outlet));
  for (const { offer, at, index, targets } of offers.values()) {
    unit('offers', index, () => {
      if (!targets.size) fail(at, 'at least one binding for each offer');
      // A menu's action is always there and an item's may not be: either names the view it opens, which is a local offer of the contributor, bound to the exact point the action names.
      const action = offer.kind === 'menu' || offer.kind === 'item' ? offer.action : undefined;
      if (action?.kind === 'openView') {
        const destination = offers.get(action.offer);
        if (destination?.offer.kind !== 'view') fail(`${at}.action.offer`, 'a local view offer');
        if (!destination.targets.has(action.point))
          fail(
            `${at}.action.point`,
            'an explicit binding of the destination view offer to this exact point',
          );
      }
      // What a heading opens is a view of the plugin's at a point of a plugin, which needs no resource, or, on the page of a resource, a tab the plugin adds to it. It is looked for after the bindings: a view that lost its own is not loaded, and a heading that opened it would open nothing.
      const { opens } = offer as { readonly opens?: string };
      if (opens !== undefined) {
        const view = offers.get(opens);
        const reached =
          view?.offer.kind === 'view' &&
          view.targets.size > 0 &&
          (!view.offer.protocol.startsWith('host/') ||
            (view.offer.protocol === 'host/resource-tab@1' &&
              (offer as { readonly protocol?: string }).protocol === 'host/resource-panel@1'));
        if (!reached)
          fail(
            `opens of offer "${offer.id}"`,
            'a view offer of this plugin at a point of a plugin, or its tab for a panel of a resource',
          );
      }
    });
  }
}

/** Byte readers must cap the artifact at 256 KiB before decoding with fatal UTF-8. This entry never evaluates plugin code. */
// What the offers of one plugin read links of goes to the host as one read for a page, which the host holds to these bounds (`MaxAsks`, `MaxCountTypes`): the strict decoder refuses a plugin over them, and the reader of a later manifest leaves out the parts that are over.
const MAX_LINKED_KINDS = 64;
const MAX_LINKED_ASKS = 32;

export function linkedBounds({ offers, bindings }: Manifest): void {
  const kinds = new Set<string>();
  const asks = new Set<string>();
  const ask = (
    named: readonly string[],
    relationships: readonly string[] | undefined,
    weak: boolean,
    of: string | undefined,
  ): void => {
    for (const kind of named) kinds.add(kind);

    asks.add(
      JSON.stringify([
        [...named].sort(),
        relationships ? [...relationships].sort() : null,
        weak,
        of ?? null,
      ]),
    );
  };

  for (const offer of offers) {
    // A column of what is linked is read by the host on its own, and its type counts among the types a plugin reads links of.
    if (offer.kind === 'cell' && offer.value.linked) kinds.add(offer.value.linked.kind);
    const linked = offer.kind === 'view' || offer.kind === 'section' ? offer.linked : undefined;
    if (linked) ask(linked.kinds, linked.relationships, linked.includeWeak === true, linked.of);
    for (const binding of bindings.filter((one) => one.offer === offer.id)) {
      for (const test of binding.when ?? []) {
        if (test.linked !== undefined)
          ask([test.linked], undefined, linked?.includeWeak === true, test.of);
      }
    }
  }

  if (kinds.size > MAX_LINKED_KINDS)
    fail('linked', `at most ${MAX_LINKED_KINDS} types over all offers and conditions`);
  if (asks.size > MAX_LINKED_ASKS)
    fail('linked', `at most ${MAX_LINKED_ASKS} selections over all offers and conditions`);
}

export function decodeExtensionManifest(
  installedId: string,
  json: string,
  outlet?: OutletTests,
): Manifest {
  const result = parseManifestJson(json);
  checkManifest(result, installedId, outlet);
  linkedBounds(result);
  return result;
}
