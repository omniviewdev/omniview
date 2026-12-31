import type {
  CanvasEdge,
  CanvasNode,
  DataColor,
  GraphBoundary,
  GraphChip,
  GraphEdgeRole,
  GraphEdgeState,
  GraphFlowDirection,
  GraphGroup,
  GraphKind,
  GraphLane,
  GraphMark,
  GraphNodeState,
  VisualRef,
} from '@omniviewdev/kit';
import { unobservedSet } from './scope';
import { resourceVisualKey, typeVisualKey } from '../visuals/keys';
import type { GraphChipHint, GraphHints, GraphRelationHint, VisualReader } from '../visuals/types';
import { graphChips } from './graphChips';
import { groupingOf } from './grouping';
import { fact, lineHintOf, nodeHint, type NodeHint } from './hints';
import type { GraphKit } from './kit';
import { leadsOf, type Lead, type SceneMissing } from './missing';
import { calledOf } from './names';
import { flowPolicy, isStatusFact, STATUS_SINCE, type FlowPolicy, type GraphLens } from './lenses';
import type {
  ReadEdge,
  ReadNeighbourhood,
  ReadNode,
  ReadNodeState,
  ReadReference,
  ReadResource,
} from './read';
import { isCoreRelation, isEquivalence, roleOf } from './roles';
import { stubNamesOf } from './stubs';
import { compareText } from '../values';

// The filters apply to the read. A lens then changes how the remaining resources are drawn, not their identities or what the inspector holds.
// Pure: the same read, options and words give the same scene. The words are the caller's: this module says none.

/** What a scene says in words. A person's words are the host's and each plugin's own, never this package's. */
export type SceneWords = {
  /** The word on the line of a relationship, in the sense it is declared: it reads from the source to the target. */
  readonly relationship: (type: string) => string;
  /** What a node that is not simply present is called, in the list's State column and to a screen reader: removed, replaced since, last known, or only referenced (`unresolved`: the history holds no state of it). */
  readonly stateLabel: (state: ReadNodeState, unobserved: boolean, unresolved: boolean) => string;
  /** What a stub is called on its card, in the list's State column and to a screen reader: a resource that a link reaches and the caller may not read. A scene draws stubs only for a caller that gives it: without it a stub is not in the scene, and neither is the relationship that reaches it. */
  readonly stub?: string;
  /** What something that a resource leads to and the host does not have is called, and what that may mean, in the tip of its card, in the list and to a screen reader. A scene draws it only for a caller that gives the words and asks for `missing`. */
  readonly missing?: { readonly label: string; readonly detail: string };
  /** The caller's words for the recorded counts and the whole seconds of age that the host says as chips. Without them it says none. */
  readonly chips?: {
    readonly restarts: (count: number) => string;
    readonly ready: (count: number, desired?: number) => string;
    readonly age: (seconds: number) => string;
  };
};

export type SceneOptions = {
  readonly hiddenKinds: ReadonlySet<string>;
  readonly hiddenRelationships: ReadonlySet<string>;
  readonly showRemoved: boolean;
  /** The name of a type in the person's words: the plugin's catalog says it, and the type's own token stands in until it has. */
  readonly kindName: (type: string) => string;
  readonly words: SceneWords;
  /** Without an explicit layout, a lens draws a flow and no lens draws rings. Select flow without a lens for the types' own defaults. */
  readonly layout?: 'rings' | 'flow' | undefined;
  readonly lens?: GraphLens | undefined;
  /** Personal choices take priority over the selected lens. An empty list explicitly turns grouping off. */
  readonly groupBy?: GraphLens['groupBy'] | undefined;
  readonly fold?: GraphLens['fold'] | undefined;
  /** The window's resolved type visuals. Only reachable, recorded nodes of a flow contribute hints. */
  readonly graphVisuals?: Pick<VisualReader, 'get'> | undefined;
  /** The host's Kit formatter for declared fact units. */
  readonly formatUnit?: GraphKit['formatUnit'];
  /** Opt in only for a fresh read of the current neighbourhood, never a retained or historical answer. Open findings and signal declarations of a live node of a flow are admitted by this and by nothing else. */
  readonly liveStatus?: boolean | undefined;
  /** Draw what a resource leads to and the host does not have (`GraphMissingHint`). Opt in only for a current read of now that is kept current: of any other the host cannot say what is not there. */
  readonly missing?: boolean | undefined;
  /** Keep independently requested history facts in the inspector. This never opts the drawing into live status. */
  readonly recordedStatus?: boolean | undefined;
  /** The caller's Kit guard. An absent or unrecognised role leaves the recorded word unadorned. */
  readonly isStatusRole?: GraphKit['isStatusRole'];
  /** The caller's Kit guard for a step of the severity scale. Without it no badge of findings is drawn. */
  readonly isSeverity?: GraphKit['isSeverity'];
  /** The instant of the picture: the requested instant, or the host-certified watermark of a current read. Never a local clock. Without it, or with a comparison, no chip says an age. */
  readonly pictureAt?: string | undefined;
  /** The kit's reader of an instant: the caller's, like its formatter. Without it `pictureAt` says nothing. */
  readonly parseInstant?: GraphKit['parseInstant'] | undefined;
  /** The marks of a comparison, by the id of the node or of the relationship: what is drawn as added, removed or changed. Without them nothing is marked. */
  readonly marks?:
    | {
        readonly nodes: ReadonlyMap<string, GraphMark>;
        readonly edges: ReadonlyMap<string, GraphMark>;
        /** A comparison can retain a live-looking node from the earlier answer when the other end is only a reference. */
        readonly unknown?: ReadonlySet<string> | undefined;
      }
    | undefined;
};

