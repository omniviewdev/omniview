import type {
  CanvasEdge,
  DataColor,
  GraphBoundary,
  GraphBoundaryKind,
  GraphGroup,
  GraphLane,
} from '@omniviewdev/kit';
import type { NodeHint } from './hints';
import type { FlowPolicy, GraphGroupBy } from './lenses';
import type { GraphProjectionEdge, SceneNode } from './scene';
import { calledOf } from './names';
import { compareText } from '../values';

type Grouping = {
  readonly groups: readonly GraphGroup[];
  readonly boundaries: readonly GraphBoundary[];
  readonly lanes: readonly GraphLane[];
  readonly groupIds: ReadonlyMap<string, string>;
  readonly tiers: ReadonlyMap<string, number>;
};

// Keys are tuples of recorded data, never display strings. In particular two resources with the same printed name can be different containers.
type Part = {
  readonly key: readonly unknown[];
  readonly label: string;
  readonly kind: GraphBoundaryKind;
  readonly hueKey?: string;
  readonly packed?: boolean;
};

type Relation = Extract<GraphGroupBy, { by: 'relation' }>;
type Target = Part & { readonly id: string };
type RelationIndex = ReadonlyMap<Relation, ReadonlyMap<string, readonly Target[]>>;

const byId = (a: { readonly id: string }, b: { readonly id: string }): number =>
  compareText(a.id, b.id);

// The same relation can supply an exclusive frame in one direction and overlapping sets in the other.
// Index the descriptors once, then visit each edge in read order, regardless of how its arrow is drawn.
function relationIndex(
  lens: FlowPolicy,
  nodes: readonly SceneNode[],
  edges: readonly GraphProjectionEdge[],
): RelationIndex {
  const index = new Map<Relation, Map<string, Target[]>>();
  const types = new Map<string, { descriptor: Relation; members: Map<string, Target[]> }[]>();
  for (const descriptor of [...(lens.groupBy ?? []), ...(lens.boundaries ?? [])]) {
    if (descriptor.by === 'relation' && !index.has(descriptor)) {
      const members = new Map<string, Target[]>();
      index.set(descriptor, members);
      const entries = types.get(descriptor.type) ?? [];
      entries.push({ descriptor, members });
      types.set(descriptor.type, entries);
    }
  }

  if (types.size === 0) {
    return index;
  }

  const names = new Map(nodes.map((node) => [node.id, calledOf(node).name]));
  for (const { source, target, edge } of edges) {
    const entries = types.get(edge.type);
    if (entries === undefined || !names.has(source) || !names.has(target)) {
      continue;
    }
    for (const { descriptor, members } of entries) {
      const selection = descriptor.group === 'source';
      // An expired, inferred or undirected connection cannot assert what a source selects.
      if (
        selection &&
        (source === target ||
          edge.to !== '' ||
          edge.sense === 'symmetric' ||
          edge.via?.strength === 'weak')
      ) {
        continue;
      }
      const id = selection ? source : target;
      const label = names.get(id);
      if (!label) {
        continue;
      }
      const member = selection ? target : source;
      const targets = members.get(member) ?? [];
      const key = selection ? ['relation', edge.type, 'source', id] : ['relation', edge.type, id];
      targets.push({ id, key, label, kind: descriptor.kind ?? 'placement' });
      members.set(member, targets);
    }
  }

  for (const members of index.values()) {
    for (const targets of members.values()) {
      targets.sort(byId);
    }
  }

  return index;
}

