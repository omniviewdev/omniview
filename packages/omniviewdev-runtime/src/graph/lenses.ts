import type { GraphEdgeRole, GraphFlowDirection } from '@omniviewdev/kit';
import type { SceneOptions } from './scene';

/**
 * A key read from the neighbourhood, never inferred from a resource name. An empty scope dimension selects the complete scope.
 * A relation groups the source under its target in read order, regardless of which end is drawn first.
 */
export type GraphGroupBy =
  | { readonly by: 'scope'; readonly dimension: string }
  | { readonly by: 'fact'; readonly name: string }
  | { readonly by: 'relation'; readonly type: string }
  | { readonly by: 'connection' }
  | { readonly by: 'plugin' }
  | { readonly by: 'kind' };

/** A saved choice of structure and detail for a flow drawing. Pages can supply their own plain data or start from a built-in lens. */
export type GraphLens = {
  readonly id: string;
  readonly label: string;
  /** Only these roles contribute to ranking. An empty spine packs the groups instead. */
  readonly spine: readonly GraphEdgeRole[];
  /** Exclusive frames, outermost first. At most two levels are drawn. */
  readonly groupBy: readonly GraphGroupBy[];
  /** Overlapping sets shown over the frames. */
  readonly boundaries?: readonly GraphGroupBy[];
  /** Prefer adjacent siblings in the same boundary when their order is otherwise tied. */
  readonly keepTogether?: boolean;
  readonly lanes: boolean;
  readonly direction: GraphFlowDirection;
  readonly fold: { readonly dock: boolean; readonly stackAt: number };
  /** Relationship types to draw, independently of which roles rank the nodes. */
  readonly relations: readonly string[] | 'all';
};

/** A flow with no chosen lens leaves its frames and fold thresholds to the types it draws. */
export type FlowPolicy = Pick<GraphLens, 'spine' | 'boundaries' | 'lanes' | 'direction' | 'relations'> & Partial<Pick<GraphLens, 'groupBy' | 'fold'>>;

const defaultFlow: FlowPolicy = {
  spine: Object.freeze(['hierarchy', 'flow'] as const),
  lanes: false,
  direction: 'right',
  relations: 'all',
};

/** An explicit empty grouping is a choice too. Neither a lens nor a pack can put frames back after the person turned them off. */
export function flowPolicy({ layout, lens, groupBy, fold }: SceneOptions): FlowPolicy | undefined {
  if (layout === 'rings') {
    return undefined;
  }
  const base = lens ?? (layout === 'flow' ? defaultFlow : undefined);
  if (base === undefined || (groupBy === undefined && fold === undefined)) {
    return base;
  }
  return { ...base, ...(groupBy === undefined ? {} : { groupBy }), ...(fold === undefined ? {} : { fold }) };
}

// The window and every plugin share the same presets. A page changes one by deriving a new lens, not by editing the shared arrays or descriptors.
function preset(lens: GraphLens): GraphLens {
  Object.freeze(lens.spine);
  for (const group of lens.groupBy) {
    Object.freeze(group);
  }
  Object.freeze(lens.groupBy);
  Object.freeze(lens.fold);
  if (lens.relations !== 'all') {
    Object.freeze(lens.relations);
  }
  return Object.freeze(lens);
}

/** Built-in structures. The labels are defaults; a page can supply its own words. */
export const graphLenses: Readonly<Record<'ownership' | 'traffic' | 'placement' | 'dependencies', GraphLens>> = Object.freeze({
  ownership: preset({
    id: 'ownership',
    label: 'Ownership',
    spine: ['hierarchy'],
    groupBy: [{ by: 'scope', dimension: '' }],
    lanes: false,
    direction: 'right',
    fold: { dock: true, stackAt: 4 },
    relations: 'all',
  }),
  traffic: preset({
    id: 'traffic',
    label: 'Traffic',
    spine: ['flow'],
    groupBy: [{ by: 'scope', dimension: '' }],
    lanes: true,
    direction: 'right',
    fold: { dock: false, stackAt: 4 },
    relations: ['exposes', 'selects', 'backed_by'],
  }),
  placement: preset({
    id: 'placement',
    label: 'Placement',
    spine: [],
    groupBy: [{ by: 'fact', name: 'zone' }, { by: 'relation', type: 'runs_on' }],
    lanes: false,
    direction: 'right',
    fold: { dock: false, stackAt: 4 },
    relations: ['runs_on', 'member_of'],
  }),
  dependencies: preset({
    id: 'dependencies',
    label: 'Dependencies',
    spine: ['flow', 'reference'],
    groupBy: [],
    lanes: false,
    direction: 'down',
    fold: { dock: false, stackAt: 4 },
    relations: 'all',
  }),
});

export const ATTRIBUTE_LIMIT = 16;

// Only the live-status preference can request these facts. Neither a lens nor a visual pack can opt in.
const statusFacts: readonly string[] = ['status', 'statusRole'];
export const isStatusFact = (name: string): boolean => statusFacts.includes(name);

function addFacts(names: string[], groups: readonly GraphGroupBy[]): void {
  for (const group of groups) {
    if (names.length === ATTRIBUTE_LIMIT) {
      break;
    }
    if (group.by === 'fact' && group.name !== '' && !isStatusFact(group.name) && !names.includes(group.name)) {
      names.push(group.name);
    }
  }
}

/** The history projection, in priority order up to the read limit: status when enabled, then distinct frame and boundary facts in lens order. */
export function graphAttributes(lens: GraphLens | undefined, status: boolean): readonly string[] {
  const names = status ? [...statusFacts] : [];
  if (lens) {
    addFacts(names, lens.groupBy);
    if (lens.boundaries) {
      addFacts(names, lens.boundaries);
    }
  }
  return names;
}
