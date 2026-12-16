import type { CanvasEdge, GraphKind, CanvasNode, GraphNodeState, StatusSummaryItem } from '@omniviewdev/kit';
import type { GraphHistoryCatalog, GraphHistoryRecording, GraphHistoryTypeState } from '@omniviewdev/runtime/models';
import { hueOf } from '@omniviewdev/runtime/api';
import { typeVisualKey } from '@omniviewdev/runtime/ui/v2';
import { BANNER, FAILURE, relationshipWord, SCHEMA, typeStateLabel } from '../words';
import type { Carrier } from './carriers';
import { pairsOf, type Join } from './joins';
import { problemLine, recordedKinds, type Banner } from './present';
import type { Problem } from './problem';
import type { Recent } from './windowMemory';

// The first open of Explore, as data the views draw: the map of the kinds of a connection (a node for each kind the history holds or the host is about to record, a line for each way two kinds are joined) and what the pane beside it says of the connection and of
// the kind that is chosen. Pure: what was read (`Catalog`, how the kinds are joined, what the host records, how the relationships read) gives the same map every time, so every state of it is a case here and is tested here.
//
// THE LAYOUT. The canvas lays the nodes out in rings round a centre (`rings`): the centre is the most joined kind, the kinds joined to it are on the first ring, those that are joined to those and the ones farther on the second (`RINGS_MOST`: every ring the layout
// adds is another ellipse as wide as the last, and a map of eighteen kinds with four of them is drawn at half the size, its names too small to read), and the kinds that are not joined to it (none at all, or only to others) are on the outer ring. It is the
// kit's layout as it is: a kind that comes later takes a place beside the kind it hangs from and nothing moves.

/** The most kinds the map draws, with the node that stands for the others when there are more. Every read is bounded: the history lists at most a thousand of each, and a thousand nodes are no map. */
export const SCHEMA_NODES = 300;

/** The most rings of kinds joined to the centre. The kinds that are farther than this are on the last of them, and the ring says so (`further`). */
export const RINGS_MOST = 2;

/** The id of the node that stands for the kinds the map leaves out. A kind's token is the history's, and none begins with this. */
export const MORE_KINDS = '\u0000more';

/** The most label keys the card of a kind lists. */
export const MOST_LABEL_KEYS = 5;

/** The states of a kind the host reads, or is about to: it records it, has begun to list it, is trying it again after a wait, or has it listed in part. The kinds in no other state are not recorded. */
const FOLLOWED: Readonly<Record<GraphHistoryTypeState, boolean>> = { recording: true, starting: true, interrupted: true, incomplete: true, stopped: false, noEnvironment: false, overLimit: false, unsupportedScope: false };

/** One kind of the connection, as the map and its card say it. */
export type SchemaKind = {
  /** The token the history names it by, and a statement writes it with. */
  readonly token: string;
  /** What its plugin calls it (its token when it gives none). */
  readonly name: string;
  /** How many resources of it the history holds now: none when it holds none yet. */
  readonly count: number;
  /** What the host does with it; none when the host says nothing of it (it is in the history from another connection to the same system, or a relationship only names it). */
  readonly state: GraphHistoryTypeState | undefined;
  /** A relationship names it and the history holds nothing of it, and the host records none of it: it is known by name only. */
  readonly referred: boolean;
};

/** Which way a relationship reads: from the kind that holds it to the kind it names (`forward`), the other way (`inverse`), or not known (`unknown`: the history stopped looking before it knew). */
export type Sense = 'forward' | 'inverse' | 'unknown';

/** One way two kinds are joined: the relationship, the kind that holds it and the kind it names, how many there are (`atLeast`: at least so many), and which way it reads. */
export type SchemaJoin = { readonly id: string; readonly type: string; readonly from: string; readonly to: string; readonly count: number; readonly atLeast: boolean; readonly sense: Sense };

export type SchemaMap = {
  /** Every kind, by name: also those the canvas leaves out. */
  readonly kinds: readonly SchemaKind[];
  readonly byToken: ReadonlyMap<string, SchemaKind>;
  /** Every way two kinds are joined, the most numerous first: also those the canvas cannot draw (a kind joined to itself). */
  readonly joins: readonly SchemaJoin[];
  /** What the canvas draws. */
  readonly nodes: readonly CanvasNode[];
  readonly edges: readonly CanvasEdge[];
  readonly kindStyles: Readonly<Record<string, GraphKind>>;
  readonly centreId: string;
  /** How many rings there are. */
  readonly steps: number;
  /** The ring of the kinds that are not joined to the centre, or 0 when there are none. */
  readonly outer: number;
  /** A kind is farther from the centre than the last ring of joined kinds says: that ring holds the kinds that many joins away and those beyond. */
  readonly further: boolean;
  /** How many kinds the canvas leaves out. */
  readonly left: number;
  readonly totals: { readonly kinds: number; readonly resources: number; readonly relationships: number; readonly types: number };
  /** The history lists at most so many of each, and a list was cut: what is counted may be low. */
  readonly cut: boolean;
  /** Part of what is recorded was not observed, so a count may be low. */
  readonly partial: boolean;
  /** The history stopped looking before it knew which way some of the relationships read, so that some lines have no head: that is not a count that may be low, and has the mark of what was partly observed too. */
  readonly sensesCut: boolean;
};

