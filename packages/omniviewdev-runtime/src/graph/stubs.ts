import type { ReadEdge, ReadNode } from './read';

// What a stub is called. A stub stands for a resource that a link reaches and the caller may not read: the hub tells its plugin and its type and nothing else, so nothing in the node names it. What can be seen of it is the resource the link reaches it from (a resource the caller may read, which
// is named by its address key) and what kind of link it is: the kind of key, the rule and its strength. Those make its name, so that the same stub in two reads is one stub, whatever place it has in either, and a resource that comes before it in a later read moves nothing. Never a
// position, and never what the hub withheld.

/** The start of every name of a stub: no address key begins with it, so the name of a stub is never the key of a resource. */
export const STUB_PREFIX = 'stub\u0000';

/** Whether an id is the name of a stub (`stubNamesOf`). */
export const isStubId = (id: string): boolean => id.startsWith(STUB_PREFIX);

/**
 * The name of each stub of a read, by the index of its node. The hub makes one stub for each resource a rule links it from, so no two have one name; an answer that holds two with one name (it never does) gives the later ones a number, so that no two share an id.
 */
export function stubNamesOf(
  nodes: readonly Pick<ReadNode, 'stub' | 'resource'>[],
  edges: readonly Pick<ReadEdge, 'source' | 'target' | 'via'>[],
): ReadonlyMap<number, string> {
  const names = new Map<number, string>();
  const used = new Map<string, number>();
  nodes.forEach((node, index) => {
    if (node.stub === undefined || node.stub === null) {
      return;
    }

    const reached: string[] = [];
    for (const { source, target, via } of edges) {
      if (source !== index && target !== index) {
        continue;
      }

      const far = nodes[source === index ? target : source];
      const key =
        far === undefined || (far.stub !== undefined && far.stub !== null)
          ? ''
          : far.resource.addressKey;
      reached.push(JSON.stringify([key, via?.kind ?? '', via?.rule ?? '', via?.strength ?? '']));
    }

    const name = `${STUB_PREFIX}${JSON.stringify([node.stub.plugin, node.stub.type, reached.sort()])}`;
    const seen = used.get(name) ?? 0;
    used.set(name, seen + 1);
    names.set(index, seen === 0 ? name : `${name}\u0000${String(seen)}`);
  });
  return names;
}
