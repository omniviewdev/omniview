import type { Scene, SceneEdge, SceneNode } from '@omniviewdev/runtime/api';
import type {
  GraphEdge,
  GraphExplanation,
  GraphNode,
  GraphResource,
  GraphTarget,
} from '@omniviewdev/runtime/models';
import { equalJson } from '../../shell/core/tabs/json';
import type { Json } from '../../shell/core/tabs/types';
import { invalidatesHistoryAccess, problemOf, type Problem } from './problem';
import type { GraphData, HistoryPort } from './types';

export type EdgeExplanationResult =
  | { readonly kind: 'ready'; readonly hop: GraphEdge }
  | { readonly kind: 'unavailable' }
  | { readonly kind: 'failed'; readonly problem: Problem };

export type EdgeExplanationView = EdgeExplanationResult | { readonly kind: 'loading' };
export type ExplainEdge = (originalEdgeId: string) => Promise<EdgeExplanationResult>;

type Scope = {
  readonly data: GraphData;
  readonly scene: Scene<GraphResource>;
  readonly at: string;
  readonly plugin: string;
  readonly connection: string;
};

type Read = NonNullable<HistoryPort['explain']>;
const UNAVAILABLE = { kind: 'unavailable' } as const;
const NO_EXPLANATION = Promise.resolve(UNAVAILABLE);
const CACHE_SIZE = 64;

function admitted(
  node: SceneNode<GraphResource> | undefined,
  scope: Scope,
): node is SceneNode<GraphResource> {
  if (
    node === undefined ||
    node.unobserved ||
    node.unresolved ||
    (scope.data.at === undefined && node.state !== 'live')
  ) {
    return false;
  }

  const { pluginID, route, reference } = node.resource;
  return (
    pluginID === scope.plugin &&
    route.connection === scope.connection &&
    reference.address.authority !== ''
  );
}

function original(scope: Scope, id: string): SceneEdge | undefined {
  const line = scope.scene.edgeById.get(id);
  if (
    line === undefined ||
    line.source === line.target ||
    line.edge.origin !== 'stored' ||
    !scope.scene.edges.some((edge) => edge.id === id)
  ) {
    return undefined;
  }

  // The canvas ID can coalesce declarations with the same type, ends and start.
  const { source, target, type, from } = line.edge;
  let found = false;
  for (const edge of scope.data.read.edges) {
    if (
      edge.source === source &&
      edge.target === target &&
      edge.type === type &&
      edge.from === from
    ) {
      if (found) {
        return undefined;
      }

      found = true;
    }
  }

  return found ? line : undefined;
}

function targetOf({
  resource: { pluginID, route, reference },
}: SceneNode<GraphResource>): GraphTarget {
  return { pluginID, route, reference };
}

function sameEnd(node: GraphNode | undefined, expected: SceneNode<GraphResource>): boolean {
  if (
    node === undefined ||
    node.stub !== undefined ||
    node.unresolved ||
    node.state !== expected.state
  ) {
    return false;
  }

  const { addressKey, pluginID, route, reference } = node.resource;
  const held = expected.resource;
  const a = reference.address;
  const b = held.reference.address;
  return (
    addressKey === held.addressKey &&
    pluginID === held.pluginID &&
    route.connection === held.route.connection &&
    reference.incarnation === held.reference.incarnation &&
    a.authority === b.authority &&
    a.provider === b.provider &&
    a.type === b.type &&
    a.id === b.id &&
    a.scope.length === b.scope.length &&
    a.scope.every(
      ({ dimension, value }, index) =>
        b.scope[index]?.dimension === dimension && b.scope[index]?.value === value,
    )
  );
}