export type SchemaInput = {
  readonly catalog: GraphHistoryCatalog;
  /** How the kinds are joined, when that is known. */
  readonly joins: readonly Join[];
  readonly recording: GraphHistoryRecording | undefined;
  readonly kindName: (token: string) => string;
  /** The provider of the kinds: what the glyph of each is looked up by. Empty while it is not known. */
  readonly provider: string;
  /** The history stopped looking before it knew which way some of the relationships read. */
  readonly sensesCut: boolean;
};

const compare = (a: string, b: string): number => (a < b ? -1 : a > b ? 1 : 0);

/** The map of a connection's kinds: a node for each, a line for each way two are joined, and where each is. */
export function schemaOf(input: SchemaInput): SchemaMap {
  const { catalog, joins, sensesCut, recording, kindName, provider } = input;
  const states = new Map((recording?.types ?? []).map((type) => [type.type, type.state] as const));

  // The kinds: what the history holds, the kinds the host reads or is about to read that it holds nothing of yet, and the kinds a relationship names that are neither. A kind is never drawn as absent for being new, and none is dropped for having no resource.
  const held = new Map<string, SchemaKind>();
  for (const entry of catalog.types) {
    held.set(entry.name, { token: entry.name, name: kindName(entry.name), count: entry.count, state: states.get(entry.name), referred: false });
  }

  for (const type of recording?.types ?? []) {
    if (FOLLOWED[type.state] && !held.has(type.type)) {
      held.set(type.type, { token: type.type, name: kindName(type.type), count: 0, state: type.state, referred: false });
    }
  }

  for (const join of joins) {
    for (const token of [join.from, join.to]) {
      if (!held.has(token)) {
        held.set(token, { token, name: kindName(token), count: 0, state: states.get(token), referred: true });
      }
    }
  }

  // A pair of kinds is one line when its relationships were stored in one sense, and one line each way when they were stored in both. The relationships whose sense is not known are counted with the line of a sense that is known; a pair with none that is known is a
  // line with no head. A kind joined to itself is one join, whichever way they were stored.
  const schemaJoins = pairsOf(joins)
    .flatMap((pair): SchemaJoin[] => {
      const [forward, inverse, unknown] = [pair.rows.filter((row) => row.inverse === false), pair.rows.filter((row) => row.inverse === true), pair.rows.filter((row) => row.inverse === undefined)];
      const line = (sense: Sense, rows: readonly Join[]): SchemaJoin => ({
        id: JSON.stringify([pair.type, pair.from, pair.to, sense]),
        type: pair.type,
        from: pair.from,
        to: pair.to,
        count: rows.reduce((sum, row) => sum + row.count, 0),
        atLeast: rows.some((row) => !row.exact),
        sense,
      });
      if (pair.from === pair.to) {
        return [line(forward.length + inverse.length === 0 ? 'unknown' : 'forward', pair.rows)];
      }

      const lines: SchemaJoin[] = [];
      if (forward.length > 0) {
        lines.push(line('forward', [...forward, ...unknown]));
      }

      if (inverse.length > 0) {
        lines.push(line('inverse', forward.length > 0 ? inverse : [...inverse, ...unknown]));
      }

      return lines.length > 0 ? lines : [line('unknown', unknown)];
    })
    .sort((a, b) => b.count - a.count || compare(a.id, b.id));

  // How joined each kind is: the joins it is at an end of. A join of a kind to itself is no line (the canvas draws no loop): the kind carries the kit's "+N" pill, with how many relationships there are.
  const degree = new Map<string, number>();
  const itself = new Map<string, number>();
  for (const join of schemaJoins) {
    if (join.from === join.to) {
      itself.set(join.from, (itself.get(join.from) ?? 0) + join.count);
    } else {
      degree.set(join.from, (degree.get(join.from) ?? 0) + 1);
      degree.set(join.to, (degree.get(join.to) ?? 0) + 1);
    }
  }

  // The map holds at most `SCHEMA_NODES` nodes: the most joined kinds, then the most numerous, are kept, and one node stands for the rest.
  const ranked = [...held.values()].sort((a, b) => (degree.get(b.token) ?? 0) - (degree.get(a.token) ?? 0) || b.count - a.count || compare(a.token, b.token));
  const drawn = ranked.length > SCHEMA_NODES ? ranked.slice(0, SCHEMA_NODES - 1) : ranked;
  const left = ranked.length - drawn.length;
  const shown = new Set(drawn.map((kind) => kind.token));
  const joined = schemaJoins.filter((join) => join.from !== join.to && shown.has(join.from) && shown.has(join.to));

  // The ring of a kind: how many joins away from the centre it is. What is not joined to the centre is on the ring after the last.
  const centre = drawn[0];
  const neighbours = new Map<string, string[]>();
  for (const join of joined) {
    neighbours.set(join.from, [...(neighbours.get(join.from) ?? []), join.to]);
    neighbours.set(join.to, [...(neighbours.get(join.to) ?? []), join.from]);
  }

  const rings = new Map<string, number>();
  let further = false;
  if (centre !== undefined) {
    rings.set(centre.token, 0);
    const queue = [centre.token];
    for (const token of queue) {
      const next = (rings.get(token) ?? 0) + 1;
      for (const neighbour of neighbours.get(token) ?? []) {
        if (!rings.has(neighbour)) {
          further ||= next > RINGS_MOST;
          rings.set(neighbour, Math.min(RINGS_MOST, next));
          queue.push(neighbour);
        }
      }
    }
  }

  const reached = Math.max(0, ...rings.values());
  const unjoined = drawn.some((kind) => !rings.has(kind.token)) || left > 0;
  const outer = unjoined ? Math.max(1, reached + 1) : 0;
  const steps = Math.max(1, reached, outer);

  const nodes: CanvasNode[] = drawn.map((kind) => {
    const starting = kind.state === 'starting';
    const state: GraphNodeState = kind.referred ? 'unknown' : starting ? 'unavailable' : 'present';
    return {
      id: kind.token,
      kind: kind.token,
      label: kind.name,
      sublabel: kind.referred || starting ? undefined : SCHEMA.count(kind.count),
      step: rings.get(kind.token) ?? outer,
      state,
      stateLabel: kind.referred ? SCHEMA.referred : starting ? typeStateLabel('starting') : undefined,
      dimmed: !kind.referred && !starting && kind.count === 0,
      hiddenConnections: itself.get(kind.token),
      ...(provider === '' ? {} : { visual: { type: typeVisualKey(provider, kind.token), fallback: 'box' as const } }),
    };
  });
  const kindStyles: Record<string, GraphKind> = {};
  for (const kind of drawn) {
    kindStyles[kind.token] = { label: kind.name, hue: hueOf(kind.token), glyph: 'box' };
  }

  if (left > 0) {
    nodes.push({ id: MORE_KINDS, kind: MORE_KINDS, label: SCHEMA.more(left), step: outer, state: 'group', stateLabel: SCHEMA.moreState });
    kindStyles[MORE_KINDS] = { label: SCHEMA.moreState, hue: 'gray', glyph: 'boxes' };
  }

  // A relationship reads in its own sense, with the word of its type: the same line and word the neighbourhood draws for it. One whose sense is not known is a line with no head.
  const edges = joined.map((join): CanvasEdge => {
    const [from, to] = join.sense === 'inverse' ? [join.to, join.from] : [join.from, join.to];
    return { id: join.id, from, to, label: SCHEMA.joined(relationshipWord(join.type), join.count, join.atLeast), state: 'present', ...(join.sense === 'unknown' ? { directed: false } : {}) };
  });

  return {
    kinds: [...held.values()].sort((a, b) => a.name.localeCompare(b.name) || compare(a.token, b.token)),
    byToken: held,
    joins: schemaJoins,
    nodes,
    edges,
    kindStyles,
    centreId: centre?.token ?? '',
    steps,
    outer,
    further,
    left,
    totals: {
      kinds: held.size,
      resources: catalog.types.reduce((sum, entry) => sum + entry.count, 0),
      relationships: catalog.relationships.reduce((sum, entry) => sum + entry.count, 0),
      types: catalog.relationships.length,
    },
    cut: catalog.truncation.truncated,
    partial: catalog.coverage.partial,
    sensesCut,
  };
}