function partsOf(
  descriptor: GraphGroupBy,
  node: SceneNode,
  relations: RelationIndex,
  kindName: (type: string) => string,
): readonly Part[] {
  const {
    pluginID,
    route,
    reference: { address },
  } = node.resource;
  switch (descriptor.by) {
    case 'relation':
      return relations.get(descriptor)?.get(node.id) ?? [];
    case 'connection':
      return route.connection === ''
        ? []
        : [
            {
              key: ['connection', pluginID, route.connection],
              label: route.connection,
              kind: 'scope',
              hueKey: route.connection,
              packed: true,
            },
          ];
    case 'plugin':
      return pluginID === ''
        ? []
        : [{ key: ['plugin', pluginID], label: pluginID, kind: 'custom', hueKey: pluginID }];
    case 'kind':
      return [
        {
          key: ['kind', pluginID, address.provider, address.type],
          label: kindName(address.type),
          kind: 'custom',
          hueKey: address.type,
        },
      ];
    case 'scope': {
      const { scope } = address;
      const { dimension } = descriptor;
      const end =
        dimension === ''
          ? scope.length - 1
          : scope.findIndex((entry) => entry.dimension === dimension);
      const entry = scope[end];
      if (entry === undefined) {
        return [];
      }
      const prefix = end === scope.length - 1 ? scope : scope.slice(0, end + 1);
      if (prefix.some((part) => part.dimension === '' || part.value.trim() === '')) {
        return [];
      }
      const label = dimension === '' ? prefix.map((part) => part.value).join(' / ') : entry.value;
      const path = prefix.map((part) => [part.dimension, part.value]);
      return [
        {
          key: [
            'scope',
            dimension,
            pluginID,
            route.connection,
            address.provider,
            address.authority,
            path,
          ],
          label,
          kind: descriptor.kind ?? 'scope',
        },
      ];
    }
    case 'fact': {
      const { attributes } = node;
      if (attributes === undefined || !Object.hasOwn(attributes, descriptor.name)) {
        return [];
      }

      const value = attributes[descriptor.name];
      const scalar =
        (typeof value === 'string' && value.trim() !== '') ||
        typeof value === 'boolean' ||
        (typeof value === 'number' && Number.isFinite(value));
      if (!scalar) {
        return [];
      }

      return [{ key: ['fact', descriptor.name, value], label: String(value), kind: 'custom' }];
    }
  }
}

// A hint is a lower bound, not a rank. Visit the highest bounds first so each descendant is reached once, even across
// unhinted intermediates or cycles. Equal tiers are legal: the layout still owns rank spacing and cycle orientation.
function clampTiers(
  tiers: Map<string, number>,
  spine: FlowPolicy['spine'],
  edges: readonly CanvasEdge[],
): void {
  if (tiers.size < 2 || spine.length === 0) {
    return;
  }
  const children = new Map<string, string[]>();
  for (const { from, to, role, equivalent } of edges) {
    if (from === to || equivalent || !spine.includes(role ?? 'reference')) {
      continue;
    }
    const targets = children.get(from) ?? [];
    targets.push(to);
    children.set(from, targets);
  }
  const seen = new Set<string>();
  const pending: string[] = [];
  for (const [id, tier] of [...tiers].sort((a, b) => b[1] - a[1])) {
    if (seen.has(id)) {
      continue;
    }
    seen.add(id);
    pending.push(id);
    for (const parent of pending) {
      for (const child of children.get(parent) ?? []) {
        if (!seen.has(child)) {
          seen.add(child);
          pending.push(child);
          if (tiers.has(child)) {
            tiers.set(child, tier);
          }
        }
      }
    }
    pending.length = 0;
  }
}

const ungrouped: Grouping = {
  groups: [],
  boundaries: [],
  lanes: [],
  groupIds: new Map(),
  tiers: new Map(),
};

