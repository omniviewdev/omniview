import type {
  GraphCanvasReady,
  GraphFlowDirection,
  GraphStructureControls,
  GraphView,
} from '@omniviewdev/kit';
import { graphLenses, type GraphLens, type GraphProjection } from '@omniviewdev/runtime/api';
import { createContext, useContext, useMemo, useState } from 'react';
import type { GraphModel, GraphSnapshot } from '../core/model';
import { TOOLBAR } from '../words';

type Projection = GraphSnapshot['queryProjection'];
type Drawing = Pick<GraphProjection, 'groups' | 'boundaries' | 'lanes' | 'direction' | 'spine'>;
type Closed = { readonly drawing: string; readonly ids: ReadonlySet<string> };

type CanvasStructure = Partial<Drawing> &
  Pick<GraphCanvasReady, 'onCollapse'> & {
    readonly layout: Projection['layout'];
    readonly viewToggle: 'external';
    readonly onDirectionChange?: (direction: GraphFlowDirection) => void;
  };

export type StructureBinding = {
  /** The layout, lens and grouping the toolbar offers, for `GraphViewToggle`. */
  readonly structure: GraphStructureControls;
  /** The choices a drawing of the same nodes and lines is made from. */
  readonly projection: Pick<Projection, 'layout' | 'lens' | 'groupBy'>;
  readonly view: GraphView;
  readonly onViewChange: (view: GraphView) => void;
  /** The canvas's `fit` key: another lens, grouping, centre or answer is a new drawing. Absent in rings. */
  readonly fit: string | undefined;
  /** What `useStructureCanvas` draws with. The frames the person closed are kept here, with the choices, so they outlive the canvas that shows them. */
  readonly canvasChoices: {
    readonly layout: Projection['layout'];
    readonly direction: Projection['direction'];
    readonly closed: Closed | undefined;
    readonly onClosedChange: (closed: Closed | undefined) => void;
    readonly onDirectionChange: (direction: GraphFlowDirection) => void;
  };
};

/** The room, in pixels, that the views and the structure choices need to stand on one line with their words. Below it a toolbar draws them as glyphs with the same names as tips, which leaves the lens and the grouping the room to sit beside them. */
export const STRUCTURE_ROOM = 700;

/** The two pages of a tab have separate choices. A result drawn outside a tab keeps its own. */
export const StructureContext = createContext<
  { readonly model: GraphModel; readonly state: GraphSnapshot } | undefined
>(undefined);

const STRUCTURE: Projection = {
  layout: 'flow',
  lens: undefined,
  groupBy: undefined,
  direction: undefined,
};
const PRESETS = Object.values(graphLenses);
const AUTOMATIC = { value: '', label: TOOLBAR.automatic };
const GROUP_OPTIONS = Object.entries(TOOLBAR.group).map(([value, label]) => ({ value, label }));

// An absent choice leaves the decision to the lens or the type's hints. An empty list turns both off.
function grouping(value: string): GraphLens['groupBy'] | undefined {
  switch (value) {
    case 'none':
      return [];
    case 'scope':
      return [{ by: 'scope', dimension: '' }];
    case 'kind':
    case 'connection':
    case 'plugin':
      return [{ by: value }];
    default:
      return undefined;
  }
}

/**
 * Bind one toolbar and one canvas to the same choices. Only Explore can ask the history for facts: the explorer's choices go to the model, which reads again when a lens or grouping needs other facts. A statement's result draws from the answer it already holds, so
 * its choices are kept apart from the explorer's, in the tab's memory, and read nothing.
 */
