import type { DataColor, GraphEdge, GraphEdgeState, GraphKind, GraphMark, GraphNode, GraphNodeState, VisualRef } from '@omniviewdev/kit';
import { resourceKeyOf, unobservedSet } from '../ui/historyScope';
import { resourceVisualKey, typeVisualKey } from '../visuals/keys';
import type { ReadEdge, ReadNeighbourhood, ReadNode, ReadNodeState, ReadReference, ReadResource } from './read';

// A neighbourhood the host read, as the canvas draws it. The host answers with resources and relationships in its own terms (nodes with a signed depth and a state, edges that read from a source to a target in the sense of their relationship); the canvas wants a
// node for each, on the ring of its distance, with the state in a ring and in words. The filters of the page (kinds, relationships, removed resources) are applied here, on what was read: counts are of the whole read, and what a filter leaves out is counted, never
// lost. Pure: the same read, options and words give the same scene. The words are the caller's: this module says none.

/** What a scene says in words. A person's words are the host's and each plugin's own, never this package's. */
export type SceneWords = {
  /** The word on the line of a relationship, in the sense it is declared: it reads from the source to the target. */
  readonly relationship: (type: string) => string;
  /** What a node that is not simply present is called, in the list's State column and to a screen reader: removed, replaced since, last known, or only referenced (`unresolved`: the history holds no state of it). */
  readonly stateLabel: (state: ReadNodeState, unobserved: boolean, unresolved: boolean) => string;
};

export type SceneOptions = {
  readonly hiddenKinds: ReadonlySet<string>;
  readonly hiddenRelationships: ReadonlySet<string>;
  readonly showRemoved: boolean;
  /** The name of a type in the person's words: the plugin's catalog says it, and the type's own token stands in until it has. */
  readonly kindName: (type: string) => string;
  readonly words: SceneWords;
  /** The marks of a comparison, by the id of the node or of the relationship: what is drawn as added, removed or changed. Without them nothing is marked. */
  readonly marks?: { readonly nodes: ReadonlyMap<string, GraphMark>; readonly edges: ReadonlyMap<string, GraphMark> } | undefined;
};

/** A resource that stands for one: a stub names a plugin and a type and has no reference. */
export type NamedResource<Resource extends ReadResource> = Resource & { readonly reference: ReadReference };

/** What the page keeps of a node it draws: the resource, how far it is from the centre, and how it stands. */
export type SceneNode<Resource extends ReadResource = ReadResource> = {
  readonly id: string;
  readonly resource: NamedResource<Resource>;
  /** Signed: negative for what is reached by following relationships up, positive down. */
  readonly depth: number;
  readonly state: ReadNodeState;
  /** Its population was not observed at the instant read: what is drawn is the last known state. */
  readonly unobserved: boolean;
  /** The history holds no state of it at the instant read: a relationship names it, and nothing was recorded of what it is. It is drawn as a resource that is referred to and not recorded, never as one that existed. */
  readonly unresolved: boolean;
};

/** What the page keeps of a relationship it draws. */
export type SceneEdge = {
  readonly id: string;
  readonly edge: ReadEdge;
  /** The ids of the nodes it joins, in the sense of the relationship. */
  readonly source: string;
  readonly target: string;
};

export type SceneKindFacet = { readonly id: string; readonly label: string; readonly count: number; readonly checked: boolean; readonly hue: DataColor; readonly visual: VisualRef };
export type SceneRelationshipFacet = { readonly id: string; readonly label: string; readonly count: number; readonly checked: boolean };

export type Scene<Resource extends ReadResource = ReadResource> = {
  /** The nodes and relationships to draw, after the filters. */
  readonly nodes: readonly GraphNode[];
  readonly edges: readonly GraphEdge[];
  readonly kinds: Readonly<Record<string, GraphKind>>;
  readonly centreId: string;
  /** How many rings have a node on them. */
  readonly steps: number;
  /** What was read, before the filters: the counts of the kinds and the relationships. */
  readonly kindFacets: readonly SceneKindFacet[];
  readonly relationshipFacets: readonly SceneRelationshipFacet[];
  readonly read: { readonly resources: number; readonly relationships: number };
  /** What is drawn. */
  readonly shown: { readonly resources: number; readonly relationships: number };
  /** The nodes the page holds, by the id the canvas uses, for the inspector. */
  readonly byId: ReadonlyMap<string, SceneNode<Resource>>;
  readonly edgeById: ReadonlyMap<string, SceneEdge>;
  /** The centre's population was not observed at the instant: the whole picture is a last known state. */
  readonly centreUnobserved: boolean;
};

/** The hues a type may take, in the data palette. Red is for errors and gray for the muted, so neither is a kind's. */
const HUES: readonly DataColor[] = ['blue', 'green', 'amber', 'purple', 'cyan'];

