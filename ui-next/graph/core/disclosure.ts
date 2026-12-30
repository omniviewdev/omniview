import {
  instantOf,
  isStatusRole,
  parseInstant,
  type CanvasNode,
  type GraphChip,
  type StatusRole,
} from '@omniviewdev/kit';
import type { Scene, SceneEdge, SceneNode } from '@omniviewdev/runtime/api';
import type { GraphResource } from '@omniviewdev/runtime/models';

// What a card on the canvas and the inspector say of the same resource or relationship: one list of facts, made here once, from what the scene holds of it, and drawn by both (`Facts.tsx`). The inspector adds what a read of its versions says; neither
// asks the history for what is said here. Pure.

/** The status of a resource and when it began: the one the card shows (a live read), or, when only the details were asked for, the one that was recorded. `since` is an instant. */
export type StatusFact = {
  readonly label: string;
  readonly role: StatusRole | undefined;
  readonly since: string | undefined;
  readonly recorded: boolean;
};

/** How many relationships a resource has in the picture of one type, in the sense they read from it (`out`: it is the source, `up`: it is the target). */
export type RelationCount = {
  readonly type: string;
  readonly direction: 'out' | 'up';
  readonly count: number;
};

export type NodeFacts = {
  readonly status: StatusFact | undefined;
  /** The open findings and the highest step of the scale among them, as the card badges them. */
  readonly findings: NonNullable<CanvasNode['findings']> | undefined;
  /** Every chip the card holds, in its order (the card draws as many of the first three as its line has room for and counts the rest): the host's, the plugin's, then the values of the live measures. */
  readonly chips: readonly GraphChip[];
  readonly relations: readonly RelationCount[];
};

export type EdgeFacts = {
  /** The host calls a link that keys made, by a rule that is not sure of it, weak. */
  readonly strength: 'strong' | 'weak';
  readonly origin: 'stored' | 'keys' | 'live';
  readonly sense: 'forward' | 'inverse' | 'symmetric';
  /** When it began, and when it ended: absent for one that has not, and for a link that was read live, which has no times. Instants. */
  readonly since: string | undefined;
  readonly until: string | undefined;
};

const NO_CHIPS: readonly GraphChip[] = Object.freeze([]);

/** The instant a status began, from the fact the host asked for (`statusSince`): the text of a count of microseconds, or the count itself when it is a whole number. */
function sinceOf(facts: SceneNode<GraphResource>['attributes']): string | undefined {
  const held =
    facts !== undefined && Object.hasOwn(facts, 'statusSince') ? facts.statusSince : undefined;
  if (typeof held === 'string') {
    return parseInstant(held) === undefined ? undefined : held;
  }

  return typeof held === 'number' && Number.isSafeInteger(held) && held > 0
    ? instantOf(BigInt(held))
    : undefined;
}

/** What a resource shows of its status: the word the card draws (a live read), else the one that was recorded and kept for the inspector. A word that is not text, or is blank, is none. */
function statusOf(
  node: SceneNode<GraphResource>,
  drawn: CanvasNode | undefined,
): StatusFact | undefined {
  const since = sinceOf(node.attributes);
  if (drawn?.status !== undefined) {
    return { label: drawn.status.label, role: drawn.status.role, since, recorded: false };
  }

  const facts = node.attributes;
  const label = facts !== undefined && Object.hasOwn(facts, 'status') ? facts.status : undefined;
  if (facts === undefined || typeof label !== 'string' || label.trim() === '') {
    return undefined;
  }

  const role = Object.hasOwn(facts, 'statusRole') ? facts.statusRole : undefined;
  return {
    label,
    role: typeof role === 'string' && isStatusRole(role) ? role : undefined,
    since,
    recorded: true,
  };
}

/** The counts of the relationships of a node, by type and sense, in the order of the lines they count: the inspector lists what is held up first and then what it holds, each by type, so lines of one kind are next to each other. */
function countsOf(
  relations: ReadonlyArray<Pick<RelationCount, 'type' | 'direction'>>,
): readonly RelationCount[] {
  const counts: RelationCount[] = [];
  for (const { type, direction } of relations) {
    const last = counts.at(-1);
    if (last?.type === type && last.direction === direction) {
      counts[counts.length - 1] = { ...last, count: last.count + 1 };
    } else {
      counts.push({ type, direction, count: 1 });
    }
  }

  return counts;
}

/**
 * The facts of one node: from the node of the scene, the card the canvas draws for it (when it draws one: a kind that is filtered out has none) and the relationships it has in what is drawn, `relations` being those lines in the order the inspector lists them.
 * Nothing here is read of the history: a resource that is not present has no status, chips or findings to say.
 */
export function nodeFactsOf(
  scene: Scene<GraphResource>,
  node: SceneNode<GraphResource>,
  relations: ReadonlyArray<Pick<RelationCount, 'type' | 'direction'>>,
): NodeFacts {
  const drawn = scene.nodes.find(({ id }) => id === node.id);
  return {
    status: statusOf(node, drawn),
    findings: drawn?.findings,
    chips: drawn?.chips ?? NO_CHIPS,
    relations: countsOf(relations),
  };
}

/** The facts of one relationship, as it was read: how firmly it holds, where it came from, which way it reads, and when it began and ended. */
export function edgeFactsOf({ edge }: SceneEdge): EdgeFacts {
  return {
    strength: edge.via?.strength === 'weak' ? 'weak' : 'strong',
    origin: edge.origin === 'keys' || edge.origin === 'live' ? edge.origin : 'stored',
    sense: edge.sense === 'inverse' || edge.sense === 'symmetric' ? edge.sense : 'forward',
    since: edge.from === '' ? undefined : edge.from,
    until: edge.to === '' ? undefined : edge.to,
  };
}
