import {
  instantOf,
  parseInstant,
  type ChangeListRow,
  type GraphMark,
  type TimeBand,
  type TimeSpan,
} from '@omniviewdev/kit';
import type {
  GraphChanges,
  GraphEdge,
  GraphNeighbourhood,
  GraphNode,
  GraphResource,
} from '@omniviewdev/runtime/models';
import {
  calledOf,
  idOfEdge,
  isStubId,
  membersOf,
  stubNamesOf,
  visualOf,
  type Scene,
} from '@omniviewdev/runtime/api';
import { unobservedSet } from '@omniviewdev/runtime/ui/v2';
import { COMPARE } from '../words';
import { linksIncomplete } from './links';

// The neighbourhood of a resource at two times, and the changes between them, as one picture: the resources and relationships of both, each marked as added (not there at the earlier time), removed (not there at the later one) or changed (there at both, with
// a change between them), or replaced (there at both, and the name holds another object at the later time, as the incarnation each read gives it says). The marks say only what the reads let them say. A resource that is absent from one read because its population was not observed then is not marked: that it was not there is unknown, not known. A resource drawn without a mark
// is not shown to be unchanged unless the changes were read to the end (`changesCut` says they were not), and a resource that was joined to the centre only for a while between the two times is in neither read, so it is not here at all: the page says that
// limit in its own words wherever a comparison is shown. Pure.

/** What the host answered: the neighbourhood at each time, and the pages of changes in the window between them. `changesCut`: the changes were read only as far as the page's bound on them, and more exist. */
export type CompareRead = {
  readonly a: GraphNeighbourhood;
  readonly b: GraphNeighbourhood;
  readonly changes: readonly GraphChanges[];
  readonly changesCut: boolean;
};

export type CompareMarks = {
  readonly nodes: ReadonlyMap<string, GraphMark>;
  readonly edges: ReadonlyMap<string, GraphMark>;
};

export type CompareData = {
  /** The earlier time, and the later: an instant, or `live`. */
  readonly a: string;
  readonly b: string;
  /** The union of the two neighbourhoods, in the shape of one, for the scene. */
  readonly read: GraphNeighbourhood;
  readonly marks: CompareMarks;
  /**
   * The ids of the resources that are at both times as two objects: the name held one at the earlier time and holds another at the later one, as the incarnation each read gives it says. A read that names no incarnation for a resource says nothing of it, so it is never here.
   * The canvas has no mark of its own for them and draws the mark of a change; the page counts them as replaced and not as changed, and compares none of their versions, since what was recorded of one is not an earlier version of the other.
   */
  readonly replaced: ReadonlySet<string>;
  /** The ids of the resources that are in one read only and whose population was not observed at the time of the other, and of those that a read holds only because a relationship names them: they are drawn as last known, with no mark. */
  readonly unknown: ReadonlySet<string>;
  readonly counts: {
    readonly added: number;
    readonly removed: number;
    readonly changed: number;
    readonly replaced: number;
    readonly unknown: number;
  };
  readonly changes: readonly GraphChanges[];
  readonly changesCut: boolean;
  /** The bounds that cut the neighbourhood at each time. */
  readonly truncation: { readonly a: readonly string[]; readonly b: readonly string[] };
  /** A change was found after a gap, so the time it happened at is not known. */
  readonly undated: boolean;
  /** Which of the two times is before the history starts: nothing is known of it, so nothing is marked added or removed against it. */
  readonly beforeStart: { readonly a: boolean; readonly b: boolean };
  /** The links of one of the two reads are not all the links there are (`linksIncomplete`: the index of keys is not complete, or a read of a past time left out what only the live index knows), so a link that is missing may only be unknown. */
  readonly linksIncomplete: boolean;
  /** Which resources the later read holds (`membersOf`): what the changes of the axis are scoped to, since the host reads them for the resources of the neighbourhood. */
  readonly members: string;
};

type Keyed = {
  readonly id: string;
  readonly source: string;
  readonly target: string;
  readonly edge: GraphEdge;
};

const edgesOf = (side: GraphNeighbourhood, keys: readonly string[]): Keyed[] =>
  side.edges.flatMap((edge) => {
    const source = keys[edge.source];
    const target = keys[edge.target];
    return source === undefined || target === undefined
      ? []
      : [{ id: idOfEdge(edge, source, target), source, target, edge }];
  });