function answerOf(
  answer: GraphExplanation,
  line: SceneEdge,
  source: SceneNode<GraphResource>,
  target: SceneNode<GraphResource>,
): EdgeExplanationResult {
  const [hop] = answer.edges;
  if (
    !answer.related ||
    hop === undefined ||
    answer.edges.length !== 1 ||
    answer.nodes.length !== 2 ||
    hop.source !== 0 ||
    hop.target !== 1 ||
    !sameEnd(answer.nodes[0], source) ||
    !sameEnd(answer.nodes[1], target)
  ) {
    return UNAVAILABLE;
  }

  const { edge } = line;
  // Explain chooses a shortest path, not a relationship. Its one hop can be a
  // different declaration even when the endpoints, relationship and start match.
  return hop.type === edge.type &&
    hop.origin === edge.origin &&
    hop.sense === edge.sense &&
    hop.label === (edge.label ?? '') &&
    hop.from === edge.from &&
    hop.to === edge.to &&
    equalJson(hop.attributes as Json | undefined, edge.attributes as Json | undefined)
    ? { kind: 'ready', hop }
    : UNAVAILABLE;
}

/** One admitted graph revision. Binding it performs no reads; only a mounted disclosure asks about an edge. */
export function edgeExplanations(
  read: Read,
  scope: Scope,
  revoke: () => void,
): { readonly ask: ExplainEdge; readonly stop: () => void } {
  type Entry = {
    readonly answer: Promise<EdgeExplanationResult>;
    readonly finish: (result: EdgeExplanationResult) => void;
    call: ReturnType<Read> | undefined;
  };
  const entries = new Map<string, Entry>();
  let active = true;

  const abort = (entry: Entry): void => {
    entry.finish(UNAVAILABLE);
    try {
      entry.call?.cancel();
    } catch {
      // Even a call that cannot be cancelled may not answer for this scope again.
    }

    entry.call = undefined;
  };

  const stop = (): void => {
    active = false;
    for (const entry of entries.values()) {
      abort(entry);
    }

    entries.clear();
  };

  return {
    stop,
    // The answer is the cached promise itself: every card that shows one relationship holds the same read, which an async function would wrap in another.
    // oxlint-disable-next-line typescript/promise-function-async -- the answer is the cached promise itself, which an async function would wrap in another
    ask: (id) => {
      if (!active) {
        return NO_EXPLANATION;
      }

      const held = entries.get(id);
      if (held !== undefined) {
        entries.delete(id);
        entries.set(id, held);
        return held.answer;
      }

      const line = original(scope, id);
      if (line === undefined) {
        return NO_EXPLANATION;
      }

      const source = scope.scene.byId.get(line.source);
      const target = scope.scene.byId.get(line.target);
      if (!admitted(source, scope) || !admitted(target, scope)) {
        return NO_EXPLANATION;
      }

      if (entries.size >= CACHE_SIZE) {
        const oldest = entries.keys().next();
        if (!oldest.done) {
          const entry = entries.get(oldest.value);
          entries.delete(oldest.value);
          if (entry !== undefined) {
            abort(entry);
          }
        }
      }

      let finish: Entry['finish'] = () => undefined;
      const answer = new Promise<EdgeExplanationResult>((resolve) => {
        finish = resolve;
      });
      const entry: Entry = { answer, finish, call: undefined };
      entries.set(id, entry);

      const refused = (): void => {
        stop();
        revoke();
      };

      const failed = (error: unknown): void => {
        if (!active || entries.get(id) !== entry) {
          return;
        }

        entry.call = undefined;
        if (invalidatesHistoryAccess(error)) {
          refused();
        } else {
          entries.delete(id);
          finish({ kind: 'failed', problem: problemOf(error) });
        }
      };

      try {
        const call = read({ from: targetOf(source), to: targetOf(target), at: scope.at, hops: 1 });
        entry.call = call;
        void Promise.resolve(call).then((reply) => {
          if (!active || entries.get(id) !== entry) {
            return;
          }

          entry.call = undefined;
          if (!reply.related && reply.reason === 'outOfReach') {
            refused();
          } else {
            finish(answerOf(reply, line, source, target));
          }
        }, failed);
      } catch (error) {
        failed(error);
      }

      return answer;
    },
  };
}
