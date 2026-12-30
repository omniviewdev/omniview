import { lowerLinked, lowerValue, lowerWhen, writtenAs } from './lower';
import {
  decodeExtensionManifest,
  extensionOfferRole,
  offerExports,
  publishedProtocol,
  type OutletTests,
  type Placement,
} from '@omniviewdev/runtime/internal/extensions-v2';
import { hostPoints } from '@omniviewdev/runtime/ui/extensions/v2';
import {
  closed,
  equal,
  fail,
  list,
  object,
  sdkData,
  text,
  type Data,
  type DataObject,
  type Role,
} from './data';
import type { StaticGraph } from './static';

/** Shared consts form a DAG. Stop an oversized expansion before JSON.stringify materializes it.
 * These are lower bounds; the canonical decoder still checks the exact encoded bytes. */
function wireJSON(value: DataObject): string {
  let nodes = 0,
    bytes = 0;
  return JSON.stringify(value, function (key: string, item: Data) {
    if (!Array.isArray(this)) {
      bytes += Buffer.byteLength(key);
    }

    if (typeof item === 'string') {
      bytes += Buffer.byteLength(item);
    }

    if (++nodes > 256 * 1024 || bytes > 256 * 1024) {
      fail('manifest exceeds 256 KiB');
    }

    return item;
  });
}

function protocol(value: Data): DataObject {
  const p = object(value, 'protocol');
  closed(p, 'protocol', ['id', 'kind', 'published', 'fields', 'schema', 'optional']);
  const { id, kind, published, ...definition } = p;
  if (published === true) {
    // What the host publishes is the catalogue's: the data must be the SDK's own, and the wire form is its id and kind, since the host holds the definition.
    const known = typeof id === 'string' ? publishedProtocol(id) : undefined;
    if (known === undefined || !equal(p, sdkData(known))) {
      fail('protocol: unknown SDK publication');
    }

    return { protocol: id, kind };
  }

  if (published !== false) {
    fail('protocol: expected a private definition or SDK publication');
  }

  if (definition.optional !== undefined && !list(definition.optional, 'protocol.optional').length) {
    delete definition.optional;
  }

  return { protocol: id, kind, ...definition };
}

function comparable(p: DataObject): DataObject {
  return Array.isArray(p.optional) ? { ...p, optional: [...p.optional].sort() } : p;
}

/** An offer's own members in the order the manifest writes them; `action` and what its protocol says follow. */
const MEMBERS = [
  'label',
  'requests',
  'linked',
  'value',
  'width',
  'align',
  'size',
  'opens',
  'order',
] as const;

/** The reference of a point the host declares, proven by being the SDK's own data and not by what it says it is. Its wire form is its target, `host/<id>`, and it has no contract locator. */
function hostPointRef(
  p: DataObject,
): { ref: string; shape: DataObject; placement: Placement } | undefined {
  const known = Object.values(hostPoints).find((candidate) => equal(p, sdkData(candidate)));
  return (
    known && {
      ref: `${text(p.owner, 'point.owner')}/${text(p.id, 'point.id')}`,
      shape: protocol(p.protocol),
      placement: known.placement,
    }
  );
}

/** A test as the manifest writes it: the selectors of `type` and `serves` are a list, also where an author wrote the one. */
function written(test: Data): Data {
  if (typeof test !== 'object' || Array.isArray(test)) {
    return test;
  }

  const out: DataObject = { ...test };
  for (const member of ['type', 'serves']) {
    if (Object.hasOwn(out, member) && !Array.isArray(out[member])) {
      out[member] = [out[member]];
    }
  }

  return out;
}

/**
 * A set of facts of types as the manifest writes it: its id is its protocol, and its types are a list. The decoder holds the rest. On an offer it has the fields that the offer `requests` and no other (a condition tests a requested one):
 * what the set holds besides is nothing the offer needs of the owner's.
 */