/** The incarnation each node of a read has, by the key of its address: the object that held the name at the time read. Nothing is kept of a node whose read names none (a plugin that gives none, a resource that only a relationship names). */
const objectsOf = (
  side: GraphNeighbourhood,
  keys: readonly string[],
): ReadonlyMap<string, string> => {
  const objects = new Map<string, string>();
  side.nodes.forEach((node, index) => {
    const incarnation = node.resource.reference?.incarnation ?? '';
    if (incarnation !== '') {
      objects.set(keys[index] ?? '', incarnation);
    }
  });
  return objects;
};

/**
 * What a node of a read is called in the union of two: the key of its address. A stub stands for a resource that the caller may not read and names none: it is called by what can be seen of it (`stubNamesOf`: the resource the link reaches it from, its plugin and type, and the
 * kind, rule and strength of the link), so the same stub at both times is one node, and a link to one that was added or removed is marked as any relationship is. No mark is made of the stub itself: it is no resource, and nothing says what it is.
 */
const keysOf = (side: GraphNeighbourhood): string[] => {
  const named = stubNamesOf(side.nodes, side.edges);
  return side.nodes.map((node, index) => named.get(index) ?? node.resource.addressKey);
};

export function compareOf(
  read: CompareRead,
  ends: { readonly a: string; readonly b: string },
): CompareData {
  const keysA = keysOf(read.a);
  const keysB = keysOf(read.b);
  const objectsA = objectsOf(read.a, keysA);
  const objectsB = objectsOf(read.b, keysB);
  // A resource is there at a time when the read of that time holds it, whatever state the read gives it: that state says how it stands now, not then. A resource that a read holds only because a relationship names it (the history holds no state of it
  // then) is not there in that sense, and is not known to be missing either: it is neither added nor removed, but unknown.
  const inA = new Set(keysA);
  const inB = new Set(keysB);
  const referredA = new Set(
    read.a.nodes.filter((node) => node.unresolved).map((node) => node.resource.addressKey),
  );
  const referredB = new Set(
    read.b.nodes.filter((node) => node.unresolved).map((node) => node.resource.addressKey),
  );

  // The nodes of the union: those of the later time as it read them, then what only the earlier one had. The root first, the rest by distance from it.
  const merged = new Map<string, GraphNode>();
  read.b.nodes.forEach((node, index) => {
    merged.set(keysB[index] ?? '', node);
  });
  read.a.nodes.forEach((node, index) => {
    const key = keysA[index] ?? '';
    const held = merged.get(key);
    // Of a resource that one read holds only as referred to, the read that holds a state of it draws it.
    if (held === undefined || (held.unresolved && !node.unresolved)) {
      merged.set(key, node);
    }
  });
  const rootKey = keysB[0] ?? keysA[0] ?? '';
  const ordered = [...merged].sort(([one, a], [other, b]) =>
    one === rootKey ? -1 : other === rootKey ? 1 : Math.abs(a.depth) - Math.abs(b.depth),
  );
  const indexOf = new Map(ordered.map(([key], index) => [key, index] as const));

  const edgesA = edgesOf(read.a, keysA);
  const edgesB = edgesOf(read.b, keysB);
  const idsA = new Set(edgesA.map((edge) => edge.id));
  const idsB = new Set(edgesB.map((edge) => edge.id));
  const unionEdges = new Map<string, Keyed>();
  for (const edge of [...edgesB, ...edgesA]) {
    if (!unionEdges.has(edge.id)) {
      unionEdges.set(edge.id, edge);
    }
  }

  const union: GraphNeighbourhood = {
    ...read.b,
    nodes: ordered.map(([, node]) => node),
    edges: [...unionEdges.values()].flatMap(({ edge, source, target }) => {
      const from = indexOf.get(source);
      const to = indexOf.get(target);
      return from === undefined || to === undefined ? [] : [{ ...edge, source: from, target: to }];
    }),
  };

  const modified = new Set<string>();
  let undated = false;
  for (const page of read.changes) {
    for (const change of page.nodes) {
      if (change.kind === 'modified') {
        modified.add(change.resource.addressKey);
      }

      undated ||= change.atGap !== '';
    }

    undated ||= page.edges.some((change) => change.atGap !== '');
  }

  const missingA = unobservedSet(read.a.coverage.unobserved);
  const missingB = unobservedSet(read.b.coverage.unobserved);
  const nodes = new Map<string, GraphMark>();
  const replaced = new Set<string>();
  const unknown = new Set<string>();
  for (const [key, node] of merged) {
    if (isStubId(key)) {
      continue;
    }

    if (referredA.has(key) || referredB.has(key)) {
      unknown.add(key);
      continue;
    }

    const address = node.resource.reference.address;
    const earlier = inA.has(key);
    const later = inB.has(key);
    if (earlier && later) {
      // Two objects held the name: what the earlier one was is not an earlier state of the later one, so the two are not compared, whatever the changes between them say. Only an incarnation each read names can say so.
      const was = objectsA.get(key);
      const is = objectsB.get(key);
      const another = was !== undefined && is !== undefined && was !== is;
      if (another) {
        replaced.add(key);
      }

      if (another || modified.has(key)) {
        nodes.set(key, 'changed');
      }
    } else if (later) {
      if (read.a.coverage.beforeHistoryStart || missingA.holds(address)) {
        unknown.add(key);
      } else {
        nodes.set(key, 'added');
      }
    } else if (read.b.coverage.beforeHistoryStart || missingB.holds(address)) {
      unknown.add(key);
    } else {
      nodes.set(key, 'removed');
    }
  }

  const edges = new Map<string, GraphMark>();
  for (const [id, edge] of unionEdges) {
    if ((idsA.has(id) && idsB.has(id)) || unknown.has(edge.source) || unknown.has(edge.target)) {
      continue;
    }

    edges.set(id, idsB.has(id) ? 'added' : 'removed');
  }

  const count = (mark: GraphMark): number =>
    [...nodes.values()].filter((held) => held === mark).length;
  return {
    a: ends.a,
    b: ends.b,
    read: union,
    marks: { nodes, edges },
    replaced,
    unknown,
    // A replaced resource carries the mark of a change and is counted by itself.
    counts: {
      added: count('added'),
      removed: count('removed'),
      changed: count('changed') - replaced.size,
      replaced: replaced.size,
      unknown: unknown.size,
    },
    changes: read.changes,
    changesCut: read.changesCut,
    truncation: { a: read.a.truncation.causes, b: read.b.truncation.causes },
    undated,
    beforeStart: { a: read.a.coverage.beforeHistoryStart, b: read.b.coverage.beforeHistoryStart },
    linksIncomplete: linksIncomplete(read.a.coverage) || linksIncomplete(read.b.coverage),
    members: membersOf(read.b),
  };
}