/** A stable hue for a type: the same token is the same colour in every read, and in every window. */
export function hueOf(type: string): DataColor {
  let sum = 0;
  for (let at = 0; at < type.length; at += 1) {
    sum = (sum * 31 + type.charCodeAt(at)) % 1_000_003;
  }

  return HUES[sum % HUES.length] ?? 'blue';
}

/** What a resource draws: the visual the host assigns to this very resource (`resourceVisualKey` of the address key the history gives it, read through the window's store), then the host's visual of its kind (`type:<provider>/<type>`, with the user's rules and packs), then the kit's box. */
export const visualOf = ({ reference, addressKey }: { readonly reference: { readonly address: { readonly provider: string; readonly type: string } }; readonly addressKey: string }): VisualRef => ({ visual: resourceVisualKey(addressKey), type: typeVisualKey(reference.address.provider, reference.address.type), fallback: 'box' });

/** The value of each identity dimension, in order: where in the connection the resource is (`checkout`). */
const placeOf = ({ reference }: NamedResource<ReadResource>): string => reference.address.scope.map((entry) => entry.value).join(' / ');

const stateOf = (node: SceneNode<ReadResource>): GraphNodeState => (node.unresolved ? 'unknown' : node.unobserved ? 'last-seen' : node.state === 'live' ? 'present' : 'removed');

const edgeStateOf = (edge: SceneEdge, nodes: ReadonlyMap<string, SceneNode<ReadResource>>): GraphEdgeState => {
  if (nodes.get(edge.source)?.unobserved === true || nodes.get(edge.target)?.unobserved === true) {
    return 'last-seen';
  }

  return edge.edge.to === '' ? 'present' : 'removed';
};

export const idOfEdge = (edge: Pick<ReadEdge, 'type' | 'from'>, source: string, target: string): string => JSON.stringify([edge.type, source, target, edge.from]);

/** Whether a node stands for a resource that is drawn: a stub does not. It names a plugin and a type, and nothing in it makes an id, a name or a place. */
const isDrawn = <Resource extends ReadResource>(node: ReadNode<Resource>): node is ReadNode<NamedResource<Resource>> => (node.stub === undefined || node.stub === null) && node.resource.reference !== undefined && node.resource.reference !== null;