function factSet(value: Data, requests?: readonly Data[]): DataObject {
  const set = object(value, 'facts');
  closed(set, 'facts', ['id', 'kind', 'published', 'types', 'fields']);
  if (set.kind !== 'facts' || set.published !== false) {
    fail('facts: expected a set that defineProtocol made with kind "facts"');
  }

  const { types } = set;
  const fields = object(set.fields, 'facts.fields');
  return {
    protocol: set.id,
    types: Array.isArray(types) ? types : [types],
    fields: requests
      ? Object.fromEntries(Object.entries(fields).filter(([name]) => requests.includes(name)))
      : fields,
  };
}

/** An offer whose set of facts is of other types than its `when.type` names never applies. */
function neverApplies(
  { offers, bindings }: ReturnType<typeof decodeExtensionManifest>,
  outlet: OutletTests,
): string[] {
  return offers.flatMap((offer) => {
    const set = 'facts' in offer ? offer.facts : undefined;
    const named = bindings
      .filter((binding) => binding.offer === offer.id)
      .flatMap((binding) => binding.when ?? [])
      .flatMap((test) => test.type ?? []);
    const meets =
      named.length === 0 ||
      !set ||
      named.some((one) =>
        set.types.some(
          (of) =>
            of.provider === one.provider &&
            (outlet.typeMatches(one.type, of.type) || outlet.typeMatches(of.type, one.type)),
        ),
      );
    return meets
      ? []
      : [
          `offer "${offer.id}": when.type names no type of its set of facts ${set.protocol}, so it never applies.`,
        ];
  });
}

/** What an author is told of offers that request facts of a set: it builds, and behaves in a way that is easy to miss. */
function factWarnings({ offers }: ReturnType<typeof decodeExtensionManifest>): string[] {
  return offers.flatMap((offer) => {
    const set = 'facts' in offer ? offer.facts : undefined;
    if (!set) {
      return [];
    }

    const asked = offer.requests.filter((name) => Object.hasOwn(set.fields, name));
    if (offer.kind === 'menu') {
      return offer.action.kind === 'command' && asked.length > 0
        ? [
            `offer "${offer.id}": a command that requests ${asked.join(', ')} of a set of facts is refused where a value changed after its menu was opened. Request facts that hold still.`,
          ]
        : [];
    }

    // A number of a type's facts is most often a count that moves.
    const numbers = asked.filter((name) => set.fields[name] === 'number');
    return numbers.length > 0
      ? [
          `offer "${offer.id}": a change of ${numbers.join(', ')}, a number of a set of facts, draws a view again (what a person scrolled or typed is lost) and runs a card again. Request it only where the offer shows it.`,
        ]
      : [];
  });
}

/** Whether `requires` of `plugin.yaml` asks `get` for a type of another plugin: the one place that reads what `requires` says. */
function lentTypes(
  requires: unknown,
  outlet: OutletTests,
): (plugin: string, type: string) => boolean {
  type Grant = { readonly operations?: unknown; readonly resource_types?: unknown };
  const written = (
    requires as
      | {
          connections?: ReadonlyArray<
            Grant & { readonly plugin?: unknown; readonly grants?: unknown }
          >;
        }
      | null
      | undefined
  )?.connections;
  const connections = Array.isArray(written) ? written : [];
  return (plugin, type) =>
    connections
      .filter((one) => one?.plugin === plugin)
      .some((one) => {
        if (
          one.grants !== undefined &&
          (one.operations !== undefined || one.resource_types !== undefined)
        ) {
          fail(
            `requires of plugin.yaml: expected operations and resource_types, or grants, for ${plugin}, not both`,
          );
        }

        // The short form is one grant. An operation of one grant never reaches a type of another.
        const grants = (
          Array.isArray(one.grants) ? one.grants : [one]
        ) as ReadonlyArray<Grant | null>;
        return grants.some(
          (grant) =>
            Array.isArray(grant?.operations) &&
            grant.operations.includes('get') &&
            Array.isArray(grant.resource_types) &&
            grant.resource_types.some(
              (selector: unknown) =>
                typeof selector === 'string' && outlet.typeMatches(selector, type),
            ),
        );
      });
}

