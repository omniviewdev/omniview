import type { LinkedResource, VisualRef } from '@omniviewdev/kit';
import {
  calledOf,
  recordedOfVersion,
  versionAt,
  visualOf,
  type RecordedVersion,
  type RecordedWhen,
  type Scene,
  type SceneEdge,
  type SceneNode,
  type SceneMissing,
  type SceneStub,
} from '@omniviewdev/runtime/api';
import type {
  GraphEndReason,
  GraphHistoryNodeState,
  GraphResource,
  GraphVersion,
} from '@omniviewdev/runtime/models';
import { GRAPH_KIT } from '../kit';
import { INSPECTOR } from '../words';
import { edgeFactsOf, nodeFactsOf, type EdgeFacts, type NodeFacts } from './disclosure';

// What the inspector says of the node or the relationship that is selected, as data: the facts of its identity, its labels, the details the history recorded with the version that was current at the instant shown, and the relationships it
// has in what is drawn. The views draw it with the kit's parts; the words are in `words.ts`. What the history recorded of a version is the runtime's (`recordedOfVersion`). Pure.

/**
 * The resource at the other end of a relationship. `resource` is how a link names it, for the window to find the page that shows it (by no authority: a link outlives it): absent for one that is gone, or whose name holds another object now, which no page can show.
 * `stub`: the end is one that the caller may not read, which has the kind and the mark of its plugin's kind and no name (`name` is empty), and nothing to open.
 */
export type Other = {
  readonly id: string;
  readonly name: string;
  readonly type: string;
  readonly state: GraphHistoryNodeState;
  readonly visual: VisualRef;
  readonly resource: LinkedResource | undefined;
  readonly stub: boolean;
};

/** What a person is told of an end of a relationship by name: its name, and for a stub, which has none, the kind of it in words. */
export const nameOf = (
  end: Pick<Other, 'name' | 'stub' | 'type'>,
  kindName: (type: string) => string,
): string => (end.stub ? INSPECTOR.stubNamed(kindName(end.type)) : end.name);

/** A relationship of the selected node: which way it reads from the node (`out`: the node is its source; `up`: its target), and the other end. */
export type Relation = {
  readonly id: string;
  readonly direction: 'out' | 'up';
  readonly type: string;
  readonly other: Other;
};

/** When a resource that is gone ended, as far as the history knows, and why: the end of its newest version. */
export type Gone = { readonly when: RecordedWhen; readonly reason: GraphEndReason };

/** The end of the newest version of a resource, when it has ended. A version that is current ended nowhere. */
export const goneOf = (newest: GraphVersion | undefined): Gone | undefined =>
  newest !== undefined && newest.to !== ''
    ? { when: { at: newest.to, after: newest.toGap }, reason: newest.endReason }
    : undefined;

/** The versions a read of the node brought, and what they say. `scanCut`: a read named the bound on its work (`scan`), so a version with no gap mark may still have been found after a gap, and a time here may be when a change was found and not when it happened. */
export type Details =
  | { readonly kind: 'loading' }
  | { readonly kind: 'failed' }
  /** No version covers the instant: the history has none of this resource then. */
  | { readonly kind: 'absent' }
  | {
      readonly kind: 'ready';
      readonly recorded: RecordedVersion;
      readonly removed: Gone | undefined;
      readonly scanCut: boolean;
    };

/** What the inspector says of a stub: the mark of its plugin's kind and the kind, and nothing else. There is no name, no link, no fact and no read of versions: nothing is known of the resource, and the page asks nothing about it. */
export type StubInspector = {
  readonly kind: 'stub';
  readonly stub: SceneStub;
  readonly visual: VisualRef;
};

export type NodeInspector = {
  readonly kind: 'node';
  readonly node: SceneNode<GraphResource>;
  readonly visual: VisualRef;
  readonly relations: readonly Relation[];
  /** What the card says of it, made here and by nothing else. */
  readonly facts: NodeFacts;
};

export type EdgeInspector = {
  readonly kind: 'edge';
  readonly edge: SceneEdge;
  readonly source: Other;
  readonly target: Other;
  /** What the card says of it, made here and by nothing else. */
  readonly facts: EdgeFacts;
};

function otherOf(node: SceneNode<GraphResource>): Other {
  const { pluginID, route, reference } = node.resource;
  const { address, incarnation } = reference;
  const resource: LinkedResource | undefined =
    node.state === 'live'
      ? {
          plugin: pluginID,
          connection: route.connection,
          reference: {
            address: {
              provider: address.provider,
              type: address.type,
              scope: address.scope,
              id: address.id,
            },
            ...(incarnation === undefined ? {} : { incarnation }),
          },
        }
      : undefined;
  return {
    id: node.id,
    name: calledOf(node).name,
    type: address.type,
    state: node.state,
    visual: visualOf(node.resource),
    resource,
    stub: false,
  };
}

