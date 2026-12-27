import type { IconName } from '@omniviewdev/kit';
import { decodeExtensionManifest, extensionOfferRole, loadNewer, offerExports, PUBLISHED_PROTOCOLS, type ReadExtensionManifest, type ExtensionEdge, type ExtensionFactSet, type ExtensionHostPoint, type ExtensionManifest, type ExtensionOffer, type ExtensionPoint, type OutletTests, type PublishedProtocol } from '@omniviewdev/runtime/internal/extensions-v2';
import { whenOf } from './extensionDeclarations';
import type { RequiredConnection } from './requirement';

export type { ExtensionEdge, ExtensionFactSet, ExtensionHostPoint, ExtensionOffer, ExtensionPoint } from '@omniviewdev/runtime/internal/extensions-v2';
export type ExtensionFields = Readonly<Record<string, 'string' | 'number' | 'list'>>;

/** What a plugin's manifest says it is drawn by: the image the host serves for it, the brand it is the product of and the glyph its category stands for. It is there for a plugin with no page, which the window holds no other entry of. */
export type SourceMark = { readonly image?: string; readonly brand?: string; readonly glyph?: IconName };

/** One load of one installed plugin. Only the native inventory adapter constructs these rows; a generation string alone is not evidence of a load. */
export type ExtensionSource = {
  readonly id: string;
  readonly generation: string;
  readonly manifest: string;
  readonly ordinaryReady: boolean;
  /** What a person calls the plugin and the version it reports: the words of every sentence about its extensions. */
  readonly name?: string;
  readonly version?: string;
  /** The host could not read the manifest of this load (`extension.error`): the source is refused with this sentence and `manifest` is not decoded. */
  readonly error?: string;
  /** Whether the plugin has a process that serves data (any capability but `ui`), as the inventory says. A contribution's data calls are refused for one that has none; when the inventory does not say, the host is asked and answers. */
  readonly backend?: boolean;
  /** `requires` of its manifest: the types it asks other plugins' connections for. A menu item that fills a parameter is offered on such a type alone. */
  readonly requires?: { readonly connections?: readonly RequiredConnection[] | null } | null | undefined;
  /** The plugin is linked to its source tree (a development link): its dev server serves its interface and each edit of its source is another generation. The Extensions page says so. */
  readonly dev?: boolean;
  readonly mark?: SourceMark;
};

export type DeclaredExtensionPoint = {
  readonly point: string;
  /** A plugin's point, with the contract package it is exported from, or one the host declares, whose contract is the catalogue. */
  readonly declaration: ExtensionPoint | ExtensionHostPoint;
  readonly sourceGeneration: string;
};

type Protocol = {
  readonly key: string;
  readonly fields: ExtensionFields;
  readonly optional: readonly string[];
};
export type PreparedPoint = { readonly info: DeclaredExtensionPoint; readonly protocol: Protocol };
/** `when` is the condition of the binding in the words a person reads; empty where there is none. */
export type PreparedEdge = { readonly name: string; readonly offer: ExtensionOffer; readonly edge: ExtensionEdge; readonly protocol: Protocol; readonly when: string; readonly rules?: OutletTests | undefined };
export type PreparedSource = {
  readonly points: readonly PreparedPoint[];
  readonly edges: readonly PreparedEdge[];
  /** The offers whose code is in the features module and in the views module. One frozen array of each per prepared source: it is the key of the code loaded for it, so a reload never shares it. */
  readonly features: readonly string[];
  readonly views: readonly string[];
  /** The sets of facts of its types that it publishes: by the protocol of each, its whole definition as `factsKey` writes it. */
  readonly facts: ReadonlyMap<string, string>;
  /** What was left out of a manifest made for a later Omniview: the places, and the points among them. */
  readonly newer?: Pick<ReadExtensionManifest, 'left' | 'points'>;
};

/** The lists of the exports of a role whose plugin had parts left out: its modules may hold what was built for those, which nobody asks for. */
export const inPart = new WeakSet<readonly string[]>();

// The bounded canonical decoder built this tree; none of its objects can trap enumeration or property access.
function freezeManifest(value: unknown): void {
  if (value !== null && typeof value === 'object') {
    for (const key of Object.keys(value)) {
      freezeManifest(Reflect.get(value, key));
    }

    Object.freeze(value);
  }
}

function pairs(fields: ExtensionFields) {
  return Object.keys(fields).sort().map(name => [name, fields[name]] as const);
}

// The protocols the host publishes, by id, as the authority holds them: the catalogue is their definition.
const PUBLISHED: Readonly<Record<string, PublishedProtocol>> = PUBLISHED_PROTOCOLS;