/** Every type of another plugin that an offer names as linked, in its `linked`, in where a column's value comes from or in a condition, is one that the plugin asks for: without it the offer shows nothing, or "not shared". */
function asked(
  manifest: ReturnType<typeof decodeExtensionManifest>,
  requires: unknown,
  outlet: OutletTests,
): void {
  const lent = lentTypes(requires, outlet);
  const owners = (
    (requires as { connections?: ReadonlyArray<{ readonly plugin?: unknown }> } | null | undefined)
      ?.connections ?? []
  ).map((connection) => String(connection.plugin));
  const hold = (of: string | undefined, types: readonly string[], where: string) => {
    // A type of another plugin written as text would read as one of this plugin's own, and never match.
    for (const type of of === undefined ? types : []) {
      const owner = owners.find((plugin) => lent(plugin, type));
      if (owner !== undefined) {
        fail(
          `${where}: "${type}" is a type of ${owner}: name it with types({ owner, provider, type })`,
        );
      }
    }

    // A type with `*` is never lent: what is lent is asked type by type.
    const unasked =
      of === undefined ? undefined : types.find((type) => type.includes('*') || !lent(of, type));
    if (unasked !== undefined) {
      fail(
        `${where}: "${unasked}" is not among the types that requires of plugin.yaml asks get for, of ${of}`,
      );
    }
  };

  for (const offer of manifest.offers) {
    if (offer.kind === 'cell') {
      if (offer.value.linked) {
        hold(offer.value.linked.of, [offer.value.linked.kind], `offer "${offer.id}": value.linked`);
      }
    } else if ((offer.kind === 'view' || offer.kind === 'section') && offer.linked) {
      hold(offer.linked.of, offer.linked.kinds, `offer "${offer.id}": linked`);
    }
  }

  for (const binding of manifest.bindings) {
    for (const test of binding.when ?? []) {
      if (test.linked !== undefined) {
        hold(test.of, [test.linked], `offer "${binding.offer}": when.linked`);
      }
    }
  }
}

/** Lower only proven point references. The canonical decoder validates external point definitions too:
 * their placement and authority never come from a contributor's guess about a qualified ID. */