/** The scene of a read. A node that is a stub is not in it, and neither is a relationship that reaches one. */
export function sceneOf<Resource extends ReadResource>(read: ReadNeighbourhood<Resource>, options: SceneOptions): Scene<Resource> {
  const missing = unobservedSet(read.coverage.unobserved);
  const all: SceneNode<Resource>[] = [];
  const ids: Array<string | undefined> = [];
  for (const node of read.nodes) {
    if (!isDrawn(node)) {
      ids.push(undefined);
      continue;
    }

    const id = resourceKeyOf(node.resource.reference.address);
    ids.push(id);
    all.push({ id, resource: node.resource, depth: node.depth, state: node.state === '' ? 'removed' : node.state, unobserved: missing.holds(node.resource.reference.address), unresolved: node.unresolved });
  }

  const centre = all[0];
  const allEdges: SceneEdge[] = [];
  const seenEdges = new Set<string>();
  for (const edge of read.edges) {
    const source = ids[edge.source];
    const target = ids[edge.target];
    if (source === undefined || target === undefined) {
      continue;
    }

    const id = idOfEdge(edge, source, target);
    if (!seenEdges.has(id)) {
      seenEdges.add(id);
      allEdges.push({ id, edge, source, target });
    }
  }

  // What each facet counts: the whole read, so a box that was unchecked still says how much it holds.
  const kindCounts = new Map<string, { count: number; first: NamedResource<Resource> }>();
  for (const node of all) {
    const held = kindCounts.get(node.resource.reference.address.type);
    kindCounts.set(node.resource.reference.address.type, { count: (held?.count ?? 0) + 1, first: held?.first ?? node.resource });
  }

  const relationshipCounts = new Map<string, number>();
  for (const { edge } of allEdges) {
    relationshipCounts.set(edge.type, (relationshipCounts.get(edge.type) ?? 0) + 1);
  }

  const kindFacets = [...kindCounts].map(([id, { count, first }]): SceneKindFacet => ({ id, label: options.kindName(id), count, checked: !options.hiddenKinds.has(id), hue: hueOf(id), visual: visualOf(first) })).sort((a, b) => a.label.localeCompare(b.label) || a.id.localeCompare(b.id));
  const relationshipFacets = [...relationshipCounts].map(([id, count]): SceneRelationshipFacet => ({ id, label: options.words.relationship(id), count, checked: !options.hiddenRelationships.has(id) })).sort((a, b) => a.label.localeCompare(b.label) || a.id.localeCompare(b.id));

  // What the filters leave: a node of a kind that is turned off, a removed one when those are turned off, and what only a turned off relationship joined to the centre. The centre itself is never left out.
  const wanted = new Set(all.filter((node) => node === centre || (!options.hiddenKinds.has(node.resource.reference.address.type) && (options.showRemoved || node.state === 'live'))).map((node) => node.id));
  const open = allEdges.filter((edge) => !options.hiddenRelationships.has(edge.edge.type) && wanted.has(edge.source) && wanted.has(edge.target));
  const adjacent = new Map<string, string[]>();
  for (const edge of open) {
    adjacent.set(edge.source, [...(adjacent.get(edge.source) ?? []), edge.target]);
    adjacent.set(edge.target, [...(adjacent.get(edge.target) ?? []), edge.source]);
  }

  const reached = new Set<string>();
  const queue = centre === undefined ? [] : [centre.id];
  while (queue.length > 0) {
    const next = queue.pop();
    if (next === undefined || reached.has(next)) {
      continue;
    }

    reached.add(next);
    queue.push(...(adjacent.get(next) ?? []));
  }

  const nodes = all.filter((node) => reached.has(node.id));
  const byId = new Map(all.map((node) => [node.id, node] as const));
  const shownEdges = open.filter((edge) => reached.has(edge.source) && reached.has(edge.target));
  const kinds: Record<string, GraphKind> = {};
  for (const node of nodes) {
    const type = node.resource.reference.address.type;
    kinds[type] ??= { label: options.kindName(type), hue: hueOf(type), glyph: 'box' };
  }

  const canvasNodes = nodes.map((node): GraphNode => {
    const state = stateOf(node);
    const place = placeOf(node.resource);
    const mark = options.marks?.nodes.get(node.id);
    return {
      id: node.id,
      kind: node.resource.reference.address.type,
      label: node.resource.reference.address.id,
      sublabel: place === '' ? undefined : place,
      step: Math.abs(node.depth),
      state,
      stateLabel: state === 'present' ? undefined : options.words.stateLabel(node.state, node.unobserved, node.unresolved),
      live: node.state === 'live',
      visual: visualOf(node.resource),
      ...(mark === undefined ? {} : { mark }),
    };
  });
  const canvasEdges = shownEdges.map((edge): GraphEdge => {
    const mark = options.marks?.edges.get(edge.id);
    return { id: edge.id, from: edge.source, to: edge.target, label: options.words.relationship(edge.edge.type), state: edgeStateOf(edge, byId), ...(mark === undefined ? {} : { mark }) };
  });
  const rings = nodes.reduce((most, node) => Math.max(most, Math.abs(node.depth)), 1);
  return {
    nodes: canvasNodes,
    edges: canvasEdges,
    kinds,
    centreId: centre?.id ?? '',
    steps: rings,
    kindFacets,
    relationshipFacets,
    read: { resources: all.length, relationships: allEdges.length },
    shown: { resources: canvasNodes.length, relationships: canvasEdges.length },
    byId,
    edgeById: new Map(allEdges.map((edge) => [edge.id, edge] as const)),
    centreUnobserved: Boolean(centre?.unobserved),
  };
}

/** A resource that was drawn and is not in what was read now: the node as it was drawn, what the page held of it, and how it was drawn. */
export type SceneGhost<Resource extends ReadResource = ReadResource> = { readonly id: string; readonly canvas: GraphNode; readonly node: SceneNode<Resource>; readonly kind: GraphKind | undefined };

/** The resource `id` of a scene that was drawn, to be kept when what is read next no longer holds it. Nothing for one the scene does not draw. */
export function ghostOf<Resource extends ReadResource>(scene: Scene<Resource>, id: string): SceneGhost<Resource> | undefined {
  const node = scene.byId.get(id);
  const canvas = scene.nodes.find((candidate) => candidate.id === id);
  return node === undefined || canvas === undefined ? undefined : { id, canvas, node, kind: scene.kinds[canvas.kind] };
}

/**
 * The scene with a ghost drawn in it, as a resource that is gone, where it was and as it was named: it is the "removed" of the canvas, with its words and no action, and what the page says of it (the inspector) says it was removed. The counts of the scene are of what was
 * read, and the ghost was not read: they stay. A scene that holds the resource again is the scene as it is.
 */
export function withGhost<Resource extends ReadResource>(scene: Scene<Resource>, ghost: SceneGhost<Resource>, words: SceneWords): Scene<Resource> {
  if (scene.byId.has(ghost.id)) {
    return scene;
  }

  const gone: GraphNode = { ...ghost.canvas, state: 'removed', stateLabel: words.stateLabel('removed', false, false), live: false, mark: undefined };
  const kinds = ghost.kind === undefined || scene.kinds[gone.kind] !== undefined ? scene.kinds : { ...scene.kinds, [gone.kind]: ghost.kind };
  return { ...scene, nodes: [...scene.nodes, gone], kinds, byId: new Map([...scene.byId, [ghost.id, { ...ghost.node, state: 'removed', unobserved: false, unresolved: false }]]) };
}