/**
 * The scene of a comparison with the resources that were replaced called so, in the words of the list and of a screen reader: the canvas draws them with the mark of a change, which is all it has for them. What the scene already says of a node (it was replaced since
 * the later time too) stays.
 */
export function sayReplaced(
  scene: Scene<GraphResource>,
  replaced: ReadonlySet<string>,
): Scene<GraphResource> {
  if (replaced.size === 0) {
    return scene;
  }

  return {
    ...scene,
    nodes: scene.nodes.map((node) =>
      replaced.has(node.id) && node.stateLabel === undefined
        ? { ...node, stateLabel: COMPARE.mark.replaced }
        : node,
    ),
  };
}

/** The stretches of the window in which nothing was observed, from the bands of the axis, cut to the window. Not known (`undefined`) while the bands are not. */
export function gapsIn(
  bands: readonly TimeBand[] | undefined,
  window: TimeSpan,
): readonly TimeSpan[] | undefined {
  const start = parseInstant(window.from);
  const end = parseInstant(window.to);
  if (bands === undefined || start === undefined || end === undefined) {
    return undefined;
  }

  return bands.flatMap((band): TimeSpan[] => {
    const from = parseInstant(band.span.from);
    const to = parseInstant(band.span.to);
    if (
      band.kind !== 'not-observed' ||
      from === undefined ||
      to === undefined ||
      to <= start ||
      from >= end
    ) {
      return [];
    }

    return [{ from: instantOf(from < start ? start : from), to: instantOf(to > end ? end : to) }];
  });
}