export function useStructure(surface: 'explore' | 'query'): StructureBinding {
  const tab = useContext(StructureContext);
  const explore = surface === 'explore' ? tab : undefined;
  const [local, setLocal] = useState(STRUCTURE);
  const [closed, setClosed] = useState<Closed>();
  const query = tab?.state.queryProjection ?? local;
  const chosen = explore?.state.projection ?? query;
  const { layout, lens, groupBy, direction } = chosen;
  const choices = explore?.state.graphLensChoices ?? PRESETS;
  const options = useMemo(
    () => [AUTOMATIC, ...choices.map(({ id, label }) => ({ value: id, label }))],
    [choices],
  );
  const group = groupBy === undefined ? 'auto' : (groupBy[0]?.by ?? 'none');
  const project = (next: Projection) => {
    if (explore) {
      // Showing the status is not a structure choice: this changes the drawing and leaves it as it is.
      explore.model.setProjection(
        next.lens,
        explore.state.projection.status,
        next.layout,
        next.groupBy,
        next.direction,
      );
    } else if (tab) {
      tab.model.setQueryProjection(next);
    } else {
      setLocal(next);
    }
  };

  const structure: GraphStructureControls = {
    layout,
    onLayoutChange: (next) => {
      project({ ...chosen, layout: next });
    },
    lens: {
      value: lens?.id ?? AUTOMATIC.value,
      options,
      // Another lens brings its own direction.
      onValueChange: (value) => {
        project({ ...chosen, lens: choices.find(({ id }) => id === value), direction: undefined });
      },
    },
    groupBy: {
      value: group,
      options: GROUP_OPTIONS,
      onValueChange: (value) => {
        project({ ...chosen, groupBy: grouping(value) });
      },
    },
  };

  // Live batches, list selections and opening a frame do not start a new drawing. A new answer does.
  const origin = explore ? explore.state.scene?.centreId : tab?.state.query.resultId;
  const fit =
    layout === 'flow' ? JSON.stringify([origin, explore?.state.depth, lens?.id, group]) : undefined;
  const canvasChoices: StructureBinding['canvasChoices'] = {
    layout,
    direction,
    closed,
    onClosedChange: setClosed,
    onDirectionChange: (next) => {
      project({ ...chosen, direction: next });
    },
  };

  const projection = useMemo(() => ({ layout, lens, groupBy }), [layout, lens, groupBy]);
  const view = explore?.state.ui.display ?? query.display ?? 'graph';
  const onViewChange =
    explore?.model.setDisplay ??
    ((display: GraphView) => {
      project({ ...query, display });
    });
  return { structure, projection, view, onViewChange, fit, canvasChoices };
}

/**
 * What the canvas is given for a drawing that has structure: spread it first, then the nodes and lines. Rings get the layout alone. It is a hook, called on every render of the canvas whatever its state, with the drawing the projection made: that drawing cannot be an
 * argument of `useStructure`, which makes the projection. The frames closed by the person are one list for as long as the drawing and the closed frames stay the same, so that the canvas has no reason to derive its frames, rows and layout again.
 */
export function useStructureCanvas(
  { fit, canvasChoices }: StructureBinding,
  drawing: Drawing | undefined,
): CanvasStructure {
  const { layout, direction, closed, onClosedChange, onDirectionChange } = canvasChoices;
  const ids = fit !== undefined && closed?.drawing === fit ? closed.ids : undefined;
  const source = drawing?.groups;
  const groups = useMemo(
    () =>
      ids === undefined || source === undefined
        ? source
        : source.map((frame) => (ids.has(frame.id) ? { ...frame, collapsed: true } : frame)),
    [source, ids],
  );
  const base = { layout, viewToggle: 'external' } as const;
  if (fit === undefined || drawing === undefined) {
    return base;
  }

  return {
    ...base,
    groups,
    lanes: drawing.lanes,
    boundaries: drawing.boundaries,
    spine: drawing.spine,
    direction: direction ?? drawing.direction,
    onDirectionChange,
    onCollapse: (id, collapse) => {
      // Remember original frame ids only. A frame that has left the drawing shouldn't grow the set forever.
      const next = new Set<string>();
      for (const frame of drawing.groups) {
        if (frame.id === id ? collapse : ids?.has(frame.id)) {
          next.add(frame.id);
        }
      }

      onClosedChange(next.size === 0 ? undefined : { drawing: fit, ids: next });
    },
  };
}