const signatures = new WeakMap<SchemaMap, string>();

/** What a map says, in one string: everything the views draw of it. */
const signatureOf = (map: SchemaMap): string => {
  let held = signatures.get(map);
  if (held === undefined) {
    held = JSON.stringify([map.kinds, map.joins, map.nodes, map.edges, map.kindStyles, map.centreId, map.steps, map.outer, map.further, map.left, map.totals, map.cut, map.partial, map.sensesCut]);
    signatures.set(map, held);
  }

  return held;
};

/** Whether two maps say the same. A read made again that says the same changes nothing that is drawn, and the page keeps the map it holds, so that the canvas does not make its layout again for it. */
export const sameSchema = (a: SchemaMap, b: SchemaMap): boolean => a === b || signatureOf(a) === signatureOf(b);

/** The words of the rings that the first ones' default words do not say: the last ring of joined kinds when it holds the kinds beyond it too, and the outer ring of the kinds that are not joined to the centre. */
export function ringLabelsOf(map: Pick<SchemaMap, 'further' | 'outer'>): Readonly<Record<number, string>> | undefined {
  const labels: Record<number, string> = {};
  if (map.further) {
    labels[RINGS_MOST] = SCHEMA.further;
  }

  if (map.outer !== 0) {
    labels[map.outer] = SCHEMA.unjoined;
  }

  return map.further || map.outer !== 0 ? labels : undefined;
}