/** What a row of the list of changes stands for in the picture, so that choosing the row can choose it there. */
export type RowTarget =
  | { readonly kind: 'node'; readonly id: string }
  | {
      readonly kind: 'edge';
      readonly type: string;
      readonly source: string;
      readonly target: string;
    };

export type ChangeRows = {
  readonly rows: readonly ChangeListRow[];
  readonly targets: ReadonlyMap<string, RowTarget>;
};

const timeOf = (
  at: string,
  gap: string,
): { readonly at: string } | { readonly between: TimeSpan } =>
  gap === '' ? { at } : { between: { from: gap, to: at } };

/**
 * The changes of the window as the list of changes draws them, newest first, and the stretches in which nothing was observed in the window (`gaps`) in line among them: a change that happened in one is not dated, and a gap says that what changed in it is unknown,
 * not absent.
 */
export function changeRowsOf(input: {
  readonly changes: readonly GraphChanges[];
  readonly gaps: readonly TimeSpan[];
  readonly kindName: (type: string) => string;
  readonly relationshipName: (type: string) => string;
  /** What a resource is called: a change holds no fact of it, so the picture that is drawn says it. */
  readonly nodes: GraphNeighbourhood['nodes'];
}): ChangeRows {
  const { changes, gaps, kindName, relationshipName, nodes } = input;
  const names = new Map(
    nodes.flatMap((node) =>
      node.stub === undefined ? [[node.resource.addressKey, calledOf(node).name] as const] : [],
    ),
  );
  const called = ({ addressKey, reference }: GraphResource): string =>
    names.get(addressKey) ?? reference.address.id;
  const items: Array<{ readonly at: bigint; readonly order: number; readonly row: ChangeListRow }> =
    [];
  const targets = new Map<string, RowTarget>();
  const used = new Set<string>();
  const unique = (id: string): string => {
    let candidate = id;
    for (let again = 2; used.has(candidate); again += 1) {
      candidate = `${id}:${String(again)}`;
    }

    used.add(candidate);
    return candidate;
  };

  for (const page of changes) {
    for (const change of page.nodes) {
      const key = change.resource.addressKey;
      const id = unique(`n:${change.kind}:${change.at}:${key}`);
      targets.set(id, { kind: 'node', id: key });
      items.push({
        at: parseInstant(change.at) ?? 0n,
        order: 0,
        row: {
          kind: 'change',
          id,
          change:
            change.kind === 'added' ? 'created' : change.kind === 'removed' ? 'removed' : 'updated',
          ...timeOf(change.at, change.atGap),
          subject: {
            type: kindName(change.resource.reference.address.type),
            name: called(change.resource),
          },
          visual: visualOf(change.resource),
        },
      });
    }

    for (const change of page.edges) {
      const source = change.source.addressKey;
      const target = change.target.addressKey;
      const id = unique(`e:${change.kind}:${change.at}:${change.type}:${source}:${target}`);
      targets.set(id, { kind: 'edge', type: change.type, source, target });
      items.push({
        at: parseInstant(change.at) ?? 0n,
        order: 0,
        row: {
          kind: 'change',
          id,
          change: 'relationship',
          ...timeOf(change.at, change.atGap),
          subject: {
            type: relationshipName(change.type),
            name: `${called(change.source)} → ${called(change.target)}`,
          },
          chips: [
            {
              text:
                change.kind === 'added'
                  ? COMPARE.chipJoined
                  : change.kind === 'removed'
                    ? COMPARE.chipLeft
                    : COMPARE.chipChanged,
              tone:
                change.kind === 'added'
                  ? 'added'
                  : change.kind === 'removed'
                    ? 'removed'
                    : 'changed',
            },
          ],
        },
      });
    }
  }

  for (const span of gaps) {
    items.push({
      at: parseInstant(span.to) ?? 0n,
      order: 1,
      row: { kind: 'gap', id: `g:${span.from}:${span.to}`, span, reason: COMPARE.gapReason },
    });
  }

  items.sort((a, b) => (a.at === b.at ? a.order - b.order : a.at > b.at ? -1 : 1));
  return { rows: items.map((item) => item.row), targets };
}
