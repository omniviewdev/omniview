import { useMemo, useState } from 'react';
import { boundaryChoices, placeBoundaries, type BoundaryRun } from './boundaryRuns';
import type { GraphScene, GraphSceneNode } from './engine';
import { frameCrossings, type FrameCrossing } from './frameCrossings';
import { frameLabels, type FrameLabel, type FrameLabels } from './frameLabels';
import { flowLabel } from './geometry';
import { laneBands, type LaneBand } from './laneBands';
import type { GraphLayout } from './layout';
import type { GraphModel } from './model';
import type { ShapedGraph } from './shape';
import type { CanvasNode, GraphBoundary, GraphCanvasReady, GraphFlowDirection } from './types';

type Input = Pick<GraphCanvasReady, 'groups' | 'lanes' | 'boundaries' | 'onCollapse'> & {
  readonly layout?: GraphLayout | undefined;
  readonly model?: Pick<GraphModel, 'nodes' | 'byId'> | undefined;
  readonly shaped?: ShapedGraph | undefined;
  readonly direction: GraphFlowDirection;
  readonly visibleIds?: ReadonlySet<string> | undefined;
};

type Outlines = {
  readonly choices: readonly GraphBoundary[];
  readonly runs: readonly BoundaryRun[];
};
type Control = Pick<FrameLabel, 'label' | 'box' | 'count' | 'activity' | 'collapsed'>;

/** World-space paint and the text alternative share the same disclosure decisions. */
export type FrameDecoration = FrameLabels &
  Outlines & {
    readonly scopes: ReadonlyMap<string, string>;
    /** The nodes whose frame is drawn with its name, which a card then leaves off its second line. */
    readonly framed: ReadonlySet<string>;
    readonly bands: readonly LaneBand[];
    readonly direction: GraphFlowDirection;
    readonly crossings: readonly FrameCrossing[];
    readonly controls: ReadonlyMap<string, Control>;
    readonly onCollapse: GraphCanvasReady['onCollapse'];
  };

const NO_CONTROLS: FrameDecoration['controls'] = new Map();
const NO_BANDS: readonly LaneBand[] = [];
const NO_CHOICES: Outlines['choices'] = [];
const NO_RUNS: Outlines['runs'] = [];

/** Whether two lists of the menu say the same, so that what was placed for one serves the other. */
function sameChoices(a: Outlines['choices'], b: Outlines['choices']): boolean {
  return (
    a === b ||
    (a.length === b.length &&
      a.every((one, i) => {
        const other = b[i]!;
        return (
          one.id === other.id &&
          one.label === other.label &&
          one.kind === other.kind &&
          one.hue === other.hue &&
          one.memberIds.length === other.memberIds.length &&
          one.memberIds.every((id, at) => id === other.memberIds[at])
        );
      }))
  );
}

/** A protected member can keep a frame on screen beside its summary. Give that frame just one button, keyed by the original group in both states. */
function controlsFor(
  labels: FrameLabels,
  layout: GraphLayout,
  shaped: ShapedGraph | undefined,
): FrameDecoration['controls'] {
  const controls = new Map<string, Control>();
  for (const group of labels.groups) {
    controls.set(group.id, group);
  }

  if (shaped !== undefined) {
    for (const [summaryId, groupId] of shaped.groupForSummary) {
      const placed = layout.byId.get(summaryId);
      if (placed !== undefined && !controls.has(groupId)) {
        controls.set(groupId, {
          ...labels.summaries.get(summaryId)!,
          box: placed.box,
          collapsed: true,
        });
      }
    }
  }

  return controls;
}

/** Resolve innermost scopes by identity, not by comparing the possibly repeated or shortened labels in the drawing. */
function scopesFor(
  nodes: readonly CanvasNode[],
  { names, groups }: Pick<FrameLabels, 'names' | 'groups'>,
): Pick<FrameDecoration, 'scopes' | 'framed'> {
  const scopes = new Map<string, string>();
  const framed = new Set<string>();
  if (names.size > 0) {
    const drawn = new Set(groups.map((frame) => frame.id));
    for (const { id, groupId } of nodes) {
      const name = groupId === undefined ? undefined : names.get(groupId);
      if (name !== undefined) {
        scopes.set(id, name);
        if (drawn.has(groupId!)) {
          framed.add(id);
        }
      }
    }
  }

  return { scopes, framed };
}