// ---- The card of a kind ----

/** One way the chosen kind is joined to another: the relationship, which way it reads from the kind (`out`: the kind is where it starts, `in`: where it ends, `none`: not known), the kind at the other end and how many there are. */
export type KindJoin = { readonly id: string; readonly type: string; readonly direction: 'out' | 'in' | 'none'; readonly other: string; readonly count: number; readonly atLeast: boolean };

const DIRECTIONS = { out: 0, in: 1, none: 2 } as const;

/** The joins the kind is at an end of, read from the kind: those that start at it first, then those that end at it, then those whose sense is not known; the most numerous first in each. */
export function joinsOfKind(joins: readonly SchemaJoin[], token: string): readonly KindJoin[] {
  const rows: KindJoin[] = [];
  for (const join of joins) {
    if (join.from !== token && join.to !== token) {
      continue;
    }

    const other = join.from === token ? join.to : join.from;
    // The sense says which end the relationship starts at: the end that holds it for `forward`, the end it names for `inverse`. A kind joined to itself starts and ends at it, and says it as starting.
    const start = join.sense === 'inverse' ? join.to : join.from;
    const direction = join.sense === 'unknown' ? 'none' : join.from === join.to || start === token ? 'out' : 'in';
    rows.push({ id: join.id, type: join.type, direction, other, count: join.count, atLeast: join.atLeast });
  }

  return rows.sort((a, b) => DIRECTIONS[a.direction] - DIRECTIONS[b.direction] || b.count - a.count || compare(a.id, b.id));
}

/** The label keys the kind carries with how many of its resources carry each, the most numerous first, at most `MOST_LABEL_KEYS`. */
export function labelKeysOf(carriers: readonly Carrier[], token: string): ReadonlyArray<{ readonly key: string; readonly count: number }> {
  return carriers
    .filter((carrier) => carrier.kind === token)
    .sort((a, b) => b.count - a.count || compare(a.key, b.key))
    .slice(0, MOST_LABEL_KEYS)
    .map(({ key, count }) => ({ key, count }));
}

// ---- The card of the connection ----

/** What the card of the connection says, as values: what the host records and how much (`recorded` of the `meant` kinds), when the history starts, what it holds, how much room it takes and how soon it writes. Each is absent until it is known. */
export type ConnectionFacts = {
  readonly recorded: number;
  readonly meant: number;
  readonly since: string | undefined;
  readonly kinds: number | undefined;
  readonly resources: { readonly count: number; readonly atLeast: boolean } | undefined;
  readonly relationships: { readonly count: number; readonly atLeast: boolean } | undefined;
  readonly usedBytes: number | undefined;
  readonly updates: 'live' | 'economy' | undefined;
};

export function factsOf(input: { readonly recording: GraphHistoryRecording | undefined; readonly historyStart: string; readonly map: SchemaMap | undefined; readonly usedBytes: number | undefined; readonly updates: ConnectionFacts['updates'] }): ConnectionFacts {
  const { recording, historyStart, map, usedBytes, updates } = input;
  const { recorded, meant } = recording === undefined ? { recorded: 0, meant: 0 } : recordedKinds(recording);
  // A list the history cut, or part of what is recorded that was not observed, may hold more than it says: a count is then a lower bound.
  const atLeast = map !== undefined && (map.cut || map.partial);
  return {
    recorded,
    meant,
    since: historyStart === '' ? undefined : historyStart,
    kinds: map?.totals.kinds,
    resources: map === undefined ? undefined : { count: map.totals.resources, atLeast },
    relationships: map === undefined ? undefined : { count: map.totals.relationships, atLeast },
    usedBytes,
    updates,
  };
}

