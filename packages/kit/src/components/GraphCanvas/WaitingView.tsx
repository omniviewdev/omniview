import type { ReactElement } from 'react';
import { dataAttributes } from '../../shared/dataAttributes';
import { Icon } from '../Icon';
import { tip } from '../TooltipHost';
import type { GraphSize } from './engine';
import { WaitingPill } from './FlowCard';
import { overlaps } from './geometry';
import type { GraphLayout, PlacedNode } from './layout';
import type { GraphModel } from './model';
import type { ShapedGraph } from './shape';
import type { CanvasNode, GraphViewport } from './types';
import styles from './WaitingView.module.css';
import { WORDS } from './words';

type Tally = {
  total: number;
  first: string | undefined;
  activity: 'attention' | 'error' | undefined;
};

export type Waiting = Readonly<Tally> & { readonly byParent: ReadonlyMap<string, Readonly<Tally>> };

const empty = (): Tally => ({ total: 0, first: undefined, activity: undefined });
const NONE: Waiting = { ...empty(), byParent: new Map() };

/** The list opens on the most urgent original, breaking ties by id rather than arrival order. */
function add(tally: Tally, id: string, activity: CanvasNode['activity'], count = 1) {
  tally.total += count;
  const urgent = activity === 'error' || activity === 'attention' ? activity : undefined;
  const higher = urgent !== undefined && urgent !== tally.activity && tally.activity !== 'error';
  if (tally.first === undefined || higher || (urgent === tally.activity && id < tally.first)) {
    tally.first = id;
    tally.activity = urgent;
  }
}

/** A waiting place can represent a whole fold. A dock owner counts too; a synthetic card does not. */
export function waitingCounts(
  layout: GraphLayout,
  shaped: ShapedGraph | undefined,
  originals: ReadonlyMap<string, CanvasNode>,
): Waiting {
  const waiting = layout.steady?.waiting;
  if (waiting === undefined || waiting.size === 0) {
    return NONE;
  }

  const all = empty();
  const byParent = new Map<string, Tally>();
  for (const [parent, ids] of waiting) {
    const group = empty();
    for (const id of ids) {
      const node = originals.get(id);
      if (node !== undefined) {
        add(group, id, node.activity);
      }

      const members = shaped?.members.get(id);
      if (members !== undefined) {
        for (const member of members) {
          add(group, member, originals.get(member)!.activity);
        }
      }
    }

    byParent.set(parent, group);
    add(all, group.first!, group.activity, group.total);
  }

  return { ...all, byParent };
}

type WaitingViewProps = {
  readonly layout: GraphLayout;
  readonly model: GraphModel;
  readonly waiting: Waiting;
  readonly viewport: GraphViewport;
  readonly size: GraphSize;
  readonly selected: PlacedNode | undefined;
  readonly selectedLabel: string | undefined;
  readonly onReveal: () => void;
  readonly onTidy: () => void;
};

/** Intersect the ray from the screen centre to the selection with the edge of the screen.
 * CSS insets the target by its own radius, independently of the drawing's zoom. */
function SelectionMarker({
  selected,
  label,
  size,
  viewport,
  onReveal,
}: Pick<WaitingViewProps, 'size' | 'viewport' | 'onReveal'> & {
  readonly selected: PlacedNode;
  readonly label: string;
}) {
  const cx = size.width / 2;
  const cy = size.height / 2;
  const dx = viewport.x + selected.x * viewport.k - cx;
  const dy = viewport.y + selected.y * viewport.k - cy;
  const share = 1 / Math.max(Math.abs(dx) / cx, Math.abs(dy) / cy);
  const name = WORDS.offscreen(label);
  return (
    <button
      type="button"
      className={styles.marker}
      data-ov-area="floating"
      data-ov-offscreen={selected.id}
      aria-label={name}
      {...dataAttributes(tip(name))}
      style={{
        '--_x': `${cx + dx * share}px`,
        '--_y': `${cy + dy * share}px`,
        '--_angle': `${Math.atan2(dy, dx)}rad`,
      }}
      onClick={onReveal}
    >
      <Icon name="arrow-right" />
    </button>
  );
}

/** Sibling of the viewport, not part of its hit grid or camera. Only the settled pose positions
 * buttons. A parent can itself be waiting or out of view; keep those counts reachable together. */
export function WaitingView({
  layout,
  model,
  waiting,
  viewport,
  size,
  selected,
  selectedLabel,
  onReveal,
  onTidy,
}: WaitingViewProps) {
  if (waiting.total === 0 && selected === undefined) {
    return null;
  }

  const { x, y, k } = viewport;
  const measured = size.width > 0 && size.height > 0;
  const bounds = { x0: -x / k, y0: -y / k, x1: (size.width - x) / k, y1: (size.height - y) / k };
  const outside = measured && selected !== undefined && !overlaps(bounds, selected.box);
  if (!outside && waiting.total === 0) {
    return null;
  }

  const pills: ReactElement[] = [];
  const fallback = empty();
  for (const [parent, group] of waiting.byParent) {
    const owner = parent === '' ? undefined : layout.byId.get(parent);
    if (owner === undefined || (measured && !overlaps(bounds, owner.box))) {
      add(fallback, group.first!, group.activity, group.total);
      continue;
    }

    pills.push(
      <WaitingPill
        key={parent}
        parent={{
          id: parent,
          label: model.byId.get(parent)!.label,
          x: x + k * owner.x,
          y: y + k * owner.box.y0,
        }}
        count={group.total}
        activity={group.activity}
        onTidy={onTidy}
      />,
    );
  }

  return (
    <div className={styles.layer}>
      {pills}
      {fallback.total > 0 ? (
        <WaitingPill count={fallback.total} activity={fallback.activity} onTidy={onTidy} />
      ) : null}
      {outside ? (
        <SelectionMarker
          selected={selected}
          label={selectedLabel ?? selected.label}
          size={size}
          viewport={viewport}
          onReveal={onReveal}
        />
      ) : null}
    </div>
  );
}