/** No camera input. Toggling an outline does not rebuild frame labels, re-intersect routes or change an engine's scene. */
export function useFrameDecoration({
  layout,
  model,
  groups,
  lanes,
  shaped,
  direction,
  boundaries,
  visibleIds,
  onCollapse,
}: Input): FrameDecoration | undefined {
  const enabled =
    (groups?.length ?? 0) > 0 || (lanes?.length ?? 0) > 0 || (boundaries?.length ?? 0) > 0;
  const drawing = enabled && layout?.flow !== undefined ? layout : undefined;
  const labels = useMemo(() => {
    if (drawing === undefined || model === undefined) {
      return undefined;
    }

    const result = frameLabels(drawing, model, groups ?? [], lanes, shaped);
    return { ...result, ...scopesFor(shaped?.nodes ?? model.nodes, result) };
  }, [drawing, model, groups, lanes, shaped]);
  const interactive = onCollapse !== undefined;
  const controls = useMemo(
    () =>
      interactive && labels !== undefined && drawing !== undefined
        ? controlsFor(labels, drawing, shaped)
        : NO_CONTROLS,
    [interactive, labels, drawing, shaped],
  );
  const intersections = useMemo(
    () => (drawing !== undefined && groups !== undefined ? frameCrossings(drawing, groups) : []),
    [drawing, groups],
  );
  const crossings = useMemo(() => {
    if (
      intersections.length === 0 ||
      labels === undefined ||
      labels.groups.length === drawing?.groups?.length
    ) {
      return intersections;
    }

    // An unnamed singleton has no border to cross.
    const drawn = new Set(labels.groups.map((frame) => frame.id));
    return intersections.filter(({ groupId }) => drawn.has(groupId));
  }, [intersections, drawing, labels]);
  // The names are the caller's current words. The layout holds only where a band is.
  const bands = useMemo(
    () => (drawing === undefined ? NO_BANDS : laneBands(drawing, lanes ?? [], direction)),
    [drawing, lanes, direction],
  );
  const listed = useMemo(
    () =>
      drawing === undefined || model === undefined || boundaries === undefined
        ? NO_CHOICES
        : boundaryChoices(boundaries, model, drawing),
    [drawing, model, boundaries],
  );
  // A new observation makes a new list that most often says the same. The one held keeps the tags where they are, unplaced anew.
  const [held, setHeld] = useState(listed);
  const choices = sameChoices(held, listed) ? held : listed;
  if (choices !== held) {
    setHeld(choices);
  }

  // Of the shaping only the docked rows take room.
  const docked = shaped?.docked;
  const runs = useMemo(
    () =>
      drawing === undefined || choices.length === 0
        ? NO_RUNS
        : placeBoundaries(drawing, choices, { direction, visibleIds, bands, docked }),
    [drawing, choices, direction, visibleIds, bands, docked],
  );
  return useMemo(
    () =>
      labels === undefined || drawing === undefined
        ? undefined
        : { ...labels, choices, runs, bands, direction, crossings, controls, onCollapse },
    [labels, drawing, choices, runs, bands, direction, crossings, controls, onCollapse],
  );
}

/** A summary's card computes totals from the whole membership. A restricted observation contributes to the count, never the verdict. */
function summaryMembers(members: GraphSceneNode['members']): GraphSceneNode['members'] {
  if (members === undefined) {
    return undefined;
  }

  let safe: CanvasNode[] | undefined;
  for (const [index, member] of members.entries()) {
    if (
      member.activity !== undefined &&
      (member.state === 'unknown' || member.state === 'unavailable')
    ) {
      safe ??= members.slice();
      safe[index] = { ...member, activity: undefined };
    }
  }

  return safe ?? members;
}

/** Both renderers get the safe names, including tooltips and the scope in a card's second line. Never mutate the scene retained for the next repaint. */
export function useDecoratedScene(
  scene: GraphScene | undefined,
  decoration: FrameDecoration | undefined,
): GraphScene | undefined {
  const groups = decoration?.groups;
  const summaries = decoration?.summaries;
  const scopes = decoration?.scopes;
  return useMemo(() => {
    if (
      scene === undefined ||
      groups === undefined ||
      summaries === undefined ||
      scopes === undefined
    ) {
      return scene;
    }

    let nodes: GraphSceneNode[] | undefined;
    for (const [index, node] of scene.nodes.entries()) {
      const scope =
        node.state === 'unknown' || node.state === 'unavailable' ? undefined : scopes.get(node.id);
      const summary = summaries.get(node.id);
      if (summary !== undefined) {
        const members = summaryMembers(node.members);
        const label = flowLabel(summary.label, 'summary');
        if (
          members !== node.members ||
          node.label !== label ||
          node.fullLabel !== summary.label ||
          node.activity !== summary.activity ||
          node.scope !== scope
        ) {
          nodes ??= scene.nodes.slice();
          nodes[index] = {
            ...node,
            label,
            fullLabel: summary.label,
            scope,
            members,
            activity: summary.activity,
          };
        }
      } else if (scope !== node.scope) {
        nodes ??= scene.nodes.slice();
        nodes[index] = { ...node, scope };
      }
    }

    if (nodes === undefined && groups.length === 0 && (scene.groups?.length ?? 0) === 0) {
      return scene;
    }

    return { ...scene, groups, nodes: nodes ?? scene.nodes };
  }, [scene, groups, summaries, scopes]);
}