// ---- What the snapshot says ----

/** What a read of a part of the first open has come to. */
export type Read = 'idle' | 'loading' | 'ready' | 'failed';

export type SchemaView =
  /** The map is not what Explore shows, or nothing is asked of the history for it. */
  | { readonly kind: 'idle' }
  | { readonly kind: 'loading' }
  | { readonly kind: 'failed'; readonly problem: Problem }
  /** `stale`: it was read again and that failed, and what is drawn is what was read before. */
  | { readonly kind: 'ready'; readonly map: SchemaMap; readonly stale: Problem | undefined };

export type SchemaState = {
  /** Explore has nothing centred, the history can be read, and it is now that is shown: the canvas draws the map of the kinds and the pane beside it the cards, and nothing of a time or of steps. */
  readonly shown: boolean;
  readonly view: SchemaView;
  /** How the kinds are joined has been read: while it is not (`loading`, `failed`) the map draws no line and says that it does not know. */
  readonly joins: Read;
  /** Which label keys the kinds carry: read once a kind is chosen on the map. */
  readonly labelKeys: { readonly read: Read; readonly carriers: readonly Carrier[] };
  /** The kind chosen on the map: the finder's kind, when the map holds it. */
  readonly selected: string | undefined;
  /** The resources centred earlier in this window, for this connection, the latest first. */
  readonly recent: readonly Recent[];
  /** What the host says of the history as a whole: how much room it takes, and how soon it writes. */
  readonly usedBytes: number | undefined;
  readonly updates: ConnectionFacts['updates'];
};

/** What the first open is while Explore does not show the map. */
export const NO_SCHEMA: SchemaState = { shown: false, view: { kind: 'idle' }, joins: 'idle', labelKeys: { read: 'idle', carriers: [] }, selected: undefined, recent: [], usedBytes: undefined, updates: undefined };

/** The one banner over the map: a read again that failed, while what is drawn is the map that was read before. */
export function schemaBannersOf(schema: SchemaState): readonly Banner[] {
  if (schema.view.kind === 'ready' && schema.view.stale !== undefined) {
    return [{ id: 'stale', tone: 'warning', title: BANNER.staleTitle, description: `${SCHEMA.staleDetail} ${problemLine(schema.view.stale)}`.trim(), actions: [{ id: 'retry-catalog', label: BANNER.retry }] }];
  }

  return [];
}

/**
 * The line under the map, with no sentence: how many kinds and how many kinds of relationship the history holds (`300+` when it cut a list), and a mark for what the counts may get wrong (a list the history cut, part of what is recorded that was not observed) and for what was
 * not read (how the kinds are joined). A mark is a glyph with a name, and its sentence is its tip.
 */
export function schemaStatusOf(schema: SchemaState): readonly StatusSummaryItem[] {
  if (schema.view.kind !== 'ready') {
    return [];
  }

  const { map } = schema.view;
  const kinds = SCHEMA.status.kinds(map.totals.kinds);
  const types = SCHEMA.status.types(map.totals.types);
  const items: StatusSummaryItem[] = [{ value: map.cut ? `${kinds.value}+` : kinds.value, label: kinds.label, tone: map.cut ? 'warning' : undefined }, { value: types.value, label: types.label }];
  if (map.cut) {
    items.push({ badge: { icon: 'status-warning', tone: 'warning', ...SCHEMA.marks.cut } });
  }

  if (map.partial || map.sensesCut) {
    items.push({ badge: { icon: 'circle-half', tone: 'warning', ...(map.partial ? SCHEMA.marks.partial : SCHEMA.marks.senses) } });
  }

  if (schema.joins === 'failed') {
    items.push({ badge: { icon: 'circle-dashed', tone: 'warning', ...SCHEMA.marks.joinsUnread } });
  }

  return items;
}

/** The facts of a map that could not be read, for a person who reports it: what failed, why in the host's words, which connection, which request. */
export const schemaFailureRows = (problem: Problem, connection: string): ReadonlyArray<{ readonly label: string; readonly value: string; readonly mono?: boolean }> => [
  { label: FAILURE.what, value: SCHEMA.failure },
  { label: FAILURE.why, value: problemLine(problem) },
  ...(connection === '' ? [] : [{ label: FAILURE.connection, value: connection }]),
  ...(problem.requestId === undefined ? [] : [{ label: FAILURE.request, value: problem.requestId, mono: true }]),
];
