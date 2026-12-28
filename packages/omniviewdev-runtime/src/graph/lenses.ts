import type { GraphBoundaryKind, GraphEdgeRole, GraphFlowDirection } from '@omniviewdev/kit';
import type { GraphProjectionOptions } from './scene';

/**
 * A key read from the neighbourhood, never inferred from a resource name. An empty scope dimension selects the complete scope.
 * A relation groups sources under their target by default. Group by source for the set it selects, always in read order.
 * A kind describes the frame or boundary, not a resource type. It never supplies a missing key.
 */
export type GraphGroupBy =
  | { readonly by: 'scope'; readonly dimension: string; readonly kind?: GraphBoundaryKind }
  | { readonly by: 'fact'; readonly name: string }
  | {
      readonly by: 'relation';
      readonly type: string;
      readonly group?: 'source' | 'target';
      readonly kind?: GraphBoundaryKind;
    }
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
  /** Draw the listed types, every connection, or the spine roles alone (including roles declared by visual packs). */
  readonly relations: readonly string[] | 'all' | 'spine';
};

/** A flow with no chosen lens leaves its frames and fold thresholds to the types it draws. */
export type FlowPolicy = Pick<
  GraphLens,
  'spine' | 'boundaries' | 'lanes' | 'direction' | 'relations'
> &
  Partial<Pick<GraphLens, 'groupBy' | 'fold'>>;

const defaultFlow: FlowPolicy = {
  spine: Object.freeze(['hierarchy', 'flow'] as const),
  lanes: false,
  direction: 'right',
  relations: 'all',
};

/** An explicit empty grouping is a choice too. Neither a lens nor a pack can put frames back after the person turned them off. */
export function flowPolicy({
  layout,
  lens,
  groupBy,
  fold,
}: GraphProjectionOptions): FlowPolicy | undefined {
  if (layout === 'rings') {
    return undefined;
  }
  const base = lens ?? (layout === 'flow' ? defaultFlow : undefined);
  if (base === undefined || (groupBy === undefined && fold === undefined)) {
    return base;
  }
  return {
    ...base,
    ...(groupBy === undefined ? {} : { groupBy }),
    ...(fold === undefined ? {} : { fold }),
  };
}

// The window and every plugin share the same presets. A page changes one by deriving a new lens, not by editing the shared arrays or descriptors.
function preset(lens: GraphLens): GraphLens {
  Object.freeze(lens.spine);
  for (const descriptors of [lens.groupBy, lens.boundaries]) {
    if (descriptors !== undefined) {
      for (const descriptor of descriptors) {
        Object.freeze(descriptor);
      }
      Object.freeze(descriptors);
    }
  }
  Object.freeze(lens.fold);
  if (typeof lens.relations !== 'string') {
    Object.freeze(lens.relations);
  }
  return Object.freeze(lens);
}

/** Built-in structures. The labels are defaults; a page can supply its own words. */
export const graphLenses: Readonly<
  Record<'ownership' | 'traffic' | 'placement' | 'dependencies', GraphLens>
> = Object.freeze({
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
    groupBy: [{ by: 'scope', dimension: '', kind: 'network' }],
    boundaries: [{ by: 'relation', type: 'selects', group: 'source', kind: 'network' }],
    lanes: true,
    direction: 'right',
    fold: { dock: false, stackAt: 4 },
    relations: 'spine',
  }),
  placement: preset({
    id: 'placement',
    label: 'Placement',
    spine: [],
    groupBy: [
      { by: 'fact', name: 'zone' },
      { by: 'relation', type: 'runs_on' },
    ],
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

/**
 * The presets a centre offers, from the roles of the lines that reach it (`Scene.centreRoles`, which the lens in use does not hide). Traffic needs a `flow` line and Dependencies a `flow` or `reference` line: offered to a centre with none, either draws nothing.
 * Ownership, Placement and a pack's own presets are always offered, and so is the preset in use, so that a filter that hides its last line cannot take the person's choice away.
 * With no roles (nothing is read yet) neither is offered. The list is `choices` itself when nothing is left out. A preset is known by its id, not its object: a copy of one, derived or sent across a boundary, is the same preset.
 */
export function offeredGraphLenses(
  choices: readonly GraphLens[],
  roles: readonly GraphEdgeRole[] | undefined,
  active?: GraphLens,
): readonly GraphLens[] {
  const flow = roles?.includes('flow') === true;
  const traffic = flow || active?.id === graphLenses.traffic.id;
  const dependencies =
    flow || roles?.includes('reference') === true || active?.id === graphLenses.dependencies.id;
  if (traffic && dependencies) {
    return choices;
  }

  return choices.filter(
    ({ id }) =>
      (traffic || id !== graphLenses.traffic.id) &&
      (dependencies || id !== graphLenses.dependencies.id),
  );
}

export const ATTRIBUTE_LIMIT = 16;

// Only the live-status preference can request these facts. Neither a lens nor a visual pack can opt in.
const statusFacts: readonly string[] = ['status', 'statusRole'];
/** The instant a status began holds only as long as the status does: the host asks for it with the status, after every place that a request has left (`graphHintAttributes`), and withholds it with the status. */
export const STATUS_SINCE = 'statusSince';
export const isStatusFact = (name: string): boolean =>
  name === STATUS_SINCE || statusFacts.includes(name);

function addFacts(names: string[], groups: readonly GraphGroupBy[]): void {
  for (const group of groups) {
    if (names.length === ATTRIBUTE_LIMIT) {
      break;
    }
    if (
      group.by === 'fact' &&
      group.name !== '' &&
      !isStatusFact(group.name) &&
      !names.includes(group.name)
    ) {
      names.push(group.name);
    }
  }
}

/** The history projection, in priority order up to the read limit: status when enabled, then distinct frame and boundary facts in lens order. */
export function graphAttributes(
  lens: GraphLens | Pick<GraphLens, 'groupBy' | 'boundaries'> | undefined,
  status: boolean,
): readonly string[] {
  const names = status ? [...statusFacts] : [];
  if (lens) {
    addFacts(names, lens.groupBy);
    if (lens.boundaries) {
      addFacts(names, lens.boundaries);
    }
  }
  return names;
}