/** Drawing choices shared by neighbourhoods and graphs that have no centre or reachability filters. */
export type GraphProjectionOptions = Pick<
  SceneOptions,
  | 'kindName'
  | 'words'
  | 'layout'
  | 'lens'
  | 'groupBy'
  | 'fold'
  | 'graphVisuals'
  | 'formatUnit'
  | 'marks'
>;

/** A resource that stands for one: a stub names a plugin and a type and has no reference. */
export type NamedResource<Resource extends ReadResource> = Resource & {
  readonly reference: ReadReference;
};

/** What the page keeps of a node it draws: the resource, how far it is from the centre, and how it stands. */
export type SceneNode<Resource extends ReadResource = ReadResource> = {
  readonly id: string;
  readonly resource: NamedResource<Resource>;
  /** Facts the host supplied for this resource, including any requested by the lens. */
  readonly attributes?: ReadNode['attributes'];
  /** The recorded chips of the card of a flow, as drawn before any live signal chip: the host's first, then the plugin's. */
  readonly chips?: readonly GraphChip[];
  /** The open findings of a live node of a current flow, as its card shows them. */
  readonly findings?: NonNullable<CanvasNode['findings']>;
  /** The plugin's declarations with a threshold that matched this live node of a current flow, by the exact fact each one declares, for the caller to check against the signal catalogue. */
  readonly signalAlerts?: ReadonlyMap<string, GraphChipHint>;
  /** Signed: negative for what is reached by following relationships up, positive down. */
  readonly depth: number;
  readonly state: ReadNodeState;
  /** Its population was not observed at the instant read: what is drawn is the last known state. */
  readonly unobserved: boolean;
  /** The history holds no state of it at the instant read: a relationship names it, and nothing was recorded of what it is. It is drawn as a resource that is referred to and not recorded, never as one that existed. */
  readonly unresolved: boolean;
};

/**
 * A node that stands for a resource that a link reaches and the caller may not read: the plugin and the kind of it, and nothing else. It is never a resource, so it is not among the nodes of `Scene.byId`, has no reference, and nothing is read of it or opened from it.
 * Its id is made of what can be seen of it (`stubNamesOf`): the resource the link reaches it from, its plugin and type, and the kind, rule and strength of the link. Never its place in the read, and never what the hub withheld.
 */
export type SceneStub = {
  readonly id: string;
  readonly plugin: string;
  readonly type: string;
  readonly depth: number;
};

/** What the page keeps of a relationship it draws. */
export type SceneEdge = {
  readonly id: string;
  readonly edge: ReadEdge;
  /** The ids of the nodes it joins, in the sense of the relationship. */
  readonly source: string;
  readonly target: string;
};

/** The ends are node ids. A graph that already knows them needs no neighbourhood indices or synthetic read interval. */
export type GraphProjectionEdge = Pick<SceneEdge, 'id' | 'source' | 'target'> & {
  readonly edge: Pick<ReadEdge, 'type' | 'sense' | 'to' | 'via'>;
};

export type SceneKindFacet = {
  readonly id: string;
  readonly label: string;
  readonly count: number;
  readonly checked: boolean;
  readonly hue: DataColor;
  readonly visual: VisualRef;
};
export type SceneRelationshipFacet = {
  readonly id: string;
  readonly label: string;
  readonly count: number;
  readonly checked: boolean;
};

/** The canvas data for a graph, with or without a centre. */
export type GraphProjection = {
  /** The nodes and relationships to draw. */
  readonly nodes: readonly CanvasNode[];
  readonly edges: readonly CanvasEdge[];
  readonly kinds: Readonly<Record<string, GraphKind>>;
  /** Structure for a flow. Rings have no frames, boundaries, lanes or spine. */
  readonly groups: readonly GraphGroup[];
  readonly boundaries: readonly GraphBoundary[];
  readonly lanes: readonly GraphLane[];
  readonly direction: GraphFlowDirection;
  readonly spine: readonly GraphEdgeRole[];
};