/** Project only the visible scene. Stubs have no SceneNode; an unresolved endpoint must not lend even its name to another node's frame. */
export function groupingOf(
  lens: FlowPolicy,
  nodes: readonly SceneNode[],
  edges: readonly GraphProjectionEdge[],
  kindName: (type: string) => string,
  hueOf: (key: string) => DataColor,
  hints?: ReadonlyMap<string, NodeHint>,
  drawing?: readonly CanvasEdge[],
): Grouping {
  if (!lens.groupBy?.length && !lens.boundaries?.length && !lens.lanes && hints === undefined) {
    return ungrouped;
  }

  const groups = new Map<string, GraphGroup>();
  const boundaries = new Map<string, GraphBoundary & { memberIds: string[] }>();
  const groupIds = new Map<string, string>();
  const tiers = new Map<string, number>();
  const lanes: GraphLane[] = [];
  const depths = lens.lanes ? new Set<number>() : undefined;
  const visible = nodes.filter((node) => !node.unresolved).sort(byId);
  const relations = relationIndex(lens, visible, edges);

  for (const node of visible) {
    depths?.add(node.depth);
    const hint = hints?.get(node.id);
    if (hint?.tier !== undefined) {
      tiers.set(node.id, hint.tier);
    }

    const path: Part[] = [];
    const groupBy: readonly GraphGroupBy[] =
      lens.groupBy ??
      (hint?.groupBy === undefined ? [] : [{ by: 'fact', name: hint.groupBy.fact }]);
    for (const descriptor of groupBy) {
      const part = partsOf(descriptor, node, relations, kindName)[0];
      if (part !== undefined) {
        path.push(part);
      }
    }

    // The outer prefix stays shared; all remaining dimensions form one inner frame, including their full keys even when their labels collide.
    let parentId: string | undefined;
    for (let level = 0; level < 2; level += 1) {
      const part = path[level];
      if (part === undefined) {
        break;
      }

      const id = JSON.stringify([
        'frame',
        level,
        level === 0 ? [part.key] : path.map((entry) => entry.key),
      ]);
      if (!groups.has(id)) {
        const packed =
          lens.spine.length === 0 ||
          part.packed ||
          (level === 1 && path.some((entry, index) => index > 1 && entry.packed));
        const label =
          level === 0
            ? part.label
            : path
                .slice(1)
                .map((entry) => entry.label)
                .join(' / ');
        groups.set(id, {
          id,
          label,
          parentId,
          kind: part.kind,
          arrange: packed ? 'packed' : 'aligned',
          hue: hueOf(part.hueKey ?? id),
        });
      }

      parentId = id;
    }

    if (parentId !== undefined) {
      groupIds.set(node.id, parentId);
    }

    for (const descriptor of lens.boundaries ?? []) {
      for (const part of partsOf(descriptor, node, relations, kindName)) {
        const id = JSON.stringify(['boundary', part.key]);
        const boundary = boundaries.get(id);
        if (boundary === undefined) {
          const label = descriptor.by === 'fact' ? `${descriptor.name}=${part.label}` : part.label;
          boundaries.set(id, {
            id,
            label,
            kind: part.kind,
            hue: hueOf(part.hueKey ?? id),
            memberIds: [node.id],
          });
        } else if (boundary.memberIds.at(-1) !== node.id) {
          boundary.memberIds.push(node.id);
        }
      }
    }
  }

  if (depths !== undefined) {
    const tierByDepth = new Map<number, number>();
    for (const depth of [...depths].sort((a, b) => a - b)) {
      tierByDepth.set(depth, tierByDepth.size);
    }
    for (const node of visible) {
      const tier = tierByDepth.get(node.depth);
      if (tier !== undefined && !tiers.has(node.id)) {
        tiers.set(node.id, tier);
      }
    }
  }

  if (drawing !== undefined) {
    clampTiers(tiers, lens.spine, drawing);
  }
  if (lens.lanes) {
    const labelsByTier = new Map<number, Set<string>>();
    for (const node of visible) {
      const tier = tiers.get(node.id);
      if (tier !== undefined) {
        const labels = labelsByTier.get(tier) ?? new Set<string>();
        labels.add(kindName(node.resource.reference.address.type));
        labelsByTier.set(tier, labels);
      }
    }
    for (const [tier, labels] of [...labelsByTier].sort(([a], [b]) => a - b)) {
      lanes.push({ tier, label: [...labels].sort().join(', ') });
    }
  }

  return {
    groups: [...groups.values()].sort(byId),
    boundaries: [...boundaries.values()].sort(byId),
    groupIds,
    lanes,
    tiers,
  };
}
