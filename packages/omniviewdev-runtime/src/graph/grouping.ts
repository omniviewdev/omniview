import type { DataColor, GraphBoundary, GraphBoundaryKind, GraphGroup, GraphLane } from '@omniviewdev/kit';
import type { GraphGroupBy, GraphLens } from './lenses';
import type { SceneEdge, SceneNode } from './scene';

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

type Target = Part & { readonly id: string };
type RelationIndex = ReadonlyMap<string, ReadonlyMap<string, readonly Target[]>>;

const byId = (a: { readonly id: string }, b: { readonly id: string }): number => (a.id < b.id ? -1 : a.id > b.id ? 1 : 0);

// Work from the read orientation, not the arrows on the canvas. A source can be in several sets. For an exclusive frame it takes the first target by id.
function relationIndex(lens: GraphLens, nodes: readonly SceneNode[], edges: readonly SceneEdge[]): RelationIndex {
  const types = new Map<string, Map<string, Target[]>>();
  for (const descriptor of [...lens.groupBy, ...(lens.boundaries ?? [])]) {
    if (descriptor.by === 'relation' && !types.has(descriptor.type)) {
      types.set(descriptor.type, new Map());
    }
  }

  if (types.size === 0) {
    return types;
  }

  const names = new Map(nodes.map(({ id, resource }) => [id, resource.reference.address.id]));
  for (const { source, target, edge } of edges) {
    const sources = types.get(edge.type);
    const label = names.get(target);
    if (sources === undefined || !names.has(source) || !label) {
      continue;
    }

    const targets = sources.get(source) ?? [];
    targets.push({ id: target, key: ['relation', edge.type, target], label, kind: 'placement' });
    sources.set(source, targets);
  }

  for (const sources of types.values()) {
    for (const targets of sources.values()) {
      targets.sort(byId);
    }
  }

  return types;
}

function partsOf(descriptor: GraphGroupBy, node: SceneNode, relations: RelationIndex, kindName: (type: string) => string): readonly Part[] {
  const { pluginID, route, reference: { address } } = node.resource;
  switch (descriptor.by) {
    case 'relation':
      return relations.get(descriptor.type)?.get(node.id) ?? [];
    case 'connection':
      return route.connection === '' ? [] : [{ key: ['connection', pluginID, route.connection], label: route.connection, kind: 'scope', hueKey: route.connection, packed: true }];
    case 'plugin':
      return pluginID === '' ? [] : [{ key: ['plugin', pluginID], label: pluginID, kind: 'custom', hueKey: pluginID }];
    case 'kind':
      return [{ key: ['kind', pluginID, address.provider, address.type], label: kindName(address.type), kind: 'custom', hueKey: address.type }];
    case 'scope': {
      const { scope } = address;
      const { dimension } = descriptor;
      const end = dimension === '' ? scope.length - 1 : scope.findIndex((entry) => entry.dimension === dimension);
      const label = dimension === '' ? scope.map((entry) => entry.value).join(' / ') : scope[end]?.value;
      if (!label) {
        return [];
      }

      const path = (end === scope.length - 1 ? scope : scope.slice(0, end + 1)).map((entry) => [entry.dimension, entry.value]);
      return [{ key: ['scope', dimension, pluginID, route.connection, address.provider, address.authority, path], label, kind: 'scope' }];
    }
    case 'fact': {
      const { attributes } = node;
      if (attributes === undefined || !Object.hasOwn(attributes, descriptor.name)) {
        return [];
      }

      const value = attributes[descriptor.name];
      const scalar = (typeof value === 'string' && value.trim() !== '') || typeof value === 'boolean' || (typeof value === 'number' && Number.isFinite(value));
      if (!scalar) {
        return [];
      }

      return [{ key: ['fact', descriptor.name, value], label: String(value), kind: 'custom' }];
    }
  }
}

const ungrouped: Grouping = { groups: [], boundaries: [], lanes: [], groupIds: new Map(), tiers: new Map() };

/** Project only the visible scene. Stubs have no SceneNode; an unresolved endpoint must not lend even its name to another node's frame. */
export function groupingOf(lens: GraphLens, nodes: readonly SceneNode[], edges: readonly SceneEdge[], kindName: (type: string) => string, hueOf: (key: string) => DataColor): Grouping {
  if (lens.groupBy.length === 0 && !lens.boundaries?.length && !lens.lanes) {
    return ungrouped;
  }

  const groups = new Map<string, GraphGroup>();
  const boundaries = new Map<string, GraphBoundary & { memberIds: string[] }>();
  const groupIds = new Map<string, string>();
  const tiers = new Map<string, number>();
  const lanes: GraphLane[] = [];
  const depths = new Map<number, Set<string>>();
  const visible = nodes.filter((node) => !node.unresolved).sort(byId);
  const relations = relationIndex(lens, visible, edges);

  for (const node of visible) {
    if (lens.lanes) {
      const labels = depths.get(node.depth) ?? new Set<string>();
      labels.add(kindName(node.resource.reference.address.type));
      depths.set(node.depth, labels);
    }

    const path: Part[] = [];
    for (const descriptor of lens.groupBy) {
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

      const id = JSON.stringify(['frame', level, level === 0 ? [part.key] : path.map((entry) => entry.key)]);
      if (!groups.has(id)) {
        const packed = lens.spine.length === 0 || part.packed || (level === 1 && path.some((entry, index) => index > 1 && entry.packed));
        const label = level === 0 ? part.label : path.slice(1).map((entry) => entry.label).join(' / ');
        groups.set(id, { id, label, parentId, kind: part.kind, arrange: packed ? 'packed' : 'aligned', hue: hueOf(part.hueKey ?? id) });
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
          boundaries.set(id, { id, label, kind: part.kind, hue: hueOf(part.hueKey ?? id), memberIds: [node.id] });
        } else if (boundary.memberIds.at(-1) !== node.id) {
          boundary.memberIds.push(node.id);
        }
      }
    }
  }

  if (lens.lanes) {
    const tierByDepth = new Map<number, number>();
    for (const [depth, labels] of [...depths].sort(([a], [b]) => a - b)) {
      const tier = lanes.length;
      tierByDepth.set(depth, tier);
      lanes.push({ tier, label: [...labels].sort().join(', ') });
    }

    for (const node of visible) {
      const tier = tierByDepth.get(node.depth);
      if (tier !== undefined) {
        tiers.set(node.id, tier);
      }
    }
  }

  return { groups: [...groups.values()].sort(byId), boundaries: [...boundaries.values()].sort(byId), groupIds, lanes, tiers };
}