export type Scene<Resource extends ReadResource = ReadResource> = GraphProjection & {
  readonly centreId: string;
  /** Incident roles in a flow, after user filters but before the lens hides lines. Equivalence and unavailable endpoints don't offer lenses. */
  readonly centreRoles?: readonly GraphEdgeRole[];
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
  /** The stubs that are drawn, by the id the canvas uses: apart from `byId`, because a stub is no resource. A relationship of `edgeById` can end at one. */
  readonly stubs: ReadonlyMap<string, SceneStub>;
  /** What is drawn as missing, by the id the canvas uses: apart from `byId`, because it is no resource. It is in no count, and no relationship of `edgeById` ends at it. */
  readonly missing: ReadonlyMap<string, SceneMissing>;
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
export const visualOf = ({
  reference,
  addressKey,
}: {
  readonly reference: { readonly address: { readonly provider: string; readonly type: string } };
  readonly addressKey: string;
}): VisualRef => ({
  visual: resourceVisualKey(addressKey),
  type: typeVisualKey(reference.address.provider, reference.address.type),
  fallback: 'box',
});

/** The value of each identity dimension, in order: where in the connection the resource is (`checkout`). */
const placeOf = ({ reference }: NamedResource<ReadResource>): string =>
  reference.address.scope.map((entry) => entry.value).join(' / ');

const stateOf = (node: SceneNode<ReadResource>): GraphNodeState =>
  node.unresolved
    ? 'unknown'
    : node.unobserved
      ? 'last-seen'
      : node.state === 'live'
        ? 'present'
        : 'removed';

function statusOf(
  attributes: ReadNode['attributes'],
  isStatusRole: GraphKit['isStatusRole'],
): CanvasNode['status'] {
  const label = fact(attributes, 'status');
  // A role alone has no provider word for the card or its accessible name.
  if (typeof label !== 'string' || label.trim() === '') {
    return undefined;
  }
  const role = fact(attributes, 'statusRole');
  return typeof role === 'string' && isStatusRole !== undefined && isStatusRole(role)
    ? { label, role }
    : { label };
}

// A retained answer can still contain these facts after opt-out: the word, the role and the time of the status. Withhold them from every visual
// projection without reading the old values or dropping other independently requested facts.
function withoutStatus<Resource extends ReadResource>(
  node: SceneNode<Resource>,
): SceneNode<Resource> {
  const facts = node.attributes;
  if (
    facts === undefined ||
    (!Object.hasOwn(facts, 'status') &&
      !Object.hasOwn(facts, 'statusRole') &&
      !Object.hasOwn(facts, STATUS_SINCE))
  ) {
    return node;
  }
  let attributes: Record<string, unknown> | undefined;
  for (const name in facts) {
    if (!isStatusFact(name) && Object.hasOwn(facts, name)) {
      attributes ??= Object.create(null) as Record<string, unknown>;
      attributes[name] = facts[name];
    }
  }
  return { ...node, attributes };
}

const edgeStateOf = (
  edge: GraphProjectionEdge,
  nodes: ReadonlyMap<string, SceneNode<ReadResource>>,
): GraphEdgeState => {
  if (nodes.get(edge.source)?.unobserved === true || nodes.get(edge.target)?.unobserved === true) {
    return 'last-seen';
  }

  return edge.edge.to === '' ? 'present' : 'removed';
};

export const idOfEdge = (
  edge: Pick<ReadEdge, 'type' | 'from'>,
  source: string,
  target: string,
): string => JSON.stringify([edge.type, source, target, edge.from]);

/** Whether a node stands for a resource that is drawn: a stub does not. It names a plugin and a type, and nothing in it makes an id, a name or a place. */
const isDrawn = <Resource extends ReadResource>(
  node: ReadNode<Resource>,
): node is ReadNode<NamedResource<Resource>> =>
  (node.stub === undefined || node.stub === null) &&
  node.resource.reference !== undefined &&
  node.resource.reference !== null;

/**
 * The badge of a card: the count of open findings, above zero, and the highest step of the one severity scale, as the hub says it. Text that is no step of the scale says nothing, and neither does a value of another type:
 * nothing is coerced, and only these two fields are kept. Without the kit's guard no step can be told from any other text.
 */
function findingMark(
  value: ReadNode['findings'],
  isSeverity: GraphKit['isSeverity'],
): CanvasNode['findings'] {
  if (
    !value ||
    isSeverity === undefined ||
    !Object.hasOwn(value, 'count') ||
    !Object.hasOwn(value, 'severity')
  ) {
    return undefined;
  }
  const { count, severity } = value;
  return Number.isSafeInteger(count) &&
    count > 0 &&
    typeof severity === 'string' &&
    isSeverity(severity)
    ? { count, severity }
    : undefined;
}

const byIdentity = (a: { readonly id: string }, b: { readonly id: string }): number =>
  compareText(a.id, b.id);
const NONE: readonly never[] = [];

// A plugin's relation can join two other types. Collect declarations from the visible types only, once per type in stable node order.
// A conditional type hint, in contrast, must be matched against each resource's own recorded facts.
function hintsOf(
  nodes: readonly SceneNode[],
  visuals: Pick<VisualReader, 'get'>,
  formatUnit: SceneOptions['formatUnit'],
  current: boolean,
) {
  const types = new Map<string, GraphHints | null>();
  let hints: Map<string, NodeHint> | undefined;
  let roles: Map<string, GraphRelationHint> | undefined;
  let hasTiers = false;
  for (const node of nodes) {
    if (node.unresolved) {
      continue;
    }
    const { provider, type } = node.resource.reference.address;
    const key = typeVisualKey(provider, type);
    let graph = types.get(key);
    if (graph === undefined) {
      graph = visuals.get(key)?.graph ?? null;
      types.set(key, graph);
      if (graph?.relations?.length) {
        roles ??= new Map();
        for (const relation of graph.relations) {
          if (!roles.has(relation.type) && !isCoreRelation(relation.type)) {
            roles.set(relation.type, relation);
          }
        }
      }
    }
    if (graph?.types?.length) {
      const hint = nodeHint(
        graph,
        node.attributes,
        formatUnit,
        current && node.state === 'live' && !node.unobserved,
      );
      if (hint !== undefined) {
        hints ??= new Map();
        hints.set(node.id, hint);
        hasTiers ||= hint.tier !== undefined;
      }
    }
  }
  return { hints, roles, hasTiers };
}

/** The scene of a read. A node that is a stub is a node of its own (`Scene.stubs`), never a resource, when the caller gives the words for one (`SceneWords.stub`): it is no part of the counts of what was read, of the kinds, or of what the page holds of resources. Without the words it is not in the scene. */
export function sceneOf<Resource extends ReadResource>(
  read: ReadNeighbourhood<Resource>,
  options: SceneOptions,
): Scene<Resource> {
  const lens = flowPolicy(options);
  const missing = unobservedSet(read.coverage.unobserved);
  let reported: Map<string, NonNullable<ReadNode['findings']>> | undefined;
  const all: SceneNode<Resource>[] = [];
  const ids: Array<string | undefined> = [];
  const stubbed = new Map<string, SceneStub>();
  const named = options.words.stub === undefined ? undefined : stubNamesOf(read.nodes, read.edges);
  for (const [index, node] of read.nodes.entries()) {
    if (node.stub !== undefined && node.stub !== null) {
      const id = named?.get(index);
      ids.push(id);
      if (id !== undefined) {
        stubbed.set(id, { id, plugin: node.stub.plugin, type: node.stub.type, depth: node.depth });
      }

      continue;
    }

    if (!isDrawn(node)) {
      ids.push(undefined);
      continue;
    }

    const id = node.resource.addressKey;
    ids.push(id);
    const held: SceneNode<Resource> = {
      id,
      resource: node.resource,
      depth: node.depth,
      state: node.state === '' ? 'removed' : node.state,
      unobserved: missing.holds(node.resource.reference.address),
      unresolved: node.unresolved,
      ...(node.unresolved || node.attributes === undefined ? {} : { attributes: node.attributes }),
    };
    all.push(held);
    if (Object.hasOwn(node, 'findings') && node.findings) {
      (reported ??= new Map()).set(id, node.findings);
    }
  }

  const centre = all[0];
  const edgeById = new Map<string, SceneEdge>();
  for (const edge of read.edges) {
    const source = ids[edge.source];
    const target = ids[edge.target];
    if (source === undefined || target === undefined) {
      continue;
    }

    const id = idOfEdge(edge, source, target);
    if (!edgeById.has(id)) {
      edgeById.set(id, { id, edge, source, target });
    }
  }

  // What each facet counts: the whole read, so a box that was unchecked still says how much it holds.
  const kindCounts = new Map<string, { count: number; first: NamedResource<Resource> }>();
  for (const node of all) {
    const held = kindCounts.get(node.resource.reference.address.type);
    kindCounts.set(node.resource.reference.address.type, {
      count: (held?.count ?? 0) + 1,
      first: held?.first ?? node.resource,
    });
  }

  const relationshipCounts = new Map<string, number>();
  for (const { edge } of edgeById.values()) {
    relationshipCounts.set(edge.type, (relationshipCounts.get(edge.type) ?? 0) + 1);
  }

  const kindFacets = [...kindCounts]
    .map(([id, { count, first }]): SceneKindFacet => ({
      id,
      label: options.kindName(id),
      count,
      checked: !options.hiddenKinds.has(id),
      hue: hueOf(id),
      visual: visualOf(first),
    }))
    .sort((a, b) => a.label.localeCompare(b.label) || a.id.localeCompare(b.id));
  const relationshipFacets = [...relationshipCounts]
    .map(([id, count]): SceneRelationshipFacet => ({
      id,
      label: options.words.relationship(id),
      count,
      checked: !options.hiddenRelationships.has(id),
    }))
    .sort((a, b) => a.label.localeCompare(b.label) || a.id.localeCompare(b.id));

  // What the filters leave: a node of a kind that is turned off, a removed one when those are turned off, and what only a turned off relationship joined to the centre. The centre itself is never left out.
  const adjacent = new Map<string, string[]>();
  for (const node of all) {
    if (
      node === centre ||
      (!options.hiddenKinds.has(node.resource.reference.address.type) &&
        (options.showRemoved || node.state === 'live'))
    ) {
      adjacent.set(node.id, []);
    }
  }

  for (const stub of stubbed.values()) {
    if (!options.hiddenKinds.has(stub.type)) {
      adjacent.set(stub.id, []);
    }
  }

  const open: SceneEdge[] = [];
  for (const edge of edgeById.values()) {
    const source = adjacent.get(edge.source);
    const target = adjacent.get(edge.target);
    if (
      source === undefined ||
      target === undefined ||
      options.hiddenRelationships.has(edge.edge.type)
    ) {
      continue;
    }

    source.push(edge.target);
    target.push(edge.source);
    open.push(edge);
  }

  // A Set visits newly added neighbours once, including those reached through more than one path.
  const reached = new Set(centre === undefined ? [] : [centre.id]);
  for (const id of reached) {
    for (const next of adjacent.get(id) ?? NONE) {
      reached.add(next);
    }
  }

  // An unavailable centre cannot promote a neighbour to a new source of current facts.
  const centreKey = ids[0] === undefined || stubbed.has(ids[0]) ? undefined : ids[0];
  const observed =
    centreKey !== undefined && centre !== undefined && !centre.unresolved && !centre.unobserved;
  const liveStatus = options.liveStatus === true && observed && centre.state === 'live';
  const recordedStatus = options.recordedStatus === true && observed;
  const byId = new Map<string, SceneNode<Resource>>();
  const nodes: SceneNode<Resource>[] = [];
  for (const node of all) {
    const visible = reached.has(node.id);
    const admitted =
      (liveStatus || recordedStatus) &&
      visible &&
      !node.unresolved &&
      !node.unobserved &&
      options.marks?.nodes.get(node.id) !== 'removed' &&
      !options.marks?.unknown?.has(node.id);
    const drawing = admitted && liveStatus && node.state === 'live' ? node : withoutStatus(node);
    byId.set(node.id, admitted && recordedStatus ? node : drawing);
    if (visible) {
      nodes.push(drawing);
    }
  }
  const connections = open.filter((edge) => reached.has(edge.source) && reached.has(edge.target));
  const drawnStubs = [...stubbed.values()].filter((stub) => reached.has(stub.id)).sort(byIdentity);
  const projection = projectVisible(
    lens === undefined ? nodes : nodes.sort(byIdentity),
    connections,
    byId,
    options,
    lens,
    centreKey,
    liveStatus,
    observed,
    reported,
    drawnStubs,
    options.missing === true && options.marks === undefined ? leadsOf(read, ids) : undefined,
  );
  const { missing: absent, leads, ...drawing } = projection;
  const rings = drawnStubs.reduce(
    (most, stub) => Math.max(most, Math.abs(stub.depth)),
    nodes.reduce((most, node) => Math.max(most, Math.abs(node.depth)), 1),
  );
  return {
    ...drawing,
    centreId: centre?.id ?? '',
    steps: rings,
    kindFacets,
    relationshipFacets,
    read: { resources: all.length, relationships: edgeById.size },
    shown: {
      resources: drawing.nodes.length - drawnStubs.length - absent.size,
      relationships: drawing.edges.length - leads,
    },
    byId,
    stubs: new Map(drawnStubs.map((stub) => [stub.id, stub])),
    missing: absent,
    edgeById,
    centreUnobserved: Boolean(centre?.unobserved),
  };
}

/** What a stub draws: the kind in the person's words and the mark of the plugin's kind, and nothing of a resource: no name, place, status, chip, activity or action. */
const stubNodeOf = (
  stub: SceneStub,
  options: Pick<GraphProjectionOptions, 'kindName' | 'words'>,
  flow: boolean,
): CanvasNode => ({
  id: stub.id,
  kind: stub.type,
  label: options.kindName(stub.type),
  step: flow ? stub.depth : Math.abs(stub.depth),
  state: 'unknown',
  ...(options.words.stub === undefined ? {} : { stateLabel: options.words.stub }),
  live: false,
  visual: { type: typeVisualKey(stub.plugin, stub.type), fallback: 'box' },
});

/** The key of a kind of missing things among the kinds of a drawing: never a type, so that no filter names it. */
const kindOfMissing = ({ kind }: SceneMissing): string => `missing\u0000${kind}`;

/** What is missing draws its name, its kind in the plugin's words, and that it is not found, as something to look at. There is nothing to open. */
const missingNodeOf = (
  missing: SceneMissing,
  { label, detail }: NonNullable<SceneWords['missing']>,
): CanvasNode => ({
  id: missing.id,
  kind: kindOfMissing(missing),
  label: missing.name,
  identifier: detail,
  step: missing.depth,
  state: 'present',
  stateLabel: label,
  status: { role: 'attention', label },
  fold: { dock: false },
  live: false,
  visual: { type: typeVisualKey(missing.provider, missing.type), fallback: 'box' },
});

/** Draw the supplied resources, including disconnected ones. Only connections between supplied ids can contribute to the picture. */
export function projectGraph(
  nodes: readonly SceneNode[],
  edges: readonly GraphProjectionEdge[],
  options: GraphProjectionOptions,
): GraphProjection {
  const lens = flowPolicy(options);
  const byId = new Map<string, SceneNode>();
  for (const node of nodes) {
    byId.set(node.id, node);
  }
  const connections = edges.filter(({ source, target }) => byId.has(source) && byId.has(target));
  const {
    missing: _missing,
    leads: _leads,
    ...projection
  } = projectVisible(
    lens === undefined ? nodes : [...nodes].sort(byIdentity),
    connections,
    byId,
    options,
    lens,
  );
  return projection;
}

// Flow nodes arrive in stable id order. The filtered connections are private to this projection. A graph with no centre (`projectGraph`) draws no live status: only a fresh read of the current neighbourhood opts in, and `sceneOf` says so.
function projectVisible(
  nodes: readonly SceneNode[],
  connections: GraphProjectionEdge[],
  byId: Map<string, SceneNode>,
  options: GraphProjectionOptions &
    Partial<
      Pick<
        SceneOptions,
        'isStatusRole' | 'isSeverity' | 'pictureAt' | 'parseInstant' | 'hiddenRelationships'
      >
    >,
  lens: FlowPolicy | undefined,
  centreId?: string,
  liveStatus = false,
  observed = false,
  reported?: ReadonlyMap<string, NonNullable<ReadNode['findings']>>,
  stubs: readonly SceneStub[] = NONE,
  leadOf?: (node: SceneNode, hint: NodeHint | undefined) => Lead | undefined,
): GraphProjection & Pick<Scene, 'centreRoles' | 'missing'> & { readonly leads: number } {
  if (lens !== undefined) {
    connections.sort(byIdentity);
  }

  // Open findings and signal declarations belong to a fresh read of the present, drawn as one picture: never a comparison, which has two.
  const current = liveStatus && lens !== undefined && options.marks === undefined;
  // The host's chips say recorded facts of a flow whose centre was read. An age needs the picture's own instant, which a comparison has two of.
  const chipWords = lens !== undefined && observed ? options.words.chips : undefined;
  const pictureAt =
    chipWords !== undefined && options.marks === undefined && options.pictureAt !== undefined
      ? options.parseInstant?.(options.pictureAt)
      : undefined;
  const advice =
    lens !== undefined && options.graphVisuals !== undefined
      ? hintsOf(nodes, options.graphVisuals, options.formatUnit, current)
      : undefined;
  const kinds: Record<string, GraphKind> = {};
  for (const node of nodes) {
    const type = node.resource.reference.address.type;
    kinds[type] ??= { label: options.kindName(type), hue: hueOf(type), glyph: 'box' };
  }

  for (const { type } of stubs) {
    kinds[type] ??= { label: options.kindName(type), hue: hueOf(type), glyph: 'box' };
  }

  const relations =
    lens === undefined || typeof lens.relations === 'string' ? undefined : new Set(lens.relations);
  const centreRoles: GraphEdgeRole[] | undefined =
    lens !== undefined && centreId !== undefined ? [] : undefined;
  const canvasEdges: CanvasEdge[] = [];
  const led = new Map<string, SceneMissing>();
  let lines: readonly GraphProjectionEdge[] = connections;
  if (leadOf !== undefined && options.words.missing !== undefined) {
    for (const node of nodes) {
      const lead = leadOf(node, advice?.hints?.get(node.id));
      if (lead !== undefined && options.hiddenRelationships?.has(lead.relation) !== true) {
        const { id, depth } = lead.missing;
        const before = led.get(id);
        led.set(id, before !== undefined && before.depth <= depth ? before : lead.missing);
        const line: GraphProjectionEdge = {
          id: JSON.stringify([lead.relation, node.id, id]),
          source: node.id,
          target: id,
          edge: { type: lead.relation, sense: 'forward', to: '' },
        };
        lines = [...lines, line];
      }
    }
  }
  const missing = new Map<string, SceneMissing>();
  let leads = 0;
  let constrainTiers = advice?.hasTiers ?? false;
  for (const line of lines) {
    const { id, source, target, edge } = line;
    // The host already oriented source and target by sense. Only the role may turn the drawing around; IDs and marks stay on the original relationship.
    const declared = advice?.roles?.get(edge.type);
    const drawing = lens !== undefined && declared === undefined ? roleOf(edge.type) : undefined;
    const role = declared?.role ?? drawing?.role;
    const equivalent = lens !== undefined && isEquivalence(edge.type);
    // A stub, like a node that is only referred to, is an unavailable end: a relationship that reaches it offers no lens.
    const from = byId.get(source);
    const to = byId.get(target);
    if (
      centreRoles &&
      role !== undefined &&
      !equivalent &&
      source !== target &&
      (source === centreId || target === centreId) &&
      !centreRoles.includes(role) &&
      from !== undefined &&
      to !== undefined &&
      !from.unresolved &&
      !to.unresolved
    ) {
      centreRoles.push(role);
    }
    if (
      (relations !== undefined && !relations.has(edge.type)) ||
      (lens?.relations === 'spine' &&
        (equivalent || role === undefined || !lens.spine.includes(role)))
    ) {
      continue;
    }

    const reverse = declared === undefined ? drawing?.reverse : declared.first === 'target';
    if (declared !== undefined && lens?.spine.includes(declared.role)) {
      constrainTiers = true;
    }
    const strength = edge.via?.strength;
    const mark = options.marks?.edges.get(id);
    // Of the end that the relationship begins at, however the drawing is turned.
    const ink = lineHintOf(advice?.hints?.get(source), edge.type);
    const absent = led.get(target);
    if (absent !== undefined) {
      missing.set(target, absent);
      leads += 1;
    }
    canvasEdges.push({
      id,
      from: reverse ? target : source,
      to: reverse ? source : target,
      label: options.words.relationship(edge.type),
      state: edgeStateOf(line, byId),
      ...(role === undefined ? {} : { role }),
      ...(equivalent ? { equivalent: true } : {}),
      ...(equivalent || (lens !== undefined && edge.sense === 'symmetric')
        ? { directed: false }
        : {}),
      ...(strength === 'weak' || strength === 'strong' ? { strength } : {}),
      ...(mark === undefined ? {} : { mark }),
      ...(ink === undefined ? {} : { tone: ink.tone, meaning: ink.label }),
    });
  }

  // Frames use the read's orientation, including relationships the lens doesn't draw. Tier constraints use only the drawn spine.
  // A stub is in no frame, lane or tier: the grouping is of resources, and sees only the connections between them.
  const between =
    stubs.length === 0
      ? connections
      : connections.filter(({ source, target }) => byId.has(source) && byId.has(target));
  const spine = constrainTiers
    ? stubs.length === 0 && leads === 0
      ? canvasEdges
      : canvasEdges.filter(({ from, to }) => byId.has(from) && byId.has(to))
    : undefined;
  const grouping =
    lens === undefined
      ? undefined
      : groupingOf(lens, nodes, between, options.kindName, hueOf, advice?.hints, spine);
  const canvasNodes = nodes.map((node): CanvasNode => {
    const state = stateOf(node);
    const status = liveStatus ? statusOf(node.attributes, options.isStatusRole) : undefined;
    const called = calledOf(node);
    const place = lens !== undefined && node.unresolved ? '' : placeOf(node.resource);
    const mark = options.marks?.nodes.get(node.id);
    const groupId = grouping?.groupIds.get(node.id);
    const tier = grouping?.tiers.get(node.id);
    const hint = advice?.hints?.get(node.id);
    const fold =
      lens?.fold ?? (hint?.fold === undefined ? undefined : { stackAt: hint.fold.atLeast });
    // A node that was not observed or has no state here keeps the plugin's chips as before and gets none from the host. Only a resource that exists has an age.
    const chips = graphChips(
      node.attributes,
      hint?.chips,
      node.unobserved || node.unresolved ? undefined : chipWords,
      node.state === 'live' ? pictureAt : undefined,
    );
    const findings =
      current && node.state === 'live' && !node.unresolved && !node.unobserved
        ? findingMark(reported?.get(node.id), options.isSeverity)
        : undefined;
    const signalAlerts = hint?.signalAlerts;
    if (chips || findings || signalAlerts) {
      // Keep the inspector's original resource and recorded fields, not a filtered drawing or a frame summary.
      byId.set(node.id, {
        ...(byId.get(node.id) ?? node),
        ...(chips && { chips }),
        ...(findings && { findings }),
        ...(signalAlerts && { signalAlerts }),
      });
    }
    return {
      id: node.id,
      kind: node.resource.reference.address.type,
      label: called.name,
      sublabel: place === '' ? undefined : place,
      ...(called.id === undefined ? {} : { identifier: called.id }),
      step: lens === undefined ? Math.abs(node.depth) : node.depth,
      ...(groupId === undefined ? {} : { groupId }),
      ...(tier === undefined ? {} : { tier }),
      ...(fold === undefined ? {} : { fold }),
      ...(hint?.form === undefined ? {} : { form: hint.form }),
      ...(chips && { chips }),
      ...(findings && { findings }),
      ...(status === undefined ? {} : { status }),
      state,
      stateLabel:
        state === 'present'
          ? undefined
          : options.words.stateLabel(node.state, node.unobserved, node.unresolved),
      live: node.state === 'live',
      visual: visualOf(node.resource),
      ...(mark === undefined ? {} : { mark }),
    };
  });
  const words = options.words.missing;
  const absent = words === undefined ? NONE : [...missing.values()].sort(byIdentity);
  for (const one of absent) {
    kinds[kindOfMissing(one)] = { label: one.kind, hue: 'amber', glyph: 'box' };
  }
  return {
    missing,
    leads,
    nodes:
      stubs.length === 0 && absent.length === 0
        ? canvasNodes
        : [
            ...canvasNodes,
            ...stubs.map((stub): CanvasNode => stubNodeOf(stub, options, lens !== undefined)),
            ...absent.map((one): CanvasNode => missingNodeOf(one, words!)),
          ],
    edges: canvasEdges,
    kinds,
    groups: grouping?.groups ?? NONE,
    boundaries: grouping?.boundaries ?? NONE,
    lanes: grouping?.lanes ?? NONE,
    direction: lens?.direction ?? 'right',
    spine: lens?.spine ?? NONE,
    ...(centreRoles === undefined ? {} : { centreRoles }),
  };
}

/** A resource that was drawn and is not in what was read now: the node as it was drawn, what the page held of it, and how it was drawn. */
export type SceneGhost<Resource extends ReadResource = ReadResource> = {
  readonly id: string;
  readonly canvas: CanvasNode;
  readonly node: SceneNode<Resource>;
  readonly kind: GraphKind | undefined;
};

/** The resource `id` of a scene that was drawn, to be kept when what is read next no longer holds it. Nothing for one the scene does not draw. */
export function ghostOf<Resource extends ReadResource>(
  scene: Scene<Resource>,
  id: string,
): SceneGhost<Resource> | undefined {
  const node = scene.byId.get(id);
  const canvas = scene.nodes.find((candidate) => candidate.id === id);
  return node === undefined || canvas === undefined
    ? undefined
    : { id, canvas, node, kind: scene.kinds[canvas.kind] };
}

/**
 * The scene with a ghost drawn in it, as a resource that is gone, where it was and as it was named: it is the "removed" of the canvas, with its words and no action, and what the page says of it (the inspector) says it was removed. The counts of the scene are of what was
 * read, and the ghost was not read: they stay. A scene that holds the resource again is the scene as it is.
 */
export function withGhost<Resource extends ReadResource>(
  scene: Scene<Resource>,
  ghost: SceneGhost<Resource>,
  words: SceneWords,
): Scene<Resource> {
  if (scene.byId.has(ghost.id)) {
    return scene;
  }

  // A resource that is gone has nothing live to say: neither the facts that the lens projected, nor a badge, nor a signal's declaration. The inspector keeps what was recorded of it.
  const { status: _status, chips: _chips, findings: _findings, ...canvas } = ghost.canvas;
  const { chips: _recorded, findings: _reported, signalAlerts: _alerts, ...held } = ghost.node;
  const lostGroup =
    canvas.groupId !== undefined && !scene.groups.some((group) => group.id === canvas.groupId);
  const gone: CanvasNode = {
    ...canvas,
    ...(lostGroup ? { groupId: undefined } : {}),
    state: 'removed',
    stateLabel: words.stateLabel('removed', false, false),
    live: false,
    mark: undefined,
  };
  const kinds =
    ghost.kind === undefined || scene.kinds[gone.kind] !== undefined
      ? scene.kinds
      : { ...scene.kinds, [gone.kind]: ghost.kind };
  return {
    ...scene,
    nodes: [...scene.nodes, gone],
    kinds,
    byId: new Map([
      ...scene.byId,
      [
        ghost.id,
        { ...withoutStatus(held), state: 'removed', unobserved: false, unresolved: false },
      ],
    ]),
  };
}
