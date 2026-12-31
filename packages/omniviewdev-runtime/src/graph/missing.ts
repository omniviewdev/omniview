import { fact, type NodeHint } from './hints';
import { plainName } from './names';
import type { ReadNeighbourhood } from './read';
import type { SceneNode } from './scene';

// Something that a resource names and that the host knows it does not have. It is no resource: it is made of a fact of the resource that names it, and it is drawn only where the host has said both grounds for it, that nothing answers the reference of the resource (`unanswered`) and that every
// type that could is known whole (`listed`). What the host does not say is not known, and draws nothing.

/** What a resource leads to and the host does not have: its name and its kind in the words of the plugin, and the resources that name it. */
export type SceneMissing = {
  readonly id: string;
  readonly name: string;
  readonly kind: string;
  /** The provider and the first of the types that it would be one of: whose picture it is drawn with. */
  readonly provider: string;
  readonly type: string;
  readonly depth: number;
};

/** What a resource leads to that is missing, and the relationship that says so. */
export type Lead = { readonly missing: SceneMissing; readonly relation: string };

/** The start of every id of something missing: no address key begins with it. */
const PREFIX = 'missing\u0000';

/** Reads, of the resources of one answer, what each leads to and the host does not have. Nothing where a bound cut the answer: only the depth of the walk may, for it cuts nothing of a resource that has something unanswered. */
export function leadsOf(
  read: ReadNeighbourhood,
  ids: readonly (string | undefined)[],
): ((node: SceneNode, hint: NodeHint | undefined) => Lead | undefined) | undefined {
  const { listed } = read.coverage;
  if (!listed?.length || read.truncation.causes.some((cause) => cause !== 'depth')) {
    return undefined;
  }

  const unanswered = new Map<string, readonly string[]>();
  for (const [index, node] of read.nodes.entries()) {
    const id = ids[index];
    if (id !== undefined && node.unanswered?.length) {
      unanswered.set(id, node.unanswered);
    }
  }

  return ({ id, depth, resource, attributes, state }, hint) => {
    const open = unanswered.get(id);
    if (open === undefined || state !== 'live') {
      return undefined;
    }

    for (const { fact: named, label, relations, types } of hint?.missing ?? []) {
      const name = plainName(fact(attributes, named));
      if (name === undefined) {
        continue;
      }

      // The first that names something is what the resource leads to: no later entry makes good for what is not known of it.
      const { pluginID, route, reference } = resource;
      const { provider } = reference.address;
      const whole = listed.find(
        ({ plugin, connection }) => plugin === pluginID && connection === route.connection,
      )?.types;
      const [relation] = relations;
      const [type] = types;
      if (
        relation === undefined ||
        type === undefined ||
        !relations.some((one) => open.includes(one)) ||
        !types.every((one) => whole?.includes(one)) ||
        answers(read, ids, id, relations, provider, types)
      ) {
        return undefined;
      }

      return {
        relation,
        missing: {
          id: `${PREFIX}${JSON.stringify([provider, route.connection, label, name])}`,
          name,
          kind: label,
          provider,
          type,
          depth: depth + 1,
        },
      };
    }

    return undefined;
  };
}

/** Whether a line of one of the relationships begins at the resource and ends at a resource of one of the types, or at one that this window may not read. */
function answers(
  read: ReadNeighbourhood,
  ids: readonly (string | undefined)[],
  id: string,
  relations: readonly string[],
  provider: string,
  types: readonly string[],
): boolean {
  for (const edge of read.edges) {
    const near = ids[edge.source] === id ? edge.target : undefined;
    // The hub tells no sense of the link to a stub, so it may begin at either end.
    const far = read.nodes[near ?? (ids[edge.target] === id ? edge.source : -1)];
    if (far === undefined || !relations.includes(edge.type)) {
      continue;
    }

    const address = far.resource.reference?.address;
    if (
      address === undefined ||
      (near !== undefined && address.provider === provider && types.includes(address.type))
    ) {
      return true;
    }
  }

  return false;
}