/** The mark a stub draws, as the scene drew it. */
function visualOfStub(scene: Scene<GraphResource>, stub: SceneStub): VisualRef {
  return scene.nodes.find(({ id }) => id === stub.id)?.visual ?? { fallback: 'box' };
}

/** The end of a relationship that the scene holds: a resource, or a stub. */
function endOf(scene: Scene<GraphResource>, id: string): Other | undefined {
  const node = scene.byId.get(id);
  if (node !== undefined) {
    return otherOf(node);
  }

  const stub = scene.stubs.get(id);
  return stub === undefined
    ? undefined
    : {
        id,
        name: '',
        type: stub.type,
        state: 'live',
        visual: visualOfStub(scene, stub),
        resource: undefined,
        stub: true,
      };
}

/** How a resource of the scene is named to open it: its plugin, connection and reference, for the window to find the page that shows it. Nothing for a stub, a resource that is gone, or an id the scene does not hold. */
export const linkedResourceOf = (
  scene: Scene<GraphResource>,
  id: string,
): LinkedResource | undefined => {
  const node = scene.byId.get(id);
  return node === undefined ? undefined : otherOf(node).resource;
};

/** The stub the canvas has selected. A stub the scene does not draw is no selection. */
export function inspectStub(scene: Scene<GraphResource>, id: string): StubInspector | undefined {
  const stub = scene.stubs.get(id);
  return stub === undefined ? undefined : { kind: 'stub', stub, visual: visualOfStub(scene, stub) };
}

/** What the inspector says of something that a resource leads to and the connection does not have: its name, its kind in the plugin's words, and that it is not found. */
export type MissingInspector = {
  readonly kind: 'missing';
  readonly missing: SceneMissing;
  readonly visual: VisualRef;
};

export function inspectMissing(
  scene: Scene<GraphResource>,
  id: string,
): MissingInspector | undefined {
  const missing = scene.missing.get(id);
  return missing === undefined
    ? undefined
    : {
        kind: 'missing',
        missing,
        visual: scene.nodes.find((node) => node.id === id)?.visual ?? { fallback: 'box' },
      };
}

/** The node the canvas has selected, with the relationships it has in the scene. A node the scene does not hold is no selection. */
export function inspectNode(scene: Scene<GraphResource>, id: string): NodeInspector | undefined {
  const node = scene.byId.get(id);
  if (node === undefined) {
    return undefined;
  }

  const relations: Relation[] = [];
  for (const edge of scene.edgeById.values()) {
    const other =
      edge.source === id || edge.target === id
        ? endOf(scene, edge.source === id ? edge.target : edge.source)
        : undefined;
    if (other !== undefined) {
      relations.push({
        id: edge.id,
        direction: edge.source === id ? 'out' : 'up',
        type: edge.edge.type,
        other,
      });
    }
  }

  relations.sort(
    (a, b) =>
      (a.direction === b.direction ? 0 : a.direction === 'up' ? -1 : 1) ||
      a.type.localeCompare(b.type) ||
      a.other.name.localeCompare(b.other.name),
  );
  return {
    kind: 'node',
    node,
    visual: visualOf(node.resource),
    relations,
    facts: nodeFactsOf(scene, node, relations),
  };
}

/** The relationship the canvas has selected, with its two ends. One whose ends the scene does not hold is no selection. */
export function inspectEdge(scene: Scene<GraphResource>, id: string): EdgeInspector | undefined {
  const edge = scene.edgeById.get(id);
  const source = edge === undefined ? undefined : endOf(scene, edge.source);
  const target = edge === undefined ? undefined : endOf(scene, edge.target);
  return edge === undefined || source === undefined || target === undefined
    ? undefined
    : { kind: 'edge', edge, source, target, facts: edgeFactsOf(edge) };
}

/**
 * What the history says of a node at an instant, from the versions read around it: the version current then, and, for a node that is not live now, the end of its newest version, which is when it was removed or replaced. A read that
 * brought no version for the instant says `absent`, which is not an empty node. `scanCut`: a read named the bound on its work (see `Details`).
 */
export function detailsOf(
  at: string | undefined,
  versions: readonly GraphVersion[],
  newest: GraphVersion | undefined,
  scanCut = false,
): Details {
  const version = versionAt(versions, at, GRAPH_KIT);
  return version === undefined
    ? { kind: 'absent' }
    : { kind: 'ready', removed: goneOf(newest), scanCut, recorded: recordedOfVersion(version) };
}