export function compileManifest(
  installedId: string,
  descriptor: DataObject,
  graph: StaticGraph,
  outlet: OutletTests,
  requires?: unknown,
): { json: string; roles: Role[]; warnings: string[] } {
  closed(descriptor, 'plugin', ['id', 'points', 'offers', 'facts']);
  if (descriptor.id !== installedId) {
    fail('plugin.id must match plugin.yaml');
  }

  const points: DataObject[] = [],
    offers: DataObject[] = [],
    bindings: DataObject[] = [];
  const verified = new WeakMap<DataObject, DataObject>();
  // The placements each offer is bound at: only here is that of a point of another plugin known.
  const placed = new Map<string, Set<Placement>>();
  const definitions = new Map<string, DataObject>();

  function point(value: Data): {
    ref: string;
    wire: DataObject;
    shape: DataObject;
    placement: Placement;
  } {
    const p = object(value, 'point');
    const locator = graph.locators.get(p);
    if (!locator) {
      fail('point: expected the actual named export of a pinned public contract package');
    }

    const owner = text(p.owner, 'point.owner'),
      ref = `${owner}/${text(p.id, 'point.id')}`;
    const shape = protocol(p.protocol);
    let wire = verified.get(p);
    if (!wire) {
      closed(p, 'point', ['id', 'owner', 'protocol', 'label', 'placement']);
      const { owner: _owner, protocol: _protocol, ...options } = p;
      wire = { ...options, ...shape, contract: { ...locator } };
      decodeExtensionManifest(
        owner,
        wireJSON({ schemaVersion: 2, id: owner, points: [wire], offers: [], bindings: [] }),
        outlet,
      );
      const contract = { placement: p.placement, ...comparable(shape) };
      const previous = definitions.get(ref);
      if (previous && !equal(previous, contract)) {
        fail('target: conflicting definitions of the same published point');
      }

      definitions.set(ref, contract);
      verified.set(p, wire);
    }

    // The decoder above holds the point's placement to the catalogue's.
    return { ref, wire, shape, placement: p.placement as Placement };
  }

  /** The point an offer is bound to: one the host declares, or one of a contract package. */
  function reference(value: Data): { ref: string; shape: DataObject; placement: Placement } {
    return hostPointRef(object(value, 'point')) ?? point(value);
  }

  // A contract package exports sets of facts beside its points: what names a kind of its own is no point.
  for (const imported of graph.importedPoints) {
    if (imported.kind !== 'facts') {
      point(imported);
    }
  }

  if (Object.hasOwn(descriptor, 'points')) {
    for (const value of list(descriptor.points, 'points')) {
      if (object(value, 'point').owner !== installedId) {
        fail('points: cannot publish another owner’s point');
      }

      points.push(point(value).wire);
    }
  }

  const declared = Object.hasOwn(descriptor, 'offers') ? object(descriptor.offers, 'offers') : {};
  for (const [id, value] of Object.entries(declared)) {
    const offer = object(value, 'offer');
    const shape = protocol(offer.protocol);
    const {
      targets,
      protocol: _protocol,
      action: ownAction,
      when: applies,
      linked: links,
      value: source,
      facts: named,
      ...options
    } = offer;
    if (graph.built.get(offer) !== 'defineOffer') {
      fail(`offer "${id}": expected defineOffer`);
    }

    let action = ownAction;
    const requests =
      offer.requests === undefined ? [] : list(offer.requests, `requests of offer "${id}"`);
    // A menu item, and an item of a bar, that opens a view says only which: the point is the one the view's own offer is bound to.
    if (options.opens !== undefined && (shape.kind === 'menu' || shape.kind === 'item')) {
      const opened = text(options.opens, `offer "${id}": opens`);
      const destination = Object.hasOwn(declared, opened)
        ? object(declared[opened], 'offer')
        : undefined;
      if (action !== undefined) {
        fail(`offer "${id}": opens: it opens a view or has an action, not both`);
      }

      if (
        destination === undefined ||
        object(destination.protocol, `offer "${opened}": protocol`).kind !== 'view'
      ) {
        fail(`offer "${id}": opens: "${opened}" is no view offer of this plugin`);
      }

      const [point] = list(destination.targets, 'targets');
      action = { kind: 'openView', point, offer: opened };
      delete (options as Record<string, Data>).opens;
    }

    closed(offer, 'offer', [
      'protocol',
      'targets',
      'label',
      'requests',
      'when',
      'linked',
      'action',
      'value',
      'facts',
      'width',
      'align',
      'order',
      'size',
      'opens',
    ]);
    // The members of an offer stand in one order, whatever order its author or a builder wrote them in: two descriptors that say the same pack to the same bytes.
    const members: DataObject = {
      ...options,
      ...(links === undefined ? {} : { linked: lowerLinked(id, links) }),
      ...(source === undefined ? {} : { value: lowerValue(id, source) }),
    };
    const wire: DataObject = {
      id,
      ...Object.fromEntries(
        MEMBERS.filter((member) => Object.hasOwn(members, member)).map((member) => [
          member,
          members[member],
        ]),
      ),
      ...shape,
      ...(named === undefined ? {} : { facts: factSet(named, requests) }),
    };
    if (action !== undefined) {
      const a = object(action, 'offer.action');
      if (a.kind === 'openView') {
        if (a.point === undefined || a.offer === undefined) {
          fail(
            `offer "${id}": action: openView names a point and an offer; to open a view of your own, write opens: 'its offer id' and no action`,
          );
        }

        const dest = reference(a.point);
        if (dest.shape.kind !== 'view') {
          fail('action.point: expected a published view point');
        }

        wire.action = { ...a, point: dest.ref };
      } else {
        wire.action = a;
      }
    }

    // What the author wrote, as the manifest says it: `when` as a list of tests of the one binding.
    const when = applies === undefined ? undefined : lowerWhen(id, applies, requests).map(written);
    // A column of what another plugin lends stands on that plugin's lists: said of the two keys the author wrote, before the decoder says it of the manifest's.
    const lender = ((members.value as DataObject | undefined)?.linked as DataObject | undefined)
      ?.of;
    const listed = when?.find((test) => (test as DataObject).type !== undefined) as
      | DataObject
      | undefined;
    if (
      shape.kind === 'cell' &&
      typeof lender === 'string' &&
      listed &&
      (listed.type as DataObject[]).some((one) => one.provider !== lender)
    ) {
      fail(
        `offer "${id}": value.linked: its owner is "${lender}", so every type of when.type is one of ${lender}: a column of what a plugin lends is on that plugin's lists`,
      );
    }

    for (const item of list(targets, 'targets')) {
      const p = reference(object(item, 'target'));
      if (!equal(comparable(p.shape), comparable(shape))) {
        fail(`offer "${id}": target.protocol must match the complete offer protocol`);
      }

      for (const test of when ?? []) {
        // Only here is the placement of a point of another plugin known.
        const without =
          typeof test === 'object' && !Array.isArray(test)
            ? outlet.untestable(test, p.ref, p.placement)
            : undefined;
        if (without !== undefined) {
          fail(`offer "${id}": ${writtenAs(test as DataObject)}: expected ${without}`);
        }
      }

      bindings.push({ offer: id, target: p.ref, ...(when ? { when } : {}) });
      placed.set(id, (placed.get(id) ?? new Set()).add(p.placement));
    }

    offers.push(wire);
  }

  const published = Object.hasOwn(descriptor, 'facts')
    ? list(descriptor.facts, 'facts').map((set) => factSet(set))
    : [];
  const json = wireJSON({
    schemaVersion: 2,
    id: installedId,
    points,
    offers,
    bindings,
    ...(published.length > 0 ? { facts: published } : {}),
  });
  const manifest = decodeExtensionManifest(installedId, json, outlet);
  asked(manifest, requires, outlet);
  for (const offer of offers) {
    // A heading opens a view that needs no resource, one at a sidebar; one on the page of a resource may also open the tab the plugin adds to that page.
    const tab =
      typeof offer.opens === 'string' &&
      placed.get(text(offer.id, 'offer.id'))?.has('resource-panel') === true &&
      placed.get(offer.opens)?.has('resource-tab') === true;
    if (typeof offer.opens === 'string' && !tab && !placed.get(offer.opens)?.has('sidebar')) {
      fail(
        `offer "${text(offer.id, 'offer.id')}": opens: expected a view offer of this plugin at a sidebar, or its tab of a resource for a panel of one`,
      );
    }
  }

  const features: Role = { source: 'features.ts', asset: 'extensions.js', exports: [] };
  const views: Role = { source: 'views.tsx', asset: 'views.js', exports: [] };
  for (const offer of manifest.offers) {
    const role = extensionOfferRole(offer);
    if (role !== undefined) {
      (role === 'features' ? features : views).exports.push(
        ...offerExports(offer).map((name) => ({ name, offer: offer.id })),
      );
    }
  }

  return {
    json,
    roles: [features, views].filter((role) => role.exports.length > 0),
    warnings: [...neverApplies(manifest, outlet), ...factWarnings(manifest)],
  };
}
