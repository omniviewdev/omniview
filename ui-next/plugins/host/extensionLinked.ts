import type { GraphEdge, GraphLinked, GraphNode } from '@omniviewdev/runtime/models';
import type { LinkedRowV2, LinkedV2, OfferLinkedV2 } from '@omniviewdev/runtime/ui/extensions/v2';

// What a contributor to a page is linked to: one read of the host for each contributor and subject, over the kinds all its offers and conditions name, and what each offer is shown of it.

/** What the host read for one contributor, or why it has nothing yet. The rows are all the contributor's; each offer is shown those it names (`linkedFor`). */
export type LinkedAnswer = LinkedV2;
/** The one read a contributor's offers ask of a page's subject. */
export type LinkedWant = { readonly contributor: string; readonly kinds: readonly string[]; readonly relationships: readonly string[] | undefined; readonly includeWeak: boolean };
/** What one offer bound to a point of the page reads: what it declares, and what its binding's condition asks. */
export type LinkedUse = { readonly contributor: string; readonly linked: OfferLinkedV2 | undefined; readonly when: ReadonlyArray<{ readonly linked?: string | undefined; readonly field?: string | undefined; readonly equals?: unknown }> | undefined };

const LOADING: LinkedAnswer = Object.freeze({ state: 'loading' });
const NO_ROWS: readonly LinkedRowV2[] = Object.freeze([]);

/** One read for each contributor that reads links, with the union of what its offers name. A condition names no relationship, so its contributor's read follows them all. */
export function wantsOf(uses: readonly LinkedUse[]): LinkedWant[] {
  const wants = new Map<string, { kinds: Set<string>; relationships: Set<string> | undefined; includeWeak: boolean }>();
  for (const { contributor, linked, when } of uses) {
    const conditions = when?.flatMap(test => (test.linked === undefined ? [] : [test.linked])) ?? [];
    if (!linked && !conditions.length) {
      continue;
    }

    let want = wants.get(contributor);
    if (!want) {
      wants.set(contributor, want = { kinds: new Set(), relationships: new Set(), includeWeak: false });
    }

    for (const kind of [...linked?.kinds ?? [], ...conditions]) {
      want.kinds.add(kind);
    }

    want.includeWeak ||= linked?.includeWeak === true;
    if (conditions.length || !linked?.relationships) {
      want.relationships = undefined;
    }

    for (const relationship of linked?.relationships ?? []) {
      want.relationships?.add(relationship);
    }
  }

  return [...wants].sort(([a], [b]) => (a < b ? -1 : 1)).map(([contributor, { kinds, relationships, includeWeak }]) => ({
    contributor, kinds: [...kinds].sort(), relationships: relationships && [...relationships].sort(), includeWeak,
  }));
}

const weak = (row: LinkedRowV2): boolean => row.via?.strength === 'weak';

function rowOf(node: GraphNode, edge: GraphEdge, labelOf: (plugin: string, connection: string) => string): LinkedRowV2 | undefined {
  const { pluginID, route, reference, handle } = node.resource;
  if (!handle) {
    return undefined;
  }

  const via = edge.via;
  return Object.freeze({
    relationship: edge.type,
    // The subject is the first position of the answer.
    sense: edge.source === 0 ? 'outgoing' as const : 'incoming' as const,
    ...(via ? { via: Object.freeze({ kind: via.kind, rule: via.rule, strength: via.strength, ...(via.value ? { value: via.value } : {}) }) } : {}),
    plugin: pluginID,
    type: reference.address.type,
    connectionLabel: labelOf(pluginID, route.connection),
    name: reference.address.id,
    displayName: reference.address.id,
    handle,
    interval: Object.freeze({ from: edge.from, to: edge.to }),
  });
}

/** The rows of a linked read of one subject, as a contributor is shown them: each by its handle, with no address. */
export function linkedAnswerOf(result: GraphLinked, labelOf: (plugin: string, connection: string) => string): LinkedAnswer {
  const root = result.roots[0];
  const rows = root?.nodes.flatMap((node, i) => rowOf(node, root.edges[i], labelOf) ?? []) ?? [];
  return Object.freeze({
    state: 'ready', rows: rows.length ? Object.freeze(rows) : NO_ROWS, coverage: result.coverage,
    truncated: result.truncation.truncated || (root !== undefined && root.count.n > root.nodes.length),
  });
}

/** What an offer is shown of its contributor's read: the rows of its kinds and relationships, and the links of weak keys only when it asks for them. */
export function linkedFor(answer: LinkedAnswer | undefined, offer: OfferLinkedV2): LinkedV2 {
  if (answer?.state !== 'ready') {
    return answer ?? LOADING;
  }

  return Object.freeze({
    ...answer,
    rows: Object.freeze(answer.rows.filter(row => offer.kinds.includes(row.type) && (offer.relationships?.includes(row.relationship) ?? true) && (offer.includeWeak === true || !weak(row)))),
  });
}

/**
 * Whether a subject is linked to a kind of a contributor, as a condition asks. It holds with a link of the kind, and while the index that kind comes from is not listed, since what is not known is not absent; so does a read that failed. Before the first answer, and in a window that
 * reads no links, nothing is said.
 */
export function holdsLink(answer: LinkedAnswer | undefined, contributor: string, kind: string, includeWeak: boolean): boolean {
  if (answer?.state !== 'ready') {
    return answer?.state === 'failed';
  }

  return answer.rows.some(row => row.type === kind && (includeWeak || !weak(row))) ||
    (answer.coverage.indexing?.some(index => index.plugin === contributor && index.type === kind && index.state !== 'indexed') ?? false);
}