/** What a protocol the host publishes is to the authority. An offer built for it and the point the host declares for it have this one definition. */
export function publishedProtocolOf(published: PublishedProtocol): Protocol {
  const optional = [...published.optional].sort();
  return { key: JSON.stringify([published.id, published.kind, pairs(published.fields), optional, null, null]), fields: published.fields, optional };
}

/** A set of facts as one text: its types and its fields, in no order. An offer and the plugin that publishes the set have one definition of each version of it. */
export function factsKey({ types, fields }: ExtensionFactSet): string {
  return JSON.stringify([types.map(({ provider, type }) => `${provider} ${type}`).sort(), pairs(fields)]);
}

/** The offer's set of facts, where it names one. */
export const factsOf = (offer: ExtensionOffer): ExtensionFactSet | undefined => ('facts' in offer ? offer.facts : undefined);

/** The conditions of a binding, after the one that an offer naming a set of facts always has: it is at resources of the set's types. */
export function conditionsOf(offer: ExtensionOffer, when: ExtensionEdge['when']): ExtensionEdge['when'] {
  const set = factsOf(offer);
  return set ? [{ type: set.types }, ...when ?? []] : when;
}

function protocolOf(definition: ExtensionPoint | ExtensionOffer): Protocol {
  // The decoder permits an omitted definition only for what the host publishes, and forbids overriding it: the catalogue holds that definition, not the manifest.
  if (definition.fields === undefined) {
    return publishedProtocolOf(PUBLISHED[definition.protocol]);
  }

  const optional = [...definition.optional ?? []].sort();
  const schema = definition.kind === 'section' ? pairs(definition.schema) : null;
  return { key: JSON.stringify([definition.protocol, definition.kind, pairs(definition.fields), optional, schema]), fields: definition.fields, optional };
}

/** What the `features` module exports: the code of sections, information menus, commands and items (an item's `watch`, and its command when it carries one). */
export function featureExports(manifest: ExtensionManifest): string[] {
  return manifest.offers.filter(offer => extensionOfferRole(offer) === 'features').flatMap(offer => offerExports(offer)).sort();
}

/** The offers whose code is the `views` module. */
export function viewExports(manifest: ExtensionManifest): string[] {
  return manifest.offers.filter(offer => extensionOfferRole(offer) === 'views').flatMap(offer => offerExports(offer)).sort();
}

/** Never opens an asset. The role modules are read, and checked against these names, only when a binding is selected. Nothing where the source is to be prepared again. */
export async function prepareExtensionSource(source: Pick<ExtensionSource, 'id' | 'generation' | 'manifest'>): Promise<PreparedSource | undefined> {
  let manifest: ExtensionManifest;
  let newer: ReadExtensionManifest | undefined;
  try {
    manifest = decodeExtensionManifest(source.id, source.manifest);
  } catch {
    // Refused, or made for a later Omniview, or with tests whose rules are not here: the reader of those comes in its own chunk. Where it does not load, nothing is known of this manifest: it is neither taken nor refused.
    const reader = await loadNewer().catch(() => undefined);
    if (!reader) {
      return undefined;
    }

    newer = reader.readExtensionManifest(source.id, source.manifest); // Throws the refusal of the whole manifest.
    manifest = newer.manifest;
  }

  freezeManifest(manifest);
  const offers = new Map<string, ExtensionOffer>(manifest.offers.map(offer => [offer.id, offer]));
  // The decoder proved one definition per protocol within this source. Compare the full canonical key across sources.
  const definitions = new Map<string, Protocol>();
  function protocol(definition: ExtensionPoint | ExtensionOffer): Protocol {
    let result = definitions.get(definition.protocol);
    if (!result) {
      definitions.set(definition.protocol, result = protocolOf(definition));
    }

    return result;
  }

  const edges = manifest.bindings.map(edge => {
    const offer = offers.get(edge.offer)!; // The canonical decoder resolved every local offer.
    // The rules go with a condition that tests its outlet and is answered: a later manifest is read with them whether or not it has one.
    const conditions = conditionsOf(offer, edge.when);
    const rules = conditions?.some(test => test.type !== undefined || test.label !== undefined || test.serves !== undefined) ? newer?.rules : undefined;
    return { name: `${source.id}/${offer.id}`, offer, edge, protocol: protocol(offer), when: whenOf(conditions, newer?.rules), rules };
  });
  const points = manifest.points.map(declaration => {
    const info = Object.freeze({ point: `${source.id}/${declaration.id}`, declaration, sourceGeneration: source.generation });
    return { info, protocol: protocol(declaration) };
  });
  const features = Object.freeze(featureExports(manifest));
  const views = Object.freeze(viewExports(manifest));
  const part = newer?.unread.length ? newer : undefined;
  if (part) {
    inPart.add(features).add(views);
  }

  const facts = new Map(manifest.facts?.map(set => [set.protocol, factsKey(set)]));
  return { points, edges, features, views, facts, newer: part };
}
